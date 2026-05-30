// Package config loads and validates TunAPI server configuration from the
// environment (and an optional .env file in the working directory).
package config

import (
	"fmt"
	"os"
	"strings"

	"github.com/joho/godotenv"
)

// Config holds all runtime configuration for the TunAPI server (TunaHub).
type Config struct {
	ListenPort     string
	RoutesFile     string
	AgentsFile     string
	AllowlistFile  string
	Secret         string
	BaseDomain     string
	PublicScheme   string
	AllowedTargets string // raw comma-separated; parsed by the allowlist package
}

// Load reads configuration from the environment, applying defaults, and
// validates it. A .env file in the working directory is loaded first if present
// (env vars already set take precedence — godotenv does not override).
func Load() (Config, error) {
	_ = godotenv.Load()

	c := Config{
		ListenPort:     envOr("TUNAPI_PORT", "8443"),
		RoutesFile:     envOr("TUNAPI_ROUTES_FILE", "/etc/tunapi/routes.json"),
		AgentsFile:     envOr("TUNAPI_AGENTS_FILE", "/etc/tunapi/agents.json"),
		AllowlistFile:  envOr("TUNAPI_ALLOWLIST_FILE", "/etc/tunapi/allowed_targets.json"),
		Secret:         envOr("TUNAPI_SECRET", "changeme"),
		BaseDomain:     strings.TrimSpace(envOr("TUNAPI_BASE_DOMAIN", "tunapi.local")),
		PublicScheme:   strings.TrimSpace(envOr("TUNAPI_PUBLIC_SCHEME", "https")),
		AllowedTargets: envOr("TUNAPI_ALLOWED_TARGETS", "127.0.0.1,localhost"),
	}

	if err := c.validate(); err != nil {
		return c, err
	}
	return c, nil
}

func (c Config) validate() error {
	if c.Secret == "changeme" {
		return fmt.Errorf("TUNAPI_SECRET is using insecure default 'changeme'; set a strong secret")
	}
	if c.BaseDomain == "" {
		return fmt.Errorf("TUNAPI_BASE_DOMAIN is required")
	}
	if c.PublicScheme != "http" && c.PublicScheme != "https" {
		return fmt.Errorf("TUNAPI_PUBLIC_SCHEME must be http or https")
	}
	return nil
}

func envOr(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}
