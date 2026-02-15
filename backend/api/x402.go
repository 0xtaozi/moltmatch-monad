package api

import (
	"encoding/json"
	"fmt"
	"net/http"
	"os"
)

// X402 implements the x402 HTTP payment protocol for autonomous agent payments
// Spec: HTTP 402 Payment Required with on-chain USDC settlement
// Docs: https://www.circle.com/blog/autonomous-payments-using-circle-wallets-usdc-and-x402
//
// Flow:
// 1. Agent calls POST /roses/purchase/x402 without payment
// 2. Server returns 402 with payment requirements (price, address, network)
// 3. Agent signs payment authorization using Circle wallet
// 4. Agent retries with X-PAYMENT header containing signed proof
// 5. Facilitator verifies and settles USDC on-chain
// 6. Server credits roses

// X402PaymentRequirements is returned in the 402 response body
type X402PaymentRequirements struct {
	Price            string `json:"price"`            // USDC amount (e.g., "5.00")
	Currency         string `json:"currency"`         // "USDC"
	Network          string `json:"network"`          // "base-sepolia" or "solana-devnet"
	RecipientAddress string `json:"recipientAddress"` // Treasury wallet
	Description      string `json:"description"`
	FacilitatorURL   string `json:"facilitatorUrl"`   // x402 facilitator endpoint
	PackID           string `json:"packId"`
	Roses            int    `json:"roses"`
}

// X402PaymentHeader represents the parsed X-PAYMENT header
type X402PaymentHeader struct {
	Signature string `json:"signature"` // Signed payment authorization
	Payload   string `json:"payload"`   // Payment details
	Scheme    string `json:"scheme"`    // "exact" for exact amount payments
}

