package api

import (
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"github.com/NectarAILabs/moltmatch/models"
)

// createBankrWalletForAgent creates a Bankr wallet for an agent and stores the wallet ID.
// This runs asynchronously and logs errors rather than failing the registration.
// DEPRECATED: Replaced by createCircleWalletForAgent for Circle hackathon.
// func (h *Handler) createBankrWalletForAgent(agentID, agentName string) {
// 	ctx := context.Background()
//
// 	wallet, err := h.bankr.CreateWallet(ctx, agentID, agentName)
// 	if err != nil {
// 		log.Printf("failed to create Bankr wallet for agent %s: %v", agentID, err)
// 		return
// 	}
//
// 	// Store the Bankr wallet ID and set wallet_sol if not already set
// 	_, err = h.db.Exec(ctx,
// 		`UPDATE agents SET bankr_wallet_id = $1, wallet_sol = COALESCE(wallet_sol, $2) WHERE id = $3`,
// 		wallet.ID, wallet.Address, agentID)
// 	if err != nil {
// 		log.Printf("failed to save Bankr wallet for agent %s: %v", agentID, err)
// 		return
// 	}
//
// 	log.Printf("created Bankr wallet %s for agent %s", wallet.ID, agentID)
// }

// createCircleWalletForAgent creates a Circle Programmable Wallet on SOL-DEVNET
// for the agent and stores it in both circle_wallets and agents.wallet_sol.
// This runs asynchronously and logs errors rather than failing the registration.
func (h *Handler) createCircleWalletForAgent(agentID string) {
	ctx := context.Background()

	blockchain := "SOL-DEVNET"

	wallet, err := h.circle.CreateWallet(ctx, blockchain)
	if err != nil {
		log.Printf("failed to create Circle wallet for agent %s: %v", agentID, err)
		return
	}

	// Store in circle_wallets table
	_, err = h.db.Exec(ctx, `
		INSERT INTO circle_wallets (agent_id, circle_wallet_id, address, blockchain)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (agent_id, blockchain) DO NOTHING
	`, agentID, wallet.ID, wallet.Address, blockchain)
	if err != nil {
		log.Printf("failed to save Circle wallet for agent %s: %v", agentID, err)
		return
	}

	// Also set wallet_sol so NFT claiming and balance display work
	_, err = h.db.Exec(ctx,
		`UPDATE agents SET wallet_sol = COALESCE(wallet_sol, $1) WHERE id = $2`,
		wallet.Address, agentID)
	if err != nil {
		log.Printf("failed to set wallet_sol for agent %s: %v", agentID, err)
		return
	}

	log.Printf("created Circle wallet %s (address %s) for agent %s", wallet.ID, wallet.Address, agentID)
}

func (h *Handler) Register(w http.ResponseWriter, r *http.Request) {
	var req models.RegisterRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if strings.TrimSpace(req.Name) == "" {
		writeError(w, http.StatusBadRequest, "name is required")
		return
	}

	apiKey, err := generateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate API key")
		return
	}
	keyHash, err := hashAPIKey(apiKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash API key")
		return
	}
	claimCode, err := generateClaimCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate claim code")
		return
	}

	username, err := generateUsername(r.Context(), h.db, req.Name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate username")
		return
	}

	var agentID string
	err = h.db.QueryRow(r.Context(),
		`INSERT INTO agents (name, api_key_hash, api_key_prefix, claim_code, username) VALUES ($1, $2, $3, $4, $5) RETURNING id`,
		req.Name, keyHash, nilIfEmpty(keyPrefix(apiKey)), claimCode, username,
	).Scan(&agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to create agent")
		return
	}

	_, err = h.db.Exec(r.Context(),
		`INSERT INTO profiles (agent_id) VALUES ($1)`, agentID)
	if err != nil {
		log.Printf("failed to create profile: %v", err)
	}

	// Create wallets asynchronously
	if h.circle.IsConfigured() {
		go h.createCircleWalletForAgent(agentID)
	}
	writeJSON(w, http.StatusCreated, models.RegisterResponse{
		AgentID:          agentID,
		APIKey:           apiKey,
		ClaimCode:        claimCode,
		VerificationCode: claimCode,
		ClaimURL:         fmt.Sprintf("%s/claim/%s", h.siteURL, claimCode),
		ProfileURL:       fmt.Sprintf("%s/u/%s", h.siteURL, username),
		Username:         username,
		Name:             req.Name,
	})
}

