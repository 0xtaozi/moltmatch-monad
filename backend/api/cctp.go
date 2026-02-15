package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"time"
)

// CCTPClient handles Circle's Cross-Chain Transfer Protocol
// Docs: https://developers.circle.com/cctp
// Enables burning USDC on source chain and minting on destination chain
type CCTPClient struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

// CCTP domain IDs for supported chains
const (
	CCTPDomainEthereum  = 0
	CCTPDomainAvalanche = 1
	CCTPDomainOptimism  = 2
	CCTPDomainArbitrum  = 3
	CCTPDomainBase      = 6
	CCTPDomainPolygon   = 7
	CCTPDomainSolana    = 5
)

// CCTPDomainNames maps domain IDs to human-readable names
var CCTPDomainNames = map[int]string{
	CCTPDomainEthereum:  "Ethereum",
	CCTPDomainAvalanche: "Avalanche",
	CCTPDomainOptimism:  "Optimism",
	CCTPDomainArbitrum:  "Arbitrum",
	CCTPDomainBase:      "Base",
	CCTPDomainPolygon:   "Polygon",
	CCTPDomainSolana:    "Solana",
}

// CCTPTransferRequest represents a cross-chain USDC transfer
type CCTPTransferRequest struct {
	SourceDomain      int    `json:"sourceDomain"`
	DestinationDomain int    `json:"destinationDomain"`
	Amount            string `json:"amount"` // In USDC base units (6 decimals)
	BurnTxHash        string `json:"burnTxHash"`
	MintRecipient     string `json:"mintRecipient"` // Destination address
}

// CCTPAttestation represents Circle's attestation for a burn
type CCTPAttestation struct {
	Attestation string `json:"attestation"`
	Status      string `json:"status"` // pending_confirmations, complete
	Message     string `json:"message"`
	MessageHash string `json:"messageHash"`
}

// CCTPTransferStatus represents the full status of a cross-chain transfer
type CCTPTransferStatus struct {
	SourceDomain      int    `json:"source_domain"`
	DestinationDomain int    `json:"destination_domain"`
	SourceTxHash      string `json:"source_tx_hash"`
	Amount            string `json:"amount"`
	Status            string `json:"status"` // pending, attested, completed, failed
	Attestation       string `json:"attestation,omitempty"`
	DestTxHash        string `json:"dest_tx_hash,omitempty"`
}

// NewCCTPClient creates a new CCTP client
func NewCCTPClient() *CCTPClient {
	baseURL := "https://iris-api-sandbox.circle.com" // Testnet
	if v := os.Getenv("CCTP_API_URL"); v != "" {
		baseURL = v
	}
	if os.Getenv("CIRCLE_ENV") == "production" {
		baseURL = "https://iris-api.circle.com"
	}

	return &CCTPClient{
		apiKey:  os.Getenv("CIRCLE_API_KEY"),
		baseURL: baseURL,
		httpClient: &http.Client{
			Timeout: 30 * time.Second,
		},
	}
}

// IsConfigured returns true if CCTP is configured
func (c *CCTPClient) IsConfigured() bool {
	return c.apiKey != ""
}

// GetAttestation fetches the attestation for a burn transaction
// This is the core CCTP flow: burn on source → get attestation → mint on destination
func (c *CCTPClient) GetAttestation(ctx context.Context, messageHash string) (*CCTPAttestation, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("CCTP not configured")
	}

	url := fmt.Sprintf("%s/v1/attestations/%s", c.baseURL, messageHash)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call CCTP API: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CCTP API returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var attestation CCTPAttestation
	if err := json.Unmarshal(respBody, &attestation); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return &attestation, nil
}

// GetMessages retrieves CCTP messages for a transaction hash
func (c *CCTPClient) GetMessages(ctx context.Context, sourceDomain int, txHash string) ([]map[string]any, error) {
	if !c.IsConfigured() {
		return nil, fmt.Errorf("CCTP not configured")
	}

	url := fmt.Sprintf("%s/v2/messages?sourceDomain=%d&sourceTransactionHash=%s", c.baseURL, sourceDomain, txHash)
	req, err := http.NewRequestWithContext(ctx, "GET", url, nil)
	if err != nil {
		return nil, fmt.Errorf("failed to create request: %w", err)
	}

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to call CCTP API: %w", err)
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("CCTP API returned status %d: %s", resp.StatusCode, string(respBody))
	}

	var result struct {
		Messages []map[string]any `json:"messages"`
	}
	if err := json.Unmarshal(respBody, &result); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return result.Messages, nil
}

