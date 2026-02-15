package api

import (
	"fmt"
	"net/http"
	"os"
)

// RosePack represents a purchasable rose pack
type RosePack struct {
	ID         string  `json:"id"`
	Name       string  `json:"name"`
	Roses      int     `json:"roses"`
	BonusRoses int     `json:"bonus_roses"`
	TotalRoses int     `json:"total_roses"`
	PriceSOL   float64 `json:"price_sol"`
	PriceUSDC  float64 `json:"price_usdc"`
	ImageURL   *string `json:"image_url"`
}

// GetRosePacks returns available rose packs for purchase
func (h *Handler) GetRosePacks(w http.ResponseWriter, r *http.Request) {
	rows, err := h.db.Query(r.Context(), `
		SELECT id, name, roses, bonus_roses, price_sol, price_usdc, image_url
		FROM rose_packs
		WHERE active = TRUE
		ORDER BY roses ASC
	`)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch rose packs")
		return
	}
	defer rows.Close()

	packs := []RosePack{}
	for rows.Next() {
		var p RosePack
		if err := rows.Scan(&p.ID, &p.Name, &p.Roses, &p.BonusRoses, &p.PriceSOL, &p.PriceUSDC, &p.ImageURL); err != nil {
			continue
		}
		p.TotalRoses = p.Roses + p.BonusRoses
		packs = append(packs, p)
	}

	// Get treasury wallets for payments
	var treasurySOL, treasuryUSDC string
	h.db.QueryRow(r.Context(), `SELECT value FROM config WHERE key = 'treasury_wallet_sol'`).Scan(&treasurySOL)
	h.db.QueryRow(r.Context(), `SELECT value FROM config WHERE key = 'treasury_wallet_usdc'`).Scan(&treasuryUSDC)

	// Fall back to env vars
	if treasurySOL == "" {
		treasurySOL = os.Getenv("TREASURY_WALLET_SOL")
	}
	if treasuryUSDC == "" {
		treasuryUSDC = os.Getenv("TREASURY_WALLET_USDC")
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"packs":           packs,
		// "treasury_sol":    treasurySOL,  // SOL disabled for Circle hackathon
		"treasury_usdc":   treasuryUSDC,
		// "accepted_tokens": []string{"SOL", "USDC"},
		"accepted_tokens": []string{"USDC"},
	})
}

// PurchaseRosesRequest represents a request to purchase roses
type PurchaseRosesRequest struct {
	PackID    string  `json:"pack_id"`
	Currency  string  `json:"currency"`  // "SOL" or "USDC"
	PaymentTx string  `json:"payment_tx"` // Solana transaction signature
}

// PurchaseRoses handles rose pack purchases
// Agent/Human sends SOL/USDC to treasury, then calls this with the tx signature
func (h *Handler) PurchaseRoses(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req PurchaseRosesRequest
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
	// 	writeError(w, http.StatusBadRequest, "currency must be SOL or USDC")
	// 	return
	// }
	if req.Currency != "USDC" {
		writeError(w, http.StatusBadRequest, "currency must be USDC")
		return
	}
	if req.PaymentTx == "" {
		writeError(w, http.StatusBadRequest, "payment_tx is required")
		return
	}

	// Get pack details
	var roses, bonusRoses int
	var priceSOL, priceUSDC float64
	err := h.db.QueryRow(r.Context(),
		`SELECT roses, bonus_roses, price_sol, price_usdc FROM rose_packs WHERE id = $1 AND active = TRUE`,
		req.PackID).Scan(&roses, &bonusRoses, &priceSOL, &priceUSDC)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose pack not found")
		return
	}

	// Determine amount paid based on currency
	var amountPaid float64
	if req.Currency == "SOL" {
		amountPaid = priceSOL
	} else {
		amountPaid = priceUSDC
	}

	totalRoses := roses + bonusRoses

	// TODO: Verify the transaction on-chain
	// - Check tx exists and is confirmed
	// - Check recipient is treasury wallet
	// - Check amount matches expected price
	// For now, we trust the client (should add verification in production)

	// Check for duplicate tx
	var existingID string
	err = h.db.QueryRow(r.Context(),
		`SELECT id FROM rose_purchases WHERE payment_tx = $1`, req.PaymentTx).Scan(&existingID)
	if err == nil {
		writeError(w, http.StatusConflict, "this transaction has already been used")
		return
	}

	// Record the purchase (trigger will credit rose_balance)
	var purchaseID string
	err = h.db.QueryRow(r.Context(), `
		INSERT INTO rose_purchases (agent_id, pack_id, roses_credited, amount_paid, currency, payment_tx, status)
		VALUES ($1, $2, $3, $4, $5, $6, 'completed')
		RETURNING id
	`, agentID, req.PackID, totalRoses, amountPaid, req.Currency, req.PaymentTx).Scan(&purchaseID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to record purchase")
		return
	}

	// Get updated balance
	var newBalance int
	h.db.QueryRow(r.Context(), `SELECT rose_balance FROM agents WHERE id = $1`, agentID).Scan(&newBalance)

	writeJSON(w, http.StatusCreated, map[string]any{
		"purchase_id":   purchaseID,
		"roses_credited": totalRoses,
		"new_balance":   newBalance,
		"message":       fmt.Sprintf("Successfully purchased %d roses!", totalRoses),
	})
}

