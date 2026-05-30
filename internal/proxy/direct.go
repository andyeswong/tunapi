// Package proxy implements direct-mode proxying: forwarding a request straight
// to a target IP:port via a single-host reverse proxy.
package proxy

import (
	"fmt"
	"log"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"time"
)

var transport = &http.Transport{
	Proxy:                 http.ProxyFromEnvironment,
	DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
	MaxIdleConns:          100,
	IdleConnTimeout:       90 * time.Second,
	TLSHandshakeTimeout:   10 * time.Second,
	ExpectContinueTimeout: 1 * time.Second,
	ResponseHeaderTimeout: 30 * time.Second,
}

// ServeDirect proxies req to target:port over HTTP and writes the response to w.
// subdomain is used only for logging.
func ServeDirect(w http.ResponseWriter, req *http.Request, subdomain, target string, port int) {
	upstream := fmt.Sprintf("http://%s:%d", target, port)
	proxyURL, err := url.Parse(upstream)
	if err != nil {
		http.Error(w, "invalid target", http.StatusBadGateway)
		return
	}

	rp := httputil.NewSingleHostReverseProxy(proxyURL)
	rp.Transport = transport
	rp.ErrorHandler = func(rw http.ResponseWriter, _ *http.Request, err error) {
		log.Printf("proxy error %s -> %s: %v", subdomain, upstream, err)
		http.Error(rw, "bad gateway", http.StatusBadGateway)
	}

	req.URL.Host = proxyURL.Host
	req.URL.Scheme = proxyURL.Scheme
	req.Host = proxyURL.Host

	log.Printf("proxying %s -> %s%s", subdomain, upstream, req.URL.Path)
	rp.ServeHTTP(w, req)
}
