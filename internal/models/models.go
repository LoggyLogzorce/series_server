package models

type Series struct {
	ID          int64  `json:"id"`
	Title       string `json:"title"`
	Description string `json:"description"`
	PosterPath  string `json:"posterPath,omitempty"`
	Year        int    `json:"year"`
	Genre       string `json:"genre"`
	CreatedAt   string `json:"createdAt"`
}

type Season struct {
	ID           int64  `json:"id"`
	SeriesID     int64  `json:"seriesId"`
	SeasonNumber int    `json:"seasonNumber"`
	Title        string `json:"title,omitempty"`
}

type Episode struct {
	ID             int64   `json:"id"`
	SeasonID       int64   `json:"seasonId"`
	EpisodeNumber  int     `json:"episodeNumber"`
	Title          string  `json:"title"`
	Description    string  `json:"description"`
	ThumbnailPath  string  `json:"thumbnailPath,omitempty"`
	Duration       float64 `json:"duration"` // seconds
	HLSMasterPath  string  `json:"hlsMasterPath,omitempty"` // relative path to .m3u8
	// Watch progress (filled from watch_progress table on read; 0 / false if none)
	ProgressSeconds float64 `json:"progressSeconds,omitempty"`
	Completed       bool    `json:"completed,omitempty"`
}

// CreateSeriesInput is the payload for creating a series (no ID).
type CreateSeriesInput struct {
	Title       string `json:"title"`
	Description string `json:"description"`
	Year        int    `json:"year"`
	Genre       string `json:"genre"`
}

type CreateSeasonInput struct {
	SeriesID     int64  `json:"seriesId"`
	SeasonNumber int    `json:"seasonNumber"`
	Title        string `json:"title"`
}

// UpdateSeriesInput holds the (optional) fields to update on an existing series.
// Pointers are used so the client can update only the fields it provides — omitted
// fields keep their current value.
type UpdateSeriesInput struct {
	Title       *string `json:"title"`
	Description *string `json:"description"`
	Year        *int    `json:"year"`
	Genre       *string `json:"genre"`
}

// UpdateSeasonInput holds the optional fields to update on an existing season.
type UpdateSeasonInput struct {
	SeasonNumber *int    `json:"seasonNumber"`
	Title        *string `json:"title"`
}

// UpdateEpisodeInput holds the optional fields to update on an existing episode.
type UpdateEpisodeInput struct {
	EpisodeNumber *int     `json:"episodeNumber"`
	Title         *string  `json:"title"`
	Description   *string  `json:"description"`
	Duration      *float64 `json:"duration"`
}

type CreateEpisodeInput struct {
	SeasonID      int64   `json:"seasonId"`
	EpisodeNumber int     `json:"episodeNumber"`
	Title         string  `json:"title"`
	Description   string  `json:"description"`
	Duration      float64 `json:"duration"`
}

// WatchProgress records how far a viewer got in an episode (resume support).
type WatchProgress struct {
	EpisodeID       int64   `json:"episodeId"`
	PositionSeconds float64 `json:"positionSeconds"` // where playback stopped
	DurationSeconds float64 `json:"durationSeconds"` // total duration at last update
	Completed       bool    `json:"completed"`
	UpdatedAt       string  `json:"updatedAt,omitempty"`
}
