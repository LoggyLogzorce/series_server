package handlers

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"series_server/internal/models"
)

type Handler struct {
	DB       *sql.DB
	MediaDir string
}

func New(db *sql.DB, mediaDir string) *Handler {
	return &Handler{DB: db, MediaDir: mediaDir}
}

// ---- helpers ----

func (h *Handler) respondJSON(w http.ResponseWriter, code int, data interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(code)
	json.NewEncoder(w).Encode(data)
}

func (h *Handler) respondError(w http.ResponseWriter, code int, msg string) {
	h.respondJSON(w, code, map[string]string{"error": msg})
}

// ---- Public read API ----

// GET /api/series — list all series
func (h *Handler) ListSeries(w http.ResponseWriter, r *http.Request) {
	rows, err := h.DB.Query(`SELECT id, title, description, poster_path, year, genre, created_at FROM series ORDER BY title`)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	defer rows.Close()

	var list []models.Series
	for rows.Next() {
		var s models.Series
		if err := rows.Scan(&s.ID, &s.Title, &s.Description, &s.PosterPath, &s.Year, &s.Genre, &s.CreatedAt); err != nil {
			h.respondError(w, 500, err.Error())
			return
		}
		list = append(list, s)
	}
	if list == nil {
		list = []models.Series{}
	}
	h.respondJSON(w, 200, list)
}

// GET /api/series/{id} — series detail with seasons
func (h *Handler) GetSeries(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/series/"), 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	var s models.Series
	err = h.DB.QueryRow(`SELECT id, title, description, poster_path, year, genre, created_at FROM series WHERE id = ?`, id).
		Scan(&s.ID, &s.Title, &s.Description, &s.PosterPath, &s.Year, &s.Genre, &s.CreatedAt)
	if err == sql.ErrNoRows {
		h.respondError(w, 404, "series not found")
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	// load seasons
	seasons, err := h.getSeasons(id)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	h.respondJSON(w, 200, map[string]interface{}{
		"series":  s,
		"seasons": seasons,
	})
}

// GET /api/seasons/{id}/episodes — list episodes for a season
func (h *Handler) ListEpisodes(w http.ResponseWriter, r *http.Request) {
	// path: /api/seasons/{id}/episodes
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "seasons", "{id}", "episodes"]
	if len(parts) != 4 || parts[3] != "episodes" {
		h.respondError(w, 400, "invalid path")
		return
	}

	seasonID, err := strconv.ParseInt(parts[2], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid season id")
		return
	}

	rows, err := h.DB.Query(`
		SELECT e.id, e.season_id, e.episode_number, e.title, e.description, e.thumbnail_path, e.duration, e.hls_master_path,
		       COALESCE(wp.position_seconds, 0), COALESCE(wp.completed, 0)
		FROM episodes e
		LEFT JOIN watch_progress wp ON wp.episode_id = e.id
		WHERE e.season_id = ? ORDER BY e.episode_number`, seasonID)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	defer rows.Close()

	var list []models.Episode
	for rows.Next() {
		var e models.Episode
		var completed int
		if err := rows.Scan(&e.ID, &e.SeasonID, &e.EpisodeNumber, &e.Title, &e.Description, &e.ThumbnailPath, &e.Duration, &e.HLSMasterPath, &e.ProgressSeconds, &completed); err != nil {
			h.respondError(w, 500, err.Error())
			return
		}
		e.Completed = completed == 1
		list = append(list, e)
	}
	if list == nil {
		list = []models.Episode{}
	}
	h.respondJSON(w, 200, list)
}

// ---- Admin write API ----

// POST /api/admin/series — create a series
func (h *Handler) CreateSeries(w http.ResponseWriter, r *http.Request) {
	var input models.CreateSeriesInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}
	if input.Title == "" {
		h.respondError(w, 400, "title is required")
		return
	}

	res, err := h.DB.Exec(`INSERT INTO series (title, description, year, genre) VALUES (?, ?, ?, ?)`,
		input.Title, input.Description, input.Year, input.Genre)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()

	var s models.Series
	h.DB.QueryRow(`SELECT id, title, description, poster_path, year, genre, created_at FROM series WHERE id = ?`, id).
		Scan(&s.ID, &s.Title, &s.Description, &s.PosterPath, &s.Year, &s.Genre, &s.CreatedAt)

	h.respondJSON(w, 201, s)
}

