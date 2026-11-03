package handlers

import (
	"net/http"
	"strings"

	"series_server/internal/handlers/adminui"
)

// SetupRouter creates the HTTP mux with all routes.
// Public routes (no auth): GET /api/series, GET /api/series/{id},
// GET /api/seasons/{id}/episodes, and static media serving.
// Admin routes (auth): POST/DELETE under /api/admin/.
func (h *Handler) SetupRouter(token string) http.Handler {
	mux := http.NewServeMux()

	// ---- Public read API ----
	mux.HandleFunc("/api/series", h.handleSeriesCollection)
	mux.HandleFunc("/api/series/", h.handleSeriesItem) // trailing slash for {id}
	mux.HandleFunc("/api/seasons/", h.handleSeasonEpisodes) // /api/seasons/{id}/episodes
	mux.HandleFunc("/api/episodes/", h.handleEpisodeProgress) // /api/episodes/{id}/progress (public)

	// ---- Admin API (auth required) ----
	adminMux := http.NewServeMux()
	adminMux.HandleFunc("/api/admin/series", h.handleAdminSeries)
	adminMux.HandleFunc("/api/admin/series/", h.handleAdminSeriesItem) // {id}, {id}/seasons, {id}/poster
	adminMux.HandleFunc("/api/admin/seasons/", h.handleAdminSeasons)   // {id}/episodes
	adminMux.HandleFunc("/api/admin/episodes/", h.handleAdminEpisodes)  // {id}/upload

	mux.Handle("/api/admin/", adminMux)

	// Auth wrapper for admin routes
	var handler http.Handler = mux
	if token != "" {
		// We need selective auth: only /api/admin/* requires token.
		// The sub-mux approach above doesn't give us that automatically,
		// so we use a wrapper.
		handler = &selectiveAuthHandler{
			inner:   mux,
			adminMux: adminMux,
			token:   token,
		}
	}

	// ---- Admin Web UI (no auth — token is entered in the UI) ----
	adminUI := adminui.New()
	mux.HandleFunc("/admin", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/admin/", http.StatusFound)
	})
	mux.Handle("/admin/", adminUI)

	// Static media serving (no auth — files are served to Flutter app)
	handler = h.withStaticMedia(handler)

	return handler
}

// selectiveAuthHandler applies auth only to /api/admin/* requests.
type selectiveAuthHandler struct {
	inner    http.Handler
	adminMux http.Handler
	token    string
}

func (s *selectiveAuthHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasPrefix(r.URL.Path, "/api/admin/") {
		header := r.Header.Get("Authorization")
		expected := "Bearer " + s.token
		if header != expected {
			http.Error(w, `{"error":"unauthorized"}`, http.StatusUnauthorized)
			return
		}
		s.adminMux.ServeHTTP(w, r)
		return
	}
	s.inner.ServeHTTP(w, r)
}

// withStaticMedia wraps the handler and serves static files from MediaDir
// for any path starting with /media/.
func (h *Handler) withStaticMedia(inner http.Handler) http.Handler {
	fileServer := http.StripPrefix("/media/", http.FileServer(http.Dir(h.MediaDir)))

	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if strings.HasPrefix(r.URL.Path, "/media/") {
			fileServer.ServeHTTP(w, r)
			return
		}
		inner.ServeHTTP(w, r)
	})
}

// ---- Route dispatchers ----

func (h *Handler) handleSeriesCollection(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		h.ListSeries(w, r)
		return
	}
	http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
}

func (h *Handler) handleSeriesItem(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodGet {
		h.GetSeries(w, r)
		return
	}
	http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
}

func (h *Handler) handleSeasonEpisodes(w http.ResponseWriter, r *http.Request) {
	// /api/seasons/{id}/episodes
	if r.Method == http.MethodGet {
		h.ListEpisodes(w, r)
		return
	}
	http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
}

func (h *Handler) handleAdminSeries(w http.ResponseWriter, r *http.Request) {
	// /api/admin/series (no trailing id)
	if r.Method == http.MethodPost {
		h.CreateSeries(w, r)
		return
	}
	http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
}

func (h *Handler) handleAdminSeriesItem(w http.ResponseWriter, r *http.Request) {
	// /api/admin/series/{id}  → DELETE
	// /api/admin/series/{id}/seasons → POST
	// /api/admin/series/{id}/poster → POST
	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	// ["api", "admin", "series", "{id}", ...]

	if len(parts) < 4 {
		http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
		return
	}

	if len(parts) == 4 {
		// /api/admin/series/{id}
		if r.Method == http.MethodDelete {
			h.DeleteSeries(w, r)
			return
		}
		if r.Method == http.MethodPut {
			h.UpdateSeries(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if len(parts) == 5 && parts[4] == "seasons" {
		if r.Method == http.MethodPost {
			h.CreateSeason(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if len(parts) == 5 && parts[4] == "poster" {
		if r.Method == http.MethodPost {
			h.UploadPoster(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if len(parts) == 5 && parts[4] == "poster-generate" {
		if r.Method == http.MethodPost {
			h.GeneratePoster(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
}

func (h *Handler) handleAdminSeasons(w http.ResponseWriter, r *http.Request) {
	// /api/admin/seasons/{id}/episodes → POST
	// /api/admin/seasons/{id}          → PUT
	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	// ["api", "admin", "seasons", "{id}" (, "episodes")]

	if len(parts) == 4 {
		if r.Method == http.MethodPut {
			h.UpdateSeason(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if len(parts) == 5 && parts[4] == "episodes" {
		if r.Method == http.MethodPost {
			h.CreateEpisode(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
}

func (h *Handler) handleAdminEpisodes(w http.ResponseWriter, r *http.Request) {
	// /api/admin/episodes/{id}/upload    → POST (initial bulk HLS upload)
	// /api/admin/episodes/{id}/segments  → POST (append fragments in batches)
	path := strings.Trim(r.URL.Path, "/")
	parts := strings.Split(path, "/")
	// ["api", "admin", "episodes", "{id}", "upload" | "segments"]

	if len(parts) == 4 {
		if r.Method == http.MethodPut {
			h.UpdateEpisode(w, r)
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	if len(parts) == 5 && (parts[4] == "upload" || parts[4] == "segments" || parts[4] == "poster") {
		if r.Method == http.MethodPost {
			switch parts[4] {
			case "upload":
				h.UploadEpisodeFiles(w, r)
			case "segments":
				h.AppendEpisodeSegments(w, r)
			case "poster":
				h.UploadEpisodePoster(w, r)
			}
			return
		}
		http.Error(w, `{"error":"method not allowed"}`, http.StatusMethodNotAllowed)
		return
	}

	http.Error(w, `{"error":"not found"}`, http.StatusNotFound)
}
