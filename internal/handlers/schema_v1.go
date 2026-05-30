package handlers

import (
	"encoding/json"
	"fmt"
	"net/http"
)

// ---- types for the agent-oriented schema document ----

type v1Field struct {
	Name     string `json:"name"`
	Type     string `json:"type"`
	Required bool   `json:"required"`
	Notes    string `json:"notes,omitempty"`
}

type v1Endpoint struct {
	Method      string            `json:"method"`
	Path        string            `json:"path"`
	Auth        string            `json:"auth"`
	Description string            `json:"description"`
	Request     []v1Field         `json:"request,omitempty"`
	QueryParams []v1Field         `json:"query_params,omitempty"`
	Response    map[string]string `json:"response,omitempty"`
	ExampleCurl string            `json:"example_curl,omitempty"`
}

type v1Step struct {
	Step        int         `json:"step"`
	Title       string      `json:"title"`
	Method      string      `json:"method,omitempty"`
	Path        string      `json:"path,omitempty"`
	Body        interface{} `json:"body,omitempty"`
	ExampleCurl string      `json:"example_curl,omitempty"`
	Note        string      `json:"note,omitempty"`
}

type v1Flow struct {
	Mode    string   `json:"mode"`
	When    string   `json:"when"`
	Summary string   `json:"summary"`
	Steps   []v1Step `json:"steps"`
}

type v1Schema struct {
	Name             string       `json:"name"`
	Version          string       `json:"version"`
	Description      string       `json:"description"`
	BaseDomain       string       `json:"base_domain"`
	PublicURLPattern string       `json:"public_url_pattern"`
	Auth             v1Auth       `json:"auth"`
	RouteModes       []string     `json:"route_modes"`
	HowToPublish     []v1Flow     `json:"how_to_publish"`
	Endpoints        []v1Endpoint `json:"endpoints"`
	Notes            []string     `json:"notes"`
}

type v1Auth struct {
	Header string `json:"header"`
	Note   string `json:"note"`
}

