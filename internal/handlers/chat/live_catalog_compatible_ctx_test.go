package chat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"

	"nox9go/proxy/internal/handlers/shared"
	"nox9go/proxy/internal/models"
	internalproxy "nox9go/proxy/internal/proxy"
)

// A self-hosted OpenAI-compatible node (llama-server under Unsloth Studio, LM
// Studio, llama.cpp) publishes model ids on `/v1/models` but says nothing about
// the context window it actually loaded. Without asking, the gateway falls back
// to the static 128k default and every client believes the model accepts four
// times what it does, so compaction never triggers before the upstream
// truncates the prompt.
//
// The node's own metadata endpoint is the only authority: llama.cpp and Unsloth
// Studio answer `GET /props` with `default_generation_settings.n_ctx`, LM Studio
// answers `GET /api/v0/models` with a per-model `max_context_length`.
func TestFetchCompatibleNodeModelsReadsLocalContextWindow(t *testing.T) {
	tests := []struct {
		name string
		// basePath is appended to the test server origin to form the node's
		// configured baseUrl, exactly as the dashboard stores what the operator
		// typed.
		basePath string
		// models is the `/v1/models` body the node serves.
		models string
		// metadata maps a path on the node origin to its body.
		metadata map[string]string
		want     map[string]int
	}{
		{
			name:     "llama.cpp props reports the loaded window for every model",
			basePath: "/v1",
			models:   `{"data":[{"id":"unsloth/Qwen3-4B-GGUF"}]}`,
			metadata: map[string]string{
				"/props": `{"default_generation_settings":{"n_ctx":8192},"total_slots":1}`,
			},
			want: map[string]int{"unsloth/Qwen3-4B-GGUF": 8192},
		},
		{
			name:     "top-level n_ctx is accepted too",
			basePath: "/v1",
			models:   `{"data":[{"id":"local-model"}]}`,
			metadata: map[string]string{
				"/props": `{"n_ctx":4096}`,
			},
			want: map[string]int{"local-model": 4096},
		},
		{
			name:     "lm studio reports a window per model",
			basePath: "/v1",
			models:   `{"data":[{"id":"qwen3-4b"},{"id":"gemma-3-1b"}]}`,
			metadata: map[string]string{
				"/api/v0/models": `{"data":[{"id":"qwen3-4b","max_context_length":32768},{"id":"gemma-3-1b","max_context_length":8192}]}`,
			},
			want: map[string]int{"qwen3-4b": 32768, "gemma-3-1b": 8192},
		},
		{
			name:     "an origin-only baseUrl still reaches the v1 catalogue",
			basePath: "",
			models:   `{"data":[{"id":"origin-model"}]}`,
			metadata: map[string]string{
				"/props": `{"default_generation_settings":{"n_ctx":2048}}`,
			},
			want: map[string]int{"origin-model": 2048},
		},
		{
			name:     "a node with no metadata endpoint keeps the id only",
			basePath: "/v1",
			models:   `{"data":[{"id":"remote-model"}]}`,
			metadata: map[string]string{},
			want:     map[string]int{"remote-model": 0},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Header.Get("Authorization") != "Bearer sk-node" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.URL.Path == "/v1/models" || r.URL.Path == "/models" {
					w.Write([]byte(tt.models))
					return
				}
				body, ok := tt.metadata[r.URL.Path]
				if !ok {
					w.WriteHeader(http.StatusNotFound)
					return
				}
				w.Write([]byte(body))
			}))
			defer srv.Close()

			h := &ChatHandler{Client: srv.Client()}
			conn := &models.ProviderConnection{ID: "conn-ctx-" + tt.name, Provider: "openai-compatible-ctx", IsActive: 1}
			connData := &shared.ConnectionData{
				APIKey:               "sk-node",
				ProviderSpecificData: map[string]any{"baseUrl": srv.URL + tt.basePath},
			}

			got := h.fetchCompatibleNodeModels(context.Background(), conn, connData, "openai-compatible-ctx")
			if len(got) != len(tt.want) {
				t.Fatalf("got %d models (%v), want %d", len(got), idsOf(got), len(tt.want))
			}
			for _, model := range got {
				wantCtx, ok := tt.want[model.ID]
				if !ok {
					t.Fatalf("unexpected model %q in %v", model.ID, idsOf(got))
				}
				if model.ContextLength != wantCtx {
					t.Errorf("%s: ContextLength = %d, want %d", model.ID, model.ContextLength, wantCtx)
				}
				// Only a number read from the node itself may outrank the
				// static table; a guessed default must not claim authority.
				if wantAuth := wantCtx > 0; model.LimitsAuthoritative != wantAuth {
					t.Errorf("%s: LimitsAuthoritative = %v, want %v", model.ID, model.LimitsAuthoritative, wantAuth)
				}
			}
		})
	}
}

