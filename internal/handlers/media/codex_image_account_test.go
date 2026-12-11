package media

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/providers"
)

// codexAccountHeaderUpstream records the header each attempt carries and
// answers the way the endpoint it was asked for would.
type codexAccountHeaderUpstream struct {
	server  *httptest.Server
	mu      sync.Mutex
	paths   []string
	headers []http.Header
	answer  func(w http.ResponseWriter, r *http.Request)
}

func newCodexAccountHeaderUpstream(t *testing.T, answer func(w http.ResponseWriter, r *http.Request)) *codexAccountHeaderUpstream {
	t.Helper()
	up := &codexAccountHeaderUpstream{answer: answer}
	up.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		up.mu.Lock()
		up.paths = append(up.paths, r.URL.Path)
		up.headers = append(up.headers, r.Header.Clone())
		up.mu.Unlock()
		up.answer(w, r)
	}))
	t.Cleanup(up.server.Close)
	return up
}

func (up *codexAccountHeaderUpstream) seen() ([]string, []http.Header) {
	up.mu.Lock()
	defer up.mu.Unlock()
	return append([]string(nil), up.paths...), append([]http.Header(nil), up.headers...)
}

// newCodexImageAccountHandler seeds the codex connection the way the OAuth flow
// stores it: the ChatGPT account id travels in providerSpecificData, and the
// backend rejects any call that does not repeat it in chatgpt-account-id
// (internal/handlers/oauth/codex_account.go).
func newCodexImageAccountHandler(t *testing.T, accountID string) *MediaHandler {
	t.Helper()
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	connData, err := json.Marshal(map[string]any{
		"apiKey":               "sk-codex-TEST",
		"providerSpecificData": map[string]any{"chatgptAccountId": accountID},
	})
	if err != nil {
		t.Fatalf("marshal conn data: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-codex-acct', 'codex', 'apikey', 'Codex Account Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	return newTestMediaHandler(db.NewRepo(database))
}


func newCodexImageAccountHandlerWithPlan(t *testing.T, accountID, planType string) *MediaHandler {
	t.Helper()
	database, cleanup := setupMultimodalTestDB(t)
	t.Cleanup(cleanup)
	connData, err := json.Marshal(map[string]any{
		"apiKey": "sk-codex-TEST",
		"providerSpecificData": map[string]any{
			"chatgptAccountId": accountID,
			"chatgptPlanType":  planType,
		},
	})
	if err != nil {
		t.Fatalf("marshal conn data: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-codex-plan', 'codex', 'apikey', 'Codex Plan Test', 1, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`, string(connData)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}
	return newTestMediaHandler(db.NewRepo(database))
}

// The native Images endpoint answers 403 for a call without the account id, so

// the header is not cosmetic on this path either.
func TestHandleImages_Codex_NativeSendsChatGPTAccountID(t *testing.T) {
	up := newCodexAccountHeaderUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"aW1hZ2U="}]}`))
	})
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler := newCodexImageAccountHandler(t, "acct-1")

	req := httptest.NewRequest("POST", "/v1/images/generations",
		strings.NewReader(`{"model":"codex/gpt-image-1.5","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from the native path, got %d: %s", rec.Code, rec.Body.String())
	}
	paths, headers := up.seen()
	if len(headers) != 1 {
		t.Fatalf("upstream calls = %d, want the single native send", len(headers))
	}
	if !strings.HasSuffix(paths[0], "/images/generations") {
		t.Errorf("path = %q, want the native Images endpoint", paths[0])
	}
	if got := headers[0].Get("chatgpt-account-id"); got != "acct-1" {
		t.Errorf("chatgpt-account-id = %q, want acct-1", got)
	}
}

// The Responses path needs the same header: a request that carries the tool but
// no account id authorizes and then fails upstream.
func TestHandleImages_Codex_ResponsesSendsChatGPTAccountID(t *testing.T) {
	up := newCodexAccountHeaderUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"error":{"message":"boom"}}`)
	})
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler := newCodexImageAccountHandler(t, "acct-1")

	// size forces the Responses path, which is where the tool-hosted request
	// travels when the native endpoint cannot honour the caller's controls.
	req := httptest.NewRequest("POST", "/v1/images/generations",
		strings.NewReader(`{"model":"codex/gpt-image-1.5","prompt":"a red fox","size":"1024x1024"}`))
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	paths, headers := up.seen()
	if len(headers) == 0 {
		t.Fatalf("no upstream call recorded: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.HasSuffix(paths[0], "/responses") {
		t.Fatalf("path = %q, want the Responses endpoint", paths[0])
	}
	if got := headers[0].Get("chatgpt-account-id"); got != "acct-1" {
		t.Errorf("chatgpt-account-id = %q, want acct-1", got)
	}
}

// A connection stored without the account id must not gain an empty header:
// sending it blank would replace the backend's own resolution with nothing.
func TestCodexAccountIDEmptyWhenNotStored(t *testing.T) {
	if got := codexAccountID(nil); got != "" {
		t.Errorf("codexAccountID(nil) = %q, want empty", got)
	}
}
// A ChatGPT Free account has the image_generation tool stripped server-side, so
// dialing it can only end in 400 "Tool choice 'image_generation' not found".
// Upstream skips the credential in selection; this lane skips it per attempt and
// lets the rotation reach an account that can answer.
func TestHandleImages_Codex_FreePlanNeverCallsUpstream(t *testing.T) {
	up := newCodexAccountHeaderUpstream(t, func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"created":1,"data":[{"b64_json":"aW1hZ2U="}]}`))
	})
	overrideCodexProvider(t, providers.ProviderConfig{
		BaseURL:    up.server.URL + "/backend-api/codex/responses",
		AuthHeader: "Authorization",
		AuthScheme: "bearer",
	})
	handler := newCodexImageAccountHandlerWithPlan(t, "acct-1", "free")

	req := httptest.NewRequest("POST", "/v1/images/generations",
		strings.NewReader(`{"model":"codex/gpt-image-1.5","prompt":"a red fox"}`))
	rec := httptest.NewRecorder()
	handler.HandleImages(rec, req)

	paths, _ := up.seen()
	if len(paths) != 0 {
		t.Fatalf("upstream calls = %d (%v), want none for a Free account", len(paths), paths)
	}
	if rec.Code == http.StatusOK {
		t.Fatalf("Free plan answered 200: %s", rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "ChatGPT Free") {
		t.Errorf("body does not name the plan gate: %s", rec.Body.String())
	}
}
