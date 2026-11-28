package media

import (
	"database/sql"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/providers"
)

// Brave serves its web search as a GET whose term travels in `q`. The gateway
// body carries `query` plus its own field names, so forwarding the JSON verbatim
// makes Brave answer 422 ("Field required: query, q"). Issue #1561.
func TestHandleSearch_BraveSendsTermAsQueryParam(t *testing.T) {
	var gotMethod, gotRawQuery, gotBody, gotToken string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod = r.Method
		gotRawQuery = r.URL.RawQuery
		gotToken = r.Header.Get("X-Subscription-Token")
		body, _ := io.ReadAll(r.Body)
		gotBody = string(body)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"web":{"results":[{"title":"Go","url":"https://go.dev"}]}}`))
	}))
	defer upstream.Close()

	database, cleanup := setupMultimodalTestDB(t)
	defer cleanup()
	seedBraveConn(t, database, upstream.URL)

	handler := newTestMediaHandler(db.NewRepo(database))
	body := `{"model":"brave","query":"golang","max_results":5,"country":"US","language":"es"}`
	req := httptest.NewRequest("POST", "/v1/search", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleSearch(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotMethod != http.MethodGet {
		t.Errorf("Brave search must be sent as GET, got %s", gotMethod)
	}
	if gotBody != "" {
		t.Errorf("a GET search must carry no body, got %q", gotBody)
	}
	if gotToken != "brave-token-123" {
		t.Errorf("expected X-Subscription-Token brave-token-123, got %q", gotToken)
	}
	q, err := url.ParseQuery(gotRawQuery)
	if err != nil {
		t.Fatalf("parse upstream query: %v", err)
	}
	for param, want := range map[string]string{
		"q":           "golang",
		"count":       "5",
		"country":     "US",
		"search_lang": "es",
	} {
		if got := q.Get(param); got != want {
			t.Errorf("query parameter %s = %q, want %q (raw query %q)", param, got, want, gotRawQuery)
		}
	}
}

func TestSearchRequestTarget(t *testing.T) {
	brave := providers.KnownProviders["brave-search"]
	exa := providers.KnownProviders["exa"]

	tests := []struct {
		name       string
		cfg        *providers.ProviderConfig
		endpoint   string
		method     string
		body       string
		wantMethod string
		wantURL    string
		wantBody   string
	}{
		{
			name:       "brave turns the body into query parameters",
			cfg:        &brave,
			endpoint:   "/v1/search",
			method:     http.MethodPost,
			body:       `{"query":"go lang","max_results":10}`,
			wantMethod: http.MethodGet,
			wantURL:    "https://api.search.brave.com/res/v1/web/search?count=10&q=go+lang",
			wantBody:   "",
		},
		{
			name:       "brave without a term sends no fabricated parameter",
			cfg:        &brave,
			endpoint:   "/v1/search",
			method:     http.MethodPost,
			body:       `{"max_results":10}`,
			wantMethod: http.MethodGet,
			wantURL:    "https://api.search.brave.com/res/v1/web/search?count=10",
			wantBody:   "",
		},
		{
			name:       "a POST search keeps its body untouched",
			cfg:        &exa,
			endpoint:   "/v1/search",
			method:     http.MethodPost,
			body:       `{"query":"go lang"}`,
			wantMethod: http.MethodPost,
			wantURL:    "https://api.exa.ai/search",
			wantBody:   `{"query":"go lang"}`,
		},
		{
			name:       "another endpoint is not a search",
			cfg:        &brave,
			endpoint:   "/v1/embeddings",
			method:     http.MethodPost,
			body:       `{"query":"go lang"}`,
			wantMethod: http.MethodPost,
			wantURL:    "https://api.search.brave.com/res/v1/web/search",
			wantBody:   `{"query":"go lang"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotURL, gotMethod, gotBody := searchRequestTarget(tt.cfg, tt.endpoint, tt.cfg.BaseURL, tt.method, []byte(tt.body))
			if gotMethod != tt.wantMethod {
				t.Errorf("method = %s, want %s", gotMethod, tt.wantMethod)
			}
			if gotURL != tt.wantURL {
				t.Errorf("url = %q, want %q", gotURL, tt.wantURL)
			}
			if string(gotBody) != tt.wantBody {
				t.Errorf("body = %q, want %q", string(gotBody), tt.wantBody)
			}
		})
	}
}

func TestMediaTargetURL_BraveSearchUsesRegistryEndpoint(t *testing.T) {
	cfg := providers.KnownProviders["brave-search"]
	got := mediaTargetURL(&cfg, nil, "/v1/search")
	if got != "https://api.search.brave.com/res/v1/web/search" {
		t.Errorf("brave /v1/search target = %q, want the registry search endpoint", got)
	}
}

func seedBraveConn(t *testing.T, database *sql.DB, baseURL string) {
	t.Helper()
	connData, err := json.Marshal(map[string]any{
		"apiKey":  "brave-token-123",
		"baseUrl": baseURL,
	})
	if err != nil {
		t.Fatalf("marshal connection: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-brave-1', 'brave-search', 'apikey', 'Brave Dev', 1, 1, ?, '2026-11-29T00:00:00Z', '2026-11-29T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed brave connection: %v", err)
	}
}