// The operator types whatever the node's own docs show: an API root, a full chat
// route, or (Unsloth Studio) the root plus `/v1`. Asking for the base URL itself
// returns 404 on every real node, so the listing route is derived rather than
// assumed.
func TestCompatibleModelsURL(t *testing.T) {
	tests := []struct {
		name    string
		baseURL string
		want    string
	}{
		{name: "versioned API root", baseURL: "http://127.0.0.1:8888/v1", want: "http://127.0.0.1:8888/v1/models"},
		{name: "origin only", baseURL: "http://127.0.0.1:8888", want: "http://127.0.0.1:8888/models"},
		{name: "full chat route", baseURL: "http://127.0.0.1:8888/v1/chat/completions", want: "http://127.0.0.1:8888/v1/models"},
		{name: "trailing slash is ignored", baseURL: "http://127.0.0.1:8888/v1/", want: "http://127.0.0.1:8888/v1/models"},
		{name: "already a models route", baseURL: "http://127.0.0.1:8888/v1/models", want: "http://127.0.0.1:8888/v1/models"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := compatibleModelsURL(tt.baseURL); got != tt.want {
				t.Errorf("compatibleModelsURL(%q) = %q, want %q", tt.baseURL, got, tt.want)
			}
		})
	}
}

// llama.cpp serves `/props` at the server root, not under `/v1`, so a baseUrl
// carrying the version prefix must still resolve the metadata route.
func TestOriginOf(t *testing.T) {
	tests := []struct {
		baseURL string
		want    string
	}{
		{"http://127.0.0.1:8888/v1", "http://127.0.0.1:8888"},
		{"http://127.0.0.1:8888", "http://127.0.0.1:8888"},
		{"http://127.0.0.1:8888/v1/", "http://127.0.0.1:8888"},
		{"https://node.example.com/api/v1", "https://node.example.com"},
	}
	for _, tt := range tests {
		t.Run(tt.baseURL, func(t *testing.T) {
			if got := originOf(tt.baseURL); got != tt.want {
				t.Errorf("originOf(%q) = %q, want %q", tt.baseURL, got, tt.want)
			}
		})
	}
}

// The catalogue client carries the SSRF guard, and the guard refuses loopback
// unless the request context authorizes it. The inference path authorizes the
// same destination by endpoint (proxy.IsLoopbackURL); the catalogue path did
// not, so every listing request to a local node was refused before it dialled —
// with a plain client the unit tests above never see it, because their client
// has no guard at all. This test wires the real transport so the refusal would
// be real.
func TestFetchCompatibleNodeModelsReachesLoopbackThroughSSRFGuard(t *testing.T) {
	// TestMain opens private networking for the whole package so the handler
	// tests can reach their own httptest servers; closing it here is what makes
	// the guard real, and it is the state a live gateway runs in.
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Write([]byte(`{"data":[{"id":"loopback-model"}]}`))
		case "/props":
			w.Write([]byte(`{"default_generation_settings":{"n_ctx":28672}}`))
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	guarded := internalproxy.NewSafeTransport()
	h := &ChatHandler{Client: &http.Client{Transport: guarded}}
	conn := &models.ProviderConnection{ID: "conn-loopback-guard", Provider: "openai-compatible-guard", IsActive: 1}
	connData := &shared.ConnectionData{
		APIKey:               "sk-node",
		ProviderSpecificData: map[string]any{"baseUrl": srv.URL + "/v1"},
	}

	got := h.fetchCompatibleNodeModels(context.Background(), conn, connData, "openai-compatible-guard")
	if len(got) != 1 || got[0].ID != "loopback-model" {
		t.Fatalf("got %v, want the loopback node's catalogue — the SSRF guard refused the dial", idsOf(got))
	}
	if got[0].ContextLength != 28672 {
		t.Errorf("ContextLength = %d, want 28672 from /props", got[0].ContextLength)
	}
}

