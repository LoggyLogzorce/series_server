package config

import (
	"encoding/json"
	"os"
	"path/filepath"
)

type Config struct {
	Server struct {
		Port string `json:"port"`
		Host string `json:"host"`
	} `json:"server"`
	Storage struct {
		DataDir      string `json:"dataDir"`      // root directory for media + db
		MediaDir     string `json:"mediaDir"`     // resolved: DataDir/media
		DatabasePath string `json:"databasePath"` // resolved: DataDir/series.db
	} `json:"storage"`
	Auth struct {
		APIToken string `json:"apiToken"`
	} `json:"auth"`
}

func Default() *Config {
	c := &Config{}
	c.Server.Port = "8080"
	c.Server.Host = "0.0.0.0"
	c.Storage.DataDir = "./data"
	c.Auth.APIToken = ""
	return c
}

// resolve resolves DataDir to an absolute path and derives MediaDir + DatabasePath.
func (c *Config) resolve() error {
	abs, err := filepath.Abs(c.Storage.DataDir)
	if err != nil {
		return err
	}
	c.Storage.DataDir = abs
	c.Storage.MediaDir = filepath.Join(abs, "media")
	c.Storage.DatabasePath = filepath.Join(abs, "series.db")
	return nil
}

func Load(path string) (*Config, error) {
	c := Default()

	data, err := os.ReadFile(path)
	if err != nil {
		if os.IsNotExist(err) {
			// generate default config file with resolved paths
			if err := c.resolve(); err != nil {
				return nil, err
			}
			if err := Save(c, path); err != nil {
				return nil, err
			}
			return c, nil
		}
		return nil, err
	}

	if err := json.Unmarshal(data, c); err != nil {
		return nil, err
	}

	// resolve paths from the loaded config
	if err := c.resolve(); err != nil {
		return nil, err
	}

	return c, nil
}

func Save(c *Config, path string) error {
	data, err := json.MarshalIndent(c, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}
