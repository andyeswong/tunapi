package handlers

import (
	"net"
	"net/http"
	"strings"

	"tunapi/internal/proxy"
	"tunapi/pkg/types"
)

// Proxy is the catch-all handler: it resolves the request's subdomain to a route
// and serves it in direct or agent mode. It is registered at "/" and only the
// management API paths take precedence.
func (h *Handlers) Proxy(w http.ResponseWriter, req *http.Request) {
	host := req.Host
	if hh, _, err := net.SplitHostPort(host); err == nil {
		host = hh
	}
	host = strings.ToLower(strings.TrimSpace(host))

	suffix := "." + h.Cfg.BaseDomain
	if !strings.HasSuffix(host, suffix) {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}
	subdomain := strings.TrimSuffix(host, suffix)
	if subdomain == "" || strings.Contains(subdomain, ".") {
		http.Error(w, "not found", http.StatusNotFound)
		return
	}

	route, ok := h.Routes.Find(subdomain)
	if !ok {
		http.Error(w, "route not found: "+subdomain, http.StatusNotFound)
		return
	}

	if route.Mode == types.ModeAgent {
		h.Hub.RouteHTTPViaAgent(route.AgentID, route.LocalPort, req.Method, req.URL.Path, dumpHeaders(req), nil, w)
		return
	}

	proxy.ServeDirect(w, req, subdomain, route.Target, route.Port)
}

func dumpHeaders(req *http.Request) map[string]string {
	out := make(map[string]string)
	for k, v := range req.Header {
		if len(v) > 0 {
			out[k] = v[0]
		}
	}
	out["Host"] = req.Host
	return out
}
