package chat

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"nox9go/proxy/internal/db"
)

// TestHandleChatCompletions_RedirectRefusalDoesNotLeakTheQueryString is the
// end-to-end pin for a leak the unit test alone cannot see.
//
// The redirect policy refuses the hop and names only hosts, but net/http wraps
// that refusal in a *url.Error that carries the whole target URL. The handler
// writes that error into the 502 body, so a key the caller put in a query
// parameter would reach the dashboard and the log. The redaction lives at the
// response boundary (handlerutil.SanitizedUpstreamError) for exactly that reason:
// the policy never sees the wrapper.
func TestHandleChatCompletions_RedirectRefusalDoesNotLeakTheQueryString(t *testing.T) {
	database, cleanup := setupChatTestDB(t)
	defer cleanup()
	// A seeded row has no baseUrl, so it would resolve to the real provider URL
	// and the test would leave the machine.
	if _, err := database.Exec(`DELETE FROM providerConnections WHERE id IN ('conn-1', 'conn-2')`); err != nil {
		t.Fatalf("clear seeded connections: %v", err)
	}

	const secret = "sk-query-SECRET"
	var targetHits int32
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&targetHits, 1)
		w.WriteHeader(http.StatusOK)
	}))
	defer target.Close()

	source := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, target.URL+"/v1/chat/completions?key="+secret+"&alt=sse", http.StatusTemporaryRedirect)
	}))
	defer source.Close()

	data, _ := json.Marshal(map[string]any{
		"apiKey":  "sk-connection-key",
		"baseUrl": source.URL + "/v1/chat/completions",
	})
	if _, err := database.Exec(`INSERT INTO providerConnections
		(id, provider, authType, name, priority, isActive, data, createdAt, updatedAt)
		VALUES ('conn-redirect', 'deepseek', 'apikey', 'Redirecting DeepSeek', 0, 1, ?, '2026-07-18T00:00:00Z', '2026-07-18T00:00:00Z')`,
		string(data)); err != nil {
		t.Fatalf("seed connection: %v", err)
	}

	handler := NewChatHandler(db.NewRepo(database))
	reqBody := `{"model":"deepseek/deepseek-chat","messages":[{"role":"user","content":"hello"}],"stream":false}`
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/completions", strings.NewReader(reqBody))
	rec := httptest.NewRecorder()
	handler.HandleChatCompletions(rec, req)

	body := rec.Body.String()
	if hits := atomic.LoadInt32(&targetHits); hits != 0 {
		t.Errorf("the redirect target received %d request(s); the hop must be refused before it is sent", hits)
	}
	if rec.Code != http.StatusBadGateway {
		t.Fatalf("status = %d, want 502 (body: %s)", rec.Code, body)
	}
	if strings.Contains(body, secret) {
		t.Errorf("the 502 body echoes the redirect target query string: %s", body)
	}
	if !strings.Contains(body, "upstream error") {
		t.Errorf("the 502 body lost the upstream error entirely, so the operator cannot diagnose it: %s", body)
	}

	// The persisted request-detail row is the third surface that carries error
	// text (LogFailure stores it). Nothing about a query parameter may reach it
	// either.
	rows, err := database.Query(`SELECT data FROM requestDetails`)
	if err != nil {
		t.Fatalf("query requestDetails: %v", err)
	}
	defer rows.Close()
	persisted := 0
	for rows.Next() {
		var blob string
		if err := rows.Scan(&blob); err != nil {
			t.Fatalf("scan: %v", err)
		}
		persisted++
		if strings.Contains(blob, secret) {
			t.Errorf("the persisted requestDetail row echoes the redirect target query string: %s", blob)
		}
	}
	if err := rows.Err(); err != nil {
		t.Fatalf("iterate requestDetails: %v", err)
	}
	if persisted == 0 {
		// Recorded, not asserted: this path may not persist a detail row at all,
		// and a silent zero would read like coverage that does not exist.
		t.Logf("no requestDetails row was persisted, so the persistence surface was not exercised")
	}
}