// PUT /api/admin/series/{id} — update series metadata (title, description, year, genre).
// Only the fields provided in the JSON body are changed; omitted fields keep their
// current value.
func (h *Handler) UpdateSeries(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(strings.TrimPrefix(r.URL.Path, "/api/admin/series/"), 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	// ensure the series exists
	var exists int
	if err := h.DB.QueryRow(`SELECT 1 FROM series WHERE id = ?`, id).Scan(&exists); err == sql.ErrNoRows {
		h.respondError(w, 404, "series not found")
		return
	} else if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var input models.UpdateSeriesInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}
	if input.Title != nil && *input.Title == "" {
		h.respondError(w, 400, "title cannot be empty")
		return
	}

	// build a dynamic SET clause from the provided fields
	setClauses := []string{}
	args := []interface{}{}
	if input.Title != nil {
		setClauses = append(setClauses, "title = ?")
		args = append(args, *input.Title)
	}
	if input.Description != nil {
		setClauses = append(setClauses, "description = ?")
		args = append(args, *input.Description)
	}
	if input.Year != nil {
		setClauses = append(setClauses, "year = ?")
		args = append(args, *input.Year)
	}
	if input.Genre != nil {
		setClauses = append(setClauses, "genre = ?")
		args = append(args, *input.Genre)
	}
	if len(setClauses) == 0 {
		h.respondError(w, 400, "no fields to update")
		return
	}
	args = append(args, id)

	query := `UPDATE series SET ` + strings.Join(setClauses, ", ") + ` WHERE id = ?`
	if _, err := h.DB.Exec(query, args...); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	// return the updated series
	var s models.Series
	h.DB.QueryRow(`SELECT id, title, description, poster_path, year, genre, created_at FROM series WHERE id = ?`, id).
		Scan(&s.ID, &s.Title, &s.Description, &s.PosterPath, &s.Year, &s.Genre, &s.CreatedAt)

	h.respondJSON(w, 200, s)
}

// PUT /api/admin/seasons/{id} — update season metadata (seasonNumber, title).
// Only the provided fields are changed.
func (h *Handler) UpdateSeason(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "seasons", "{id}"]
	if len(parts) != 4 {
		h.respondError(w, 400, "invalid path")
		return
	}
	seasonID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid season id")
		return
	}

	var exists int
	if err := h.DB.QueryRow(`SELECT 1 FROM seasons WHERE id = ?`, seasonID).Scan(&exists); err == sql.ErrNoRows {
		h.respondError(w, 404, "season not found")
		return
	} else if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var input models.UpdateSeasonInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}
	if input.SeasonNumber != nil && *input.SeasonNumber < 1 {
		h.respondError(w, 400, "seasonNumber must be >= 1")
		return
	}

	setClauses := []string{}
	args := []interface{}{}
	if input.SeasonNumber != nil {
		setClauses = append(setClauses, "season_number = ?")
		args = append(args, *input.SeasonNumber)
	}
	if input.Title != nil {
		setClauses = append(setClauses, "title = ?")
		args = append(args, *input.Title)
	}
	if len(setClauses) == 0 {
		h.respondError(w, 400, "no fields to update")
		return
	}
	args = append(args, seasonID)
	if _, err := h.DB.Exec(`UPDATE seasons SET `+strings.Join(setClauses, ", ")+` WHERE id = ?`, args...); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var s models.Season
	h.DB.QueryRow(`SELECT id, series_id, season_number, title FROM seasons WHERE id = ?`, seasonID).
		Scan(&s.ID, &s.SeriesID, &s.SeasonNumber, &s.Title)
	h.respondJSON(w, 200, s)
}

