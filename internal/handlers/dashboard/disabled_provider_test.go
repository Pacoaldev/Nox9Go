package dashboard

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/go-chi/chi/v5"

	"nox9go/proxy/internal/providers"
)

// The dashboard must not create, validate or list connections for a disabled
// provider: the traffic it would carry is the reason it was disabled.
func TestHandleCreateConnection_RefusesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	for _, provider := range []string{"antigravity", "ag"} {
		t.Run(provider, func(t *testing.T) {
			// authType apikey with a key keeps the request otherwise valid, so
			// a 403 can only come from the disabled-provider gate.
			rec := postConnection(t, router, `{"provider":"`+provider+`","authType":"apikey","name":"AG","apiKey":"k"}`)
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
		})
	}
	conns, err := repo.GetProviderConnections("antigravity", false)
	if err != nil {
		t.Fatalf("read connections: %v", err)
	}
	if len(conns) != 0 {
		t.Fatalf("a disabled-provider connection was stored anyway: %d rows", len(conns))
	}
}

func TestHandleValidateProvider_RefusesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	router := setupTestRouter(repo)

	req := httptest.NewRequest(http.MethodPost, "/api/providers/validate",
		strings.NewReader(`{"provider":"antigravity","apiKey":"k"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

// A stored row for a retired provider still carries an access token. The quota
// read must refuse it before a fetcher or a token refresh spends that
// credential upstream.
func TestHandleGetConnectionUsage_RefusesDisabledProvider(t *testing.T) {
	repo := newUsageTestRepo(t)
	now := time.Now().UTC().Format(time.RFC3339)
	for _, provider := range []string{"antigravity", "ag"} {
		t.Run(provider, func(t *testing.T) {
			connID := "ag-conn-" + provider
			if _, err := repo.RawDB().Exec(
				`INSERT INTO providerConnections (id, provider, authType, isActive, data, createdAt, updatedAt)
				 VALUES (?, ?, 'oauth', 1, '{"accessToken":"tok","projectId":"p"}', ?, ?)`,
				connID, provider, now, now); err != nil {
				t.Fatalf("seed connection: %v", err)
			}
			h := NewDashboardHandler(repo)
			r := chi.NewRouter()
			r.Get("/api/usage/{connectionId}", h.HandleGetConnectionUsage)
			rec := httptest.NewRecorder()
			r.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/usage/"+connID, nil))
			if rec.Code != http.StatusForbidden {
				t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
			}
			if !strings.Contains(rec.Body.String(), providers.DisabledProviderMessage) {
				t.Errorf("body = %s, want %q", rec.Body.String(), providers.DisabledProviderMessage)
			}
		})
	}
}

// The usage page lists one row per connected provider; a disabled provider's
// stored rows must not be offered there.
func TestHandleGetUsageProviders_ExcludesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateProviderConnectionFull("ag-conn", "antigravity", "oauth", "AG", nil, `{}`); err != nil {
		t.Fatalf("seed antigravity connection: %v", err)
	}
	if err := repo.CreateProviderConnectionFull("oa-conn", "openai", "apikey", "OpenAI", nil, `{"apiKey":"k"}`); err != nil {
		t.Fatalf("seed openai connection: %v", err)
	}
	router := setupTestRouter(repo)

	req := httptest.NewRequest(http.MethodGet, "/api/usage/providers", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "antigravity") {
		t.Errorf("usage providers still lists the disabled provider: %s", body)
	}
	if !strings.Contains(body, "openai") {
		t.Errorf("usage providers dropped the healthy provider: %s", body)
	}
}

// The provider options the dashboard builds its picker from must not offer a
// disabled provider. Stored rows stay visible in /api/connections (the accounts
// page) so the operator can delete them — the same split Hidden providers use.
func TestHandleGetProvidersClient_ExcludesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateProviderConnectionFull("ag-conn", "antigravity", "oauth", "AG", nil, `{}`); err != nil {
		t.Fatalf("seed antigravity connection: %v", err)
	}
	if err := repo.CreateProviderConnectionFull("oa-conn", "openai", "apikey", "OpenAI", nil, `{"apiKey":"k"}`); err != nil {
		t.Fatalf("seed openai connection: %v", err)
	}
	h := NewDashboardHandler(repo)
	req := httptest.NewRequest(http.MethodGet, "/api/providers", nil)
	rec := httptest.NewRecorder()
	h.HandleGetProvidersClient(rec, req)
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}
	body := rec.Body.String()
	if strings.Contains(body, "antigravity") {
		t.Errorf("provider picker still offers the disabled provider: %s", body)
	}
	if !strings.Contains(body, "openai") {
		t.Errorf("provider picker dropped the healthy provider: %s", body)
	}
}

// Probing a stored disabled-provider connection would send its credentials
// upstream, exactly the traffic the block exists to stop.
func TestHandleTestConnection_RefusesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateProviderConnectionFull("ag-conn", "antigravity", "oauth", "AG", nil, `{}`); err != nil {
		t.Fatalf("seed antigravity connection: %v", err)
	}
	router := setupTestRouter(repo)

	req := httptest.NewRequest(http.MethodPost, "/api/connections/ag-conn/test", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}

// Model import for a stored connection follows the same refusal.
func TestHandleGetConnectionModels_RefusesDisabledProvider(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := repo.CreateProviderConnectionFull("ag-conn", "antigravity", "oauth", "AG", nil, `{}`); err != nil {
		t.Fatalf("seed antigravity connection: %v", err)
	}
	router := setupTestRouter(repo)

	req := httptest.NewRequest(http.MethodGet, "/api/providers/ag-conn/models", nil)
	rec := httptest.NewRecorder()
	router.ServeHTTP(rec, req)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("status = %d, want 403: %s", rec.Code, rec.Body.String())
	}
}
