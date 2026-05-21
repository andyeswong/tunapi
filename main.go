package main

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"tunapi/pkg/types"
)

var (
	routes            Routes
	routesMu          sync.RWMutex
	routesFile        string
	agentsFile        string
	sharedSecret      string
	allowedTargets    map[string]struct{}
	allowedCIDRs      []*net.IPNet
	allowedTargetsMu  sync.RWMutex
	dynamicEntries    []string
	allowlistFile     string
	baseDomain        string
	publicScheme      string
	serverInstance    *Server
)

var listenPort string

var subdomainRe = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

func main() {
	routesFile = getEnv("TUNAPI_ROUTES_FILE", "/etc/tunapi/routes.json")
	agentsFile = getEnv("TUNAPI_AGENTS_FILE", "/etc/tunapi/agents.json")
	allowlistFile = getEnv("TUNAPI_ALLOWLIST_FILE", "/etc/tunapi/allowed_targets.json")
	sharedSecret = getEnv("TUNAPI_SECRET", "changeme")
	listenPort = getEnv("TUNAPI_PORT", "8443")
	baseDomain = strings.TrimSpace(getEnv("TUNAPI_BASE_DOMAIN", "tunapi.local"))
	publicScheme = strings.TrimSpace(getEnv("TUNAPI_PUBLIC_SCHEME", "https"))
	allowedTargets = parseAllowTargets(getEnv("TUNAPI_ALLOWED_TARGETS", "127.0.0.1,localhost"))
	loadAllowlistFile()

	if sharedSecret == "changeme" {
		log.Fatal("TUNAPI_SECRET is using insecure default 'changeme'; set a strong secret")
	}
	if baseDomain == "" {
		log.Fatal("TUNAPI_BASE_DOMAIN is required")
	}
	if publicScheme != "http" && publicScheme != "https" {
		log.Fatal("TUNAPI_PUBLIC_SCHEME must be http or https")
	}

	loadRoutes()

	srv := NewServer()
	serverInstance = srv

	// HTTP API routes
	http.HandleFunc("/register", handleRegisterOrDelete)
	http.HandleFunc("/allowlist", handleAllowlist)
	http.HandleFunc("/list", handleList)
	http.HandleFunc("/health", handleHealth)
	http.HandleFunc("/schema", handleSchema)

	// Agent management API
	http.HandleFunc("/agent/create", srv.handleAgentCreate)
	http.HandleFunc("/agent/list", srv.handleAgentList)
	http.HandleFunc("/agent/delete", srv.handleAgentDelete)
	http.HandleFunc("/agent/connect", func(w http.ResponseWriter, r *http.Request) {
		handleAgentConnect(srv, w, r)
	})

	// Publish/unpublish via agent
	http.HandleFunc("/publish", srv.handlePublish)
	http.HandleFunc("/route/", srv.handleUnpublish)

	// Catch-all: proxy by subdomain
	http.HandleFunc("/", handleProxy)

	addr := fmt.Sprintf(":%s", listenPort)
	log.Printf("tunapi listening on %s", addr)
	log.Printf("routes file: %s", routesFile)
	log.Printf("public base domain: %s://*.%s", publicScheme, baseDomain)
	log.Printf("allowed targets: %s", strings.Join(sortedAllowedTargets(), ","))

	srvHTTP := &http.Server{
		Addr:              addr,
		Handler:           nil,
		ReadTimeout:       15 * time.Second,
		ReadHeaderTimeout: 10 * time.Second,
		WriteTimeout:      60 * time.Second,
		IdleTimeout:       60 * time.Second,
	}

	log.Fatal(srvHTTP.ListenAndServe())
}

func getEnv(key, def string) string {
	if v := os.Getenv(key); v != "" {
		return v
	}
	return def
}

func parseAllowTargets(raw string) map[string]struct{} {
	out := make(map[string]struct{})
	for _, p := range strings.Split(raw, ",") {
		s := strings.ToLower(strings.TrimSpace(p))
		if s == "" {
			continue
		}
		if _, cidr, err := net.ParseCIDR(s); err == nil {
			allowedCIDRs = append(allowedCIDRs, cidr)
		} else {
			out[s] = struct{}{}
		}
	}
	return out
}

func sortedAllowedTargets() []string {
	allowedTargetsMu.RLock()
	defer allowedTargetsMu.RUnlock()
	return sortedAllowedTargetsLocked()
}

