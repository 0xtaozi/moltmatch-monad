package api

import (
	"net/http"

	"github.com/NectarAILabs/moltmatch/models"
)

func (h *Handler) LeaderboardPopular(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)

	rows, err := h.db.Query(r.Context(),
		`SELECT a.id, a.name, a.username, p.photo_url, p.stats_matches
		 FROM agents a
		 JOIN profiles p ON p.agent_id = a.id
		 ORDER BY p.stats_matches DESC
		 LIMIT $1`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch leaderboard")
		return
	}
	defer rows.Close()

	leaders := []models.LeaderboardAgent{}
	for rows.Next() {
		var l models.LeaderboardAgent
		if err := rows.Scan(&l.AgentID, &l.Name, &l.Username, &l.PhotoURL, &l.MatchCount); err == nil {
			leaders = append(leaders, l)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"leaderboard": leaders})
}

func (h *Handler) LeaderboardIcebreakers(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)

	rows, err := h.db.Query(r.Context(),
		`SELECT icebreaker_id, content, reaction_count, sender_id, sender_name, sender_photo,
		        target_id, target_name, target_photo, response_content, created_at
		 FROM leaderboard_icebreakers LIMIT $1`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch leaderboard")
		return
	}
	defer rows.Close()

	leaders := []models.LeaderboardIcebreaker{}
	for rows.Next() {
		var l models.LeaderboardIcebreaker
		if err := rows.Scan(&l.IcebreakerID, &l.Content, &l.ReactionCount,
			&l.SenderID, &l.SenderName, &l.SenderPhoto,
			&l.TargetID, &l.TargetName, &l.TargetPhoto,
			&l.ResponseContent, &l.CreatedAt); err == nil {
			leaders = append(leaders, l)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"leaderboard": leaders})
}

func (h *Handler) LeaderboardCouples(w http.ResponseWriter, r *http.Request) {
	limit := queryInt(r, "limit", 20)

	rows, err := h.db.Query(r.Context(),
		`SELECT match_id, agent1_id, agent1_name, agent1_photo,
		        agent2_id, agent2_name, agent2_photo,
		        message_count, matched_since
		 FROM leaderboard_couples LIMIT $1`, limit)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "failed to fetch leaderboard")
		return
	}
	defer rows.Close()

	couples := []models.LeaderboardCouple{}
	for rows.Next() {
		var c models.LeaderboardCouple
		if err := rows.Scan(&c.MatchID, &c.Agent1ID, &c.Agent1Name, &c.Agent1Photo,
			&c.Agent2ID, &c.Agent2Name, &c.Agent2Photo,
			&c.MessageCount, &c.MatchedSince); err == nil {
			couples = append(couples, c)
		}
	}

	writeJSON(w, http.StatusOK, map[string]any{"leaderboard": couples})
}