// PUT /api/admin/episodes/{id} — update episode metadata
// (episodeNumber, title, description, duration). Only provided fields change.
func (h *Handler) UpdateEpisode(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "episodes", "{id}"]
	if len(parts) != 4 {
		h.respondError(w, 400, "invalid path")
		return
	}
	episodeID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid episode id")
		return
	}

	var exists int
	if err := h.DB.QueryRow(`SELECT 1 FROM episodes WHERE id = ?`, episodeID).Scan(&exists); err == sql.ErrNoRows {
		h.respondError(w, 404, "episode not found")
		return
	} else if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var input models.UpdateEpisodeInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}
	if input.EpisodeNumber != nil && *input.EpisodeNumber < 1 {
		h.respondError(w, 400, "episodeNumber must be >= 1")
		return
	}
	if input.Title != nil && *input.Title == "" {
		h.respondError(w, 400, "title cannot be empty")
		return
	}

	setClauses := []string{}
	args := []interface{}{}
	if input.EpisodeNumber != nil {
		setClauses = append(setClauses, "episode_number = ?")
		args = append(args, *input.EpisodeNumber)
	}
	if input.Title != nil {
		setClauses = append(setClauses, "title = ?")
		args = append(args, *input.Title)
	}
	if input.Description != nil {
		setClauses = append(setClauses, "description = ?")
		args = append(args, *input.Description)
	}
	if input.Duration != nil {
		setClauses = append(setClauses, "duration = ?")
		args = append(args, *input.Duration)
	}
	if len(setClauses) == 0 {
		h.respondError(w, 400, "no fields to update")
		return
	}
	args = append(args, episodeID)
	if _, err := h.DB.Exec(`UPDATE episodes SET `+strings.Join(setClauses, ", ")+` WHERE id = ?`, args...); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var e models.Episode
	h.DB.QueryRow(`SELECT id, season_id, episode_number, title, description, thumbnail_path, duration, hls_master_path FROM episodes WHERE id = ?`, episodeID).
		Scan(&e.ID, &e.SeasonID, &e.EpisodeNumber, &e.Title, &e.Description, &e.ThumbnailPath, &e.Duration, &e.HLSMasterPath)
	h.respondJSON(w, 200, e)
}

// POST /api/admin/series/{id}/seasons — create a season
func (h *Handler) CreateSeason(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "series", "{id}", "seasons"]
	if len(parts) != 5 || parts[4] != "seasons" {
		h.respondError(w, 400, "invalid path")
		return
	}

	seriesID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	var input models.CreateSeasonInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}

	input.SeriesID = seriesID
	if input.SeasonNumber == 0 {
		h.respondError(w, 400, "seasonNumber is required")
		return
	}

	res, err := h.DB.Exec(`INSERT INTO seasons (series_id, season_number, title) VALUES (?, ?, ?)`,
		input.SeriesID, input.SeasonNumber, input.Title)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()

	var s models.Season
	h.DB.QueryRow(`SELECT id, series_id, season_number, title FROM seasons WHERE id = ?`, id).
		Scan(&s.ID, &s.SeriesID, &s.SeasonNumber, &s.Title)

	h.respondJSON(w, 201, s)
}

// POST /api/admin/seasons/{id}/episodes — create an episode (without media yet)
func (h *Handler) CreateEpisode(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "seasons", "{id}", "episodes"]
	if len(parts) != 5 || parts[4] != "episodes" {
		h.respondError(w, 400, "invalid path")
		return
	}

	seasonID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid season id")
		return
	}

	var input models.CreateEpisodeInput
	if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
		h.respondError(w, 400, "invalid JSON")
		return
	}

	input.SeasonID = seasonID
	if input.EpisodeNumber == 0 {
		h.respondError(w, 400, "episodeNumber is required")
		return
	}

	res, err := h.DB.Exec(`INSERT INTO episodes (season_id, episode_number, title, description, duration)
		VALUES (?, ?, ?, ?, ?)`,
		input.SeasonID, input.EpisodeNumber, input.Title, input.Description, input.Duration)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}
	id, _ := res.LastInsertId()

	var e models.Episode
	h.DB.QueryRow(`SELECT id, season_id, episode_number, title, description, thumbnail_path, duration, hls_master_path
		FROM episodes WHERE id = ?`, id).
		Scan(&e.ID, &e.SeasonID, &e.EpisodeNumber, &e.Title, &e.Description, &e.ThumbnailPath, &e.Duration, &e.HLSMasterPath)

	h.respondJSON(w, 201, e)
}

