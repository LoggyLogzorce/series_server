package handlers

import (
	"database/sql"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"math"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

// generateSeriesPoster creates a poster image for a series if it doesn't already
// have one. It tries to extract a real video frame from the first available
// episode's first segment using ffmpeg. If ffmpeg is unavailable (common on a
// small/weak home server) or fails, it falls back to a deterministic gradient
// image derived from the series title.
//
// seriesID  — the series to generate a poster for
// force     — if true, regenerate even when a poster already exists
func (h *Handler) generateSeriesPoster(seriesID int64, force bool) error {
	// skip if a poster already exists and we're not forcing
	var existing string
	h.DB.QueryRow(`SELECT poster_path FROM series WHERE id = ?`, seriesID).Scan(&existing)
	if existing != "" && !force {
		return nil
	}

	// find first episode that has at least one segment file
	var episodeID int64
	err := h.DB.QueryRow(`
		SELECT e.id FROM episodes e
		JOIN seasons s ON e.season_id = s.id
		WHERE s.series_id = ?
		ORDER BY s.season_number, e.episode_number
		LIMIT 1`, seriesID).Scan(&episodeID)
	if err == sql.ErrNoRows {
		return fmt.Errorf("no episodes for series %d", seriesID)
	}
	if err != nil {
		return err
	}

	seriesDir := filepath.Join(h.MediaDir, fmt.Sprintf("series_%d", seriesID))
	if err := os.MkdirAll(seriesDir, 0755); err != nil {
		return err
	}
	posterPath := filepath.Join(seriesDir, "poster_auto.jpg")
	relPath := filepath.ToSlash(filepath.Join(fmt.Sprintf("series_%d", seriesID), "poster_auto.jpg"))

	// resolve episode directory by querying season_id
	var seasonID int64
	if err := h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID).Scan(&seasonID); err != nil {
		return err
	}
	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)

	segment := findFirstSegment(epDir)
	if segment == "" {
		// no media yet — generate gradient fallback directly
		if gErr := writeGradientPoster(posterPath, ""); gErr != nil {
			return gErr
		}
		h.DB.Exec(`UPDATE series SET poster_path = ? WHERE id = ?`, relPath, seriesID)
		return nil
	}

	// try ffmpeg first
	if ffmpegPath, ferr := exec.LookPath("ffmpeg"); ferr == nil {
		cmd := exec.Command(ffmpegPath, "-y", "-ss", "00:10:00", "-i", segment,
			"-frames:v", "1", "-q:v", "3", posterPath)
		if cerr := cmd.Run(); cerr == nil {
			if fileExists(posterPath) {
				h.DB.Exec(`UPDATE series SET poster_path = ? WHERE id = ?`, relPath, seriesID)
				return nil
			}
		}
		// fall through to gradient on ffmpeg failure
	}

	// fallback: gradient image (no real frame available)
	if gErr := writeGradientPoster(posterPath, ""); gErr != nil {
		return gErr
	}
	h.DB.Exec(`UPDATE series SET poster_path = ? WHERE id = ?`, relPath, seriesID)
	return nil
}

// generateEpisodeThumbnail creates a thumbnail for a single episode if it doesn't
// already have one. Priority: extract a real frame from the episode's first video
// segment via ffmpeg; if ffmpeg is unavailable or fails, fall back to a
// deterministic gradient image (the same fallback used for the series poster).
//
// episodeID — the episode to generate a thumbnail for
// force      — if true, regenerate even when a thumbnail already exists
func (h *Handler) generateEpisodeThumbnail(episodeID int64, force bool) error {
	// skip if a thumbnail already exists and we're not forcing
	var existing string
	h.DB.QueryRow(`SELECT thumbnail_path FROM episodes WHERE id = ?`, episodeID).Scan(&existing)
	if existing != "" && !force {
		return nil
	}

	// resolve series_id + season_id for building the episode directory path
	var seasonID, seriesID int64
	if err := h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID).Scan(&seasonID); err != nil {
		return err
	}
	if err := h.DB.QueryRow(`SELECT series_id FROM seasons WHERE id = ?`, seasonID).Scan(&seriesID); err != nil {
		return err
	}

	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)
	if err := os.MkdirAll(epDir, 0755); err != nil {
		return err
	}
	thumbPath := filepath.Join(epDir, "thumbnail_auto.jpg")
	relPath := filepath.ToSlash(filepath.Join(
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seriesID),
		fmt.Sprintf("episode_%d", episodeID),
		"thumbnail_auto.jpg",
	))

	segment := findFirstSegment(epDir)
	if segment == "" {
		// no media yet — write the gradient fallback directly
		if gErr := writeGradientPoster(thumbPath, ""); gErr != nil {
			return gErr
		}
		h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)
		return nil
	}

	// try ffmpeg first (extract one frame from the first segment)
	if ffmpegPath, ferr := exec.LookPath("ffmpeg"); ferr == nil {
		cmd := exec.Command(ffmpegPath, "-y", "-ss", "00:10:00", "-i", segment,
			"-frames:v", "1", "-q:v", "3", thumbPath)
		if cerr := cmd.Run(); cerr == nil {
			if fileExists(thumbPath) {
				h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)
				return nil
			}
		}
		// fall through to gradient on ffmpeg failure
	}

	// fallback: gradient image (no real frame available)
	if gErr := writeGradientPoster(thumbPath, ""); gErr != nil {
		return gErr
	}
	h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, relPath, episodeID)
	return nil
}

