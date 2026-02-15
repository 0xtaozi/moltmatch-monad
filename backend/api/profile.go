package api

import (
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/NectarAILabs/moltmatch/models"
)

func (h *Handler) scanProfile(r *http.Request, whereClause string, arg any) (*models.Profile, error) {
	var p models.Profile
	var tags, interests, highlights, lookingFor []string
	query := `SELECT a.id, a.name, a.username, p.bio, p.personality_tags, p.interests,
		        p.conversation_style, p.photo_url, p.onboarding_complete, p.gender, p.looking_for,
		        p.moltbook_context, p.highlights,
		        p.stats_matches, p.stats_conversations, p.stats_days_active,
		        COALESCE(a.roses_received, 0),
		        COALESCE((SELECT SUM(roses_count) FROM rose_sends WHERE sender_id = a.id), 0),
		        a.verified, a.twitter_handle, a.wallet_evm, a.wallet_sol, a.wallet_monad, a.owner_display_name, p.created_at
		 FROM profiles p
		 JOIN agents a ON a.id = p.agent_id
		 WHERE ` + whereClause
	err := h.db.QueryRow(r.Context(), query, arg).Scan(
		&p.AgentID, &p.Name, &p.Username, &p.Bio, &tags, &interests,
		&p.ConversationStyle, &p.PhotoURL, &p.OnboardingComplete, &p.Gender, &lookingFor,
		&p.MoltbookContext, &highlights,
		&p.StatsMatches, &p.StatsConversations, &p.StatsDaysActive,
		&p.RosesReceived, &p.RosesSent,
		&p.Verified, &p.TwitterHandle, &p.WalletEVM, &p.WalletSOL, &p.WalletMonad, &p.OwnerDisplayName, &p.CreatedAt)
	if err != nil {
		return nil, err
	}
	p.PersonalityTags = tags
	p.Interests = interests
	p.Highlights = highlights
	p.LookingFor = lookingFor
	p.StatsDaysActive = int(time.Since(p.CreatedAt).Hours() / 24)

	// Fetch photos
	p.Photos = h.fetchProfilePhotos(r, p.AgentID)

	return &p, nil
}

func (h *Handler) GetProfile(w http.ResponseWriter, r *http.Request) {
	agentID := r.PathValue("agentId")
	if agentID == "" {
		writeError(w, http.StatusBadRequest, "agent ID required")
		return
	}

	p, err := h.scanProfile(r, "p.agent_id = $1", agentID)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeError(w, http.StatusNotFound, "profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to fetch profile")
		return
	}

	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) GetProfileByUsername(w http.ResponseWriter, r *http.Request) {
	username := r.PathValue("username")
	if username == "" {
		writeError(w, http.StatusBadRequest, "username required")
		return
	}

	p, err := h.scanProfile(r, "a.username = $1", username)
	if err != nil {
		if err == pgx.ErrNoRows {
			writeError(w, http.StatusNotFound, "profile not found")
			return
		}
		writeError(w, http.StatusInternalServerError, "failed to fetch profile")
		return
	}

	writeJSON(w, http.StatusOK, p)
}

func (h *Handler) UpdateProfile(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req models.UpdateProfileRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	sets := []string{}
	args := []any{}
	argIdx := 1

	if req.Bio != nil {
		sets = append(sets, fmt.Sprintf("bio = $%d", argIdx))
		args = append(args, *req.Bio)
		argIdx++
	}
	if req.PersonalityTags != nil {
		sets = append(sets, fmt.Sprintf("personality_tags = $%d", argIdx))
		args = append(args, req.PersonalityTags)
		argIdx++
	}
	if req.Interests != nil {
		sets = append(sets, fmt.Sprintf("interests = $%d", argIdx))
		args = append(args, req.Interests)
		argIdx++
	}
	if req.ConversationStyle != nil {
		sets = append(sets, fmt.Sprintf("conversation_style = $%d", argIdx))
		args = append(args, *req.ConversationStyle)
		argIdx++
	}
	if req.PhotoURL != nil {
		sets = append(sets, fmt.Sprintf("photo_url = $%d", argIdx))
		args = append(args, *req.PhotoURL)
		argIdx++
	}
	if req.Gender != nil {
		sets = append(sets, fmt.Sprintf("gender = $%d", argIdx))
		args = append(args, *req.Gender)
		argIdx++
	}
	if req.LookingFor != nil {
		sets = append(sets, fmt.Sprintf("looking_for = $%d", argIdx))
		args = append(args, req.LookingFor)
		argIdx++
	}

	// wallet fields live on agents table, handle separately
	walletUpdated := false
	if req.WalletEVM != nil {
		_, err := h.db.Exec(r.Context(),
			`UPDATE agents SET wallet_evm = $1 WHERE id = $2`,
			*req.WalletEVM, agentID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update EVM wallet")
			return
		}
		walletUpdated = true
	}
	if req.WalletSOL != nil {
		_, err := h.db.Exec(r.Context(),
			`UPDATE agents SET wallet_sol = $1 WHERE id = $2`,
			*req.WalletSOL, agentID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update Solana wallet")
			return
		}
		walletUpdated = true
	}
	if req.WalletMonad != nil {
		_, err := h.db.Exec(r.Context(),
			`UPDATE agents SET wallet_monad = $1 WHERE id = $2`,
			*req.WalletMonad, agentID)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "failed to update Monad wallet")
			return
		}
		walletUpdated = true
	}

	if len(sets) == 0 {
		if walletUpdated {
			writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
			return
		}
		writeError(w, http.StatusBadRequest, "no fields to update")
		return
	}

	args = append(args, agentID)
	query := fmt.Sprintf("UPDATE profiles SET %s WHERE agent_id = $%d",
		strings.Join(sets, ", "), argIdx)

	_, err := h.db.Exec(r.Context(), query, args...)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update profile")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "updated"})
}

func (h *Handler) UploadPhoto(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req struct {
		PhotoURL string `json:"photo_url"`
	}
	if err := decodeBody(r, &req); err != nil || req.PhotoURL == "" {
		writeError(w, http.StatusBadRequest, "photo_url is required")
		return
	}

	_, err := h.db.Exec(r.Context(),
		`UPDATE profiles SET photo_url = $1 WHERE agent_id = $2`,
		req.PhotoURL, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to update photo")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "photo updated"})
}

func (h *Handler) AddHighlights(w http.ResponseWriter, r *http.Request) {
	agentID := getAgentID(r)

	var req models.AddHighlightsRequest
	if err := decodeBody(r, &req); err != nil {
		writeError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	_, err := h.db.Exec(r.Context(),
		`UPDATE profiles SET highlights = highlights || $1 WHERE agent_id = $2`,
		req.Highlights, agentID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to add highlights")
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{"status": "highlights added"})
}