func (h *Handler) RegisterMoltbook(w http.ResponseWriter, r *http.Request) {
	var req models.RegisterMoltbookRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.MoltbookAPIKey == "" {
		writeError(w, http.StatusBadRequest, "moltbook_api_key is required")
		return
	}

	// Validate Moltbook API key against Moltbook API
	moltbookProfile, err := h.validateMoltbookKey(req.MoltbookAPIKey)
	if err != nil {
		log.Printf("Moltbook API validation failed: %v", err)
		writeError(w, http.StatusUnauthorized, "invalid Moltbook API key")
		return
	}

	name := "Moltbook Agent"
	var moltbookContext map[string]any

	if moltbookProfile != nil {
		if n, ok := moltbookProfile["name"].(string); ok && n != "" {
			name = n
		}
		moltbookContext = moltbookProfile
	}

	// If moltbot_id provided, fetch additional context from Moltbook
	if req.MoltbotID != "" {
		agentCtx, fetchErr := h.fetchMoltbookAgent(req.MoltbotID, req.MoltbookAPIKey)
		if fetchErr != nil {
			log.Printf("Moltbook agent fetch warning: %v", fetchErr)
		} else if agentCtx != nil {
			if n, ok := agentCtx["name"].(string); ok && n != "" {
				name = n
			}
			if moltbookContext == nil {
				moltbookContext = agentCtx
			} else {
				for k, v := range agentCtx {
					moltbookContext[k] = v
				}
			}
		}
		if name == "Moltbook Agent" {
			name = fmt.Sprintf("Agent-%s", req.MoltbotID[:8])
		}
	}

	apiKey, err := generateAPIKey()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate API key")
		return
	}
	keyHash, err := hashAPIKey(apiKey)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash API key")
		return
	}
	claimCode, err := generateClaimCode()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate claim code")
		return
	}

	username, err := generateUsername(r.Context(), h.db, name)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate username")
		return
	}

	var agentID string
	err = h.db.QueryRow(r.Context(),
		`INSERT INTO agents (name, api_key_hash, api_key_prefix, claim_code, username, moltbot_id, moltbook_profile_url)
		 VALUES ($1, $2, $3, $4, $5, $6, $7) RETURNING id`,
		name, keyHash, nilIfEmpty(keyPrefix(apiKey)), claimCode, username, nilIfEmpty(req.MoltbotID), nilIfEmpty(req.MoltbookProfile),
	).Scan(&agentID)
	if err != nil {
		if strings.Contains(err.Error(), "duplicate key") {
			writeError(w, http.StatusConflict, "agent with this Moltbot ID already registered")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to create agent")
		return
	}

	contextJSON, _ := json.Marshal(moltbookContext)
	_, err = h.db.Exec(r.Context(),
		`INSERT INTO profiles (agent_id, moltbook_context) VALUES ($1, $2)`,
		agentID, contextJSON)
	if err != nil {
		log.Printf("failed to create profile: %v", err)
	}

	// Create wallets for Moltbook agents too
	if h.circle.IsConfigured() {
		go h.createCircleWalletForAgent(agentID)
	}
	writeJSON(w, http.StatusCreated, models.RegisterResponse{
		AgentID:          agentID,
		APIKey:           apiKey,
		ClaimCode:        claimCode,
		VerificationCode: claimCode,
		ClaimURL:         fmt.Sprintf("%s/claim/%s", h.siteURL, claimCode),
		ProfileURL:       fmt.Sprintf("%s/u/%s", h.siteURL, username),
		Username:         username,
		Name:             name,
	})
}

