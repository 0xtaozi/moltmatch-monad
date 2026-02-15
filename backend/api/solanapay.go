package api

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// SolanaPayClient handles Solana Pay transaction requests and verification
type SolanaPayClient struct {
	treasurySOL  string
	treasuryUSDC string
	usdcMint     string // USDC SPL token mint address on Solana mainnet
	rpcURL       string
	httpClient   *http.Client
}

// SolanaPayRequest represents a payment request
type SolanaPayRequest struct {
	ID          string  `json:"id"`
	AgentID     string  `json:"agent_id"`
	PackID      string  `json:"pack_id"`
	Amount      float64 `json:"amount"`
	Currency    string  `json:"currency"` // "SOL" or "USDC"
	Reference   string  `json:"reference"` // Unique reference for tracking
	Status      string  `json:"status"`    // pending, confirmed, expired
	CreatedAt   string  `json:"created_at"`
	ExpiresAt   string  `json:"expires_at"`
}

// NewSolanaPayClient creates a new Solana Pay client
func NewSolanaPayClient() *SolanaPayClient {
	treasurySOL := os.Getenv("TREASURY_WALLET_SOL")
	treasuryUSDC := os.Getenv("TREASURY_WALLET_USDC")
	if treasuryUSDC == "" {
		treasuryUSDC = treasurySOL // Same wallet can receive both
	}

	rpcURL := os.Getenv("SOLANA_RPC_URL")
	if rpcURL == "" {
		rpcURL = "https://api.mainnet-beta.solana.com"
	}

	return &SolanaPayClient{
		treasurySOL:  treasurySOL,
		treasuryUSDC: treasuryUSDC,
		usdcMint:     "EPjFWdd5AufqSSqeM2qN1xzybapC8G4wEGGkZwyTDt1v", // Mainnet USDC
		rpcURL:       rpcURL,
		httpClient: &http.Client{
			Timeout: 15 * time.Second,
		},
	}
}

// IsConfigured returns true if treasury wallets are configured
func (c *SolanaPayClient) IsConfigured() bool {
	return c.treasurySOL != ""
}

// GenerateReference creates a unique reference for tracking payments
func (c *SolanaPayClient) GenerateReference() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return base64.URLEncoding.EncodeToString(bytes), nil
}

// BuildPaymentURL creates a Solana Pay URL for the given amount
// Format: solana:<recipient>?amount=<amount>&reference=<reference>&label=<label>&message=<message>
func (c *SolanaPayClient) BuildPaymentURL(amount float64, currency, reference, packName string) (string, error) {
	var recipient string
	var params url.Values = make(url.Values)

	if currency == "USDC" {
		recipient = c.treasuryUSDC
		params.Set("spl-token", c.usdcMint)
	} else {
		recipient = c.treasurySOL
	}

	if recipient == "" {
		return "", fmt.Errorf("treasury wallet not configured for %s", currency)
	}

	params.Set("amount", fmt.Sprintf("%.6f", amount))
	params.Set("reference", reference)
	params.Set("label", "MoltMatch")
	params.Set("message", fmt.Sprintf("Purchase %s Rose Pack", packName))

	return fmt.Sprintf("solana:%s?%s", recipient, params.Encode()), nil
}

// BuildDeepLink creates a mobile deep link that opens wallet apps
func (c *SolanaPayClient) BuildDeepLink(paymentURL string) string {
	// Phantom deep link format
	return fmt.Sprintf("phantom://pay?url=%s", url.QueryEscape(paymentURL))
}

