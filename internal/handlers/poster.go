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
	"sort"
	"strconv"
	"strings"
)

// frameSeek is the playback position we try to grab a real frame from. We use
// ~10 minutes because the first seconds of every episode are typically a black
// screen or an identical title card.
const frameSeek = "00:10:00"

// minDurationForFrame is the minimum amount of uploaded media (seconds) required
// before we even attempt to extract the frame at frameSeek. If there isn't
// enough media yet, generation is deferred (the client keeps showing a
// placeholder) instead of committing a premature gradient fallback.
const minDurationForFrame = 600.0

// generateSeriesPoster creates a poster image for a series if it doesn't already
// have one. It tries to extract a real video frame from the first available
// episode's segments using ffmpeg. If ffmpeg is unavailable (common on a
// small/weak home server) or fails, it falls back to a deterministic gradient
// image derived from the series title.
//
// seriesID  — the series to generate a poster for
// force     — if true, regenerate even when a poster already exists
func (h *Handler) generateSeriesPoster(seriesID int64, force bool) error {
	// skip if a custom (non-auto) poster already exists and we're not forcing
	var existing string
	h.DB.QueryRow(`SELECT poster_path FROM series WHERE id = ?`, seriesID).Scan(&existing)
	if existing != "" && !force && !strings.HasSuffix(existing, "poster_auto.jpg") {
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
	relPath := seriesPosterRelPath(seriesID)

	// resolve the episode directory (uses season_id, NOT series_id)
	var seasonID int64
	if err := h.DB.QueryRow(`SELECT season_id FROM episodes WHERE id = ?`, episodeID).Scan(&seasonID); err != nil {
		return err
	}
	epDir := filepath.Join(h.MediaDir,
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
	)

	return h.extractFrame(epDir, posterPath, relPath, func(p string) error {
		_, e := h.DB.Exec(`UPDATE series SET poster_path = ? WHERE id = ?`, p, seriesID)
		return e
	})
}

// generateEpisodeThumbnail creates a thumbnail for a single episode if it doesn't
// already have one. Priority: extract a real frame from the episode's video
// segments via ffmpeg; if ffmpeg is unavailable or fails, fall back to a
// deterministic gradient image (the same fallback used for the series poster).
//
// episodeID — the episode to generate a thumbnail for
// force      — if true, regenerate even when a thumbnail already exists
func (h *Handler) generateEpisodeThumbnail(episodeID int64, force bool) error {
	// skip if a custom (non-auto) cover already exists and we're not forcing
	var existing string
	h.DB.QueryRow(`SELECT thumbnail_path FROM episodes WHERE id = ?`, episodeID).Scan(&existing)
	if existing != "" && !force && !strings.HasSuffix(existing, "thumbnail_auto.jpg") {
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
	// IMPORTANT: the season component of the stored relative path MUST use the
	// season DB id (seasonID), not the series id. A mismatch here is what caused
	// 404s on episode cover requests in the past.
	relPath := episodeThumbRelPath(seriesID, seasonID, episodeID)

	return h.extractFrame(epDir, thumbPath, relPath, func(p string) error {
		_, e := h.DB.Exec(`UPDATE episodes SET thumbnail_path = ? WHERE id = ?`, p, episodeID)
		return e
	})
}

// extractFrame is the shared implementation for series posters and episode
// thumbnails. It concatenates all available segments in the episode directory
// and tries to grab one frame at frameSeek with ffmpeg. If there isn't enough
// media yet, generation is deferred (the cover stays unset / placeholder). On
// ffmpeg failure it falls back to a deterministic gradient image.
//
// store is called with relPath once a frame (real or gradient) has been written.
func (h *Handler) extractFrame(epDir, outPath, relPath string, store func(string) error) error {
	concatPath, segs, err := buildConcatInput(epDir)
	if err != nil {
		return err
	}
	if concatPath != "" {
		defer os.Remove(concatPath)
	}

	if len(segs) == 0 {
		// no media at all yet — write a gradient placeholder so the item still
		// has a cover to show
		if gErr := writeGradientPoster(outPath, ""); gErr != nil {
			return gErr
		}
		return store(relPath)
	}

	// If we can determine the total duration, defer generation until there is
	// enough media to actually reach the 10:00 mark. This avoids committing a
	// premature gradient cover while the user is still uploading segments.
	if dur, ok := probeSegmentsDuration(segs); ok && dur < minDurationForFrame {
		return nil
	}

	// try ffmpeg first (extract one frame from the concatenated segments)
	if ffmpegPath, ferr := exec.LookPath("ffmpeg"); ferr == nil {
		cmd := exec.Command(ffmpegPath, "-y",
			"-ss", frameSeek,
			"-f", "concat", "-safe", "0", "-i", concatPath,
			"-frames:v", "1", "-q:v", "3", outPath)
		if cerr := cmd.Run(); cerr == nil && fileExists(outPath) {
			return store(relPath)
		}
		// fall through to gradient on ffmpeg failure
	}

	// fallback: gradient image (no real frame available)
	if gErr := writeGradientPoster(outPath, ""); gErr != nil {
		return gErr
	}
	return store(relPath)
}

// buildConcatInput creates a temporary ffmpeg concat-demuxer list file from all
// segment files in dir (sorted) and returns its path plus the ordered segment
// paths. Returns ("", nil, nil) when the directory has no segments.
func buildConcatInput(dir string) (string, []string, error) {
	segs := findAllSegments(dir)
	if len(segs) == 0 {
		return "", nil, nil
	}
	tmp, err := os.CreateTemp("", "ffconcat-*.txt")
	if err != nil {
		return "", nil, err
	}
	for _, s := range segs {
		if _, err := fmt.Fprintf(tmp, "file '%s'\n", s); err != nil {
			tmp.Close()
			os.Remove(tmp.Name())
			return "", nil, err
		}
	}
	if err := tmp.Close(); err != nil {
		os.Remove(tmp.Name())
		return "", nil, err
	}
	return tmp.Name(), segs, nil
}

// probeSegmentsDuration returns the total duration (seconds) of a set of
// segments by summing each segment's duration from ffprobe. It returns early
// once the accumulated duration passes minDurationForFrame, so long episodes
// don't require probing every segment. The second return value is false when
// the duration could not be determined (e.g. ffprobe not installed, or a
// segment that ffprobe cannot measure).
func probeSegmentsDuration(segs []string) (float64, bool) {
	ffprobe, err := exec.LookPath("ffprobe")
	if err != nil {
		return 0, false
	}
	total := 0.0
	for _, s := range segs {
		cmd := exec.Command(ffprobe, "-v", "error",
			"-show_entries", "format=duration",
			"-of", "default=noprint_wrappers=1:nokey=1",
			s)
		out, err := cmd.Output()
		if err != nil {
			return 0, false
		}
		d, err := strconv.ParseFloat(strings.TrimSpace(string(out)), 64)
		if err != nil {
			return 0, false
		}
		total += d
		if total >= minDurationForFrame {
			return total, true
		}
	}
	return total, true
}

// findAllSegments returns all .ts / .m4s segment files in dir (sorted), or nil.
func findAllSegments(dir string) []string {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	out := []string{}
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(e.Name()))
		if ext == ".ts" || ext == ".m4s" {
			out = append(out, filepath.Join(dir, e.Name()))
		}
	}
	sort.Strings(out)
	return out
}

func fileExists(p string) bool {
	info, err := os.Stat(p)
	return err == nil && !info.IsDir()
}

// seriesPosterRelPath returns the media-relative path of the auto-generated
// series poster.
func seriesPosterRelPath(seriesID int64) string {
	return filepath.ToSlash(filepath.Join(fmt.Sprintf("series_%d", seriesID), "poster_auto.jpg"))
}

// episodeThumbRelPath returns the media-relative path of the auto-generated
// episode thumbnail. The season component uses the season DB id — NOT the series
// id — which is what kept episode covers from 404ing in the past.
func episodeThumbRelPath(seriesID, seasonID, episodeID int64) string {
	return filepath.ToSlash(filepath.Join(
		fmt.Sprintf("series_%d", seriesID),
		fmt.Sprintf("season_%d", seasonID),
		fmt.Sprintf("episode_%d", episodeID),
		"thumbnail_auto.jpg",
	))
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