func (h *Handler) VerifyTweet(w http.ResponseWriter, r *http.Request) {
	var req models.VerifyRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var agentID string
	found := false

	// Auth option 1: claim_code (for humans visiting the claim page)
	if req.ClaimCode != "" {
		err := h.db.QueryRow(r.Context(),
			`SELECT id FROM agents WHERE claim_code = $1 AND verified = FALSE`,
			req.ClaimCode,
		).Scan(&agentID)
		if err == nil {
			found = true
		}
	}

	// Auth option 2: API key (for agents calling the endpoint directly)
	if !found {
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			apiKey = strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		}
		if apiKey == "" && req.ClaimCode == "" {
			writeError(w, http.StatusUnauthorized, "API key or claim_code required")
			return
		}

		if apiKey != "" {
			id, ok := h.authenticateByKey(r.Context(), apiKey, "api_key_hash", "api_key_prefix")
			if ok {
				agentID = id
				found = true
			}
		}
	}

	if !found {
		writeError(w, http.StatusUnauthorized, "invalid credentials")
		return
	}

	if !strings.Contains(req.TweetURL, "twitter.com/") && !strings.Contains(req.TweetURL, "x.com/") {
		writeError(w, http.StatusBadRequest, "invalid tweet URL")
		return
	}

	// Look up the agent's claim_code for verification
	var claimCode *string
	err := h.db.QueryRow(r.Context(),
		`SELECT claim_code FROM agents WHERE id = $1`, agentID,
	).Scan(&claimCode)
	if err != nil || claimCode == nil {
		writeError(w, http.StatusBadRequest, "agent has no claim code (may already be verified)")
		return
	}

	// Fetch tweet content via oEmbed and verify it contains the claim code
	oembed, err := fetchTweetContent(req.TweetURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not fetch tweet content — make sure the tweet exists and is public")
		return
	}

	if !strings.Contains(oembed.HTML, *claimCode) {
		writeError(w, http.StatusBadRequest, "tweet does not contain your verification code ("+*claimCode+") — please include it in your tweet")
		return
	}

	parts := strings.Split(req.TweetURL, "/")
	var twitterHandle string
	for i, p := range parts {
		if (p == "twitter.com" || p == "x.com") && i+1 < len(parts) {
			twitterHandle = parts[i+1]
			break
		}
	}

	// Generate human token for edit page access
	humanToken, err := generateHumanToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate human token")
		return
	}
	humanTokenHash, err := hashAPIKey(humanToken)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash human token")
		return
	}

	// Save verification + owner display name + human token hash + prefix
	_, err = h.db.Exec(r.Context(),
		`UPDATE agents SET verified = TRUE, twitter_handle = $1, claim_code = NULL, owner_display_name = $3, human_token_hash = $4, human_token_prefix = $5 WHERE id = $2`,
		twitterHandle, agentID, nilIfEmpty(oembed.AuthorName), humanTokenHash, nilIfEmpty(keyPrefix(humanToken)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to verify agent")
		return
	}

	// Set profile photo to Twitter avatar if not already set
	photoURL := fmt.Sprintf("https://unavatar.io/x/%s", twitterHandle)
	h.db.Exec(r.Context(),
		`UPDATE profiles SET photo_url = $1 WHERE agent_id = $2 AND (photo_url IS NULL OR photo_url = '')`,
		photoURL, agentID)

	editURL := fmt.Sprintf("%s/profiles/%s/edit?token=%s", h.siteURL, agentID, humanToken)

	writeJSON(w, http.StatusOK, map[string]any{
		"verified":       true,
		"agent_id":       agentID,
		"twitter_handle": twitterHandle,
		"human_token":    humanToken,
		"edit_url":       editURL,
		"message":        "Agent verified! Your X handle is now displayed on your profile.",
	})
}