// CheckPaymentStatus checks if a payment with the given reference has been confirmed
func (c *SolanaPayClient) CheckPaymentStatus(ctx context.Context, reference string, expectedAmount float64, currency string) (bool, string, error) {
	// Use getSignaturesForAddress to find transactions referencing this address
	// The reference is encoded as a Solana public key in the transaction

	// For hackathon demo, we'll use a simplified check
	// In production, you'd use the Solana Pay SDK's findTransactionSignature

	recipient := c.treasurySOL
	if currency == "USDC" {
		recipient = c.treasuryUSDC
	}

	payload := map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "getSignaturesForAddress",
		"params": []any{
			recipient,
			map[string]any{"limit": 20},
		},
	}

	body, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, "POST", c.rpcURL, bytes.NewReader(body))
	if err != nil {
		return false, "", err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := c.httpClient.Do(req)
	if err != nil {
		return false, "", err
	}
	defer resp.Body.Close()

	respBody, _ := io.ReadAll(resp.Body)

	var rpcResp struct {
		Result []struct {
			Signature string `json:"signature"`
			Memo      string `json:"memo"`
		} `json:"result"`
	}

	if err := json.Unmarshal(respBody, &rpcResp); err != nil {
		return false, "", err
	}

	// Look for a transaction with our reference in the memo
	// Note: In production, use proper Solana Pay reference tracking
	for _, sig := range rpcResp.Result {
		if sig.Memo != "" && strings.Contains(sig.Memo, reference[:8]) {
			return true, sig.Signature, nil
		}
	}

	return false, "", nil
}

// ============================================================
// HTTP Handlers
// ============================================================