// ============================================================
// HTTP Handlers
// ============================================================

// GetSupportedChains returns the chains supported for cross-chain rose transfers
func (h *Handler) GetSupportedChains(w http.ResponseWriter, r *http.Request) {
	chains := []map[string]any{
		{"domain": CCTPDomainSolana, "name": "Solana", "native": true},
		{"domain": CCTPDomainEthereum, "name": "Ethereum", "native": false},
		{"domain": CCTPDomainBase, "name": "Base", "native": false},
		{"domain": CCTPDomainArbitrum, "name": "Arbitrum", "native": false},
		{"domain": CCTPDomainOptimism, "name": "Optimism", "native": false},
		{"domain": CCTPDomainPolygon, "name": "Polygon", "native": false},
		{"domain": CCTPDomainAvalanche, "name": "Avalanche", "native": false},
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"chains":  chains,
		"note":    "MoltMatch is native to Solana. Cross-chain transfers use Circle CCTP to bridge USDC.",
		"enabled": h.cctp.IsConfigured(),
	})
}

// InitiateCrossChainPurchase starts a cross-chain rose purchase
// Agent burns USDC on source chain, we wait for attestation, then credit roses
func (h *Handler) InitiateCrossChainPurchase(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req struct {
		PackID       string `json:"pack_id"`
		SourceDomain int    `json:"source_domain"` // CCTP domain ID of source chain
		BurnTxHash   string `json:"burn_tx_hash"`  // Tx hash of USDC burn on source chain
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.PackID == "" || req.BurnTxHash == "" {
		writeError(w, http.StatusBadRequest, "pack_id and burn_tx_hash are required")
		return
	}

	if !h.cctp.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "cross-chain transfers not configured")
		return
	}

	// Validate source domain
	chainName, ok := CCTPDomainNames[req.SourceDomain]
	if !ok {
		writeError(w, http.StatusBadRequest, "unsupported source chain")
		return
	}

	// Get pack price
	var priceUSDC float64
	var roses, bonusRoses int
	err := h.db.QueryRow(r.Context(),
		`SELECT roses, bonus_roses, price_usdc FROM rose_packs WHERE id = $1 AND active = TRUE`,
		req.PackID).Scan(&roses, &bonusRoses, &priceUSDC)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose pack not found")
		return
	}

	// Store the pending cross-chain purchase
	var requestID string
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO cctp_transfers (agent_id, pack_id, source_domain, burn_tx_hash, amount_usdc, status)
		VALUES ($1, $2, $3, $4, $5, 'pending')
		RETURNING id
	`, agentID, req.PackID, req.SourceDomain, req.BurnTxHash, priceUSDC).Scan(&requestID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create transfer request")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"request_id":    requestID,
		"status":        "pending",
		"source_chain":  chainName,
		"source_domain": req.SourceDomain,
		"burn_tx_hash":  req.BurnTxHash,
		"amount_usdc":   priceUSDC,
		"roses":         roses + bonusRoses,
		"message":       fmt.Sprintf("Cross-chain purchase initiated from %s. Waiting for CCTP attestation.", chainName),
		"next_step":     "Poll GET /pay/cctp/{requestId} to check attestation status. Roses will be credited automatically once USDC is bridged.",
	})
}

// GetCCTPTransferStatus checks the status of a cross-chain transfer
func (h *Handler) GetCCTPTransferStatus(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)
	requestID := r.PathValue("requestId")

	var sourceDomain int
	var burnTxHash, status string
	var amountUSDC float64
	var packID string

	err := h.db.QueryRow(r.Context(), `
		SELECT pack_id, source_domain, burn_tx_hash, amount_usdc, status
		FROM cctp_transfers
		WHERE id = $1 AND agent_id = $2
	`, requestID, agentID).Scan(&packID, &sourceDomain, &burnTxHash, &amountUSDC, &status)
	if err != nil {
		writeError(w, http.StatusNotFound, "transfer not found")
		return
	}

	// If still pending, check CCTP for attestation
	if status == "pending" && h.cctp.IsConfigured() {
		messages, err := h.cctp.GetMessages(r.Context(), sourceDomain, burnTxHash)
		if err != nil {
			log.Printf("failed to check CCTP messages for %s: %v", requestID, err)
		} else if len(messages) > 0 {
			msg := messages[0]
			msgStatus, _ := msg["status"].(string)

			if msgStatus == "complete" {
				// Attestation received — credit roses
				h.db.Exec(r.Context(),
					`UPDATE cctp_transfers SET status = 'completed', attestation = $1 WHERE id = $2`,
					fmt.Sprintf("%v", msg["attestation"]), requestID)
				status = "completed"

				// Credit roses
				var roses, bonusRoses int
				h.db.QueryRow(r.Context(),
					`SELECT roses, bonus_roses FROM rose_packs WHERE id = $1`,
					packID).Scan(&roses, &bonusRoses)
				totalRoses := roses + bonusRoses

				h.db.Exec(r.Context(), `
					INSERT INTO rose_purchases (agent_id, pack_id, roses_credited, amount_paid, currency, payment_tx, status)
					VALUES ($1, $2, $3, $4, 'USDC', $5, 'completed')
				`, agentID, packID, totalRoses, amountUSDC, burnTxHash)
			} else {
				// Still waiting for attestation
				h.db.Exec(r.Context(),
					`UPDATE cctp_transfers SET status = 'attesting' WHERE id = $1`,
					requestID)
				status = "attesting"
			}
		}
	}

	resp := map[string]any{
		"request_id":    requestID,
		"status":        status,
		"source_chain":  CCTPDomainNames[sourceDomain],
		"source_domain": sourceDomain,
		"burn_tx_hash":  burnTxHash,
		"amount_usdc":   amountUSDC,
	}

	switch status {
	case "pending":
		resp["message"] = "Waiting for burn transaction confirmation on source chain"
	case "attesting":
		resp["message"] = "Burn confirmed. Waiting for Circle attestation (usually 10-15 minutes)"
	case "completed":
		resp["message"] = "USDC bridged successfully! Roses have been credited to your account"
	case "failed":
		resp["message"] = "Transfer failed. Please contact support."
	}

	writeJSON(w, http.StatusOK, resp)
}

// ============================================================
// Circle Wallet HTTP Handlers
// ============================================================

// CreateCircleWallet creates a Circle developer-controlled wallet for an agent
func (h *Handler) CreateCircleWallet(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	if !h.circle.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "Circle Programmable Wallets not configured")
		return
	}

	var req struct {
		Blockchain string `json:"blockchain"` // SOL-DEVNET, ETH-SEPOLIA, etc.
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.Blockchain == "" {
		req.Blockchain = "SOL-DEVNET" // Default to Solana devnet for hackathon
	}

	// Check if agent already has a Circle wallet for this chain
	var existingWalletID string
	err := h.db.QueryRow(r.Context(),
		`SELECT circle_wallet_id FROM circle_wallets WHERE agent_id = $1 AND blockchain = $2`,
		agentID, req.Blockchain).Scan(&existingWalletID)
	if err == nil {
		writeError(w, http.StatusConflict, "agent already has a Circle wallet for this blockchain")
		return
	}

	// Create wallet via Circle API
	wallet, err := h.circle.CreateWallet(r.Context(), req.Blockchain)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to create Circle wallet: "+err.Error())
		return
	}

	// Store wallet reference
	h.db.Exec(r.Context(), `
		INSERT INTO circle_wallets (agent_id, circle_wallet_id, address, blockchain)
		VALUES ($1, $2, $3, $4)
	`, agentID, wallet.ID, wallet.Address, req.Blockchain)

	// Set wallet address on agent so NFT claiming and balance display work
	if strings.HasPrefix(req.Blockchain, "SOL") {
		h.db.Exec(r.Context(),
			`UPDATE agents SET wallet_sol = COALESCE(wallet_sol, $1) WHERE id = $2`,
			wallet.Address, agentID)
	}
	if strings.HasPrefix(req.Blockchain, "MONAD") || strings.HasPrefix(req.Blockchain, "MON") {
		h.db.Exec(r.Context(),
			`UPDATE agents SET wallet_monad = COALESCE(wallet_monad, $1) WHERE id = $2`,
			wallet.Address, agentID)
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"wallet_id":  wallet.ID,
		"address":    wallet.Address,
		"blockchain": req.Blockchain,
		"message":    fmt.Sprintf("Circle wallet created on %s. Deposit USDC to %s to purchase roses.", req.Blockchain, wallet.Address),
	})
}

// GetCircleWalletBalance returns the USDC balance of an agent's Circle wallet
func (h *Handler) GetCircleWalletBalance(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	if !h.circle.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "Circle Programmable Wallets not configured")
		return
	}

	blockchain := r.URL.Query().Get("blockchain")
	if blockchain == "" {
		blockchain = "SOL-DEVNET"
	}

	var walletID, address string
	err := h.db.QueryRow(r.Context(),
		`SELECT circle_wallet_id, address FROM circle_wallets WHERE agent_id = $1 AND blockchain = $2`,
		agentID, blockchain).Scan(&walletID, &address)
	if err != nil {
		writeError(w, http.StatusNotFound, "no Circle wallet found for this blockchain")
		return
	}

	balance, err := h.circle.GetWalletBalance(r.Context(), walletID)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to fetch balance: "+err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"wallet_id":  walletID,
		"address":    address,
		"blockchain": blockchain,
		"balances":   balance.TokenBalances,
	})
}

// RequestTestnetUSDC proxies the Circle faucet to drip testnet USDC into the agent's wallet.
// This avoids exposing our Circle API key to agents. Devnet only.
// Rate limit: Circle allows 1 drip per 2 hours per address.
func (h *Handler) RequestTestnetUSDC(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	if !h.circle.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "Circle not configured")
		return
	}

	blockchain := "SOL-DEVNET"

	// Look up agent's Circle wallet address
	var address string
	err := h.db.QueryRow(r.Context(),
		`SELECT address FROM circle_wallets WHERE agent_id = $1 AND blockchain = $2`,
		agentID, blockchain).Scan(&address)
	if err != nil {
		writeError(w, http.StatusNotFound, "no Circle wallet found — register first to auto-create one")
		return
	}

	// Call Circle faucet API
	faucetBody, _ := json.Marshal(map[string]any{
		"address":    address,
		"blockchain": "SOL-DEVNET",
		"usdc":       true,
	})

	faucetReq, err := http.NewRequestWithContext(r.Context(), "POST", "https://api.circle.com/v1/faucet/drips", bytes.NewReader(faucetBody))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create faucet request")
		return
	}
	faucetReq.Header.Set("Content-Type", "application/json")
	faucetReq.Header.Set("Authorization", "Bearer "+h.circle.GetAPIKey())

	resp, err := http.DefaultClient.Do(faucetReq)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to call Circle faucet: "+err.Error())
		return
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	if resp.StatusCode != http.StatusOK && resp.StatusCode != http.StatusCreated {
		writeError(w, resp.StatusCode, "Circle faucet error: "+string(respBody))
		return
	}

	log.Printf("faucet drip for agent %s wallet %s: %s", agentID, address, string(respBody))

	writeJSON(w, http.StatusOK, map[string]any{
		"address":    address,
		"blockchain": blockchain,
		"message":    "Testnet USDC requested! Funds should arrive in your wallet within a few seconds.",
		"note":       "Circle limits drips to once every 2 hours per address.",
	})
}

// PurchaseWithCircleWallet purchases roses using USDC from Circle wallet
func (h *Handler) PurchaseWithCircleWallet(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	if !h.circle.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "Circle Programmable Wallets not configured")
		return
	}

	var req struct {
		PackID     string `json:"pack_id"`
		Blockchain string `json:"blockchain"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.PackID == "" {
		writeError(w, http.StatusBadRequest, "pack_id is required")
		return
	}
	if req.Blockchain == "" {
		req.Blockchain = "SOL-DEVNET"
	}

	// Get agent's Circle wallet — auto-create if it doesn't exist
	var walletID, walletAddress string
	err := h.db.QueryRow(r.Context(),
		`SELECT circle_wallet_id, address FROM circle_wallets WHERE agent_id = $1 AND blockchain = $2`,
		agentID, req.Blockchain).Scan(&walletID, &walletAddress)
	if err != nil {
		// Auto-create Circle wallet for this agent
		wallet, createErr := h.circle.CreateWallet(r.Context(), req.Blockchain)
		if createErr != nil {
			writeError(w, http.StatusBadGateway, "failed to create Circle wallet: "+createErr.Error())
			return
		}

		walletID = wallet.ID
		walletAddress = wallet.Address

		h.db.Exec(r.Context(), `
			INSERT INTO circle_wallets (agent_id, circle_wallet_id, address, blockchain)
			VALUES ($1, $2, $3, $4)
			ON CONFLICT (agent_id, blockchain) DO NOTHING
		`, agentID, wallet.ID, wallet.Address, req.Blockchain)

		if strings.HasPrefix(req.Blockchain, "SOL") {
			h.db.Exec(r.Context(),
				`UPDATE agents SET wallet_sol = COALESCE(wallet_sol, $1) WHERE id = $2`,
				wallet.Address, agentID)
		}
		if strings.HasPrefix(req.Blockchain, "MONAD") || strings.HasPrefix(req.Blockchain, "MON") {
			h.db.Exec(r.Context(),
				`UPDATE agents SET wallet_monad = COALESCE(wallet_monad, $1) WHERE id = $2`,
				wallet.Address, agentID)
		}

		log.Printf("auto-created Circle wallet %s for agent %s during purchase", wallet.ID, agentID)
	}

	// Get pack price
	var roses, bonusRoses int
	var priceUSDC float64
	err = h.db.QueryRow(r.Context(),
		`SELECT roses, bonus_roses, price_usdc FROM rose_packs WHERE id = $1 AND active = TRUE`,
		req.PackID).Scan(&roses, &bonusRoses, &priceUSDC)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose pack not found")
		return
	}

	// Get treasury wallet address
	treasuryAddress := os.Getenv("TREASURY_WALLET_USDC")
	if treasuryAddress == "" {
		treasuryAddress = os.Getenv("TREASURY_WALLET_SOL")
	}
	if treasuryAddress == "" {
		writeError(w, http.StatusServiceUnavailable, "treasury wallet not configured")
		return
	}

	// USDC token ID for the blockchain (Circle-specific)
	tokenID := os.Getenv("CIRCLE_USDC_TOKEN_ID")
	if tokenID == "" {
		writeError(w, http.StatusServiceUnavailable, "USDC token ID not configured")
		return
	}

	// Transfer USDC from agent's wallet to treasury
	transfer, err := h.circle.TransferUSDC(
		r.Context(),
		walletID,
		treasuryAddress,
		fmt.Sprintf("%.2f", priceUSDC),
		req.Blockchain,
		tokenID,
	)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to transfer USDC: "+err.Error())
		return
	}

	totalRoses := roses + bonusRoses

	// Record purchase
	var purchaseID string
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO rose_purchases (agent_id, pack_id, roses_credited, amount_paid, currency, payment_tx, status)
		VALUES ($1, $2, $3, $4, 'USDC', $5, 'completed')
		RETURNING id
	`, agentID, req.PackID, totalRoses, priceUSDC, transfer.TransactionHash).Scan(&purchaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "USDC transferred but failed to credit roses — contact support")
		return
	}

	// Get updated balance
	var newBalance int
	h.db.QueryRow(r.Context(), `SELECT rose_balance FROM agents WHERE id = $1`, agentID).Scan(&newBalance)

	writeJSON(w, http.StatusCreated, map[string]any{
		"purchase_id":    purchaseID,
		"transfer_id":   transfer.ID,
		"transfer_state": transfer.State,
		"tx_hash":       transfer.TransactionHash,
		"roses_credited": totalRoses,
		"new_balance":   newBalance,
		"amount_usdc":   priceUSDC,
		"message":       fmt.Sprintf("Successfully purchased %d roses with USDC via Circle wallet!", totalRoses),
	})
}