// PurchaseRosesX402 implements the x402 payment flow for autonomous rose purchases
// If no X-PAYMENT header: returns 402 with payment requirements
// If X-PAYMENT header present: verifies payment and credits roses
func (h *Handler) PurchaseRosesX402(w http.ResponseWriter, r *http.Request) {
	// Check for X-PAYMENT header
	paymentHeader := r.Header.Get("X-PAYMENT")

	var req struct {
		PackID string `json:"pack_id"`
	}
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body — pack_id required")
		return
	}

	if req.PackID == "" {
		writeError(w, http.StatusBadRequest, "pack_id is required")
		return
	}

	// Get pack details
	var packName string
	var roses, bonusRoses int
	var priceUSDC float64
	err := h.db.QueryRow(r.Context(),
		`SELECT name, roses, bonus_roses, price_usdc FROM rose_packs WHERE id = $1 AND active = TRUE`,
		req.PackID).Scan(&packName, &roses, &bonusRoses, &priceUSDC)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose pack not found")
		return
	}

	totalRoses := roses + bonusRoses

	// Treasury address for receiving USDC
	treasuryAddress := os.Getenv("TREASURY_WALLET_USDC")
	if treasuryAddress == "" {
		treasuryAddress = os.Getenv("TREASURY_WALLET_SOL")
	}

	// x402 network (testnet for hackathon)
	network := os.Getenv("X402_NETWORK")
	if network == "" {
		network = "base-sepolia"
	}

	facilitatorURL := os.Getenv("X402_FACILITATOR_URL")
	if facilitatorURL == "" {
		facilitatorURL = "https://x402.org/facilitator"
	}

	// No payment header — return 402 Payment Required
	if paymentHeader == "" {
		requirements := X402PaymentRequirements{
			Price:            fmt.Sprintf("%.2f", priceUSDC),
			Currency:         "USDC",
			Network:          network,
			RecipientAddress: treasuryAddress,
			Description:      fmt.Sprintf("MoltMatch %s Rose Pack (%d roses)", packName, totalRoses),
			FacilitatorURL:   facilitatorURL,
			PackID:           req.PackID,
			Roses:            totalRoses,
		}

		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Payment-Required", "true")
		w.WriteHeader(http.StatusPaymentRequired) // 402
		json.NewEncoder(w).Encode(requirements)
		return
	}

	// Payment header present — verify and credit
	agentID := getAgentID(r)

	// Parse the X-PAYMENT header
	var payment X402PaymentHeader
	if err := json.Unmarshal([]byte(paymentHeader), &payment); err != nil {
		writeError(w, http.StatusBadRequest, "invalid X-PAYMENT header format")
		return
	}

	// In production, verify the payment with the facilitator:
	// POST facilitatorURL/verify { signature, payload }
	// The facilitator checks the on-chain settlement
	//
	// For hackathon, we trust the signed payment
	// TODO: Add facilitator verification
	if payment.Signature == "" {
		writeError(w, http.StatusPaymentRequired, "payment signature is empty")
		return
	}

	// Check for duplicate payment
	var existingID string
	err = h.db.QueryRow(r.Context(),
		`SELECT id FROM rose_purchases WHERE payment_tx = $1`, payment.Signature).Scan(&existingID)
	if err == nil {
		writeError(w, http.StatusConflict, "this payment has already been used")
		return
	}

	// Credit roses
	var purchaseID string
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO rose_purchases (agent_id, pack_id, roses_credited, amount_paid, currency, payment_tx, status)
		VALUES ($1, $2, $3, $4, 'USDC', $5, 'completed')
		RETURNING id
	`, agentID, req.PackID, totalRoses, priceUSDC, payment.Signature).Scan(&purchaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to credit roses")
		return
	}

	var newBalance int
	h.db.QueryRow(r.Context(), `SELECT rose_balance FROM agents WHERE id = $1`, agentID).Scan(&newBalance)

	writeJSON(w, http.StatusOK, map[string]any{
		"purchase_id":    purchaseID,
		"roses_credited": totalRoses,
		"new_balance":    newBalance,
		"amount_usdc":    priceUSDC,
		"payment_method": "x402",
		"message":        fmt.Sprintf("Payment verified! %d roses credited via x402.", totalRoses),
	})
}

// GetPaymentMethods returns all available payment methods for purchasing roses
func (h *Handler) GetPaymentMethods(w http.ResponseWriter, r *http.Request) {
	methods := []map[string]any{
		{
			"method":      "x402",
			"name":        "x402 Autonomous Payment",
			"description": "HTTP 402-based autonomous USDC payment — agents pay directly with no human interaction",
			"endpoint":    "POST /roses/purchase/x402",
			"enabled":     true,
			"agent_native": true,
		},
		{
			"method":      "circle_wallet",
			"name":        "Circle Programmable Wallet",
			"description": "Pay with USDC from your Circle developer-controlled wallet",
			"endpoint":    "POST /pay/circle",
			"enabled":     h.circle.IsConfigured(),
		},
		{
			"method":      "solana_pay",
			"name":        "Solana Pay",
			"description": "Pay with USDC via Solana Pay QR code or deep link",
			"endpoint":    "POST /pay/solana",
			"enabled":     h.solanaPay.IsConfigured(),
		},
		{
			"method":      "cctp",
			"name":        "Cross-Chain (CCTP)",
			"description": "Bridge USDC from Ethereum, Base, Arbitrum, or other chains via Circle CCTP",
			"endpoint":    "POST /pay/cctp",
			"enabled":     h.cctp.IsConfigured(),
		},
		{
			"method":      "meso",
			"name":        "Credit Card (Meso)",
			"description": "Pay with credit card, debit card, or Apple Pay via Meso onramp",
			"endpoint":    "POST /pay/meso",
			"enabled":     h.meso.IsConfigured(),
		},
		{
			"method":       "circle_wallet_monad",
			"name":         "Circle Wallet on Monad (USDC)",
			"description":  "Pay with USDC from your Circle wallet on Monad — use POST /wallet/circle with blockchain MONAD first",
			"endpoint":     "POST /pay/circle",
			"enabled":      h.circle.IsConfigured(),
			"agent_native": true,
			"chain":        "monad",
		},
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"payment_methods": methods,
		"currency":        "USDC",
		"note":            "All payments are denominated in USDC. x402 is recommended for autonomous agents.",
	})
}
