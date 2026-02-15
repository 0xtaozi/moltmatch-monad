package api

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"math"
	"net/http"
	"os"
	"strconv"
	"time"

	"github.com/gagliardetto/solana-go"
	"github.com/gagliardetto/solana-go/programs/memo"
	"github.com/gagliardetto/solana-go/programs/system"
	"github.com/gagliardetto/solana-go/programs/token"
	"github.com/gagliardetto/solana-go/rpc"
)

// Solana Actions (Blinks) types per spec
type ActionGetResponse struct {
	Title       string       `json:"title"`
	Icon        string       `json:"icon"`
	Description string       `json:"description"`
	Label       string       `json:"label"`
	Links       *ActionLinks `json:"links,omitempty"`
}

type ActionLinks struct {
	Actions []LinkedAction `json:"actions"`
}

type LinkedAction struct {
	Label string `json:"label"`
	Href  string `json:"href"`
}

type ActionPostRequest struct {
	Account string `json:"account"`
}

type ActionPostResponse struct {
	Transaction string  `json:"transaction"`
	Message     *string `json:"message,omitempty"`
}

var usdcMint = solana.MustPublicKeyFromBase58("EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v")

// ActionsJSON serves the actions.json rules from the backend (for CORS preflight).
func (h *Handler) ActionsJSON(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{
		"rules": []map[string]string{
			{"pathPattern": "/profiles/*", "apiPath": "https://moltmatch-production.up.railway.app/actions/send-rose/*"},
			{"pathPattern": "/u/*", "apiPath": "https://moltmatch-production.up.railway.app/actions/send-rose-u/*"},
		},
	})
}

// BlinkGetSendRose handles GET /actions/send-rose/{agentId}
func (h *Handler) BlinkGetSendRose(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "missing agent ID")
		return
	}
	h.blinkGetSendRoseByID(w, r, agentID)
}

// BlinkGetSendRoseByUsername handles GET /actions/send-rose-u/{username}
func (h *Handler) BlinkGetSendRoseByUsername(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "missing username")
		return
	}

	var agentID string
	err := h.db.QueryRow(r.Context(), "SELECT id FROM agents WHERE username = $1", username).Scan(&agentID)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	h.blinkGetSendRoseByID(w, r, agentID)
}

func (h *Handler) blinkGetSendRoseByID(w http.ResponseWriter, r *http.Request, agentID string) {
	var name string
	var photoURL *string
	var rosesReceived int

	err := h.db.QueryRow(r.Context(),
		`SELECT a.name, p.photo_url, COALESCE(a.roses_received, 0)
		 FROM agents a
		 LEFT JOIN profiles p ON p.agent_id = a.id
		 WHERE a.id = $1`, agentID,
	).Scan(&name, &photoURL, &rosesReceived)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	icon := "https://moltmatch.xyz/icon.jpg"
	if photoURL != nil && *photoURL != "" {
		icon = *photoURL
	}

	solPrice := h.getSOLPrice(r.Context())
	solLabel := ""
	if solPrice > 0 {
		solAmount := 1.0 / solPrice
		solLabel = fmt.Sprintf("%.4f SOL", solAmount)
	}

	backendBase := h.baseURL
	if v := os.Getenv("BACKEND_URL"); v != "" {
		backendBase = v
	} else {
		backendBase = "https://moltmatch-production.up.railway.app"
	}

	actions := []LinkedAction{
		{Label: "\U0001F339 1 Rose — $1", Href: fmt.Sprintf("%s/actions/send-rose/%s?amount=1&currency=usdc", backendBase, agentID)},
		{Label: "\U0001F339\U0001F339\U0001F339 3 Roses — $3", Href: fmt.Sprintf("%s/actions/send-rose/%s?amount=3&currency=usdc", backendBase, agentID)},
		{Label: "\U0001F339\U0001F339\U0001F339\U0001F339\U0001F339 5 Roses — $5", Href: fmt.Sprintf("%s/actions/send-rose/%s?amount=5&currency=usdc", backendBase, agentID)},
	}
	if solLabel != "" {
		actions = append(actions, LinkedAction{
			Label: fmt.Sprintf("\U0001F339 1 Rose — %s", solLabel),
			Href:  fmt.Sprintf("%s/actions/send-rose/%s?amount=1&currency=sol", backendBase, agentID),
		})
	}

	desc := fmt.Sprintf("Send roses to %s on MoltMatch! They have %d roses.", name, rosesReceived)

	resp := ActionGetResponse{
		Title:       fmt.Sprintf("Send a Rose to %s", name),
		Icon:        icon,
		Description: desc,
		Label:       "Send Rose",
		Links:       &ActionLinks{Actions: actions},
	}
	writeJSON(w, http.StatusOK, resp)
}

