// Package middleware holds HTTP middleware for the TunAPI server.
package middleware

import "net/http"

// RequireSecret returns middleware that rejects requests lacking the correct
// shared secret. The secret may be supplied via the X-Secret header or a
// ?secret= query parameter (matching the legacy behaviour of checkSecret).
func RequireSecret(secret string) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			got := r.Header.Get("X-Secret")
			if got == "" {
				got = r.URL.Query().Get("secret")
			}
			if got != secret {
				http.Error(w, "unauthorized", http.StatusUnauthorized)
				return
			}
			next(w, r)
		}
	}
}
