package handlers

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"nox9go/proxy/internal/handlers/oauth"
)

// OAuth is how a banned-provider account would enter the gateway, so both the
// authorize and exchange routes of a disabled provider must answer 403 before
// the handler runs its flow.
func TestDisabledProviderGate(t *testing.T) {
	cases := []struct {
		provider string
		want     int
	}{
		{"antigravity", http.StatusForbidden},
		{"ag", http.StatusForbidden},
		{"openai", http.StatusOK},
		{"claude", http.StatusOK},
	}
	for _, tc := range cases {
		t.Run(tc.provider, func(t *testing.T) {
			reached := false
			handler := disabledProviderGate(tc.provider, func(w http.ResponseWriter, r *http.Request) {
				reached = true
				w.WriteHeader(http.StatusOK)
			})
			rec := httptest.NewRecorder()
			handler(rec, httptest.NewRequest(http.MethodGet, "/api/oauth/"+tc.provider+"/authorize", nil))
			if rec.Code != tc.want {
				t.Fatalf("status = %d, want %d: %s", rec.Code, tc.want, rec.Body.String())
			}
			if tc.want == http.StatusForbidden && reached {
				t.Error("the handler ran for a disabled provider")
			}
			if tc.want == http.StatusOK && !reached {
				t.Error("the gate blocked a healthy provider")
			}
		})
	}
}

// CLI token import is the other door into the same provider.
func TestHandleOAuthImport_RefusesDisabledProvider(t *testing.T) {
	handler := oauth.NewOAuthHandler(nil)
	req := httptest.NewRequest(http.MethodPost, "/api/oauth/antigravity/import", nil)
	req.SetPathValue("provider", "antigravity")
	rec := httptest.NewRecorder()
	handler.HandleOAuthImport(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}
