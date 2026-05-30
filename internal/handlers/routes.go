package handlers

import (
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net/http"
	"strings"

	"tunapi/internal/routes"
	"tunapi/pkg/types"
)

// RegisterOrDelete handles POST /register (create direct route) and
// DELETE /register?subdomain= (remove route). Auth is enforced by middleware.
func (h *Handlers) RegisterOrDelete(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.register(w, r)
	case http.MethodDelete:
		subdomain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("subdomain")))
		if subdomain == "" {
			http.Error(w, "subdomain required", http.StatusBadRequest)
			return
		}
		h.deleteRoute(w, subdomain)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *Handlers) register(w http.ResponseWriter, r *http.Request) {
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
		if err := h.Allow.Validate(req.Target, req.Port); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
	}

	if err := h.Routes.Add(req); err != nil {
		if err == routes.ErrConflict {
			http.Error(w, "subdomain already exists", http.StatusConflict)
			return
		}
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}

	fullDomain := fmt.Sprintf("%s.%s", req.Subdomain, h.Cfg.BaseDomain)
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"url":       fmt.Sprintf("%s://%s", h.Cfg.PublicScheme, fullDomain),
		"subdomain": req.Subdomain,
		"target":    fmt.Sprintf("%s:%d", req.Target, req.Port),
	})
	log.Printf("registered route: %s -> %s:%d", req.Subdomain, req.Target, req.Port)
}

func (h *Handlers) deleteRoute(w http.ResponseWriter, subdomain string) {
	removed, err := h.Routes.Delete(subdomain)
	if err != nil {
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if !removed {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"deleted": subdomain})
	log.Printf("deleted route: %s", subdomain)
}

// List handles GET /list — returns all routes. Auth enforced by middleware.
func (h *Handlers) List(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	version, all := h.Routes.Snapshot()
	writeJSON(w, http.StatusOK, map[string]interface{}{
		"version": version,
		"routes":  all,
	})
}