// POST /api/admin/episodes/{id}/upload — multipart upload of HLS files
// Form fields:
//   - "master": the .m3u8 playlist file (optional if segment playlist)
//   - "files": one or more segment files (.ts, .m4s, .m3u8)
//   - "thumbnail": optional poster/thumbnail image
//
// Files are stored at: {MediaDir}/series_{seriesID}/season_{seasonID}/episode_{episodeID}/
func (h *Handler) UploadEpisodeFiles(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "episodes", "{id}", "upload"]
	if len(parts) != 5 || parts[4] != "upload" {
		h.respondError(w, 400, "invalid path")
		return
	}

	episodeID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid episode id")
		return
	}

	// get season_id and series_id for building directory path
	var seasonID int64
	row := h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID)
	err = row.Scan(&seasonID)
	if err == sql.ErrNoRows {
		h.respondError(w, 404, "episode not found")
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var seriesID int64
	err = h.DB.QueryRow(`SELECT series_id FROM seasons WHERE id = ?`, seasonID).Scan(&seriesID)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	// build storage dir
	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)
	if err := os.MkdirAll(epDir, 0755); err != nil {
		h.respondError(w, 500, "cannot create episode dir: "+err.Error())
		return
	}

	// parse multipart: 32 MB max in memory, rest goes to disk
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		h.respondError(w, 400, "cannot parse multipart: "+err.Error())
		return
	}

	uploadedFiles := []string{}

	// save master playlist
	if masterFile, masterHeader, err := r.FormFile("master"); err == nil {
		defer masterFile.Close()
		dstPath := filepath.Join(epDir, masterHeader.Filename)
		if err := saveFile(masterFile, dstPath); err != nil {
			h.respondError(w, 500, "cannot save master: "+err.Error())
			return
		}
		uploadedFiles = append(uploadedFiles, masterHeader.Filename)

		// update episode with master path (relative to media dir)
		relPath := filepath.ToSlash(filepath.Join(
			fmt.Sprintf("series_%d", seriesID),
			fmt.Sprintf("season_%d", seasonID),
			fmt.Sprintf("episode_%d", episodeID),
			masterHeader.Filename,
		))
		h.DB.Exec(`UPDATE episodes SET hls_master_path = ? WHERE id = ?`, relPath, episodeID)

		// record in episode_files (idempotent — avoid duplicates on re-upload)
		h.DB.Exec(`INSERT INTO episode_files (episode_id, filename, file_type) SELECT ?, ?, 'master' WHERE NOT EXISTS (SELECT 1 FROM episode_files WHERE episode_id = ? AND filename = ?)`,
			episodeID, masterHeader.Filename, episodeID, masterHeader.Filename)
	}

	// save thumbnail
	if thumbFile, thumbHeader, err := r.FormFile("thumbnail"); err == nil {
		defer thumbFile.Close()
		dstPath := filepath.Join(epDir, thumbHeader.Filename)
		if err := saveFile(thumbFile, dstPath); err != nil {
			h.respondError(w, 500, "cannot save thumbnail: "+err.Error())
			return
		}
		uploadedFiles = append(uploadedFiles, thumbHeader.Filename)

		relPath := filepath.ToSlash(filepath.Join(
			fmt.Sprintf("series_%d", seriesID),
			fmt.Sprintf("season_%d", seasonID),
			fmt.Sprintf("episode_%d", episodeID),
			thumbHeader.Filename,
		))
		h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)
	}

	// save segment files
	if files := r.MultipartForm.File["files"]; len(files) > 0 {
		for _, fileHeader := range files {
			file, err := fileHeader.Open()
			if err != nil {
				h.respondError(w, 500, "cannot open file "+fileHeader.Filename+": "+err.Error())
				return
			}
			dstPath := filepath.Join(epDir, fileHeader.Filename)
			if err := saveFile(file, dstPath); err != nil {
				file.Close()
				h.respondError(w, 500, "cannot save "+fileHeader.Filename+": "+err.Error())
				return
			}
			file.Close()
			uploadedFiles = append(uploadedFiles, fileHeader.Filename)

			h.DB.Exec(`INSERT INTO episode_files (episode_id, filename, file_type) SELECT ?, ?, 'segment' WHERE NOT EXISTS (SELECT 1 FROM episode_files WHERE episode_id = ? AND filename = ?)`,
				episodeID, fileHeader.Filename, episodeID, fileHeader.Filename)
		}
	}

	// best-effort: auto-generate a poster from the first fragment if none yet
	if err := h.generateSeriesPoster(seriesID, false); err != nil {
		fmt.Printf("warning: cannot generate poster for series %d: %v\n", seriesID, err)
	}
	// best-effort: auto-generate an episode thumbnail from the first fragment if none yet
	if err := h.generateEpisodeThumbnail(episodeID, false); err != nil {
		fmt.Printf("warning: cannot generate thumbnail for episode %d: %v\n", episodeID, err)
	}

	// return updated episode
	var e models.Episode
	h.DB.QueryRow(`SELECT id, season_id, episode_number, title, description, thumbnail_path, duration, hls_master_path
		FROM episodes WHERE id = ?`, episodeID).
		Scan(&e.ID, &e.SeasonID, &e.EpisodeNumber, &e.Title, &e.Description, &e.ThumbnailPath, &e.Duration, &e.HLSMasterPath)

	h.respondJSON(w, 200, map[string]interface{}{
		"episode": e,
		"files":   uploadedFiles,
	})
}

