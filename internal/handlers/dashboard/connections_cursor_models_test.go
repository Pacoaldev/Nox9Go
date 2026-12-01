package dashboard

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
)

// seedCursorConnection inserts a Cursor connection carrying an API key, the
// shape the dashboard writes when the operator pastes one.
func seedCursorConnection(t *testing.T, db *sql.DB, key string) string {
	t.Helper()
	id := "c-cursor"
	data := `{"apiKey":"` + key + `"}`
	if _, err := db.Exec(
		`INSERT INTO providerConnections (id, provider, authType, name, data, createdAt, updatedAt)
		 VALUES (?, 'cursor', 'apikey', 'test', ?, '2026-01-01T00:00:00Z', '2026-01-01T00:00:00Z')`,
		id, data,
	); err != nil {
		t.Fatalf("seed cursor connection: %v", err)
	}
	return id
}

// TestConnectionModelsCursorListsTheLiveCatalogue pins what "Sync Models" needs:
// the Cloud Agents catalogue answers {"items":[…]} and its ids reach the
// dashboard in the shared {id,name} shape.
func TestConnectionModelsCursorListsTheLiveCatalogue(t *testing.T) {
	original := validateProbeDo
	t.Cleanup(func() { validateProbeDo = original })

	repo, cleanup := setupTestDB(t)
	defer cleanup()
	id := seedCursorConnection(t, repo.RawDB(), "grok_test_key")

	var gotURL string
	var gotHeaders map[string]string
	validateProbeDo = func(_ context.Context, method, url string, headers map[string]string, _ []byte) (int, []byte, error) {
		if method != http.MethodGet {
			t.Errorf("method = %s, want GET", method)
		}
		gotURL = url
		gotHeaders = headers
		return http.StatusOK, []byte(`{"items":[
			{"id":"composer-2","displayName":"Composer 2"},
			{"id":"gpt-5.2","displayName":"GPT-5.2"},
			{"id":"","displayName":"nameless row is dropped"}
		]}`), nil
	}

	h := NewDashboardHandler(repo)
	rec := httptest.NewRecorder()
	h.writeConnectionModels(context.Background(), rec, id)

	if gotURL != "https://api.cursor.com/v1/models" {
		t.Errorf("url = %q, want the Cloud Agents catalogue", gotURL)
	}
	if gotHeaders["Authorization"] != "Bearer grok_test_key" {
		t.Errorf("Authorization = %q, want the connection key as a bearer token", gotHeaders["Authorization"])
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body.String())
	}

	var body struct {
		Provider string `json:"provider"`
		Models   []struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		} `json:"models"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode %q: %v", rec.Body.String(), err)
	}
	if body.Provider != "cursor" {
		t.Errorf("provider = %q, want cursor", body.Provider)
	}
	if len(body.Models) != 2 {
		t.Fatalf("models = %+v, want the two named rows", body.Models)
	}
	if body.Models[0].ID != "composer-2" || body.Models[0].Name != "Composer 2" {
		t.Errorf("first model = %+v, want composer-2/Composer 2", body.Models[0])
	}
	if body.Models[1].ID != "gpt-5.2" {
		t.Errorf("second model = %+v, want gpt-5.2", body.Models[1])
	}
}

// TestConnectionModelsCursorRejectionIsReported keeps a refused key visible: the
// dashboard must hear 401, not an empty catalogue that looks like "no models".
func TestConnectionModelsCursorRejectionIsReported(t *testing.T) {
	original := validateProbeDo
	t.Cleanup(func() { validateProbeDo = original })

	repo, cleanup := setupTestDB(t)
	defer cleanup()
	id := seedCursorConnection(t, repo.RawDB(), "grok_bad_key")

	validateProbeDo = func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
		return http.StatusUnauthorized, []byte(`{"code":"error","message":"Invalid Service Token"}`), nil
	}

	h := NewDashboardHandler(repo)
	rec := httptest.NewRecorder()
	h.writeConnectionModels(context.Background(), rec, id)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
}

// TestConnectionModelsCursorWithoutKeyAnswers401 refuses to call the upstream
// with no credential at all.
func TestConnectionModelsCursorWithoutKeyAnswers401(t *testing.T) {
	original := validateProbeDo
	t.Cleanup(func() { validateProbeDo = original })

	repo, cleanup := setupTestDB(t)
	defer cleanup()
	id := seedCursorConnection(t, repo.RawDB(), "")

	called := false
	validateProbeDo = func(context.Context, string, string, map[string]string, []byte) (int, []byte, error) {
		called = true
		return http.StatusOK, []byte(`{"items":[]}`), nil
	}

	h := NewDashboardHandler(repo)
	rec := httptest.NewRecorder()
	h.writeConnectionModels(context.Background(), rec, id)

	if rec.Code != http.StatusUnauthorized {
		t.Fatalf("status = %d, want 401: %s", rec.Code, rec.Body.String())
	}
	if called {
		t.Error("the upstream was called without a credential")
	}
}
