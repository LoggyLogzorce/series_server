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

type CreateEpisodeInput struct {
	SeasonID      int64   `json:"seasonId"`
	EpisodeNumber int     `json:"episodeNumber"`
	Title         string  `json:"title"`
	Description   string  `json:"description"`
	Duration      float64 `json:"duration"`
}