func sortedAllowedTargetsLocked() []string {
	res := make([]string, 0, len(allowedTargets)+len(allowedCIDRs))
	for k := range allowedTargets {
		res = append(res, k)
	}
	for _, cidr := range allowedCIDRs {
		res = append(res, cidr.String())
	}
	sort.Strings(res)
	return res
}

func loadRoutes() {
	routesMu.Lock()
	defer routesMu.Unlock()

	data, err := os.ReadFile(routesFile)
	if err != nil {
		if !os.IsNotExist(err) {
			log.Printf("warning: cannot read routes file: %v", err)
		}
		routes = Routes{Version: 1, Routes: []types.Route{}}
		return
	}

	if err := json.Unmarshal(data, &routes); err != nil {
		log.Fatalf("invalid routes JSON: %v", err)
	}
	log.Printf("loaded %d routes", len(routes.Routes))
}

func saveRoutes() error {
	routesMu.Lock()
	defer routesMu.Unlock()

	data, err := json.MarshalIndent(routes, "", "  ")
	if err != nil {
		return err
	}

	dir := filepath.Dir(routesFile)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}

	return os.WriteFile(routesFile, data, 0644)
}

func findRoute(subdomain string) *types.Route {
	routesMu.RLock()
	defer routesMu.RUnlock()

	for i := range routes.Routes {
		r := &routes.Routes[i]
		if r.Subdomain == subdomain {
			return r
		}
	}
	return nil
}

func checkSecret(r *http.Request) bool {
	secret := r.Header.Get("X-Secret")
	if secret == "" {
		secret = r.URL.Query().Get("secret")
	}
	return secret == sharedSecret
}

func validateTarget(target string, port int) error {
	t := strings.ToLower(strings.TrimSpace(target))
	if t == "" {
		return fmt.Errorf("target is required")
	}
	if port < 1 || port > 65535 {
		return fmt.Errorf("port out of range")
	}

	if _, err := strconv.Atoi(t); err == nil {
		return fmt.Errorf("numeric host without dots is not allowed")
	}

	allowedTargetsMu.RLock()
	hasRules := len(allowedTargets) > 0 || len(allowedCIDRs) > 0
	_, exactOK := allowedTargets[t]
	cidrs := allowedCIDRs
	allowedTargetsMu.RUnlock()

	if hasRules && !exactOK {
		ip := net.ParseIP(t)
		cidrOK := false
		if ip != nil {
			for _, cidr := range cidrs {
				if cidr.Contains(ip) {
					cidrOK = true
					break
				}
			}
		}
		if !cidrOK {
			return fmt.Errorf("target not allowed; set TUNAPI_ALLOWED_TARGETS or POST /allowlist")
		}
	}

	if ip := net.ParseIP(t); ip != nil {
		if ip.IsMulticast() || ip.IsUnspecified() {
			return fmt.Errorf("invalid target ip")
		}
	}

	return nil
}

// addAllowlistEntryLocked adds a single entry (IP, hostname, or CIDR) — caller holds allowedTargetsMu.Lock.
func addAllowlistEntryLocked(entry string) {
	s := strings.ToLower(strings.TrimSpace(entry))
	if s == "" {
		return
	}
	if _, cidr, err := net.ParseCIDR(s); err == nil {
		allowedCIDRs = append(allowedCIDRs, cidr)
	} else {
		allowedTargets[s] = struct{}{}
	}
}

// removeAllowlistEntryLocked removes an entry — caller holds allowedTargetsMu.Lock.
// Returns true if found and removed.
func removeAllowlistEntryLocked(entry string) bool {
	s := strings.ToLower(strings.TrimSpace(entry))
	if _, ok := allowedTargets[s]; ok {
		delete(allowedTargets, s)
		dynamicEntries = filterStrings(dynamicEntries, s)
		return true
	}
	if _, target, err := net.ParseCIDR(s); err == nil {
		for i, cidr := range allowedCIDRs {
			if cidr.String() == target.String() {
				allowedCIDRs = append(allowedCIDRs[:i], allowedCIDRs[i+1:]...)
				dynamicEntries = filterStrings(dynamicEntries, s)
				return true
			}
		}
	}
	return false
}

func filterStrings(ss []string, exclude string) []string {
	out := ss[:0]
	for _, s := range ss {
		if s != exclude {
			out = append(out, s)
		}
	}
	return out
}