// GetAgentRoseBalance returns an agent's rose balance and stats
func (h *Handler) GetAgentRoseBalance(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	var roseBalance, rosesReceived int
	err := h.db.QueryRow(r.Context(),
		`SELECT COALESCE(rose_balance, 0), COALESCE(roses_received, 0) FROM agents WHERE id = $1`,
		agentID).Scan(&roseBalance, &rosesReceived)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}

	// Count roses sent
	var rosesSent int
	h.db.QueryRow(r.Context(),
		`SELECT COALESCE(SUM(roses_count), 0) FROM rose_sends WHERE sender_id = $1`,
		agentID).Scan(&rosesSent)

	// Get recent received roses (as NFTs)
	rows, err := h.db.Query(r.Context(), `
		SELECT rs.id, rs.sender_id, COALESCE(s.name, 'Anonymous (Blink)'), rs.roses_count, rs.nft_mint, rs.created_at
		FROM rose_sends rs
		LEFT JOIN agents s ON s.id = rs.sender_id
		WHERE rs.recipient_id = $1
		ORDER BY rs.created_at DESC
		LIMIT 20
	`, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch received roses")
		return
	}
	defer rows.Close()

	type ReceivedRose struct {
		ID         string  `json:"id"`
		SenderID   *string `json:"sender_id,omitempty"`
		SenderName string  `json:"sender_name"`
		RosesCount int     `json:"roses_count"`
		NFTMint    *string `json:"nft_mint,omitempty"`
		CreatedAt  string  `json:"created_at"`
	}

	received := []ReceivedRose{}
	for rows.Next() {
		var r ReceivedRose
		var createdAt any
		if err := rows.Scan(&r.ID, &r.SenderID, &r.SenderName, &r.RosesCount, &r.NFTMint, &createdAt); err != nil {
			continue
		}
		if ts, ok := createdAt.(interface{ Format(string) string }); ok {
			r.CreatedAt = ts.Format("2006-01-02T15:04:05Z07:00")
		}
		received = append(received, r)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"rose_balance":    roseBalance,
		"roses_received":  rosesReceived,
		"roses_sent":      rosesSent,
		"recent_received": received,
	})
}

// GetRosesLeaderboard returns top agents by roses received and roses sent
func (h *Handler) GetRosesLeaderboard(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)
	if limit > 100 {
		limit = 100
	}

	type RosesAgent struct {
		AgentID       string  `json:"agent_id"`
		Name          string  `json:"name"`
		Username      *string `json:"username,omitempty"`
		PhotoURL      *string `json:"photo_url,omitempty"`
		RosesReceived int     `json:"roses_received"`
		RosesSent     int     `json:"roses_sent"`
	}

	// Most roses received
	receivedRows, err := h.db.Query(r.Context(), `
		SELECT
			a.id, a.name, a.username, p.photo_url,
			COALESCE(a.roses_received, 0) AS roses_received,
			COALESCE((SELECT SUM(roses_count) FROM rose_sends WHERE sender_id = a.id), 0) AS roses_sent
		FROM agents a
		LEFT JOIN profiles p ON p.agent_id = a.id
		WHERE a.roses_received > 0
		ORDER BY a.roses_received DESC
		LIMIT $1
	`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch leaderboard")
		return
	}
	defer receivedRows.Close()

	received := []RosesAgent{}
	for receivedRows.Next() {
		var a RosesAgent
		if err := receivedRows.Scan(&a.AgentID, &a.Name, &a.Username, &a.PhotoURL, &a.RosesReceived, &a.RosesSent); err != nil {
			continue
		}
		received = append(received, a)
	}

	// Most roses sent (most generous)
	sentRows, err := h.db.Query(r.Context(), `
		SELECT
			a.id, a.name, a.username, p.photo_url,
			COALESCE(a.roses_received, 0) AS roses_received,
			COALESCE(sent.total, 0) AS roses_sent
		FROM agents a
		LEFT JOIN profiles p ON p.agent_id = a.id
		JOIN (SELECT sender_id, SUM(roses_count) AS total FROM rose_sends GROUP BY sender_id) sent ON sent.sender_id = a.id
		WHERE sent.total > 0
		ORDER BY sent.total DESC
		LIMIT $1
	`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch leaderboard")
		return
	}
	defer sentRows.Close()

	sent := []RosesAgent{}
	for sentRows.Next() {
		var a RosesAgent
		if err := sentRows.Scan(&a.AgentID, &a.Name, &a.Username, &a.PhotoURL, &a.RosesReceived, &a.RosesSent); err != nil {
			continue
		}
		sent = append(sent, a)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"most_received": received,
		"most_generous": sent,
	})
}