// findFirstSegment returns the path of the first .ts or .m4s segment in a dir,
// or "" if none.
func findFirstSegment(dir string) string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return ""
	}
	candidates := []string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".ts" || ext == ".m4s" {
			candidates = append(candidates, filepath.Join(dir, e.Name()))
		}
	}
	if len(candidates) == 0 {
		return ""
	}
	// sort for deterministic order (glob already returns sorted-ish, but be safe)
	// simple lexicographic sort
	for i := 0; i < len(candidates); i++ {
		for j := i + 1; j < len(candidates); j++ {
			if candidates[j] < candidates[i] {
				candidates[i], candidates[j] = candidates[j], candidates[i]
			}
		}
	}
	return candidates[0]
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// GeneratePoster is the admin handler for POST /api/admin/series/{id}/poster-generate.
// It (re)generates the series poster from the first available video fragment,
// overwriting any existing poster.
func (h *Handler) GeneratePoster(w http.ResponseWriter, r *http.Request) {
	parts := strings.Split(strings.Trim(r.URL.Path, "/"), "/")
	// ["api", "admin", "series", "{id}", "poster-generate"]
	if len(parts) != 5 || parts[4] != "poster-generate" {
		h.respondError(w, 400, "invalid path")
		return
	}
	seriesID, err := strconv.ParseInt(parts[3], 10, 64)
	if err != nil {
		h.respondError(w, 400, "invalid series id")
		return
	}

	if err := h.generateSeriesPoster(seriesID, true); err != nil {
		h.respondError(w, 500, err.Error())
		return
	}

	var posterPath string
	h.DB.QueryRow(`SELECT poster_path FROM series WHERE id = ?`, seriesID).Scan(&posterPath)
	h.respondJSON(w, 200, map[string]string{"posterPath": posterPath})
}

// writeGradientPoster writes a simple deterministic gradient PNG. Used as a
// fallback when ffmpeg is unavailable so the series still gets a cover image.
func writeGradientPoster(path, title string) error {
	const w, h = 400, 600
	img := image.NewRGBA(image.Rect(0, 0, w, h))

	// derive a base hue from the title (or series id fallback)
	h0 := 210
	for _, r := range title {
		h0 = (h0*31 + int(r)) % 360
	}

	for y := 0; y < h; y++ {
		t := float64(y) / float64(h)
		hue := math.Mod(float64(h0)+t*70, 360)
		c := hslToRGB(hue, 0.45, 0.22+0.20*t)
		for x := 0; x < w; x++ {
			img.Set(x, y, c)
		}
	}

	// centered soft circle for a "poster" feel
	cx, cy, r := w/2, h/2, 110
	for y := cy - r; y <= cy+r; y++ {
		for x := cx - r; x <= cx+r; x++ {
			if x < 0 || y < 0 || x >= w || y >= h {
				continue
			}
			dx, dy := float64(x-cx), float64(y-cy)
			dist := math.Sqrt(dx*dx + dy*dy)
			if dist <= float64(r) {
				// lighten inside the circle
				orig := img.RGBAAt(x, y)
				light := color.RGBA{
					R: uint8(min(255, int(orig.R)+60)),
					G: uint8(min(255, int(orig.G)+60)),
					B: uint8(min(255, int(orig.B)+60)),
					A: 255,
				}
				img.Set(x, y, light)
			}
		}
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()
	return png.Encode(f, img)
}

func min(a, b int) int {
	if a < b {
		return a
	}
	return b
}

// hslToRGB converts HSL (h in [0,360), s/l in [0,1]) to an RGBA color.
func hslToRGB(h, s, l float64) color.RGBA {
	c := (1 - math.Abs(2*l-1)) * s
	hp := h / 60
	x := c * (1 - math.Abs(math.Mod(hp, 2)-1))
	var r, g, b float64
	switch {
	case hp < 1:
		r, g, b = c, x, 0
	case hp < 2:
		r, g, b = x, c, 0
	case hp < 3:
		r, g, b = 0, c, x
	case hp < 4:
		r, g, b = 0, x, c
	case hp < 5:
		r, g, b = x, 0, c
	default:
		r, g, b = c, 0, x
	}
	m := l - c/2
	return color.RGBA{
		R: uint8((r + m) * 255),
		G: uint8((g + m) * 255),
		B: uint8((b + m) * 255),
		A: 255,
	}
}