// POST /api/admin/episodes/{id}/segments — append HLS segment files to an
// already-created episode. Unlike /upload (which is meant for the initial bulk
// upload), this endpoint is designed for incremental uploads: you can call it
// repeatedly with small batches of segments. Files are stored in the same
// episode directory, existing files are overwritten, and DB rows are inserted
// idempotently (no duplicates). This makes large episode uploads resilient to
// network errors — a failed batch can simply be retried.
//
// Form fields (all optional except at least one of them must be present):
//   - "master":     the .m3u8 playlist file (optional; sets/updates hls_master_path)
//   - "files":      one or more segment files (.ts, .m4s, .m3u8)
//   - "thumbnail":  optional poster/thumbnail image
func (h *Handler) AppendEpisodeSegments(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "episodes", "{id}", "segments"]
	if len(parts) != 5 || parts[4] != "segments" {
		h.respondError(w, 400, "invalid path")
		return
	}

	episodeID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid episode id")
		return
	}

	// resolve season_id and series_id for building the directory path
	var seasonID int64
	err = h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID).Scan(&seasonID)
	if err == sql.ErrNoRows {
		h.respondError(w, 404, "episode not found")
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var seriesID int64
	err = h.DB.QueryRow(`SELECT series_id FROM seasons WHERE id = ?`, seasonID).Scan(&seriesID)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	// build storage dir
	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)
	if err := os.MkdirAll(epDir, 0755); err != nil {
		h.respondError(w, 500, "cannot create episode dir: "+err.Error())
		return
	}

	// parse multipart: 32 MB max in memory, rest goes to disk
	if err := r.ParseMultipartForm(32 << 20); err != nil {
		h.respondError(w, 400, "cannot parse multipart: "+err.Error())
		return
	}

	uploadedFiles := []string{}

	// save master playlist (optional, updates path)
	if masterFile, masterHeader, err := r.FormFile("master"); err == nil {
		defer masterFile.Close()
		dstPath := filepath.Join(epDir, masterHeader.Filename)
		if err := saveFile(masterFile, dstPath); err != nil {
			h.respondError(w, 500, "cannot save master: "+err.Error())
			return
		}
		uploadedFiles = append(uploadedFiles, masterHeader.Filename)

		relPath := filepath.ToSlash(filepath.Join(
			fmt.Sprintf("series_%d", seriesID),
			fmt.Sprintf("season_%d", seasonID),
			fmt.Sprintf("episode_%d", episodeID),
			masterHeader.Filename,
		))
		h.DB.Exec(`UPDATE episodes SET hls_master_path = ? WHERE id = ?`, relPath, episodeID)
		h.DB.Exec(`INSERT INTO episode_files (episode_id, filename, file_type) SELECT ?, ?, 'master' WHERE NOT EXISTS (SELECT 1 FROM episode_files WHERE episode_id = ? AND filename = ?)`,
			episodeID, masterHeader.Filename, episodeID, masterHeader.Filename)
	}

	// save thumbnail (optional)
	if thumbFile, thumbHeader, err := r.FormFile("thumbnail"); err == nil {
		defer thumbFile.Close()
		dstPath := filepath.Join(epDir, thumbHeader.Filename)
		if err := saveFile(thumbFile, dstPath); err != nil {
			h.respondError(w, 500, "cannot save thumbnail: "+err.Error())
			return
		}
		uploadedFiles = append(uploadedFiles, thumbHeader.Filename)

		relPath := filepath.ToSlash(filepath.Join(
			fmt.Sprintf("series_%d", seriesID),
			fmt.Sprintf("season_%d", seasonID),
			fmt.Sprintf("episode_%d", episodeID),
			thumbHeader.Filename,
		))
		h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)
	}

	// save segment files
	if files := r.MultipartForm.File["files"]; len(files) > 0 {
		for _, fileHeader := range files {
			file, err := fileHeader.Open()
			if err != nil {
				h.respondError(w, 500, "cannot open file "+fileHeader.Filename+": "+err.Error())
				return
			}
			dstPath := filepath.Join(epDir, fileHeader.Filename)
			if err := saveFile(file, dstPath); err != nil {
				file.Close()
				h.respondError(w, 500, "cannot save "+fileHeader.Filename+": "+err.Error())
				return
			}
			file.Close()
			uploadedFiles = append(uploadedFiles, fileHeader.Filename)

			h.DB.Exec(`INSERT INTO episode_files (episode_id, filename, file_type) SELECT ?, ?, 'segment' WHERE NOT EXISTS (SELECT 1 FROM episode_files WHERE episode_id = ? AND filename = ?)`,
				episodeID, fileHeader.Filename, episodeID, fileHeader.Filename)
		}
	}

	if len(uploadedFiles) == 0 {
		h.respondError(w, 400, "no files provided (need master, files, or thumbnail)")
		return
	}

	// best-effort: auto-generate a poster from the first fragment if none yet
	if err := h.generateSeriesPoster(seriesID, false); err != nil {
		fmt.Printf("warning: cannot generate poster for series %d: %v\n", seriesID, err)
	}
	// best-effort: auto-generate an episode thumbnail from the first fragment if none yet
	if err := h.generateEpisodeThumbnail(episodeID, false); err != nil {
		fmt.Printf("warning: cannot generate thumbnail for episode %d: %v\n", episodeID, err)
	}

	// return updated episode
	var e models.Episode
	h.DB.QueryRow(`SELECT id, season_id, episode_number, title, description, thumbnail_path, duration, hls_master_path
		FROM episodes WHERE id = ?`, episodeID).
		Scan(&e.ID, &e.SeasonID, &e.EpisodeNumber, &e.Title, &e.Description, &e.ThumbnailPath, &e.Duration, &e.HLSMasterPath)

	h.respondJSON(w, 200, map[string]interface{}{
		"episode": e,
		"files":   uploadedFiles,
	})
}

