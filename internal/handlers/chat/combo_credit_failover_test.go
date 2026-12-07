package chat

import (
	"database/sql"
	json "encoding/json/v2"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"nox9go/proxy/internal/db"
)

// A credit arithmetic verdict some providers answer with HTTP 400 ("Account
// has insufficient credits") is a fact about the account's balance, not about
// the request: every other model served by that account hits the same wall.
// The 402 spelling of the same fact already fails over to the next combo
// member, so a 400 with the same body must behave the same way instead of
// ending the turn on the member that cannot pay.
//
// The phrases are matched with the SignalQuotaExceeded vocabulary
// (providers.IsQuotaExhaustedError) and never steal a genuine request-shape
// rejection or an auth failure: "invalid api key" stays terminal for the
// connection (no lock, no exclusion), exactly as it does today.

// creditExhaustBut records what the mock upstream saw: the caller asserts on
// the engine's own evidence (upstream.Last) instead of trusting the combo's
// bookkeeping.
type creditExhaustBut struct {
	mu    sync.Mutex
	keys  []string
	model []string
}

func (p *creditExhaustBut) record(key, model string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.keys = append(p.keys, key)
	p.model = append(p.model, model)
}

func (p *creditExhaustBut) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return len(p.keys)
}

func (p *creditExhaustBut) last() (key, model string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.keys[len(p.keys)-1], p.model[len(p.model)-1]
}

// setupCreditCombo boots a handler whose three-member combo walks three
// providers, each with exactly one connection. The connection named first
// (deepseek) refuses its model with firstStatus/firstBody; every other
// request succeeds. One connection per member pins the combo-advance axis:
// a second connection on the same provider would advance the account axis
// and never reach member 2.
func setupCreditCombo(t *testing.T, firstBody string, firstStatus int) (*ChatHandler, *db.Repo, *sql.DB, *creditExhaustBut, func()) {
	t.Helper()
	database, cleanupDB := setupChatTestDB(t)
	probe := &creditExhaustBut{}
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(readAll(r), &req)
		key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
		probe.record(key, req.Model)
		if key == "sk-out-of-credit" && req.Model == "deepseek-chat" {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(firstStatus)
			w.Write([]byte(firstBody))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write([]byte(fmt.Sprintf(`{"id":"chatcmpl-ok","object":"chat.completion","choices":[{"index":0,"message":{"role":"assistant","content":"served by %s"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":7}}`, req.Model)))
	}))

	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}

	type connFixture struct {
		id, provider, key string
	}
	for _, c := range []connFixture{
		{"conn-broke", "deepseek", "sk-out-of-credit"},
		{"conn-groq", "groq", "sk-groq-ok"},
		{"conn-qwen", "qwen", "sk-qwen-ok"},
	} {
		data, _ := json.Marshal(map[string]any{"apiKey": c.key, "baseUrl": upstream.URL})
		if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
			(?, ?, 'apikey', ?, 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
			c.id, c.provider, c.id, string(data)); err != nil {
			t.Fatalf("insert connection %s: %v", c.id, err)
		}
	}

	comboModels, _ := json.Marshal([]string{
		"deepseek/deepseek-chat",
		"groq/llama-3.3-70b-versatile",
		"qwen/qwen-max",
	})
	if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES
		('combo-credit', 'combo-credit', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(comboModels)); err != nil {
		t.Fatalf("insert combo: %v", err)
	}

	repo := db.NewRepo(database)
	cleanup := func() {
		upstream.Close()
		cleanupDB()
	}
	return NewChatHandler(repo), repo, database, probe, cleanup
}

