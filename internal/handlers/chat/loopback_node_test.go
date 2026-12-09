package chat

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"nox9go/proxy/internal/db"
)

// A self-hosted OpenAI-compatible node (Unsloth Studio, LM Studio, llama.cpp)
// lives on the operator's own machine. The chat path used to authorize loopback
// only for providers the catalog marks LocalByDesign, so a custom node whose
// endpoint is 127.0.0.1 answered 502 "request to private/reserved IP blocked by
// SSRF protection" while the dashboard's own node validation reached it. The
// node is not a catalog provider, so the exception has to follow the endpoint.
func TestCustomNodeChatPermitsLoopbackUpstream(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")

	var gotPath string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusOK)
		w.Write([]byte(`{"id":"chat-1","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"local"},"finish_reason":"stop"}]}`))
	}))
	defer srv.Close()

	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	const nodeID = "openai-compatible-chat-unsloth"
	if _, err := database.Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES
		(?, 'openai-compatible', 'Unsloth Local', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		nodeID, `{"prefix":"unsloth","apiType":"chat","baseUrl":"`+srv.URL+`/v1"}`); err != nil {
		t.Fatalf("seed providerNode: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('customModels', ?, ?)`,
		nodeID+"|local-model|chat",
		`{"providerAlias":"`+nodeID+`","id":"local-model","type":"chat","name":"local-model"}`); err != nil {
		t.Fatalf("seed customModels: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-unsloth', ?, 'apikey', 'unsloth personal', 1, 1, '{"apiKey":"sk-unsloth-test","providerSpecificData":{"prefix":"unsloth"}}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		nodeID); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	handler := NewChatHandler(db.NewRepo(database))
	body := []byte(`{"model":"unsloth/local-model","messages":[{"role":"user","content":"hi"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 from a loopback custom node, got %d: %s", rec.Code, rec.Body.String())
	}
	if gotPath != "/v1/chat/completions" {
		t.Errorf("upstream received path %q, want /v1/chat/completions", gotPath)
	}
}

// The exception is scoped to loopback. A custom node pointing at RFC1918 space
// stays blocked, so the scoped fix cannot be mistaken for a general opening of
// the private-network guard.
func TestCustomNodeChatStillBlocksPrivateNetwork(t *testing.T) {
	t.Setenv("ALLOW_PRIVATE_NETWORKING", "false")

	database, cleanup := setupChatTestDB(t)
	defer cleanup()

	const nodeID = "openai-compatible-chat-lan"
	if _, err := database.Exec(`INSERT INTO providerNodes (id, type, name, data, createdAt, updatedAt) VALUES
		(?, 'openai-compatible', 'LAN Node', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		nodeID, `{"prefix":"lan","apiType":"chat","baseUrl":"http://192.168.1.10:11434/v1"}`); err != nil {
		t.Fatalf("seed providerNode: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO kv (scope, key, value) VALUES ('customModels', ?, ?)`,
		nodeID+"|lan-model|chat",
		`{"providerAlias":"`+nodeID+`","id":"lan-model","type":"chat","name":"lan-model"}`); err != nil {
		t.Fatalf("seed customModels: %v", err)
	}
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-lan', ?, 'apikey', 'lan node', 1, 1, '{"apiKey":"sk-lan-test","providerSpecificData":{"prefix":"lan"}}', '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		nodeID); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	handler := NewChatHandler(db.NewRepo(database))
	body := []byte(`{"model":"lan/lan-model","messages":[{"role":"user","content":"hi"}]}`)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()

	handler.HandleChatCompletions(rec, req)

	if rec.Code == http.StatusOK {
		t.Fatalf("a custom node on RFC1918 space must stay blocked, got 200: %s", rec.Body.String())
	}
	if !bytes.Contains(rec.Body.Bytes(), []byte("SSRF")) {
		t.Errorf("expected the SSRF guard to refuse the dial, got %d: %s", rec.Code, rec.Body.String())
	}
}
