package adminui

import (
	"embed"
	"io/fs"
	"net/http"
)

//go:embed index.html
var adminHTML embed.FS

// Handler serves the admin panel HTML page at /admin/.
type Handler struct {
	content []byte
}

// New creates a new admin UI handler.
func New() *Handler {
	data, err := fs.ReadFile(adminHTML, "index.html")
	if err != nil {
		panic("cannot read embedded admin index.html: " + err.Error())
	}
	return &Handler{content: data}
}

// ServeHTTP serves the admin panel.
func (h *Handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "text/html; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	w.Write(h.content)
}