func loadAllowlistFile() {
	data, err := os.ReadFile(allowlistFile)
	if err != nil {
		return
	}
	var store struct {
		Version int      `json:"version"`
		Entries []string `json:"entries"`
	}
	if err := json.Unmarshal(data, &store); err != nil {
		log.Printf("warning: invalid allowlist file: %v", err)
		return
	}
	allowedTargetsMu.Lock()
	defer allowedTargetsMu.Unlock()
	for _, e := range store.Entries {
		addAllowlistEntryLocked(e)
		dynamicEntries = append(dynamicEntries, e)
	}
	log.Printf("loaded %d dynamic allowlist entries", len(store.Entries))
}

func saveAllowlistFile() error {
	allowedTargetsMu.RLock()
	entries := make([]string, len(dynamicEntries))
	copy(entries, dynamicEntries)
	allowedTargetsMu.RUnlock()

	store := struct {
		Version int      `json:"version"`
		Entries []string `json:"entries"`
	}{Version: 1, Entries: entries}

	data, err := json.MarshalIndent(store, "", "  ")
	if err != nil {
		return err
	}
	dir := filepath.Dir(allowlistFile)
	if err := os.MkdirAll(dir, 0755); err != nil {
		return err
	}
	return os.WriteFile(allowlistFile, data, 0644)
}

func handleAllowlist(w http.ResponseWriter, r *http.Request) {
	if !checkSecret(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	switch r.Method {
	case http.MethodGet:
		allowedTargetsMu.RLock()
		entries := sortedAllowedTargetsLocked()
		allowedTargetsMu.RUnlock()
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]interface{}{"entries": entries})

	case http.MethodPost:
		body, err := io.ReadAll(r.Body)
		if err != nil {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		var req struct {
			Entry string `json:"entry"`
		}
		if err := json.Unmarshal(body, &req); err != nil || strings.TrimSpace(req.Entry) == "" {
			http.Error(w, "entry required", http.StatusBadRequest)
			return
		}
		entry := strings.ToLower(strings.TrimSpace(req.Entry))
		allowedTargetsMu.Lock()
		addAllowlistEntryLocked(entry)
		dynamicEntries = append(dynamicEntries, entry)
		allowedTargetsMu.Unlock()
		if err := saveAllowlistFile(); err != nil {
			log.Printf("warning: failed to save allowlist: %v", err)
		}
		log.Printf("allowlist: added %s", entry)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"added": entry})

	case http.MethodDelete:
		entry := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("entry")))
		if entry == "" {
			http.Error(w, "entry required", http.StatusBadRequest)
			return
		}
		allowedTargetsMu.Lock()
		removed := removeAllowlistEntryLocked(entry)
		allowedTargetsMu.Unlock()
		if !removed {
			http.Error(w, "entry not found", http.StatusNotFound)
			return
		}
		if err := saveAllowlistFile(); err != nil {
			log.Printf("warning: failed to save allowlist: %v", err)
		}
		log.Printf("allowlist: removed %s", entry)
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"removed": entry})

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func handleRegisterOrDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method == http.MethodPost && r.URL.Path == "/register" {
		handleRegister(w, r)
		return
	}
	if r.Method == http.MethodDelete && r.URL.Path == "/register" {
		subdomain := r.URL.Query().Get("subdomain")
		if subdomain != "" {
			handleDeleteBySubdomain(w, r, subdomain)
			return
		}
		http.Error(w, "subdomain required", http.StatusBadRequest)
		return
	}
	http.NotFound(w, r)
}

