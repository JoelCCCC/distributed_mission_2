package config

import (
	"fmt"
	"os"
	"strconv"
	"strings"
)

type SFTPNodeConfig struct {
	Name string
	Host string
	Port string
	User string
	Pass string
}

type Config struct {
	Port               string
	DatabaseURL        string
	JWTSecret          string
	AdminEmail         string
	AdminPassword      string
	CORSAllowedOrigins []string
	SyncWorkers        int
	MaxUploadBytes     int64
	S1                 SFTPNodeConfig
	S2                 SFTPNodeConfig
	S3                 SFTPNodeConfig
}

func Load() (*Config, error) {
	cfg := &Config{
		Port:           getEnv("PORT", "8080"),
		DatabaseURL:    strings.TrimSpace(os.Getenv("DATABASE_URL")),
		JWTSecret:      getEnv("JWT_SECRET", "change-this-jwt-secret"),
		AdminEmail:     strings.TrimSpace(os.Getenv("ADMIN_EMAIL")),
		AdminPassword:  os.Getenv("ADMIN_PASSWORD"),
		SyncWorkers:    getEnvInt("SYNC_WORKERS", 6),
		MaxUploadBytes: int64(getEnvInt("MAX_UPLOAD_MB", 512)) * 1024 * 1024,
		S1: SFTPNodeConfig{
			Name: "S1-Primary",
			Host: strings.TrimSpace(os.Getenv("S1_HOST")),
			Port: getEnv("S1_PORT", "2222"),
			User: getEnv("S1_USER", "syncuser"),
			Pass: getEnv("S1_PASS", "changeme"),
		},
		S2: SFTPNodeConfig{
			Name: "S2-Replica",
			Host: strings.TrimSpace(os.Getenv("S2_HOST")),
			Port: getEnv("S2_PORT", "2222"),
			User: getEnv("S2_USER", "syncuser"),
			Pass: getEnv("S2_PASS", "changeme"),
		},
		S3: SFTPNodeConfig{
			Name: "S3-Archive",
			Host: strings.TrimSpace(os.Getenv("S3_HOST")),
			Port: getEnv("S3_PORT", "2222"),
			User: getEnv("S3_USER", "syncuser"),
			Pass: getEnv("S3_PASS", "changeme"),
		},
	}

	rawOrigins := getEnv("CORS_ALLOWED_ORIGIN", "http://localhost:3000")
	for _, o := range strings.Split(rawOrigins, ",") {
		if trimmed := strings.TrimSpace(o); trimmed != "" {
			cfg.CORSAllowedOrigins = append(cfg.CORSAllowedOrigins, trimmed)
		}
	}

	if cfg.DatabaseURL == "" {
		return nil, fmt.Errorf("DATABASE_URL is required")
	}
	if cfg.S1.Host == "" || cfg.S2.Host == "" || cfg.S3.Host == "" {
		return nil, fmt.Errorf("S1_HOST, S2_HOST, and S3_HOST are required")
	}
	if cfg.SyncWorkers < 1 {
		cfg.SyncWorkers = 4
	}
	if cfg.MaxUploadBytes < 1024*1024 {
		cfg.MaxUploadBytes = 512 * 1024 * 1024
	}

	return cfg, nil
}

func getEnv(key, fallback string) string {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		return v
	}
	return fallback
}

func getEnvInt(key string, fallback int) int {
	if v := strings.TrimSpace(os.Getenv(key)); v != "" {
		if n, err := strconv.Atoi(v); err == nil {
			return n
		}
	}
	return fallback
}
