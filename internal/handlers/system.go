package handlers

import (
	"encoding/json"
	"net/http"
)

// Health handles GET /health — public liveness check.
func (h *Handlers) Health(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]string{"status": "ok"})
}

// Schema handles GET /schema — public machine-readable API reference.
func (h *Handlers) Schema(w http.ResponseWriter, r *http.Request) {
	type Field struct {
		Name     string `json:"name"`
		Type     string `json:"type"`
		Required bool   `json:"required"`
		Notes    string `json:"notes,omitempty"`
	}
	type Endpoint struct {
		Method      string            `json:"method"`
		Path        string            `json:"path"`
		Auth        string            `json:"auth"`
		Description string            `json:"description"`
		Request     []Field           `json:"request,omitempty"`
		Response    map[string]string `json:"response,omitempty"`
		QueryParams []Field           `json:"query_params,omitempty"`
	}
	type Schema struct {
		Name       string     `json:"name"`
		Version    string     `json:"version"`
		BaseDomain string     `json:"base_domain"`
		AuthHeader string     `json:"auth_header"`
		AuthNote   string     `json:"auth_note"`
		Modes      []string   `json:"route_modes"`
		Endpoints  []Endpoint `json:"endpoints"`
		QuickStart []string   `json:"quick_start"`
	}

	base := h.Cfg.BaseDomain
	schema := Schema{
		Name:       "TunAPI",
		Version:    "1.0",
		BaseDomain: base,
		AuthHeader: "X-Secret",
		AuthNote:   "All write endpoints require the X-Secret header. GET /health and GET /schema are public.",
		Modes:      []string{"direct (proxy to IP:port)", "agent (reverse tunnel via tunagent)"},
		Endpoints: []Endpoint{
			{Method: "GET", Path: "/schema", Auth: "none", Description: "Returns this document. Machine-readable API reference for AI agents."},
			{Method: "GET", Path: "/health", Auth: "none", Description: "Liveness check.", Response: map[string]string{"status": "ok"}},
			{
				Method: "POST", Path: "/register", Auth: "X-Secret",
				Description: "Register a direct-mode route. The target IP must be in the allowlist (see POST /allowlist). Creates a public URL at {subdomain}.{base_domain}.",
				Request: []Field{
					{Name: "subdomain", Type: "string", Required: true, Notes: "lowercase alphanumeric + hyphens, e.g. my-app"},
					{Name: "target", Type: "string", Required: true, Notes: "IP address or hostname to proxy to"},
					{Name: "port", Type: "int", Required: true, Notes: "1-65535"},
					{Name: "mode", Type: "string", Required: false, Notes: "defaults to 'direct'"},
				},
				Response: map[string]string{
					"url":       "https://{subdomain}.{base_domain}",
					"subdomain": "{subdomain}",
					"target":    "{target}:{port}",
				},
			},
			{
				Method: "DELETE", Path: "/register", Auth: "X-Secret",
				Description: "Remove a direct-mode route by subdomain.",
				QueryParams: []Field{{Name: "subdomain", Type: "string", Required: true}},
				Response:    map[string]string{"deleted": "{subdomain}"},
			},
			{Method: "GET", Path: "/list", Auth: "X-Secret", Description: "List all registered routes (direct and agent modes).", Response: map[string]string{"version": "int", "routes": "[]Route"}},
			{Method: "GET", Path: "/allowlist", Auth: "X-Secret", Description: "List all allowed targets (exact IPs, hostnames, and CIDR ranges).", Response: map[string]string{"entries": "[]string"}},
			{
				Method: "POST", Path: "/allowlist", Auth: "X-Secret",
				Description: "Add a target to the allowlist at runtime. Accepts an IP, hostname, or CIDR (e.g. 192.168.1.0/24). Persisted to disk — survives restarts. Call this before POST /register if the target IP is not yet allowed.",
				Request:     []Field{{Name: "entry", Type: "string", Required: true, Notes: "IP, hostname, or CIDR — e.g. '10.0.0.5' or '192.168.1.0/24'"}},
				Response:    map[string]string{"added": "{entry}"},
			},
			{
				Method: "DELETE", Path: "/allowlist", Auth: "X-Secret",
				Description: "Remove a target from the allowlist.",
				QueryParams: []Field{{Name: "entry", Type: "string", Required: true, Notes: "exact value that was added"}},
				Response:    map[string]string{"removed": "{entry}"},
			},
			{
				Method: "POST", Path: "/agent/create", Auth: "X-Secret",
				Description: "Create a named agent slot. Returns an agent ID and token used by tunagent to open a reverse tunnel.",
				Request:     []Field{{Name: "name", Type: "string", Required: true}},
				Response:    map[string]string{"id": "agent_id", "name": "{name}", "token": "tok_..."},
			},
			{Method: "GET", Path: "/agent/list", Auth: "X-Secret", Description: "List all agents and their online/offline status."},
			{
				Method: "DELETE", Path: "/agent/{id}", Auth: "X-Secret",
				Description: "Delete an agent by ID, or by ?name=<name>. Disconnects any live session.",
				QueryParams: []Field{{Name: "name", Type: "string", Required: false, Notes: "delete by agent name instead of id"}},
			},
			{
				Method: "POST", Path: "/publish", Auth: "X-Secret",
				Description: "Register an agent-mode route. Traffic to {subdomain}.{base_domain} is tunneled to the agent and forwarded to localhost:{localPort} on the agent machine. Does not require allowlist — target is always localhost on the agent side.",
				Request: []Field{
					{Name: "subdomain", Type: "string", Required: true},
					{Name: "agent", Type: "string", Required: true, Notes: "agent name"},
					{Name: "localPort", Type: "int", Required: true, Notes: "port on the agent machine"},
				},
				Response: map[string]string{"url": "https://{subdomain}.{base_domain}"},
			},
			{
				Method: "DELETE", Path: "/publish", Auth: "X-Secret",
				Description: "Remove an agent-mode route by subdomain (also available as DELETE /route/{subdomain}).",
				QueryParams: []Field{{Name: "subdomain", Type: "string", Required: true}},
				Response:    map[string]string{"unpublished": "{subdomain}"},
			},
			{Method: "DELETE", Path: "/route/{subdomain}", Auth: "X-Secret", Description: "Remove an agent-mode route (path form)."},
		},
		QuickStart: []string{
			"1. If target IP is not yet allowed: POST /allowlist {\"entry\": \"<ip_or_cidr>\"}",
			"2. Register route: POST /register {\"subdomain\": \"my-app\", \"target\": \"<ip>\", \"port\": <port>}",
			"3. App is live at: https://my-app." + base,
			"4. To remove: DELETE /register?subdomain=my-app",
		},
	}

	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(schema)
}