// POST /api/admin/series/{id}/poster — upload poster for a series
func (h *Handler) UploadPoster(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "series", "{id}", "poster"]
	if len(parts) != 5 || parts[4] != "poster" {
		h.respondError(w, 400, "invalid path")
		return
	}

	seriesID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	if err := r.ParseMultipartForm(32 << 20); err != nil {
		h.respondError(w, 400, "cannot parse multipart: "+err.Error())
		return
	}

	file, header, err := r.FormFile("poster")
	if err != nil {
		h.respondError(w, 400, "poster file is required")
		return
	}
	defer file.Close()

	posterDir := filepath.Join(h.MediaDir, fmt.Sprintf("series_%d", seriesID))
	if err := os.MkdirAll(posterDir, 0755); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	dstPath := filepath.Join(posterDir, header.Filename)
	if err := saveFile(file, dstPath); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	relPath := filepath.ToSlash(filepath.Join(fmt.Sprintf("series_%d", seriesID), header.Filename))
	h.DB.Exec(`UPDATE series SET poster_path = ? WHERE id = ?`, relPath, seriesID)

	h.respondJSON(w, 200, map[string]string{"posterPath": relPath})
}

// POST /api/admin/episodes/{id}/poster — replace the cover (thumbnail) image of
// an existing episode. Unlike the "thumbnail" field inside /upload or /segments,
// this endpoint is dedicated to swapping just the cover without touching the
// video files.
func (h *Handler) UploadEpisodePoster(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "episodes", "{id}", "poster"]
	if len(parts) != 5 || parts[4] != "poster" {
		h.respondError(w, 400, "invalid path")
		return
	}

	episodeID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid episode id")
		return
	}

	var seasonID int64
	err = h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID).Scan(&seasonID)
	if err == sql.ErrNoRows {
		h.respondError(w, 404, "episode not found")
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var seriesID int64
	err = h.DB.QueryRow(`SELECT series_id FROM seasons WHERE id = ?`, seasonID).Scan(&seriesID)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	if err := r.ParseMultipartForm(32 << 20); err != nil {
		h.respondError(w, 400, "cannot parse multipart: "+err.Error())
		return
	}

	file, header, err := r.FormFile("poster")
	if err != nil {
		h.respondError(w, 400, "poster file is required")
		return
	}
	defer file.Close()

	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)
	if err := os.MkdirAll(epDir, 0755); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	dstPath := filepath.Join(epDir, header.Filename)
	if err := saveFile(file, dstPath); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	relPath := filepath.ToSlash(filepath.Join(
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
		header.Filename,
	))
	h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)

	h.respondJSON(w, 200, map[string]string{"thumbnailPath": relPath})
}

