package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"os"

	"series_server/internal/config"
	"series_server/internal/db"
	"series_server/internal/handlers"
)

func main() {
	configPath := flag.String("config", "config.json", "path to config file")
	flag.Parse()

	// Load or create config
	cfg, err := config.Load(*configPath)
	if err != nil {
		log.Fatalf("Failed to load config: %v", err)
	}

	// Ensure storage directories exist
	if err := os.MkdirAll(cfg.Storage.MediaDir, 0755); err != nil {
		log.Fatalf("Failed to create media directory: %v", err)
	}

	// Init database
	database, err := db.Init(cfg.Storage.DatabasePath)
	if err != nil {
		log.Fatalf("Failed to init database: %v", err)
	}
	defer database.Close()

	// Create handler and router
	h := handlers.New(database, cfg.Storage.MediaDir)
	router := h.SetupRouter(cfg.Auth.APIToken)

	addr := fmt.Sprintf("%s:%s", cfg.Server.Host, cfg.Server.Port)
	log.Printf("Series Server starting on http://%s", addr)
	log.Printf("  Media dir: %s", cfg.Storage.MediaDir)
	log.Printf("  Database:  %s", cfg.Storage.DatabasePath)
	if cfg.Auth.APIToken == "" {
		log.Printf("  WARNING: No API token set — admin endpoints are unprotected!")
	} else {
		log.Printf("  Auth: enabled (token required for /api/admin/*)")
	}

	if err := http.ListenAndServe(addr, router); err != nil {
		log.Fatalf("Server failed: %v", err)
	}
}
