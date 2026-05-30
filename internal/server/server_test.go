package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"tunapi/internal/agents"
	"tunapi/internal/allowlist"
	"tunapi/internal/config"
	"tunapi/internal/handlers"
	"tunapi/internal/routes"
	"tunapi/internal/tunnel"
)

func testRouter(t *testing.T) http.Handler {
	t.Helper()
	dir := t.TempDir()
	cfg := config.Config{
		ListenPort:     "0",
		RoutesFile:     filepath.Join(dir, "routes.json"),
		AgentsFile:     filepath.Join(dir, "agents.json"),
		AllowlistFile:  filepath.Join(dir, "allow.json"),
		Secret:         "s3cret",
		BaseDomain:     "tunapps.test",
		PublicScheme:   "https",
		AllowedTargets: "127.0.0.1",
	}
	rs := routes.NewStore(cfg.RoutesFile)
	if err := rs.Load(); err != nil {
		t.Fatal(err)
	}
	al := allowlist.New(cfg.AllowedTargets, cfg.AllowlistFile)
	ag := agents.NewStore(cfg.AgentsFile)
	hub := tunnel.NewHub(ag)
	h := handlers.New(cfg, rs, al, ag, hub)
	return newRouter(h, cfg.Secret)
}

func TestHealthIsPublic(t *testing.T) {
	r := testRouter(t)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/health", nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("health status = %d", rec.Code)
	}
}

func TestRegisterRequiresSecret(t *testing.T) {
	r := testRouter(t)

	// no secret -> 401
	rec := httptest.NewRecorder()
	body := strings.NewReader(`{"subdomain":"app","target":"127.0.0.1","port":3000}`)
	r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, "/register", body))
	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("register without secret status = %d, want 401", rec.Code)
	}
}

func TestRegisterThenList(t *testing.T) {
	r := testRouter(t)

	// register with secret
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "/register",
		strings.NewReader(`{"subdomain":"app","target":"127.0.0.1","port":3000}`))
	req.Header.Set("X-Secret", "s3cret")
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("register status = %d body=%s", rec.Code, rec.Body.String())
	}

	// list shows it
	rec = httptest.NewRecorder()
	lreq := httptest.NewRequest(http.MethodGet, "/list", nil)
	lreq.Header.Set("X-Secret", "s3cret")
	r.ServeHTTP(rec, lreq)
	if rec.Code != http.StatusOK {
		t.Fatalf("list status = %d", rec.Code)
	}
	var out struct {
		Routes []struct {
			Subdomain string `json:"subdomain"`
		} `json:"routes"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("decode list: %v", err)
	}
	if len(out.Routes) != 1 || out.Routes[0].Subdomain != "app" {
		t.Fatalf("unexpected list: %s", rec.Body.String())
	}
}

func TestAgentEndpointsRequireSecret(t *testing.T) {
	r := testRouter(t)
	// This is the security hole the refactor closes: agent/publish endpoints
	// must now reject unauthenticated calls.
	for _, path := range []string{"/agent/create", "/agent/list", "/publish"} {
		rec := httptest.NewRecorder()
		r.ServeHTTP(rec, httptest.NewRequest(http.MethodPost, path, strings.NewReader(`{}`)))
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s without secret = %d, want 401", path, rec.Code)
		}
	}
}

func TestProxyUnknownHost404(t *testing.T) {
	r := testRouter(t)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "http://nope.example.com/", nil)
	req.Host = "nope.example.com"
	r.ServeHTTP(rec, req)
	if rec.Code != http.StatusNotFound {
		t.Fatalf("unknown host status = %d, want 404", rec.Code)
	}
}