// SchemaV1 handles GET /api/v1/schema — a detailed, AI-agent-oriented reference
// that explains every endpoint and, step by step, how to publish a route in
// both direct and agent (reverse-tunnel) modes.
func (h *Handlers) SchemaV1(w http.ResponseWriter, r *http.Request) {
	base := h.Cfg.BaseDomain
	scheme := h.Cfg.PublicScheme
	apiBase := fmt.Sprintf("%s://%s", scheme, base) // management API is reachable on the base domain

	doc := v1Schema{
		Name:             "TunaHub / TunAPI",
		Version:          "1.1",
		Description:      "Dynamic subdomain reverse proxy. Register routes at runtime to expose a service at https://{subdomain}." + base + ". Two modes: 'direct' proxies to a reachable IP:port; 'agent' tunnels to a service behind NAT via a tunagent reverse WebSocket — no inbound ports needed.",
		BaseDomain:       base,
		PublicURLPattern: fmt.Sprintf("%s://{subdomain}.%s", scheme, base),
		Auth: v1Auth{
			Header: "X-Secret",
			Note:   "All write endpoints require the X-Secret header (ask the operator for the secret value; it is never returned by the API). GET /health, GET /schema and GET /api/v1/schema are public. The management API is reachable over the public base domain, e.g. " + apiBase + "/register.",
		},
		RouteModes: []string{
			"direct — proxy traffic straight to an IP:port that TunaHub can reach (target must be in the allowlist).",
			"agent — tunnel traffic to localhost:{localPort} on a machine running tunagent (works behind NAT; no allowlist needed).",
		},
		HowToPublish: []v1Flow{
			{
				Mode:    "direct",
				When:    "Your service runs on a host TunaHub can reach directly by IP (e.g. a VM on the same network/tailnet).",
				Summary: "Add the target IP to the allowlist (once), then register the route.",
				Steps: []v1Step{
					{
						Step:        1,
						Title:       "Allow the target IP (idempotent — skip if already allowed)",
						Method:      "POST",
						Path:        "/allowlist",
						Body:        map[string]string{"entry": "10.0.0.5"},
						ExampleCurl: fmt.Sprintf(`curl -X POST %s/allowlist -H "X-Secret: $TUNAPI_SECRET" -H "Content-Type: application/json" -d '{"entry":"10.0.0.5"}'`, apiBase),
						Note:        "entry may be an IP, hostname, or CIDR (e.g. 192.168.1.0/24). Persisted to disk.",
					},
					{
						Step:        2,
						Title:       "Register the route",
						Method:      "POST",
						Path:        "/register",
						Body:        map[string]interface{}{"subdomain": "my-app", "target": "10.0.0.5", "port": 3000},
						ExampleCurl: fmt.Sprintf(`curl -X POST %s/register -H "X-Secret: $TUNAPI_SECRET" -H "Content-Type: application/json" -d '{"subdomain":"my-app","target":"10.0.0.5","port":3000}'`, apiBase),
						Note:        fmt.Sprintf("On success the service is live at %s://my-app.%s", scheme, base),
					},
					{
						Step:        3,
						Title:       "Remove when done",
						Method:      "DELETE",
						Path:        "/register?subdomain=my-app",
						ExampleCurl: fmt.Sprintf(`curl -X DELETE "%s/register?subdomain=my-app" -H "X-Secret: $TUNAPI_SECRET"`, apiBase),
					},
				},
			},
			{
				Mode:    "agent",
				When:    "Your service is behind NAT / on a laptop / has no public IP. A tunagent on that machine opens an outbound WebSocket; no inbound ports are needed.",
				Summary: "Create an agent, run tunagent on the service machine, then publish the route to that agent.",
				Steps: []v1Step{
					{
						Step:        1,
						Title:       "Create an agent slot (returns id + token, token shown once)",
						Method:      "POST",
						Path:        "/agent/create",
						Body:        map[string]string{"name": "my-laptop"},
						ExampleCurl: fmt.Sprintf(`curl -X POST %s/agent/create -H "X-Secret: $TUNAPI_SECRET" -H "Content-Type: application/json" -d '{"name":"my-laptop"}'`, apiBase),
						Note:        "Response: {\"id\":\"ag_...\",\"name\":\"my-laptop\",\"token\":\"...\"}. Save the token.",
					},
					{
						Step:  2,
						Title: "Run tunagent on the machine hosting the service",
						Note: fmt.Sprintf("Set env and run the tunagent binary so it connects out:\n"+
							"  TUNAPI_AGENT_ID=ag_...   TUNAPI_AGENT_TOKEN=...   TUNAPI_AGENT_NAME=my-laptop\n"+
							"  TUNAPI_SERVER=wss://%s/agent/connect\n"+
							"Verify it is online via GET /agent/list.", base),
					},
					{
						Step:        3,
						Title:       "Publish the route to the agent",
						Method:      "POST",
						Path:        "/publish",
						Body:        map[string]interface{}{"subdomain": "my-app", "agent": "my-laptop", "localPort": 3000},
						ExampleCurl: fmt.Sprintf(`curl -X POST %s/publish -H "X-Secret: $TUNAPI_SECRET" -H "Content-Type: application/json" -d '{"subdomain":"my-app","agent":"my-laptop","localPort":3000}'`, apiBase),
						Note:        fmt.Sprintf("Traffic to %s://my-app.%s is tunneled to 127.0.0.1:3000 on the agent machine. The agent must be online (GET /agent/list).", scheme, base),
					},
					{
						Step:        4,
						Title:       "Unpublish when done",
						Method:      "DELETE",
						Path:        "/publish?subdomain=my-app",
						ExampleCurl: fmt.Sprintf(`curl -X DELETE "%s/publish?subdomain=my-app" -H "X-Secret: $TUNAPI_SECRET"`, apiBase),
					},
				},
			},
		},
		Endpoints: []v1Endpoint{
			{Method: "GET", Path: "/api/v1/schema", Auth: "none", Description: "This document."},
			{Method: "GET", Path: "/health", Auth: "none", Description: "Liveness check.", Response: map[string]string{"status": "ok"}},
			{
				Method: "POST", Path: "/allowlist", Auth: "X-Secret",
				Description: "Add an allowed direct-mode target (IP, hostname, or CIDR). Idempotent, persisted. Required before /register if the target is not already allowed.",
				Request:     []v1Field{{Name: "entry", Type: "string", Required: true, Notes: "IP, hostname, or CIDR e.g. 10.0.0.5 or 192.168.1.0/24"}},
				Response:    map[string]string{"added": "{entry}"},
				ExampleCurl: fmt.Sprintf(`curl -X POST %s/allowlist -H "X-Secret: $TUNAPI_SECRET" -d '{"entry":"10.0.0.5"}'`, apiBase),
			},
			{Method: "GET", Path: "/allowlist", Auth: "X-Secret", Description: "List allowed targets.", Response: map[string]string{"entries": "[]string"}},
			{Method: "DELETE", Path: "/allowlist", Auth: "X-Secret", Description: "Remove an allowlist entry.", QueryParams: []v1Field{{Name: "entry", Type: "string", Required: true}}},
			{
				Method: "POST", Path: "/register", Auth: "X-Secret",
				Description: "Register a direct-mode route. Target must be in the allowlist.",
				Request: []v1Field{
					{Name: "subdomain", Type: "string", Required: true, Notes: "lowercase [a-z0-9-]"},
					{Name: "target", Type: "string", Required: true, Notes: "IP or hostname TunaHub will proxy to"},
					{Name: "port", Type: "int", Required: true, Notes: "1-65535"},
				},
				Response:    map[string]string{"url": "{public_url}", "subdomain": "{subdomain}", "target": "{target}:{port}"},
				ExampleCurl: fmt.Sprintf(`curl -X POST %s/register -H "X-Secret: $TUNAPI_SECRET" -d '{"subdomain":"my-app","target":"10.0.0.5","port":3000}'`, apiBase),
			},
			{Method: "DELETE", Path: "/register", Auth: "X-Secret", Description: "Remove a direct-mode route.", QueryParams: []v1Field{{Name: "subdomain", Type: "string", Required: true}}},
			{Method: "GET", Path: "/list", Auth: "X-Secret", Description: "List all routes (direct + agent).", Response: map[string]string{"version": "int", "routes": "[]Route"}},
			{
				Method: "POST", Path: "/agent/create", Auth: "X-Secret",
				Description: "Create an agent slot for reverse-tunnel (agent-mode) publishing. Returns the token once.",
				Request:     []v1Field{{Name: "name", Type: "string", Required: true, Notes: "lowercase letters, numbers, dash"}},
				Response:    map[string]string{"id": "ag_...", "name": "{name}", "token": "shown once"},
				ExampleCurl: fmt.Sprintf(`curl -X POST %s/agent/create -H "X-Secret: $TUNAPI_SECRET" -d '{"name":"my-laptop"}'`, apiBase),
			},
			{Method: "GET", Path: "/agent/list", Auth: "X-Secret", Description: "List agents with online/offline status and active stream count."},
			{Method: "DELETE", Path: "/agent/{id}", Auth: "X-Secret", Description: "Delete an agent by id, or by ?name=. Disconnects any live session.", QueryParams: []v1Field{{Name: "name", Type: "string", Required: false}}},
			{Method: "GET", Path: "/agent/connect", Auth: "agent token (X-Agent-ID / X-Agent-Token headers)", Description: "WebSocket endpoint the tunagent connects to (wss://{base_domain}/agent/connect). Not called by AI agents directly."},
			{
				Method: "POST", Path: "/publish", Auth: "X-Secret",
				Description: "Register an agent-mode route: tunnel {subdomain} to localhost:{localPort} on the named agent. The agent must be online.",
				Request: []v1Field{
					{Name: "subdomain", Type: "string", Required: true},
					{Name: "agent", Type: "string", Required: true, Notes: "agent name (from /agent/create)"},
					{Name: "localPort", Type: "int", Required: true, Notes: "port on the agent machine"},
				},
				Response:    map[string]string{"url": "{public_url}"},
				ExampleCurl: fmt.Sprintf(`curl -X POST %s/publish -H "X-Secret: $TUNAPI_SECRET" -d '{"subdomain":"my-app","agent":"my-laptop","localPort":3000}'`, apiBase),
			},
			{Method: "DELETE", Path: "/publish", Auth: "X-Secret", Description: "Unpublish an agent-mode route (also DELETE /route/{subdomain}).", QueryParams: []v1Field{{Name: "subdomain", Type: "string", Required: true}}},
		},
		Notes: []string{
			"Subdomains must match ^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$.",
			"Re-registering an existing subdomain in direct mode returns 409; agent-mode /publish upserts in place.",
			"Prefer direct mode for servers TunaHub can reach by IP; use agent mode for anything behind NAT.",
			"The X-Secret value is configured on the server and shared out-of-band; it is never exposed by any endpoint.",
		},
	}

	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	_ = enc.Encode(doc)
}