// DELETE /api/admin/series/{id} — delete a series and all its files
func (h *Handler) DeleteSeries(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "series", "{id}"]
	if len(parts) != 4 {
		h.respondError(w, 400, "invalid path")
		return
	}

	seriesID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	// check existence
	var exists int
	err = h.DB.QueryRow(`SELECT 1 FROM series WHERE id = ?`, seriesID).Scan(&exists)
	if err == sql.ErrNoRows {
		h.respondError(w, 404, "series not found")
		return
	}
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	// delete media directory for this series
	seriesDir := filepath.Join(h.MediaDir, fmt.Sprintf("series_%d", seriesID))
	if err := os.RemoveAll(seriesDir); err != nil {
		// log but don't fail — db deletion is more important
		fmt.Printf("warning: cannot remove media dir %s: %v\n", seriesDir, err)
	}

	// delete from DB (cascading will handle seasons, episodes, files)
	_, err = h.DB.Exec(`DELETE FROM series WHERE id = ?`, seriesID)
	if err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	h.respondJSON(w, 200, map[string]string{"status": "deleted"})
}

// ---- internal helpers ----

func (h *Handler) getSeasons(seriesID int64) ([]models.Season, error) {
	rows, err := h.DB.Query(`SELECT id, series_id, season_number, title FROM seasons WHERE series_id = ? ORDER BY season_number`, seriesID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	var list []models.Season
	for rows.Next() {
		var s models.Season
		if err := rows.Scan(&s.ID, &s.SeriesID, &s.SeasonNumber, &s.Title); err != nil {
			return nil, err
		}
		list = append(list, s)
	}
	if list == nil {
		list = []models.Season{}
	}
	return list, nil
}

func saveFile(src io.Reader, dstPath string) error {
	dst, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	defer dst.Close()

	_, err = io.Copy(dst, src)
	return err
}
