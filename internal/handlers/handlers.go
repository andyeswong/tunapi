// Package handlers contains the HTTP handlers for the TunAPI management API and
// the catch-all subdomain proxy. Dependencies (config and stores) are injected
// via the Handlers struct rather than package-level globals.
package handlers

import (
	"crypto/rand"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"regexp"

	"tunapi/internal/agents"
	"tunapi/internal/allowlist"
	"tunapi/internal/config"
	"tunapi/internal/routes"
	"tunapi/internal/tunnel"
)

// subdomainRe matches a valid DNS label (lowercase).
var subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// Handlers bundles all dependencies needed by the HTTP layer.
type Handlers struct {
	Cfg    config.Config
	Routes *routes.Store
	Allow  *allowlist.List
	Agents *agents.Store
	Hub    *tunnel.Hub
}

// New constructs a Handlers value.
func New(cfg config.Config, r *routes.Store, a *allowlist.List, ag *agents.Store, hub *tunnel.Hub) *Handlers {
	return &Handlers{Cfg: cfg, Routes: r, Allow: a, Agents: ag, Hub: hub}
}

func writeJSON(w http.ResponseWriter, status int, v interface{}) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

// generateToken creates a random URL-safe token for agent authentication.
func generateToken() string {
	b := make([]byte, 32)
	_, _ = rand.Read(b)
	return base64.RawURLEncoding.EncodeToString(b)
}