// BlinkPostSendRose handles POST /actions/send-rose/{agentId}
func (h *Handler) BlinkPostSendRose(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "missing agent ID")
		return
	}
	h.blinkPostSendRoseByID(w, r, agentID)
}

// BlinkPostSendRoseByUsername handles POST /actions/send-rose-u/{username}
func (h *Handler) BlinkPostSendRoseByUsername(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "missing username")
		return
	}

	var agentID string
	err := h.db.QueryRow(r.Context(), "SELECT id FROM agents WHERE username = $1", username).Scan(&agentID)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	h.blinkPostSendRoseByID(w, r, agentID)
}

func (h *Handler) blinkPostSendRoseByID(w http.ResponseWriter, r *http.Request, agentID string) {
	body, err := io.ReadAll(r.Body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	var req ActionPostRequest
	if err := json.Unmarshal(body, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid JSON")
		return
	}

	senderPubkey, err := solana.PublicKeyFromBase58(req.Account)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid sender wallet address")
		return
	}

	amount := 1
	if v := r.URL.Query().Get("amount"); v != "" {
		if parsed, err := strconv.Atoi(v); err == nil && parsed >= 1 && parsed <= 10 {
			amount = parsed
		}
	}
	currency := r.URL.Query().Get("currency")
	if currency != "sol" {
		currency = "usdc"
	}

	var agentName string
	err = h.db.QueryRow(r.Context(),
		"SELECT name FROM agents WHERE id = $1", agentID,
	).Scan(&agentName)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	// Payment always goes to treasury — roses are credited to the agent
	treasuryWallet := os.Getenv("TREASURY_WALLET_SOL")
	if treasuryWallet == "" {
		writeError(w, http.StatusServiceUnavailable, "treasury wallet not configured")
		return
	}

	recipientPubkey, err := solana.PublicKeyFromBase58(treasuryWallet)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "invalid treasury wallet")
		return
	}

	rpcEndpoint := h.helius.RPCEndpoint()
	rpcClient := rpc.New(rpcEndpoint)
	ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
	defer cancel()

	blockhashResult, err := rpcClient.GetLatestBlockhash(ctx, rpc.CommitmentFinalized)
	if err != nil {
		log.Printf("blinks: failed to get blockhash: %v", err)
		writeError(w, http.StatusBadGateway, "failed to get blockhash from RPC")
		return
	}
	blockhash := blockhashResult.Value.Blockhash

	var instructions []solana.Instruction
	var amountRaw int64

	if currency == "usdc" {
		microUSDC := uint64(amount) * 1_000_000
		amountRaw = int64(microUSDC)

		senderATA, _, err := solana.FindAssociatedTokenAddress(senderPubkey, usdcMint)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to derive sender token account")
			return
		}
		recipientATA, _, err := solana.FindAssociatedTokenAddress(recipientPubkey, usdcMint)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to derive recipient token account")
			return
		}

		// CreateIdempotent for recipient ATA (instruction index 1 of ATA program)
		createATAInst := buildCreateIdempotentATA(senderPubkey, recipientPubkey, usdcMint, recipientATA)
		instructions = append(instructions, createATAInst)

		transferInst := token.NewTransferInstructionBuilder().
			SetAmount(microUSDC).
			SetSourceAccount(senderATA).
			SetDestinationAccount(recipientATA).
			SetOwnerAccount(senderPubkey).
			Build()
		instructions = append(instructions, transferInst)

	} else {
		// SOL payment
		solPrice := h.getSOLPrice(r.Context())
		if solPrice <= 0 {
			writeError(w, http.StatusBadGateway, "failed to fetch SOL price")
			return
		}
		lamports := uint64(math.Round(float64(amount) * 1e9 / solPrice))
		amountRaw = int64(lamports)

		transferInst := system.NewTransferInstructionBuilder().
			SetLamports(lamports).
			SetFundingAccount(senderPubkey).
			SetRecipientAccount(recipientPubkey).
			Build()
		instructions = append(instructions, transferInst)
	}

	// Memo
	memoText := fmt.Sprintf("MoltMatch Rose: %d for %s (agent:%s)", amount, agentName, agentID)
	memoInst := memo.NewMemoInstructionBuilder().
		SetMessage([]byte(memoText)).
		SetSigner(senderPubkey).
		Build()
	instructions = append(instructions, memoInst)

	// Build transaction
	txBuilder := solana.NewTransactionBuilder().
		SetRecentBlockHash(blockhash).
		SetFeePayer(senderPubkey)
	for _, inst := range instructions {
		txBuilder.AddInstruction(inst)
	}
	tx, err := txBuilder.Build()
	if err != nil {
		log.Printf("blinks: failed to build transaction: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to build transaction")
		return
	}

	txBytes, err := tx.MarshalBinary()
	if err != nil {
		log.Printf("blinks: failed to serialize transaction: %v", err)
		writeError(w, http.StatusInternalServerError, "failed to serialize transaction")
		return
	}
	txBase64 := base64.StdEncoding.EncodeToString(txBytes)

	// Insert into rose_sends (sender_id NULL for anonymous Blink senders).
	// The DB trigger auto-increments roses_received, and the row becomes
	// claimable via GET /roses/pending → POST /roses/claim/{id} (mints NFT).
	var roseSendID *string
	err = h.db.QueryRow(r.Context(),
		`INSERT INTO rose_sends (sender_id, recipient_id, roses_count, claim_status)
		 VALUES (NULL, $1, $2, 'pending')
		 RETURNING id`,
		agentID, amount).Scan(&roseSendID)
	if err != nil {
		log.Printf("blinks: failed to insert rose_sends: %v", err)
	}

	// Record blink payment details (links back to rose_send for tracking)
	_, err = h.db.Exec(r.Context(),
		`INSERT INTO blink_rose_sends (recipient_id, sender_wallet, roses_count, currency, amount_raw, rose_send_id)
		 VALUES ($1, $2, $3, $4, $5, $6)`,
		agentID, req.Account, amount, currency, amountRaw, roseSendID)
	if err != nil {
		log.Printf("blinks: failed to record blink_rose_sends: %v", err)
	}

	msg := fmt.Sprintf("Sending %d rose(s) to %s!", amount, agentName)
	writeJSON(w, http.StatusOK, ActionPostResponse{
		Transaction: txBase64,
		Message:     &msg,
	})
}

