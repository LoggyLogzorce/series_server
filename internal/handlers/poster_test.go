package handlers

import (
	"strconv"
	"testing"
)

// TestEpisodeThumbRelPathUsesSeasonID verifies the historical bug is fixed:
// the stored thumbnail path must reference the season DB id, not the series id.
// When seriesID != seasonID (the normal case for any season past the first),
// using the series id produced a path that 404'd.
func TestEpisodeThumbRelPathUsesSeasonID(t *testing.T) {
	cases := []struct {
		seriesID, seasonID, episodeID int64
		want                          string
	}{
		{1, 1, 1, "series_1/season_1/episode_1/thumbnail_auto.jpg"},
		// season DB id differs from series id — the case that used to 404
		{1, 5, 3, "series_1/season_5/episode_3/thumbnail_auto.jpg"},
		{2, 7, 10, "series_2/season_7/episode_10/thumbnail_auto.jpg"},
	}
	for _, c := range cases {
		got := episodeThumbRelPath(c.seriesID, c.seasonID, c.episodeID)
		if got != c.want {
			t.Errorf("episodeThumbRelPath(%d,%d,%d) = %q, want %q", c.seriesID, c.seasonID, c.episodeID, got, c.want)
		}
		// the season component must always equal the season id, never the series id
		if c.seasonID != c.seriesID {
			if got == "series_"+itoa(c.seriesID)+"/season_"+itoa(c.seriesID)+"/" {
				t.Errorf("relPath incorrectly used seriesID for the season component: %q", got)
			}
		}
	}
}

func TestSeriesPosterRelPath(t *testing.T) {
	if got := seriesPosterRelPath(4); got != "series_4/poster_auto.jpg" {
		t.Errorf("seriesPosterRelPath(4) = %q, want series_4/poster_auto.jpg", got)
	}
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
