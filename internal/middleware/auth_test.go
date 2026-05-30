package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestRequireSecret(t *testing.T) {
	auth := RequireSecret("s3cret")
	ok := false
	guarded := auth(func(w http.ResponseWriter, r *http.Request) {
		ok = true
		w.WriteHeader(http.StatusOK)
	})

	cases := []struct {
		name       string
		header     string
		query      string
		wantStatus int
		wantCalled bool
	}{
		{"valid header", "s3cret", "", http.StatusOK, true},
		{"valid query", "", "s3cret", http.StatusOK, true},
		{"wrong secret", "nope", "", http.StatusUnauthorized, false},
		{"missing secret", "", "", http.StatusUnauthorized, false},
	}

	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok = false
			url := "/"
			if c.query != "" {
				url += "?secret=" + c.query
			}
			req := httptest.NewRequest(http.MethodPost, url, nil)
			if c.header != "" {
				req.Header.Set("X-Secret", c.header)
			}
			rec := httptest.NewRecorder()
			guarded(rec, req)
			if rec.Code != c.wantStatus {
				t.Errorf("status = %d, want %d", rec.Code, c.wantStatus)
			}
			if ok != c.wantCalled {
				t.Errorf("handler called = %v, want %v", ok, c.wantCalled)
			}
		})
	}
}