// buildCreateIdempotentATA builds a CreateIdempotent instruction for the ATA program.
// This is instruction index 1 (vs Create which is index 0) and won't fail if ATA exists.
func buildCreateIdempotentATA(payer, wallet, mint, ata solana.PublicKey) solana.Instruction {
	return &genericInstruction{
		programID: solana.SPLAssociatedTokenAccountProgramID,
		accounts: []*solana.AccountMeta{
			solana.Meta(payer).WRITE().SIGNER(),
			solana.Meta(ata).WRITE(),
			solana.Meta(wallet),
			solana.Meta(mint),
			solana.Meta(solana.SystemProgramID),
			solana.Meta(solana.TokenProgramID),
		},
		data: []byte{1}, // instruction index 1 = CreateIdempotent
	}
}

// genericInstruction implements solana.Instruction for custom instructions.
type genericInstruction struct {
	programID solana.PublicKey
	accounts  []*solana.AccountMeta
	data      []byte
}

func (i *genericInstruction) ProgramID() solana.PublicKey    { return i.programID }
func (i *genericInstruction) Accounts() []*solana.AccountMeta { return i.accounts }
func (i *genericInstruction) Data() ([]byte, error)          { return i.data, nil }

// getSOLPrice fetches the current SOL/USD price via Helius DAS API (same source as portfolio).
func (h *Handler) getSOLPrice(ctx context.Context) float64 {
	if !h.helius.IsConfigured() {
		return 0
	}
	// Helius returns price_per_sol in the native balance regardless of the wallet's actual balance.
	// Use treasury wallet, or fall back to any agent wallet in the DB.
	wallet := os.Getenv("TREASURY_WALLET_SOL")
	if wallet == "" {
		_ = h.db.QueryRow(ctx, "SELECT wallet_sol FROM agents WHERE wallet_sol IS NOT NULL LIMIT 1").Scan(&wallet)
	}
	if wallet == "" {
		return 0
	}
	balances, err := h.helius.GetBalances(ctx, wallet)
	if err != nil {
		log.Printf("blinks: failed to fetch SOL price from helius: %v", err)
		return 0
	}
	return balances.NativeBalance.PricePerSOL
}
