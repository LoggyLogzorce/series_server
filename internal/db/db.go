package db

import (
	"database/sql"
	"fmt"
	"os"
	"path/filepath"

	_ "modernc.org/sqlite"
)

const schema = `
CREATE TABLE IF NOT EXISTS series (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    title       TEXT    NOT NULL,
    description TEXT    DEFAULT '',
    poster_path TEXT    DEFAULT '',
    year        INTEGER DEFAULT 0,
    genre       TEXT    DEFAULT '',
    created_at  TEXT    NOT NULL DEFAULT (datetime('now'))
);

CREATE TABLE IF NOT EXISTS seasons (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    series_id     INTEGER NOT NULL,
    season_number INTEGER NOT NULL,
    title         TEXT    DEFAULT '',
    FOREIGN KEY (series_id) REFERENCES series(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS episodes (
    id              INTEGER PRIMARY KEY AUTOINCREMENT,
    season_id       INTEGER NOT NULL,
    episode_number  INTEGER NOT NULL,
    title           TEXT    DEFAULT '',
    description     TEXT    DEFAULT '',
    thumbnail_path  TEXT    DEFAULT '',
    duration        REAL    DEFAULT 0,
    hls_master_path TEXT    DEFAULT '',
    FOREIGN KEY (season_id) REFERENCES seasons(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS episode_files (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    episode_id  INTEGER NOT NULL,
    filename    TEXT    NOT NULL,
    file_type   TEXT    NOT NULL DEFAULT 'segment', -- 'master' | 'segment'
    FOREIGN KEY (episode_id) REFERENCES episodes(id) ON DELETE CASCADE
);

CREATE TABLE IF NOT EXISTS watch_progress (
    episode_id       INTEGER PRIMARY KEY,
    position_seconds REAL    NOT NULL DEFAULT 0,  -- where the user stopped
    duration_seconds REAL    NOT NULL DEFAULT 0,  -- total duration at time of last update
    completed        INTEGER NOT NULL DEFAULT 0,  -- 1 if finished watching
    updated_at       TEXT    NOT NULL DEFAULT (datetime('now')),
    FOREIGN KEY (episode_id) REFERENCES episodes(id) ON DELETE CASCADE
);

CREATE INDEX IF NOT EXISTS idx_seasons_series ON seasons(series_id);
CREATE INDEX IF NOT EXISTS idx_episodes_season ON episodes(season_id);
CREATE INDEX IF NOT EXISTS idx_episode_files_episode ON episode_files(episode_id);
`

func Init(dbPath string) (*sql.DB, error) {
	// ensure parent dir exists
	dir := filepath.Dir(dbPath)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return nil, fmt.Errorf("cannot create db directory: %w", err)
	}

	d, err := sql.Open("sqlite", dbPath)
	if err != nil {
		return nil, fmt.Errorf("cannot open db: %w", err)
	}

	// enable foreign keys
	if _, err := d.Exec("PRAGMA foreign_keys = ON"); err != nil {
		return nil, fmt.Errorf("cannot enable foreign keys: %w", err)
	}

	if _, err := d.Exec(schema); err != nil {
		return nil, fmt.Errorf("cannot apply schema: %w", err)
	}

	return d, nil
}
