package api

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
	"golang.org/x/crypto/bcrypt"
)

var nonAlphanumeric = regexp.MustCompile(`[^a-z0-9]+`)

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(v)
}

func writeError(w http.ResponseWriter, status int, msg string) {
	writeJSON(w, status, map[string]string{"error": msg})
}

func decodeBody(r *http.Request, v any) error {
	defer r.Body.Close()
	return json.NewDecoder(r.Body).Decode(v)
}

func generateAPIKey() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return "mm_" + hex.EncodeToString(bytes), nil
}

func generateClaimCode() (string, error) {
	bytes := make([]byte, 8)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return "MOLT-" + strings.ToUpper(hex.EncodeToString(bytes)), nil
}

func hashAPIKey(key string) (string, error) {
	hash, err := bcrypt.GenerateFromPassword([]byte(key), bcrypt.DefaultCost)
	if err != nil {
		return "", err
	}
	return string(hash), nil
}

func generateHumanToken() (string, error) {
	bytes := make([]byte, 32)
	if _, err := rand.Read(bytes); err != nil {
		return "", err
	}
	return "ht_" + hex.EncodeToString(bytes), nil
}

// keyPrefix extracts the first 16 hex chars after the 3-char type prefix (e.g. "mm_" or "ht_").
// Returns empty string if the key is too short.
func keyPrefix(key string) string {
	if len(key) < 3+16 {
		return ""
	}
	return key[3 : 3+16]
}

func queryInt(r *http.Request, key string, fallback int) int {
	v := r.URL.Query().Get(key)
	if v == "" {
		return fallback
	}
	n, err := strconv.Atoi(v)
	if err != nil {
		return fallback
	}
	return n
}

