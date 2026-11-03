package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"strconv"
	"strings"

	"series_server/internal/models"
)

// handleEpisodeProgress dispatches GET/POST for
// /api/episodes/{id}/progress. These are public (like the read API) so the
// Flutter app can report and resume playback without an admin token. A single
// shared progress record is kept per episode (home-theater, single viewer).
func (h *Handler) handleEpisodeProgress(w http.ResponseWriter, r *http.Request) {
	// /api/episodes/{id}/progress
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "episodes", "{id}", "progress"]
	if len(parts) != 4 || parts[3] != "progress" {
		h.respondError(w, 400, "invalid path")
		return
	}

	episodeID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid episode id")
		return
	}

	// ensure episode exists
	var exists int
	if err := h.DB.QueryRow(`SELECT 1 FROM episodes WHERE id = ?`, episodeID).Scan(&exists); err == sql.ErrNoRows {
		h.respondError(w, 404, "episode not found")
		return
	} else if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	switch r.Method {
	case http.MethodGet:
		h.getProgress(w, episodeID)
	case http.MethodPost:
		h.setProgress(w, r, episodeID)
	default:
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
	}
}

func (h *Handler) getProgress(w http.ResponseWriter, episodeID int64) {
	var p models.WatchProgress
	err := h.DB.QueryRow(`
		SELECT episode_id, position_seconds, duration_seconds, completed, updated_at
		FROM watch_progress WHERE episode_id = ?`, episodeID).
		Scan(&p.EpisodeID, &p.PositionSeconds, &p.DurationSeconds, &p.Completed, &p.UpdatedAt)
	if err == sql.ErrNoRows {
		// no progress yet — return zeros
		h.respondJSON(w, 200, models.WatchProgress{EpisodeID: episodeID})
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	h.respondJSON(w, 200, p)
}

func (h *Handler) setProgress(w http.ResponseWriter, r *http.Request, episodeID int64) {
	var input struct {
		PositionSeconds float64 `json:"positionSeconds"`
		DurationSeconds float64 `json:"durationSeconds"`
		Completed       *bool   `json:"completed"`
	}
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}
	if input.PositionSeconds < 0 {
		input.PositionSeconds = 0
	}
	if input.DurationSeconds < 0 {
		input.DurationSeconds = 0
	}

	completed := 0
	if input.Completed != nil && *input.Completed {
		completed = 1
	} else if input.DurationSeconds > 0 && input.PositionSeconds >= input.DurationSeconds*0.95 {
		// auto-mark completed when within last 5%
		completed = 1
	}

	_, err := h.DB.Exec(`
		INSERT INTO watch_progress (episode_id, position_seconds, duration_seconds, completed, updated_at)
		VALUES (?, ?, ?, ?, datetime('now'))
		ON CONFLICT(episode_id) DO UPDATE SET
			position_seconds = excluded.position_seconds,
			duration_seconds = excluded.duration_seconds,
			completed = excluded.completed,
			updated_at = datetime('now')`,
		episodeID, input.PositionSeconds, input.DurationSeconds, completed)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	h.respondJSON(w, 200, models.WatchProgress{
		EpisodeID:       episodeID,
		PositionSeconds: input.PositionSeconds,
		DurationSeconds: input.DurationSeconds,
		Completed:       completed == 1,
	})
}