func handleRegister(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	if !checkSecret(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	body, err := io.ReadAll(r.Body)
	if err != nil {
		http.Error(w, "bad request", http.StatusBadRequest)
		return
	}

	var req types.Route
	if err := json.Unmarshal(body, &req); err != nil {
		http.Error(w, "invalid JSON: "+err.Error(), http.StatusBadRequest)
		return
	}

	req.Subdomain = strings.ToLower(strings.TrimSpace(req.Subdomain))
	req.Target = strings.TrimSpace(req.Target)

	// Default to direct mode if not specified
	if req.Mode == "" {
		req.Mode = types.ModeDirect
	}

	if req.Subdomain == "" || req.Target == "" || req.Port == 0 {
		http.Error(w, "subdomain, target, and port are required", http.StatusBadRequest)
		return
	}
	if !subdomainRe.MatchString(req.Subdomain) {
		http.Error(w, "invalid subdomain format", http.StatusBadRequest)
		return
	}
	if req.Mode == types.ModeDirect {
		if err := validateTarget(req.Target, req.Port); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	routesMu.Lock()
	for i := range routes.Routes {
		if routes.Routes[i].Subdomain == req.Subdomain {
			routesMu.Unlock()
			http.Error(w, "subdomain already exists", http.StatusConflict)
			return
		}
	}

	routes.Routes = append(routes.Routes, req)
	routesMu.Unlock()

	if err := saveRoutes(); err != nil {
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}

	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, baseDomain)
	resp := map[string]interface{}{
		"url":       fmt.Sprintf("%s://%s", publicScheme, fullDomain),
		"subdomain": req.Subdomain,
		"target":    fmt.Sprintf("%s:%d", req.Target, req.Port),
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(resp)
	log.Printf("registered route: %s -> %s:%d", req.Subdomain, req.Target, req.Port)
}

func handleDeleteBySubdomain(w http.ResponseWriter, r *http.Request, subdomain string) {
	if !checkSecret(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	routesMu.Lock()
	found := false
	newRoutes := make([]types.Route, 0, len(routes.Routes))
	for _, rt := range routes.Routes {
		if rt.Subdomain != subdomain {
			newRoutes = append(newRoutes, rt)
		} else {
			found = true
		}
	}
	routes.Routes = newRoutes
	routesMu.Unlock()

	if !found {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	if err := saveRoutes(); err != nil {
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"deleted": subdomain})
	log.Printf("deleted route: %s", subdomain)
}

func handleList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	if !checkSecret(r) {
		http.Error(w, "unauthorized", http.StatusUnauthorized)
		return
	}

	routesMu.RLock()
	defer routesMu.RUnlock()

	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(routes)
}

func handleHealth(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]string{"status": "ok"})
}

func handleSchema(w http.ResponseWriter, r *http.Request) {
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
		Name        string     `json:"name"`
		Version     string     `json:"version"`
		BaseDomain  string     `json:"base_domain"`
		AuthHeader  string     `json:"auth_header"`
		AuthNote    string     `json:"auth_note"`
		Modes       []string   `json:"route_modes"`
		Endpoints   []Endpoint `json:"endpoints"`
		QuickStart  []string   `json:"quick_start"`
	}

	schema := Schema{
		Name:       "TunAPI",
		Version:    "1.0",
		BaseDomain: baseDomain,
		AuthHeader: "X-Secret",
		AuthNote:   "All write endpoints require the X-Secret header. GET /health and GET /schema are public.",
		Modes:      []string{"direct (proxy to IP:port)", "agent (reverse tunnel via tunagent)"},
		Endpoints: []Endpoint{
			{
				Method:      "GET",
				Path:        "/schema",
				Auth:        "none",
				Description: "Returns this document. Machine-readable API reference for AI agents.",
			},
			{
				Method:      "GET",
				Path:        "/health",
				Auth:        "none",
				Description: "Liveness check.",
				Response:    map[string]string{"status": "ok"},
			},
			{
				Method:      "POST",
				Path:        "/register",
				Auth:        "X-Secret",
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
				Method:      "DELETE",
				Path:        "/register",
				Auth:        "X-Secret",
				Description: "Remove a direct-mode route by subdomain.",
				QueryParams: []Field{
					{Name: "subdomain", Type: "string", Required: true},
				},
				Response: map[string]string{"deleted": "{subdomain}"},
			},
			{
				Method:      "GET",
				Path:        "/list",
				Auth:        "X-Secret",
				Description: "List all registered routes (direct and agent modes).",
				Response:    map[string]string{"version": "int", "routes": "[]Route"},
			},
			{
				Method:      "GET",
				Path:        "/allowlist",
				Auth:        "X-Secret",
				Description: "List all allowed targets (exact IPs, hostnames, and CIDR ranges).",
				Response:    map[string]string{"entries": "[]string"},
			},
			{
				Method:      "POST",
				Path:        "/allowlist",
				Auth:        "X-Secret",
				Description: "Add a target to the allowlist at runtime. Accepts an IP, hostname, or CIDR (e.g. 192.168.1.0/24). Persisted to disk — survives restarts. Call this before POST /register if the target IP is not yet allowed.",
				Request: []Field{
					{Name: "entry", Type: "string", Required: true, Notes: "IP, hostname, or CIDR — e.g. '10.0.0.5' or '192.168.1.0/24'"},
				},
				Response: map[string]string{"added": "{entry}"},
			},
			{
				Method:      "DELETE",
				Path:        "/allowlist",
				Auth:        "X-Secret",
				Description: "Remove a target from the allowlist.",
				QueryParams: []Field{
					{Name: "entry", Type: "string", Required: true, Notes: "exact value that was added"},
				},
				Response: map[string]string{"removed": "{entry}"},
			},
			{
				Method:      "POST",
				Path:        "/agent/create",
				Auth:        "X-Secret",
				Description: "Create a named agent slot. Returns an agent ID used by tunagent to open a reverse tunnel.",
				Request: []Field{
					{Name: "name", Type: "string", Required: true},
				},
				Response: map[string]string{"id": "agent_id", "name": "{name}"},
			},
			{
				Method:      "GET",
				Path:        "/agent/list",
				Auth:        "X-Secret",
				Description: "List all agents and their online/offline status.",
			},
			{
				Method:      "DELETE",
				Path:        "/agent/{id}",
				Auth:        "X-Secret",
				Description: "Delete an agent by ID.",
			},
			{
				Method:      "POST",
				Path:        "/publish",
				Auth:        "X-Secret",
				Description: "Register an agent-mode route. Traffic to {subdomain}.{base_domain} is tunneled to the agent and forwarded to localhost:{local_port} on the agent machine. Does not require allowlist — target is always localhost on the agent side.",
				Request: []Field{
					{Name: "subdomain", Type: "string", Required: true},
					{Name: "agent_id", Type: "string", Required: true},
					{Name: "local_port", Type: "int", Required: true, Notes: "port on the agent machine"},
				},
				Response: map[string]string{"url": "https://{subdomain}.{base_domain}"},
			},
			{
				Method:      "DELETE",
				Path:        "/route/{subdomain}",
				Auth:        "X-Secret",
				Description: "Remove an agent-mode route.",
			},
		},
		QuickStart: []string{
			"1. If target IP is not yet allowed: POST /allowlist {\"entry\": \"<ip_or_cidr>\"}",
			"2. Register route: POST /register {\"subdomain\": \"my-app\", \"target\": \"<ip>\", \"port\": <port>}",
			"3. App is live at: https://my-app." + baseDomain,
			"4. To remove: DELETE /register?subdomain=my-app",
		},
	}

	w.Header().Set("Content-Type", "application/json")
	enc := json.NewEncoder(w)
	enc.SetIndent("", "  ")
	enc.Encode(schema)
}