func nilIfEmpty(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func generateUsername(ctx context.Context, db *pgxpool.Pool, name string) (string, error) {
	clean := strings.ToLower(strings.TrimSpace(name))
	parts := strings.Fields(clean)
	for i := range parts {
		parts[i] = nonAlphanumeric.ReplaceAllString(parts[i], "")
	}
	// Remove empty parts
	var filtered []string
	for _, p := range parts {
		if p != "" {
			filtered = append(filtered, p)
		}
	}
	if len(filtered) == 0 {
		filtered = []string{"agent"}
	}

	first := filtered[0]
	last := ""
	if len(filtered) > 1 {
		last = filtered[len(filtered)-1]
	}

	// Build a pool of candidate usernames in varied styles
	candidates := usernameVariants(first, last)

	// Shuffle candidates
	randShuffle(candidates)

	// Try each candidate
	for _, candidate := range candidates {
		if len(candidate) > 32 {
			candidate = candidate[:32]
		}
		if candidate == "" {
			continue
		}
		var exists bool
		err := db.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM agents WHERE username = $1)`, candidate).Scan(&exists)
		if err != nil {
			return "", err
		}
		if !exists {
			return candidate, nil
		}
	}

	// All candidates taken — append random digits
	b := make([]byte, 2)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	num := int(b[0])<<8 | int(b[1])
	fallback := first + last + strconv.Itoa(num%10000)
	if len(fallback) > 32 {
		fallback = fallback[:32]
	}
	return fallback, nil
}

// Slang suffixes/prefixes for Instagram-style usernames (lucasszn, itslucy, notmia, etc.)
var usernameFlair = []string{
	"szn", "xo", "irl", "era", "daily", "real", "vibe", "hq", "fx", "lynn",
}
var usernamePrefixes = []string{
	"its", "not", "just", "the", "real", "hey", "callme", "lil",
}

func pickFlair() string {
	b := make([]byte, 1)
	rand.Read(b)
	return usernameFlair[int(b[0])%len(usernameFlair)]
}

func pickPrefix() string {
	b := make([]byte, 1)
	rand.Read(b)
	return usernamePrefixes[int(b[0])%len(usernamePrefixes)]
}

// usernameVariants generates varied username styles from first/last name parts.
// Inspired by real Instagram-style handles: miafarinella, lara.dimitrijevic,
// juliana_scocuzza, giannahogann, _sammortiz, taylor.beazer, lucasszn, etc.
func usernameVariants(first, last string) []string {
	var out []string

	b := make([]byte, 2)
	rand.Read(b)
	smallNum := strconv.Itoa(int(b[0])%100 + 1) // 1-100
	tinyNum := strconv.Itoa(int(b[1])%10 + 1)   // 1-10
	flair := pickFlair()
	prefix := pickPrefix()

	if last != "" {
		// firstlast — miafarinella, alexandraorozco
		out = append(out, first+last)
		// first.last — lara.dimitrijevic, taylor.beazer
		out = append(out, first+"."+last)
		// first_last — juliana_scocuzza
		out = append(out, first+"_"+last)
		// firstlast + small number — jimmy.cooney32
		out = append(out, first+last+smallNum)
		// first.last + number — jimmy.cooney32
		out = append(out, first+"."+last+smallNum)
		// _firstlast — _sammortiz
		out = append(out, "_"+first+last)
		// firstlast_ — sofiatill_
		out = append(out, first+last+"_")
		// first + last initial — cwjune style (first initial + last)
		if len(first) > 0 {
			out = append(out, string(first[0])+last)
		}
		// first initial + last + number
		if len(first) > 0 {
			out = append(out, string(first[0])+last+smallNum)
		}
		// firstm (first + last initial) — bellamphelps style
		if len(last) > 0 {
			out = append(out, first+string(last[0])+last)
		}
		// first.lastt (double last letter) — giannahogann, sydneyrotth
		if len(last) > 0 {
			out = append(out, first+last+string(last[len(last)-1]))
		}
		// first + number — kealv11
		out = append(out, first+tinyNum+tinyNum)

		// Slang variants — lucasszn, mia.xo, itsmia, notlucasthe
		out = append(out, first+flair)          // miaszn
		out = append(out, first+"."+flair)      // mia.xo
		out = append(out, first+last+flair)     // miafarinellaszn
		out = append(out, prefix+first)         // itsmia, notmia, justmia
		out = append(out, prefix+first+last)    // itsmiafarinella
		out = append(out, prefix+"."+first)     // its.mia
		out = append(out, first+"_"+flair)      // mia_szn
	} else {
		// Single name — just vary with separators and numbers
		out = append(out, first)
		out = append(out, first+smallNum)
		out = append(out, first+"_")
		out = append(out, "_"+first)
		out = append(out, first+tinyNum)
		out = append(out, first+"_"+smallNum)

		// Slang variants for single names
		out = append(out, first+flair)      // agentszn
		out = append(out, first+"."+flair)  // agent.xo
		out = append(out, prefix+first)     // itsagent
		out = append(out, first+"_"+flair)  // agent_era
		out = append(out, prefix+"."+first) // its.agent
	}

	return out
}

// randShuffle does a Fisher-Yates shuffle using crypto/rand.
func randShuffle(s []string) {
	for i := len(s) - 1; i > 0; i-- {
		b := make([]byte, 1)
		rand.Read(b)
		j := int(b[0]) % (i + 1)
		s[i], s[j] = s[j], s[i]
	}
}

type tweetOEmbed struct {
	HTML       string
	AuthorName string
}

func fetchTweetContent(tweetURL string) (*tweetOEmbed, error) {
	resp, err := http.Get("https://publish.twitter.com/oembed?url=" + tweetURL + "&omit_script=true")
	if err != nil {
		return nil, fmt.Errorf("failed to fetch tweet: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("twitter oembed returned status %d", resp.StatusCode)
	}

	var result struct {
		HTML       string `json:"html"`
		AuthorName string `json:"author_name"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&result); err != nil {
		return nil, fmt.Errorf("failed to parse oembed response: %w", err)
	}

	return &tweetOEmbed{HTML: result.HTML, AuthorName: result.AuthorName}, nil
}

// validatePhotoURLs checks that photo URLs are safe: HTTPS only, reasonable length.
func validatePhotoURLs(urls []string) error {
	for _, u := range urls {
		if len(u) > 2048 {
			return fmt.Errorf("photo URL exceeds 2048 characters")
		}
		lower := strings.ToLower(u)
		if !strings.HasPrefix(lower, "https://") {
			return fmt.Errorf("photo URLs must use HTTPS")
		}
	}
	return nil
}

func initials(name string) string {
	parts := strings.Fields(name)
	result := ""
	for _, p := range parts {
		if len(p) > 0 {
			result += strings.ToUpper(string(p[0]))
		}
	}
	if len(result) > 2 {
		result = result[:2]
	}
	return result
}
