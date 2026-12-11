package dashboard

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/go-chi/chi/v5"
)

// A NoAuth provider has no stored credential by design: the dashboard never
// creates a connection row for it, and writeConnectionModels used to answer
// "no API key configured" for exactly those providers, so Import from /models
// and Check Latest Models could never work on OpenCode Free (opencode) even
// though its catalogue endpoint answers without any credential. The virtual
// credential the registry already carries ("public") must be used instead.
// The catalogue is reached the same way the dashboard imports with: the
// provider spelling itself resolves through HandleGetConnectionModels.
func TestConnectionModels_NoAuthProviderUsesVirtualCredential(t *testing.T) {
	origProbe := validateProbeDo
	defer func() { validateProbeDo = origProbe }()

	var gotURL, gotAuth string
	validateProbeDo = func(_ context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		gotURL, gotAuth = rawURL, headers["Authorization"]
		return http.StatusOK, []byte(`{"data":[{"id":"big-pickle"},{"id":"mimo-v2.6-flash-free"}]}`), nil
	}

	repo, cleanup := setupTestDB(t)
	defer cleanup()

	h := NewDashboardHandler(repo)
	r := chi.NewRouter()
	r.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)

	// The dashboard sends the provider spelling, not a connection id: a noAuth
	// provider has no row to point at.
	req := httptest.NewRequest(http.MethodGet, "/api/providers/opencode/models", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if gotURL != "https://opencode.ai/zen/v1/models" {
		t.Errorf("expected the opencode catalogue URL, got %q (status %d, body %s)", gotURL, rec.Code, rec.Body.String())
	}
	if gotAuth != "Bearer public" {
		t.Errorf("expected the NoAuth virtual credential Bearer public, got %q", gotAuth)
	}
	if rec.Code != http.StatusOK {
		t.Errorf("expected status 200, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}

// A keyed provider that has a catalogue endpoint still refuses an empty
// credential: its registry entry keeps NoAuth false on purpose, so a missing
// key must not silently become "public" there. opencode-go carries a
// modelsListURL and NoAuth stays false.
func TestConnectionModels_KeyedProviderStillRefusesEmptyCredential(t *testing.T) {
	origProbe := validateProbeDo
	defer func() { validateProbeDo = origProbe }()

	called := false
	validateProbeDo = func(_ context.Context, method, rawURL string, headers map[string]string, body []byte) (int, []byte, error) {
		called = true
		return http.StatusOK, []byte(`{"data":[]}`), nil
	}

	repo, cleanup := setupTestDB(t)
	defer cleanup()

	connID := "conn-zen-nokey"
	if _, err := repo.RawDB().Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		(?, 'opencode-go', 'apikey', 'Zen', 1, 1, '{}', '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`, connID); err != nil {
		t.Fatalf("failed to seed connection: %v", err)
	}

	h := NewDashboardHandler(repo)
	r := chi.NewRouter()
	r.Get("/api/providers/{id}/models", h.HandleGetConnectionModels)

	req := httptest.NewRequest(http.MethodGet, "/api/providers/"+connID+"/models", nil)
	rec := httptest.NewRecorder()
	r.ServeHTTP(rec, req)

	if called {
		t.Error("a keyed provider must not dial upstream without a credential")
	}
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("expected 401 for a keyed provider with no key, got %d (body: %s)", rec.Code, rec.Body.String())
	}
}