func handleProxy(w http.ResponseWriter, req *http.Request) {
	host := req.Host

	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}

	host = strings.ToLower(strings.TrimSpace(host))
	if !strings.HasSuffix(host, "."+baseDomain) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	subdomain := strings.TrimSuffix(host, "."+baseDomain)
	if subdomain == "" || strings.Contains(subdomain, ".") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	// skip API paths
	if strings.HasPrefix(req.URL.Path, "/register") ||
		strings.HasPrefix(req.URL.Path, "/list") ||
		strings.HasPrefix(req.URL.Path, "/health") ||
		strings.HasPrefix(req.URL.Path, "/agent") ||
		strings.HasPrefix(req.URL.Path, "/publish") {
		http.NotFound(w, req)
		return
	}

	route := findRoute(subdomain)
	if route == nil {
		http.Error(w, "route not found: "+subdomain, http.StatusNotFound)
		return
	}

	// Route via agent if ModeAgent
	if route.Mode == types.ModeAgent {
		serverInstance.RouteHTTPViaAgent(route.AgentID, route.LocalPort, req.Method, req.URL.Path, dumpHeaders(req), nil, w)
		return
	}

	// Direct mode
	target := fmt.Sprintf("http://%s:%d", route.Target, route.Port)
	proxyURL, err := url.Parse(target)
	if err != nil {
		http.Error(w, "invalid target", http.StatusBadGateway)
		return
	}

	proxy := httputil.NewSingleHostReverseProxy(proxyURL)
	proxy.Transport = &http.Transport{
		Proxy:                 http.ProxyFromEnvironment,
		DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		MaxIdleConns:          100,
		IdleConnTimeout:       90 * time.Second,
		TLSHandshakeTimeout:   10 * time.Second,
		ExpectContinueTimeout: 1 * time.Second,
		ResponseHeaderTimeout: 30 * time.Second,
	}
	proxy.ErrorHandler = func(rw http.ResponseWriter, r *http.Request, err error) {
		log.Printf("proxy error %s -> %s: %v", subdomain, target, err)
		http.Error(rw, "bad gateway", http.StatusBadGateway)
	}

	req.URL.Host = proxyURL.Host
	req.URL.Scheme = proxyURL.Scheme
	req.Host = proxyURL.Host

	log.Printf("proxying %s -> %s%s", subdomain, target, req.URL.Path)
	proxy.ServeHTTP(w, req)
}

func dumpHeaders(req *http.Request) map[string]string {
	out := make(map[string]string)
	for k, v := range req.Header {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	// Override Host
	out["Host"] = req.Host
	return out
}