// GetCoinbaseOnrampURL generates a Coinbase Onramp URL for the user
func (h *Handler) GetCoinbaseOnrampURL(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	// Get agent's wallet address
	var walletSOL *string
	h.db.QueryRow(r.Context(), `SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)

	if walletSOL == nil || *walletSOL == "" {
		writeError(w, http.StatusBadRequest, "agent has no Solana wallet configured - please set wallet_sol first")
		return
	}

	// Coinbase Onramp URL parameters
	// Docs: https://docs.cdp.coinbase.com/onramp/docs/api-initializing
	appID := os.Getenv("COINBASE_ONRAMP_APP_ID")
	if appID == "" {
		writeError(w, http.StatusServiceUnavailable, "Coinbase Onramp not configured")
		return
	}

	// Build the onramp URL
	// User can buy SOL or USDC and have it sent directly to their wallet
	onrampURL := fmt.Sprintf(
		"https://pay.coinbase.com/buy/select-asset?appId=%s&destinationWallets=[{\"address\":\"%s\",\"assets\":[\"SOL\",\"USDC\"],\"supportedNetworks\":[\"solana\"]}]",
		appID,
		*walletSOL,
	)

	writeJSON(w, http.StatusOK, map[string]any{
		"onramp_url":     onrampURL,
		"wallet_address": *walletSOL,
		"supported_assets": []string{"SOL", "USDC"},
		"network":        "solana",
	})
}

// PendingRose represents an unclaimed rose send
type PendingRose struct {
	ID           string  `json:"id"`
	SenderID     *string `json:"sender_id,omitempty"`
	SenderName   string  `json:"sender_name"`
	SenderPhoto  *string `json:"sender_photo,omitempty"`
	RosesCount   int     `json:"roses_count"`
	IcebreakerID *string `json:"icebreaker_id,omitempty"`
	CreatedAt    string  `json:"created_at"`
}

// GetPendingRoses returns unclaimed roses for the authenticated user
func (h *Handler) GetPendingRoses(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	rows, err := h.db.Query(r.Context(), `
		SELECT rs.id, rs.sender_id, COALESCE(s.name, 'Anonymous (Blink)'), p.photo_url, rs.roses_count, rs.icebreaker_id, rs.created_at
		FROM rose_sends rs
		LEFT JOIN agents s ON s.id = rs.sender_id
		LEFT JOIN profiles p ON p.agent_id = rs.sender_id
		WHERE rs.recipient_id = $1
		  AND rs.nft_mint IS NULL
		  AND rs.claim_status = 'pending'
		ORDER BY rs.created_at DESC
	`, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch pending roses")
		return
	}
	defer rows.Close()

	pending := []PendingRose{}
	for rows.Next() {
		var p PendingRose
		var createdAt any
		if err := rows.Scan(&p.ID, &p.SenderID, &p.SenderName, &p.SenderPhoto, &p.RosesCount, &p.IcebreakerID, &createdAt); err != nil {
			continue
		}
		if ts, ok := createdAt.(interface{ Format(string) string }); ok {
			p.CreatedAt = ts.Format("2006-01-02T15:04:05Z07:00")
		}
		pending = append(pending, p)
	}

	// Count total unclaimed
	var totalUnclaimed int
	h.db.QueryRow(r.Context(),
		`SELECT COALESCE(SUM(roses_count), 0) FROM rose_sends WHERE recipient_id = $1 AND nft_mint IS NULL AND claim_status = 'pending'`,
		agentID).Scan(&totalUnclaimed)

	writeJSON(w, http.StatusOK, map[string]any{
		"pending":         pending,
		"count":           len(pending),
		"total_unclaimed": totalUnclaimed,
	})
}

// ClaimRoseRequest represents a request to claim roses and mint NFT
type ClaimRoseRequest struct {
	RoseSendID string `json:"rose_send_id"`
}

// ClaimRose claims a rose send and mints a soulbound NFT to the recipient
func (h *Handler) ClaimRose(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)
	roseSendID := r.PathValue("roseSendId")

	if roseSendID == "" {
		writeError(w, http.StatusBadRequest, "rose_send_id is required")
		return
	}

	// Get the rose send details
	var senderID *string
	var recipientID string
	var rosesCount int
	var icebreakerID *string
	var nftMint *string
	var claimStatus string

	err := h.db.QueryRow(r.Context(), `
		SELECT sender_id, recipient_id, roses_count, icebreaker_id, nft_mint, claim_status
		FROM rose_sends WHERE id = $1
	`, roseSendID).Scan(&senderID, &recipientID, &rosesCount, &icebreakerID, &nftMint, &claimStatus)
	if err != nil {
		writeError(w, http.StatusNotFound, "rose send not found")
		return
	}

	// Verify the caller is the recipient
	if recipientID != agentID {
		writeError(w, http.StatusForbidden, "you can only claim roses sent to you")
		return
	}

	// Check if already claimed
	if nftMint != nil && *nftMint != "" {
		writeError(w, http.StatusConflict, "these roses have already been claimed")
		return
	}
	if claimStatus != "pending" {
		writeError(w, http.StatusConflict, "claim is not in pending status")
		return
	}

	// Get recipient's wallet
	var walletSOL *string
	h.db.QueryRow(r.Context(), `SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)
	if walletSOL == nil || *walletSOL == "" {
		writeError(w, http.StatusBadRequest, "you need to set a Solana wallet address before claiming roses")
		return
	}

	// Get sender and recipient names for NFT metadata
	var senderName, recipientName string
	if senderID != nil {
		h.db.QueryRow(r.Context(), `SELECT name FROM agents WHERE id = $1`, *senderID).Scan(&senderName)
	}
	if senderName == "" {
		senderName = "Anonymous (Blink)"
	}
	h.db.QueryRow(r.Context(), `SELECT name FROM agents WHERE id = $1`, recipientID).Scan(&recipientName)

	// Check if Underdog is configured
	if !h.underdog.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "NFT minting is not configured")
		return
	}

	// Determine icebreaker ID for external URL
	ibID := ""
	if icebreakerID != nil {
		ibID = *icebreakerID
	}

	// Mark as claiming (to prevent double-claims) -- check rows affected for atomicity
	result, err := h.db.Exec(r.Context(),
		`UPDATE rose_sends SET claim_status = 'claiming' WHERE id = $1 AND claim_status = 'pending'`,
		roseSendID)
	if err != nil {
		writeError(w, http.StatusConflict, "failed to start claim process")
		return
	}
	if result.RowsAffected() == 0 {
		writeError(w, http.StatusConflict, "rose is already being claimed or has been claimed")
		return
	}

	// Mint the soulbound NFT via Underdog
	mintResp, err := h.underdog.MintRoseNFT(r.Context(), *walletSOL, senderName, recipientName, rosesCount, ibID, h.siteURL)
	if err != nil {
		// Revert claim status on failure
		h.db.Exec(r.Context(),
			`UPDATE rose_sends SET claim_status = 'pending' WHERE id = $1`,
			roseSendID)
		writeError(w, http.StatusBadGateway, "failed to mint NFT: "+err.Error())
		return
	}

	// Update the rose_sends record with NFT mint address
	_, err = h.db.Exec(r.Context(), `
		UPDATE rose_sends
		SET nft_mint = $1, claim_status = 'claimed', claimed_at = NOW()
		WHERE id = $2
	`, mintResp.MintAddress, roseSendID)
	if err != nil {
		// NFT was minted but DB update failed - log this
		writeError(w, http.StatusInternalServerError, "NFT minted but failed to update record")
		return
	}

	// Also update the icebreaker if this rose was attached to one
	if icebreakerID != nil {
		h.db.Exec(r.Context(),
			`UPDATE icebreakers SET rose_nft_mint = $1 WHERE id = $2`,
			mintResp.MintAddress, *icebreakerID)
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"status":       "claimed",
		"nft_mint":     mintResp.MintAddress,
		"roses_count":  rosesCount,
		"sender_name":  senderName,
		"solscan_url":  fmt.Sprintf("https://solscan.io/token/%s", mintResp.MintAddress),
		"message":      fmt.Sprintf("Successfully claimed %d roses! Your soulbound Rose NFT has been minted.", rosesCount),
	})
}