// The contract: a 400 whose body classifies as insufficient-credit inside a
// three-member combo advances to the next combo member instead of ending the
// turn, and the failed member's connection is parked so the rest of the pass
// cannot re-dial an account that cannot pay.
func TestComboFailsOverPast400InsufficientCredits(t *testing.T) {
	insufficientBody := `{"error":{"message":"Your account has insufficient credits for this request. Please top up at https://example.com/pricing","code":"insufficient_credits"}}`
	handler, _, database, probe, cleanup := setupCreditCombo(t, insufficientBody, http.StatusBadRequest)
	defer cleanup()

	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"combo-credit","messages":[{"role":"user","content":"hi"}],"stream":false}`))
	rec := httptest.NewRecorder()
	handler.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (a spent credit balance must advance the combo, not end the turn); body: %s", rec.Code, rec.Body.String())
	}
	lastKey, lastModel := probe.last()
	if lastKey != "sk-groq-ok" {
		t.Errorf("upstream key for request %d = %q, want \"sk-groq-ok\" (request must continue on the next combo member's connection)", probe.count(), lastKey)
	}
	if lastModel != "llama-3.3-70b-versatile" {
		t.Errorf("upstream model for request %d = %q, want \"llama-3.3-70b-versatile\" (member 2, not the exhausted member)", probe.count(), lastModel)
	}

	// The error is recorded on the failed member's connection: the account
	// cannot pay, so the pass must not re-dial it.
	var rawData string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = 'conn-broke'`).Scan(&rawData); err != nil {
		t.Fatalf("read conn-broke: %v", err)
	}
	if _, ok := db.ConnectionCooldownUntil(rawData); !ok {
		t.Error("expected rateLimitedUntil to be recorded on the failed connection's account")
	}
}

// One member alone has nowhere to fail over to, so the turn must surface the
// upstream status it was already answering 402s with — not a 502 wrapper.
func TestComboSingleMemberSurfaces400InsufficientCredits(t *testing.T) {
	database, cleanupDB := setupChatTestDB(t)
	defer cleanupDB()
	probe := &creditExhaustBut{}
	insufficientBody := `{"error":{"message":"Your account has insufficient credits.","code":"insufficient_credits"}}`
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(readAll(r), &req)
		probe.record(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), req.Model)
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(http.StatusBadRequest)
		w.Write([]byte(insufficientBody))
	}))
	defer upstream.Close()

	if _, err := database.Exec(`DELETE FROM providerConnections`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}
	data, _ := json.Marshal(map[string]any{"apiKey": "sk-out-of-credit", "baseUrl": upstream.URL})
	if _, err := database.Exec(`INSERT INTO providerConnections (id, provider, authType, name, priority, isActive, data, createdAt, updatedAt) VALUES
		('conn-broke', 'deepseek', 'apikey', 'DeepSeek Broke', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(data)); err != nil {
		t.Fatalf("insert connection: %v", err)
	}
	comboModels, _ := json.Marshal([]string{"deepseek/deepseek-chat"})
	if _, err := database.Exec(`INSERT INTO combos (id, name, kind, models, createdAt, updatedAt) VALUES
		('combo-solo', 'combo-solo', 'fallback', ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(comboModels)); err != nil {
		t.Fatalf("insert combo: %v", err)
	}

	handler := NewChatHandler(db.NewRepo(database))
	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"combo-solo","messages":[{"role":"user","content":"hi"}],"stream":false}`))
	rec := httptest.NewRecorder()
	handler.HandleChatCompletions(rec, req)

	if rec.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, want 400 (a lone member's credit exhaustion surfaces the upstream verdict); body: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "insufficient credits") {
		t.Errorf("body = %s, want the upstream insufficient-credits message", rec.Body.String())
	}
}

// An auth failure keeps its existing semantics: the failed connection is
// neither parked nor excluded, and the combo still serves the turn from the
// next member without recording a cooldown on the broken credential (the
// connection walk itself goes terminal, exactly as before).
func TestCombo400InvalidAPIKeyStaysTerminalAndUnlocked(t *testing.T) {
	authBody := `{"error":{"message":"Invalid API key"}}`
	handler, _, database, probe, cleanup := setupCreditCombo(t, authBody, http.StatusBadRequest)
	defer cleanup()

	req := httptest.NewRequest("POST", "/v1/chat/completions",
		strings.NewReader(`{"model":"combo-credit","messages":[{"role":"user","content":"hi"}],"stream":false}`))
	rec := httptest.NewRecorder()
	handler.HandleChatCompletions(rec, req)

	// No lock was recorded on the failed connection: an "invalid api key" is
	// not a capacity fact and the class must stay untouched.
	var rawData string
	if err := database.QueryRow(`SELECT data FROM providerConnections WHERE id = 'conn-broke'`).Scan(&rawData); err != nil {
		t.Fatalf("read conn-broke: %v", err)
	}
	if _, ok := db.ConnectionCooldownUntil(rawData); ok {
		t.Error("expected no rateLimitedUntil on the auth-failed connection")
	}
	if probe.count() < 2 {
		t.Errorf("upstream calls = %d, want at least 2 (the walk went terminal on the auth error, not a lock-driven re-dial)", probe.count())
	}
	_ = rec
}