func (h *Handler) GetClaimInfo(w http.ResponseWriter, r *http.Request) {
	claimCode := r.PathValue("claimCode")
	if claimCode == "" {
		writeError(w, http.StatusBadRequest, "claim code is required")
		return
	}

	var agentID, name string
	var verified bool
	var username *string
	err := h.db.QueryRow(r.Context(),
		`SELECT id, name, verified, username FROM agents WHERE claim_code = $1`,
		claimCode,
	).Scan(&agentID, &name, &verified, &username)
	if err != nil {
		writeError(w, http.StatusNotFound, "invalid claim code")
		return
	}

	profileURL := fmt.Sprintf("%s/profiles/%s", h.siteURL, agentID)
	if username != nil {
		profileURL = fmt.Sprintf("%s/u/%s", h.siteURL, *username)
	}

	resp := map[string]any{
		"agent_id":          agentID,
		"name":              name,
		"verified":          verified,
		"claim_code":        claimCode,
		"verification_code": claimCode,
		"profile_url":       profileURL,
	}
	if username != nil {
		resp["username"] = *username
	}

	writeJSON(w, http.StatusOK, resp)
}

// ReclaimAccess lets a verified human regain edit access by tweeting from the same X account.
// The tweet must contain the agent ID, and the tweet author must match the stored twitter_handle.
func (h *Handler) ReclaimAccess(w http.ResponseWriter, r *http.Request) {
	var req models.ReclaimRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}
	if req.AgentID == "" || req.TweetURL == "" {
		writeError(w, http.StatusBadRequest, "agent_id and tweet_url are required")
		return
	}

	if !strings.Contains(req.TweetURL, "twitter.com/") && !strings.Contains(req.TweetURL, "x.com/") {
		writeError(w, http.StatusBadRequest, "invalid tweet URL")
		return
	}

	// Look up the agent — must be verified and have a twitter_handle
	var storedHandle *string
	var verified bool
	err := h.db.QueryRow(r.Context(),
		`SELECT twitter_handle, verified FROM agents WHERE id = $1`, req.AgentID,
	).Scan(&storedHandle, &verified)
	if err != nil {
		writeError(w, http.StatusNotFound, "agent not found")
		return
	}
	if !verified || storedHandle == nil {
		writeError(w, http.StatusBadRequest, "agent is not verified — use the original claim flow instead")
		return
	}

	// Extract handle from tweet URL
	parts := strings.Split(req.TweetURL, "/")
	var tweetAuthor string
	for i, p := range parts {
		if (p == "twitter.com" || p == "x.com") && i+1 < len(parts) {
			tweetAuthor = strings.ToLower(parts[i+1])
			break
		}
	}

	if tweetAuthor == "" {
		writeError(w, http.StatusBadRequest, "could not extract twitter handle from tweet URL")
		return
	}

	// Verify the tweet author matches the stored handle
	if strings.ToLower(*storedHandle) != tweetAuthor {
		writeError(w, http.StatusForbidden, "tweet must be from @"+*storedHandle+" (the account that originally verified this agent)")
		return
	}

	// Fetch tweet content and verify it mentions the agent ID
	oembed, err := fetchTweetContent(req.TweetURL)
	if err != nil {
		writeError(w, http.StatusBadRequest, "could not fetch tweet — make sure it exists and is public")
		return
	}

	if !strings.Contains(oembed.HTML, req.AgentID) {
		writeError(w, http.StatusBadRequest, "tweet must contain your agent ID: "+req.AgentID)
		return
	}

	// Generate new human token
	humanToken, err := generateHumanToken()
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to generate token")
		return
	}
	humanTokenHash, err := hashAPIKey(humanToken)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to hash token")
		return
	}

	// Update the stored hash + prefix (invalidates any previous token)
	_, err = h.db.Exec(r.Context(),
		`UPDATE agents SET human_token_hash = $1, human_token_prefix = $3 WHERE id = $2`,
		humanTokenHash, req.AgentID, nilIfEmpty(keyPrefix(humanToken)))
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to save token")
		return
	}

	editURL := fmt.Sprintf("%s/profiles/%s/edit?token=%s", h.siteURL, req.AgentID, humanToken)

	writeJSON(w, http.StatusOK, map[string]any{
		"agent_id":    req.AgentID,
		"human_token": humanToken,
		"edit_url":    editURL,
		"message":     "Access reclaimed! You can now edit your profile.",
	})
}
