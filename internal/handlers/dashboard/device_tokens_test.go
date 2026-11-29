package dashboard

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"nox9go/proxy/internal/auth"
	"nox9go/proxy/internal/db"
)

// TestHandleDeviceTokens covers the pairing lifecycle the operator drives: create
// a credential, see it listed without its secret, revoke it, and be told what is
// wrong with an unusable name.
func TestHandleDeviceTokens(t *testing.T) {
	repo, cleanup := setupTestDB(t)
	defer cleanup()
	if err := db.EnsureCoreSchema(repo.RawDB()); err != nil {
		t.Fatalf("EnsureCoreSchema: %v", err)
	}
	router := setupTestRouter(repo)
	post := func(body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodPost, "/api/device-tokens", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(rec, req)
		return rec
	}

	t.Run("pairs a device and returns the token once", func(t *testing.T) {
		rec := post(`{"name":"Desk phone"}`)
		if rec.Code != http.StatusCreated {
			t.Fatalf("POST /api/device-tokens = %d, want 201: %s", rec.Code, rec.Body.String())
		}
		var created struct {
			ID    string `json:"id"`
			Name  string `json:"name"`
			Token string `json:"token"`
		}
		if err := json.Unmarshal(rec.Body.Bytes(), &created); err != nil {
			t.Fatalf("decode create response: %v", err)
		}
		if created.Name != "Desk phone" {
			t.Errorf("name = %q, want %q", created.Name, "Desk phone")
		}
		if id, ok := auth.ParseDeviceToken(created.Token); !ok || id != created.ID {
			t.Fatalf("token %q does not name id %q (ok=%v)", created.Token, created.ID, ok)
		}
		// The stored form must be the hash, never the usable token.
		stored, found, err := repo.DeviceTokenHash(created.ID)
		if err != nil || !found {
			t.Fatalf("stored hash lookup = %q, %v, %v", stored, found, err)
		}
		if stored == created.Token {
			t.Error("the stored value is the plaintext token")
		}
		if !auth.DeviceTokenHashMatches(created.Token, stored) {
			t.Error("the stored hash does not match the returned token")
		}

		t.Run("lists it without the secret", func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/api/device-tokens", nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("GET /api/device-tokens = %d, want 200", rec.Code)
			}
			body := rec.Body.String()
			if strings.Contains(body, created.Token) || strings.Contains(body, stored) {
				t.Errorf("the list leaks the credential: %s", body)
			}
			var listed struct {
				Tokens []db.DeviceToken `json:"tokens"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &listed); err != nil {
				t.Fatalf("decode list response: %v", err)
			}
			found := false
			for _, item := range listed.Tokens {
				if item.ID == created.ID {
					found = true
					if item.Name != "Desk phone" {
						t.Errorf("listed name = %q, want %q", item.Name, "Desk phone")
					}
				}
			}
			if !found {
				t.Fatalf("paired device %q missing from %v", created.ID, listed.Tokens)
			}
		})

		t.Run("revoke removes it from the list", func(t *testing.T) {
			rec := httptest.NewRecorder()
			router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/device-tokens/"+created.ID, nil))
			if rec.Code != http.StatusOK {
				t.Fatalf("DELETE /api/device-tokens/%s = %d, want 200: %s", created.ID, rec.Code, rec.Body.String())
			}
			if _, found, err := repo.DeviceTokenHash(created.ID); err != nil || found {
				t.Errorf("after revoking, lookup = found %v, err %v; want found false", found, err)
			}
		})
	})

	t.Run("refuses an unusable name", func(t *testing.T) {
		cases := map[string]string{
			"missing":   `{}`,
			"blank":     `{"name":"   "}`,
			"too long":  `{"name":"` + strings.Repeat("a", maxDeviceTokenName+1) + `"}`,
			"broken io": `{`,
		}
		for name, body := range cases {
			if rec := post(body); rec.Code != http.StatusBadRequest {
				t.Errorf("%s name = %d, want 400: %s", name, rec.Code, rec.Body.String())
			}
		}
	})

	t.Run("refuses to work without a database", func(t *testing.T) {
		// Every handler answers 503 rather than dereferencing a nil repo: a
		// gateway whose database failed to open must still answer, and
		// pairing is the one action it cannot fake.
		handler := NewDashboardHandler(nil)
		for name, call := range map[string]http.HandlerFunc{
			"list":   handler.HandleGetDeviceTokens,
			"create": handler.HandleCreateDeviceToken,
			"revoke": handler.HandleDeleteDeviceToken,
		} {
			rec := httptest.NewRecorder()
			req := httptest.NewRequest(http.MethodPost, "/api/device-tokens/x", strings.NewReader(`{"name":"phone"}`))
			call(rec, req)
			if rec.Code != http.StatusServiceUnavailable {
				t.Errorf("%s without a repo = %d, want 503", name, rec.Code)
			}
		}
	})

	t.Run("refuses a revoke with no id", func(t *testing.T) {
		rec := httptest.NewRecorder()
		router.ServeHTTP(rec, httptest.NewRequest(http.MethodDelete, "/api/device-tokens/", nil))
		if rec.Code != http.StatusNotFound && rec.Code != http.StatusBadRequest {
			t.Errorf("DELETE /api/device-tokens/ = %d, want 404 or 400", rec.Code)
		}
	})
}