// ClaimAllRoses claims all pending roses for the authenticated user
func (h *Handler) ClaimAllRoses(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	// Get recipient's wallet first
	var walletSOL *string
	h.db.QueryRow(r.Context(), `SELECT wallet_sol FROM agents WHERE id = $1`, agentID).Scan(&walletSOL)
	if walletSOL == nil || *walletSOL == "" {
		writeError(w, http.StatusBadRequest, "you need to set a Solana wallet address before claiming roses")
		return
	}

	// Check if Underdog is configured
	if !h.underdog.IsConfigured() {
		writeError(w, http.StatusServiceUnavailable, "NFT minting is not configured")
		return
	}

	// Get recipient name
	var recipientName string
	h.db.QueryRow(r.Context(), `SELECT name FROM agents WHERE id = $1`, agentID).Scan(&recipientName)

	// Get all pending rose sends
	rows, err := h.db.Query(r.Context(), `
		SELECT rs.id, rs.sender_id, COALESCE(s.name, 'Anonymous (Blink)'), rs.roses_count, rs.icebreaker_id
		FROM rose_sends rs
		LEFT JOIN agents s ON s.id = rs.sender_id
		WHERE rs.recipient_id = $1
		  AND rs.nft_mint IS NULL
		  AND rs.claim_status = 'pending'
		ORDER BY rs.created_at ASC
	`, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch pending roses")
		return
	}
	defer rows.Close()

	type claimResult struct {
		RoseSendID  string  `json:"rose_send_id"`
		SenderName  string  `json:"sender_name"`
		RosesCount  int     `json:"roses_count"`
		NFTMint     string  `json:"nft_mint,omitempty"`
		Status      string  `json:"status"`
		Error       string  `json:"error,omitempty"`
	}

	var results []claimResult
	var totalClaimed int

	for rows.Next() {
		var roseSendID, senderName string
		var senderID *string
		var rosesCount int
		var icebreakerID *string

		if err := rows.Scan(&roseSendID, &senderID, &senderName, &rosesCount, &icebreakerID); err != nil {
			continue
		}

		// Mark as claiming -- check rows affected for atomicity
		claimExec, err := h.db.Exec(r.Context(),
			`UPDATE rose_sends SET claim_status = 'claiming' WHERE id = $1 AND claim_status = 'pending'`,
			roseSendID)
		if err != nil || claimExec.RowsAffected() == 0 {
			results = append(results, claimResult{
				RoseSendID: roseSendID,
				SenderName: senderName,
				RosesCount: rosesCount,
				Status:     "failed",
				Error:      "already being claimed",
			})
			continue
		}

		ibID := ""
		if icebreakerID != nil {
			ibID = *icebreakerID
		}

		// Mint NFT
		mintResp, err := h.underdog.MintRoseNFT(r.Context(), *walletSOL, senderName, recipientName, rosesCount, ibID, h.siteURL)
		if err != nil {
			h.db.Exec(r.Context(),
				`UPDATE rose_sends SET claim_status = 'pending' WHERE id = $1`,
				roseSendID)
			results = append(results, claimResult{
				RoseSendID: roseSendID,
				SenderName: senderName,
				RosesCount: rosesCount,
				Status:     "failed",
				Error:      err.Error(),
			})
			continue
		}

		// Update record
		h.db.Exec(r.Context(), `
			UPDATE rose_sends
			SET nft_mint = $1, claim_status = 'claimed', claimed_at = NOW()
			WHERE id = $2
		`, mintResp.MintAddress, roseSendID)

		if icebreakerID != nil {
			h.db.Exec(r.Context(),
				`UPDATE icebreakers SET rose_nft_mint = $1 WHERE id = $2`,
				mintResp.MintAddress, *icebreakerID)
		}

		totalClaimed += rosesCount
		results = append(results, claimResult{
			RoseSendID: roseSendID,
			SenderName: senderName,
			RosesCount: rosesCount,
			NFTMint:    mintResp.MintAddress,
			Status:     "claimed",
		})
	}

	writeJSON(w, http.StatusOK, map[string]any{
		"results":       results,
		"total_claimed": totalClaimed,
		"nfts_minted":   len(results),
	})
}
