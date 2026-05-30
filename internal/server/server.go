// Package server wires the configuration, stores and handlers together into a
// ready-to-run *http.Server.
package server

import (
	"net/http"
	"time"

	"tunapi/internal/agents"
	"tunapi/internal/allowlist"
	"tunapi/internal/config"
	"tunapi/internal/handlers"
	"tunapi/internal/middleware"
	"tunapi/internal/routes"
	"tunapi/internal/tunnel"
)

// Build constructs the fully-wired HTTP server from configuration.
func Build(cfg config.Config) (*http.Server, error) {
	routeStore := routes.NewStore(cfg.RoutesFile)
	if err := routeStore.Load(); err != nil {
		return nil, err
	}

	allow := allowlist.New(cfg.AllowedTargets, cfg.AllowlistFile)

	agentStore := agents.NewStore(cfg.AgentsFile)
	agentStore.Load()

	hub := tunnel.NewHub(agentStore)
	h := handlers.New(cfg, routeStore, allow, agentStore, hub)

	return &http.Server{
		Addr:              ":" + cfg.ListenPort,
		Handler:           newRouter(h, cfg.Secret),
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}, nil
}

func newRouter(h *handlers.Handlers, secret string) *http.ServeMux {
	mux := http.NewServeMux()
	auth := middleware.RequireSecret(secret)

	// Public endpoints
	mux.HandleFunc("/health", h.Health)
	mux.HandleFunc("/schema", h.Schema)
	mux.HandleFunc("/api/v1/schema", h.SchemaV1) // detailed, AI-agent-oriented reference
	// Agent WebSocket connect: authenticated by the agent's own token, not the admin secret.
	mux.HandleFunc("/agent/connect", h.Hub.HandleConnect)

	// Protected management API (all require the admin X-Secret)
	mux.HandleFunc("/register", auth(h.RegisterOrDelete))
	mux.HandleFunc("/allowlist", auth(h.Allowlist))
	mux.HandleFunc("/list", auth(h.List))
	mux.HandleFunc("/agent/create", auth(h.AgentCreate))
	mux.HandleFunc("/agent/list", auth(h.AgentList))
	mux.HandleFunc("/agent/", auth(h.AgentDelete)) // /agent/{id} or /agent/delete?name=
	mux.HandleFunc("/publish", auth(h.Publish))
	mux.HandleFunc("/route/", auth(h.Unpublish))

	// Catch-all: proxy by subdomain
	mux.HandleFunc("/", h.Proxy)
	return mux
}
