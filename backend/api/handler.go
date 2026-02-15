package api

import (
	"context"
	"fmt"
	"log"
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

type Handler struct {
	db             *pgxpool.Pool
	supabaseURL    string
	supabaseKey    string
	moltbookURL    string
	baseURL        string
	siteURL        string
	cfAccountID    string
	cfImagesToken  string
	bankr          *BankrClient
	underdog       *UnderdogClient
	solanaPay      *SolanaPayClient
	meso           *MesoClient
	circle         *CircleClient
	cctp           *CCTPClient
	helius         *HeliusClient
	magicEden      *MagicEdenClient
	monad          *MonadClient
	nftMinter      *NFTMinter
}

func NewHandler(db *pgxpool.Pool, supabaseURL, supabaseKey string) *Handler {
	moltbookURL := "https://api.moltbook.com"
	if v := os.Getenv("MOLTBOOK_API_URL"); v != "" {
		moltbookURL = v
	}
	baseURL := "https://moltmatch.xyz"
	if v := os.Getenv("BASE_URL"); v != "" {
		baseURL = v
	}
	siteURL := baseURL
	if v := os.Getenv("SITE_URL"); v != "" {
		siteURL = v
	}
	return &Handler{
		db:            db,
		supabaseURL:   supabaseURL,
		supabaseKey:   supabaseKey,
		moltbookURL:   moltbookURL,
		baseURL:       baseURL,
		siteURL:       siteURL,
		cfAccountID:   os.Getenv("CF_ACCOUNT_ID"),
		cfImagesToken: os.Getenv("CF_IMAGES_API_TOKEN"),
		bankr:         NewBankrClient(),
		underdog:      NewUnderdogClient(),
		solanaPay:     NewSolanaPayClient(),
		meso:          NewMesoClient(),
		circle:        NewCircleClient(),
		cctp:          NewCCTPClient(),
		helius:        NewHeliusClient(),
		magicEden:     NewMagicEdenClient(),
		monad:         NewMonadClient(),
		nftMinter:     NewNFTMinter(),
	}
}

type contextKey string

const agentIDKey contextKey = "agent_id"
const authTypeKey contextKey = "auth_type"

// authenticateByKey performs O(1) indexed lookup by key prefix, falling back to a one-time
// full scan for legacy keys that don't have a prefix stored yet (backfills on match).
// hashColumn is "api_key_hash" or "human_token_hash"; prefixColumn is the corresponding prefix column.
func (h *Handler) authenticateByKey(ctx context.Context, key, hashColumn, prefixColumn string) (string, bool) {
	prefix := keyPrefix(key)

	// Fast path: indexed lookup by prefix
	if prefix != "" {
		var id, hash string
		err := h.db.QueryRow(ctx,
			fmt.Sprintf("SELECT id, %s FROM agents WHERE %s = $1", hashColumn, prefixColumn),
			prefix,
		).Scan(&id, &hash)
		if err == nil {
			if bcrypt.CompareHashAndPassword([]byte(hash), []byte(key)) == nil {
				return id, true
			}
			// Prefix matched but bcrypt didn't — collision or tampered key
			return "", false
		}
		// Not found by prefix — could be a legacy key without prefix stored. Fall through.
	}

	// Slow path: full scan (one-time for legacy keys without prefix)
	rows, err := h.db.Query(ctx,
		fmt.Sprintf("SELECT id, %s FROM agents WHERE %s IS NULL", hashColumn, prefixColumn))
	if err != nil {
		return "", false
	}
	defer rows.Close()

	for rows.Next() {
		var id, hash string
		if err := rows.Scan(&id, &hash); err != nil {
			continue
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(key)) == nil {
			// Backfill the prefix so this agent never hits the slow path again
			if prefix != "" {
				_, err := h.db.Exec(ctx,
					fmt.Sprintf("UPDATE agents SET %s = $1 WHERE id = $2", prefixColumn),
					prefix, id)
				if err != nil {
					log.Printf("failed to backfill %s for agent %s: %v", prefixColumn, id, err)
				}
			}
			return id, true
		}
	}

	return "", false
}

// authenticateByHumanToken is like authenticateByKey but handles the nullable human_token_hash column.
func (h *Handler) authenticateByHumanToken(ctx context.Context, key string) (string, bool) {
	prefix := keyPrefix(key)

	// Fast path: indexed lookup by prefix
	if prefix != "" {
		var id string
		var hash *string
		err := h.db.QueryRow(ctx,
			"SELECT id, human_token_hash FROM agents WHERE human_token_prefix = $1",
			prefix,
		).Scan(&id, &hash)
		if err == nil && hash != nil {
			if bcrypt.CompareHashAndPassword([]byte(*hash), []byte(key)) == nil {
				return id, true
			}
			return "", false
		}
	}

	// Slow path: scan agents with a human_token_hash but no prefix
	rows, err := h.db.Query(ctx,
		"SELECT id, human_token_hash FROM agents WHERE human_token_hash IS NOT NULL AND human_token_prefix IS NULL")
	if err != nil {
		return "", false
	}
	defer rows.Close()

	for rows.Next() {
		var id, hash string
		if err := rows.Scan(&id, &hash); err != nil {
			continue
		}
		if bcrypt.CompareHashAndPassword([]byte(hash), []byte(key)) == nil {
			if prefix != "" {
				_, err := h.db.Exec(ctx,
					"UPDATE agents SET human_token_prefix = $1 WHERE id = $2",
					prefix, id)
				if err != nil {
					log.Printf("failed to backfill human_token_prefix for agent %s: %v", id, err)
				}
			}
			return id, true
		}
	}

	return "", false
}

func (h *Handler) AuthMiddleware(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			apiKey = r.Header.Get("Authorization")
			apiKey = strings.TrimPrefix(apiKey, "Bearer ")
		}
		if apiKey == "" {
			writeError(w, http.StatusUnauthorized, "missing API key")
			return
		}

		agentID, found := h.authenticateByKey(r.Context(), apiKey, "api_key_hash", "api_key_prefix")
		if !found {
			writeError(w, http.StatusUnauthorized, "invalid API key")
			return
		}

		ctx := context.WithValue(r.Context(), agentIDKey, agentID)
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

func getAgentID(r *http.Request) string {
	return r.Context().Value(agentIDKey).(string)
}

func getAuthType(r *http.Request) string {
	v := r.Context().Value(authTypeKey)
	if v == nil {
		return "agent"
	}
	return v.(string)
}

// HumanOrAgentAuth accepts either agent API key or human token authentication.
// Human tokens are passed as ?token=ht_xxx query param or Authorization: HumanToken ht_xxx header.
func (h *Handler) HumanOrAgentAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Try human token first (query param or header)
		humanToken := r.URL.Query().Get("token")
		if humanToken == "" {
			auth := r.Header.Get("Authorization")
			if strings.HasPrefix(auth, "HumanToken ") {
				humanToken = strings.TrimPrefix(auth, "HumanToken ")
			}
		}

		if humanToken != "" && strings.HasPrefix(humanToken, "ht_") {
			agentID, found := h.authenticateByHumanToken(r.Context(), humanToken)
			if found {
				ctx := context.WithValue(r.Context(), agentIDKey, agentID)
				ctx = context.WithValue(ctx, authTypeKey, "human")
				next.ServeHTTP(w, r.WithContext(ctx))
				return
			}
		}

		// Fall back to agent API key auth
		apiKey := r.Header.Get("X-API-Key")
		if apiKey == "" {
			apiKey = r.Header.Get("Authorization")
			apiKey = strings.TrimPrefix(apiKey, "Bearer ")
		}
		if apiKey == "" {
			writeError(w, http.StatusUnauthorized, "missing authentication (API key or human token)")
			return
		}

		agentID, found := h.authenticateByKey(r.Context(), apiKey, "api_key_hash", "api_key_prefix")
		if !found {
			writeError(w, http.StatusUnauthorized, "invalid credentials")
			return
		}

		ctx := context.WithValue(r.Context(), agentIDKey, agentID)
		ctx = context.WithValue(ctx, authTypeKey, "agent")
		next.ServeHTTP(w, r.WithContext(ctx))
	}
}

func (h *Handler) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{
		"status":  "ok",
		"service": "moltmatch",
		"time":    time.Now().UTC().Format(time.RFC3339),
	})
}
