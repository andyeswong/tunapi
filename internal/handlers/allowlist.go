package handlers

import (
	"encoding/json"
	"io"
	"log"
	"net/http"
	"strings"
)

// Allowlist handles GET/POST/DELETE /allowlist. Auth enforced by middleware.
func (h *Handlers) Allowlist(w http.ResponseWriter, r *http.Request) {
	switch r.Method {
	case http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]interface{}{"entries": h.Allow.Entries()})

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
		if err := h.Allow.Add(entry); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		log.Printf("allowlist: added %s", entry)
		writeJSON(w, http.StatusOK, map[string]string{"added": entry})

	case http.MethodDelete:
		entry := strings.ToLower(strings.TrimSpace(r.URL.Query().Get("entry")))
		if entry == "" {
			http.Error(w, "entry required", http.StatusBadRequest)
			return
		}
		removed, err := h.Allow.Remove(entry)
		if err != nil {
			log.Printf("warning: failed to save allowlist: %v", err)
		}
		if !removed {
			http.Error(w, "entry not found", http.StatusNotFound)
			return
		}
		log.Printf("allowlist: removed %s", entry)
		writeJSON(w, http.StatusOK, map[string]string{"removed": entry})

	default:
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
	}
}