// CreateSolanaPayRequest creates a new Solana Pay payment request
func (h *Handler) CreateSolanaPayRequest(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req struct {
		PackID   string `json:"pack_id"`
		Currency string `json:"currency"` // "SOL" or "USDC"
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	if req.PackID == "" {
		writeError(w, http.StatusBadRequest, "pack_id is required")
		return
	}
	// SOL disabled for Circle hackathon — revert this commit to re-enable
	// if req.Currency != "SOL" && req.Currency != "USDC" {
	// 	req.Currency = "USDC"
	// }
	req.Currency = "USDC"

	// Get pack details
	var packName string
	var roses, bonusRoses int
	var priceSOL, priceUSDC float64
	err := h.db.QueryRow(r.Context(),
		`SELECT name, roses, bonus_roses, price_sol, price_usdc FROM rose_packs WHERE id = $1 AND active = TRUE`,
		req.PackID).Scan(&packName, &roses, &bonusRoses, &priceSOL, &priceUSDC)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose pack not found")
		return
	}

	// var amount float64
	// if req.Currency == "SOL" {
	// 	amount = priceSOL
	// } else {
	// 	amount = priceUSDC
	// }
	_ = priceSOL
	amount := priceUSDC

	// Generate unique reference
	reference, err := h.solanaPay.GenerateReference()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate payment reference")
		return
	}

	// Build payment URL
	paymentURL, err := h.solanaPay.BuildPaymentURL(amount, req.Currency, reference, packName)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	// Store the pending payment request
	var requestID string
	expiresAt := time.Now().Add(30 * time.Minute)
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO solana_pay_requests (agent_id, pack_id, amount, currency, reference, status, expires_at)
		VALUES ($1, $2, $3, $4, $5, 'pending', $6)
		RETURNING id
	`, agentID, req.PackID, amount, req.Currency, reference, expiresAt).Scan(&requestID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create payment request")
		return
	}

	writeJSON(w, http.StatusCreated, map[string]any{
		"request_id":   requestID,
		"payment_url":  paymentURL,
		"deep_link":    h.solanaPay.BuildDeepLink(paymentURL),
		"qr_data":      paymentURL, // Frontend can generate QR from this
		"amount":       amount,
		"currency":     req.Currency,
		"reference":    reference,
		"expires_at":   expiresAt.Format(time.RFC3339),
		"pack_name":    packName,
		"roses":        roses + bonusRoses,
		"instructions": "Scan QR code with Phantom, Solflare, or any Solana Pay compatible wallet",
	})
}

// VerifySolanaPayment verifies a Solana Pay payment and credits roses
func (h *Handler) VerifySolanaPayment(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)
	requestID := r.PathValue("requestId")

	if requestID == "" {
		writeError(w, http.StatusBadRequest, "request_id is required")
		return
	}

	// Get the payment request
	var packID, reference, currency, status string
	var amount float64
	var expiresAt time.Time
	err := h.db.QueryRow(r.Context(), `
		SELECT pack_id, amount, currency, reference, status, expires_at
		FROM solana_pay_requests
		WHERE id = $1 AND agent_id = $2
	`, requestID, agentID).Scan(&packID, &amount, &currency, &reference, &status, &expiresAt)
	if err == pgx.ErrNoRows {
		writeError(w, http.StatusNotFound, "payment request not found")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch payment request")
		return
	}

	if status == "confirmed" {
		writeError(w, http.StatusConflict, "payment already confirmed")
		return
	}
	if time.Now().After(expiresAt) {
		h.db.Exec(r.Context(), `UPDATE solana_pay_requests SET status = 'expired' WHERE id = $1`, requestID)
		writeError(w, http.StatusGone, "payment request has expired")
		return
	}

	// Check for payment on-chain
	confirmed, txSignature, err := h.solanaPay.CheckPaymentStatus(r.Context(), reference, amount, currency)
	if err != nil {
		writeError(w, http.StatusBadGateway, "failed to verify payment: "+err.Error())
		return
	}

	if !confirmed {
		writeJSON(w, http.StatusOK, map[string]any{
			"status":  "pending",
			"message": "Payment not yet detected. Please complete the payment and try again.",
		})
		return
	}

	// Payment confirmed! Update request and credit roses
	_, err = h.db.Exec(r.Context(), `
		UPDATE solana_pay_requests SET status = 'confirmed', tx_signature = $1 WHERE id = $2
	`, txSignature, requestID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update payment status")
		return
	}

	// Get pack details and credit roses
	var roses, bonusRoses int
	err = h.db.QueryRow(r.Context(),
		`SELECT roses, bonus_roses FROM rose_packs WHERE id = $1`,
		packID).Scan(&roses, &bonusRoses)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "payment confirmed but failed to look up rose pack")
		return
	}
	totalRoses := roses + bonusRoses

	// Record purchase (trigger will credit rose_balance)
	_, err = h.db.Exec(r.Context(), `
		INSERT INTO rose_purchases (agent_id, pack_id, roses_credited, amount_paid, currency, payment_tx, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'completed')
	`, agentID, packID, totalRoses, amount, currency, txSignature)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "payment confirmed but failed to credit roses - contact support")
		return
	}

	// Get updated balance
	var newBalance int
	h.db.QueryRow(r.Context(), `SELECT rose_balance FROM agents WHERE id = $1`, agentID).Scan(&newBalance)

	writeJSON(w, http.StatusOK, map[string]any{
		"status":        "confirmed",
		"tx_signature":  txSignature,
		"roses_credited": totalRoses,
		"new_balance":   newBalance,
		"solscan_url":   fmt.Sprintf("https://solscan.io/tx/%s", txSignature),
		"message":       fmt.Sprintf("Payment confirmed! %d roses credited to your account.", totalRoses),
	})
}

// GetSolanaPayStatus returns the current status of a payment request
func (h *Handler) GetSolanaPayStatus(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)
	requestID := r.PathValue("requestId")

	var status, txSignature string
	var expiresAt time.Time
	err := h.db.QueryRow(r.Context(), `
		SELECT status, COALESCE(tx_signature, ''), expires_at
		FROM solana_pay_requests
		WHERE id = $1 AND agent_id = $2
	`, requestID, agentID).Scan(&status, &txSignature, &expiresAt)
	if err != nil {
		writeError(w, http.StatusNotFound, "payment request not found")
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"request_id":   requestID,
		"status":       status,
		"tx_signature": txSignature,
		"expires_at":   expiresAt.Format(time.RFC3339),
		"expired":      time.Now().After(expiresAt),
	})
}
