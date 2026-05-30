package handlers

import (
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"strings"

	"tunapi/internal/agents"
	"tunapi/pkg/types"
)

// AgentCreate handles POST /agent/create. Auth enforced by middleware.
func (h *Handlers) AgentCreate(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Name == "" {
		http.Error(w, `{"error":"name required"}`, http.StatusBadRequest)
		return
	}
	for _, c := range req.Name {
		if !((c >= 'a' && c <= 'z') || (c >= '0' && c <= '9') || c == '-') {
			http.Error(w, `{"error":"name must be lowercase letters, numbers, dash only"}`, http.StatusBadRequest)
			return
		}
	}

	rawToken := generateToken()
	agent := h.Agents.Register(req.Name, types.HashToken(rawToken))
	h.Agents.Save()

	log.Printf("agent created: name=%s id=%s", req.Name, agent.ID)
	writeJSON(w, http.StatusOK, map[string]string{
		"id":    agent.ID,
		"name":  agent.Name,
		"token": rawToken, // returned only once
	})
}

// AgentList handles GET /agent/list. Auth enforced by middleware.
func (h *Handlers) AgentList(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	list := h.Agents.List()
	out := make([]map[string]interface{}, 0, len(list))
	for _, a := range list {
		streams := 0
		if s := h.Hub.Session(a.ID); s != nil {
			streams = s.StreamCount()
		}
		out = append(out, map[string]interface{}{
			"id":       a.ID,
			"name":     a.Name,
			"online":   a.Online,
			"lastSeen": a.LastSeen,
			"streams":  streams,
		})
	}
	writeJSON(w, http.StatusOK, map[string]interface{}{"agents": out})
}

// AgentDelete handles DELETE /agent/{id} and DELETE /agent/delete?name=<name>.
// It removes the agent record and disconnects any live session.
// Auth enforced by middleware.
func (h *Handlers) AgentDelete(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "DELETE only", http.StatusMethodNotAllowed)
		return
	}

	var agent *agents.Agent
	if name := strings.TrimSpace(r.URL.Query().Get("name")); name != "" {
		agent = h.Agents.GetByName(name)
	} else {
		id := strings.TrimPrefix(r.URL.Path, "/agent/")
		if id == "" || id == "delete" {
			http.Error(w, `{"error":"agent id or ?name= required"}`, http.StatusBadRequest)
			return
		}
		agent = h.Agents.Get(id)
	}
	if agent == nil {
		http.Error(w, `{"error":"agent not found"}`, http.StatusNotFound)
		return
	}

	h.Hub.Disconnect(agent.ID)
	h.Agents.Remove(agent.ID)
	h.Agents.Save()

	writeJSON(w, http.StatusOK, map[string]string{"deleted": agent.Name})
}

// Publish handles POST /publish (create agent-mode route) and
// DELETE /publish?subdomain= (remove it). Auth enforced by middleware.
func (h *Handlers) Publish(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodPost:
		h.publish(w, r)
	case http.MethodDelete:
		subdomain := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("subdomain")))
		if subdomain == "" {
			http.Error(w, `{"error":"subdomain required"}`, http.StatusBadRequest)
			return
		}
		h.unpublish(w, subdomain)
	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}

func (h *Handlers) publish(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Subdomain string `json:"subdomain"`
		AgentName string `json:"agent"`
		LocalPort int    `json:"localPort"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		http.Error(w, `{"error":"invalid body"}`, http.StatusBadRequest)
		return
	}
	if req.Subdomain == "" || req.AgentName == "" || req.LocalPort == 0 {
		http.Error(w, `{"error":"subdomain, agent, localPort required"}`, http.StatusBadRequest)
		return
	}
	if strings.Contains(req.Subdomain, ".") || !subdomainRe.MatchString(req.Subdomain) {
		http.Error(w, `{"error":"invalid subdomain"}`, http.StatusBadRequest)
		return
	}
	if req.LocalPort < 1 || req.LocalPort > 65535 {
		http.Error(w, `{"error":"port must be 1-65535"}`, http.StatusBadRequest)
		return
	}

	agent := h.Agents.GetByName(req.AgentName)
	if agent == nil {
		http.Error(w, `{"error":"agent not found"}`, http.StatusNotFound)
		return
	}
	if h.Hub.Session(agent.ID) == nil {
		http.Error(w, `{"error":"agent not connected"}`, http.StatusBadRequest)
		return
	}

	if err := h.Routes.UpsertAgentRoute(req.Subdomain, agent.ID, req.LocalPort); err != nil {
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}

	writeJSON(w, http.StatusOK, map[string]string{
		"url": fmt.Sprintf("%s://%s.%s", h.Cfg.PublicScheme, req.Subdomain, h.Cfg.BaseDomain),
	})
}

func (h *Handlers) unpublish(w http.ResponseWriter, subdomain string) {
	removed, err := h.Routes.DeleteAgentRoute(subdomain)
	if err != nil {
		http.Error(w, "failed to save routes: "+err.Error(), http.StatusInternalServerError)
		return
	}
	if !removed {
		http.Error(w, `{"error":"route not found"}`, http.StatusNotFound)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"unpublished": subdomain})
}

// Unpublish handles DELETE /route/{subdomain} (schema-documented form).
// Auth enforced by middleware.
func (h *Handlers) Unpublish(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodDelete {
		http.Error(w, "DELETE only", http.StatusMethodNotAllowed)
		return
	}
	subdomain := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(r.URL.Path, "/route/")))
	if subdomain == "" {
		http.Error(w, `{"error":"subdomain required"}`, http.StatusBadRequest)
		return
	}
	h.unpublish(w, subdomain)
}
