// Package config reads Fjolka's settings from environment variables.
package config

import (
	"fmt"
	"os"
	"runtime"
	"strconv"
	"time"
)

type Config struct {
	// Listen is the HTTP listen address.
	Listen string
	// DatabaseURL is a PostgreSQL connection string.
	DatabaseURL string
	// MusicDir is the root of the music library (read-only is fine).
	MusicDir string
	// WebDir holds the built frontend. Empty disables static file serving.
	WebDir string
	// ScanOnStart runs an incremental scan when the server starts.
	ScanOnStart bool
	// ScanInterval triggers periodic incremental scans; 0 disables them.
	ScanInterval time.Duration
	// ScanWorkers is the number of files read in parallel.
	ScanWorkers int
	// AdminUser and AdminPassword create the first admin account on start
	// when no account exists yet. Optional; otherwise the web app asks.
	AdminUser     string
	AdminPassword string
}

func Load() (Config, error) {
	c := Config{
		Listen:        env("FJOLKA_LISTEN", ":8090"),
		DatabaseURL:   env("FJOLKA_DATABASE_URL", "postgres://fjolka:fjolka@localhost:5432/fjolka"),
		MusicDir:      env("FJOLKA_MUSIC_DIR", "/music"),
		WebDir:        env("FJOLKA_WEB_DIR", "web/dist"),
		ScanOnStart:   true,
		ScanInterval:  time.Hour,
		ScanWorkers:   min(runtime.NumCPU(), 8),
		AdminUser:     os.Getenv("FJOLKA_ADMIN_USER"),
		AdminPassword: os.Getenv("FJOLKA_ADMIN_PASSWORD"),
	}
	var err error
	if v := os.Getenv("FJOLKA_SCAN_ON_START"); v != "" {
		if c.ScanOnStart, err = strconv.ParseBool(v); err != nil {
			return c, fmt.Errorf("FJOLKA_SCAN_ON_START: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_SCAN_INTERVAL"); v != "" {
		if c.ScanInterval, err = time.ParseDuration(v); err != nil {
			return c, fmt.Errorf("FJOLKA_SCAN_INTERVAL: %w", err)
		}
	}
	if v := os.Getenv("FJOLKA_SCAN_WORKERS"); v != "" {
		if c.ScanWorkers, err = strconv.Atoi(v); err != nil || c.ScanWorkers < 1 {
			return c, fmt.Errorf("FJOLKA_SCAN_WORKERS: must be a positive number")
		}
	}
	return c, nil
}

func env(key, def string) string {
	if v, ok := os.LookupEnv(key); ok {
		return v
	}
	return def
}