// The listing route for an Anthropic-compatible node is derived from its own
// contract: `/v1/messages` and `/v1/messages/models` both list from
// `/v1/models`. `fetchCompatibleNodeModels` was refactored to build a shared
// modelsURL, and this pins that the Anthropic branch kept its own rule — it must
// not be routed through the OpenAI derivation, which would leave `/messages` in
// the path and 404. Anthropic nodes are also never asked for a local window:
// `/props` and `/api/v0/models` are llama.cpp and LM Studio routes.
func TestFetchCompatibleNodeModelsAnthropicListingRoute(t *testing.T) {
	tests := []struct {
		name     string
		basePath string
	}{
		{name: "messages route", basePath: "/v1/messages"},
		{name: "messages models route", basePath: "/v1/messages/models"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotPaths []string
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				gotPaths = append(gotPaths, r.URL.Path)
				if r.Header.Get("x-api-key") != "sk-ant" || r.Header.Get("anthropic-version") != "2023-06-01" {
					w.WriteHeader(http.StatusUnauthorized)
					return
				}
				if r.URL.Path == "/v1/models" {
					w.Write([]byte(`{"data":[{"id":"claude-local"}]}`))
					return
				}
				w.WriteHeader(http.StatusNotFound)
			}))
			defer srv.Close()

			h := &ChatHandler{Client: srv.Client()}
			conn := &models.ProviderConnection{ID: "conn-anthropic-" + tt.name, Provider: "anthropic-compatible-x", IsActive: 1}
			connData := &shared.ConnectionData{
				APIKey:               "sk-ant",
				ProviderSpecificData: map[string]any{"baseUrl": srv.URL + tt.basePath},
			}

			got := h.fetchCompatibleNodeModels(context.Background(), conn, connData, "anthropic-compatible-x")
			if len(got) != 1 || got[0].ID != "claude-local" {
				t.Fatalf("got %v, want [claude-local]", idsOf(got))
			}
			for _, path := range gotPaths {
				if path != "/v1/models" {
					t.Errorf("requested %q; an Anthropic-compatible node must be listed from /v1/models only", path)
				}
			}
		})
	}
}

// Authorizing loopback must not authorize anything else. A local node is the
// operator's, but its answer is not: a redirect it returns is followed by the
// same client, on a context that still carries the authorization. The dialer's
// loopback branch is what the flag opens, so a hop to a private or metadata
// address stays refused — this pins that the exception cannot travel.
func TestCompatibleNodeLoopbackAuthorizationDoesNotFollowARedirect(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "http://169.254.169.254/latest/meta-data/", http.StatusFound)
	}))
	defer srv.Close()

	h := &ChatHandler{
		Client: &http.Client{
			Transport:     internalproxy.NewSafeTransport(),
			CheckRedirect: internalproxy.SafeRedirectPolicy,
		},
	}
	if _, ok := h.getNodeJSON(context.Background(), srv.URL+"/v1/models", map[string]string{"Authorization": "Bearer sk-node"}); ok {
		t.Fatal("a redirect from the node reached the cloud metadata address")
	}
}
