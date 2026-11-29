//go:build integration

package integration

import (
	"context"
	"net/http"
	"strings"
	"testing"
	"time"

	"nox9go/proxy/internal/auth"
	"nox9go/proxy/internal/db"
)

// seedDevice pairs a device directly in the store. Pairing over HTTP is covered
// by the dashboard package's handler test; what this file pins is the reach of
// the credential the pairing produces, on the real router.
func seedDevice(t *testing.T, env *Env) (id, token string) {
	t.Helper()
	id, token, err := auth.NewDeviceToken()
	if err != nil {
		t.Fatalf("mint device token: %v", err)
	}
	record := db.DeviceToken{ID: id, Name: "phone", CreatedAt: "2026-01-01T00:00:00Z"}
	if err := env.Repo.SaveDeviceToken(record, auth.HashDeviceToken(token)); err != nil {
		t.Fatalf("store device token: %v", err)
	}
	return id, token
}

// streamStatus asks for an SSE route and reports the status line only. The body
// never ends on its own, so the request carries a deadline and the stream is
// closed as soon as the headers arrive.
func streamStatus(t *testing.T, env *Env, path, header, value string) int {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, env.BaseURL+path, nil)
	if err != nil {
		t.Fatalf("build stream request: %v", err)
	}
	req.Header.Set(header, value)
	resp, err := env.client.Do(req)
	if err != nil {
		t.Fatalf("open %s: %v", path, err)
	}
	defer resp.Body.Close()
	return resp.StatusCode
}

// TestDeviceTokenScope pins S4-S6 on the production router: a paired device reads
// the panel routes, is refused everywhere else, never reaches an
// always-protected path, and loses access the moment it is revoked.
func TestDeviceTokenScope(t *testing.T) {
	env := newEnv(t)
	id, token := seedDevice(t, env)
	device := WithHeader(auth.DeviceTokenHeader, token)

	t.Run("reads the panel routes", func(t *testing.T) {
		for _, path := range []string{"/api/dashboard/status", "/api/connections", "/api/usage/providers"} {
			if res := env.Do(t, http.MethodGet, path, nil, WithoutAPIKey(), device); res.Status != http.StatusOK {
				t.Errorf("GET %s with a device token = %d, want 200: %s", path, res.Status, truncate(res.Body))
			}
		}
		if code := streamStatus(t, env, "/api/usage/stream", auth.DeviceTokenHeader, token); code != http.StatusOK {
			t.Errorf("GET /api/usage/stream with a device token = %d, want 200", code)
		}
	})

	t.Run("is refused outside the allowlist", func(t *testing.T) {
		for _, path := range []string{
			"/api/keys",
			"/api/combos",
			"/api/device-tokens",
			"/api/settings",
			"/api/usage/stats",
			"/api/dashboard/alerts",
		} {
			if res := env.Do(t, http.MethodGet, path, nil, WithoutAPIKey(), device); res.Status != http.StatusForbidden {
				t.Errorf("GET %s with a device token = %d, want 403", path, res.Status)
			}
		}
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/api/connections"},
			{http.MethodDelete, "/api/connections/conn-1"},
			{http.MethodPost, "/api/device-tokens"},
			{http.MethodDelete, "/api/device-tokens/" + id},
			{http.MethodPost, "/api/providers/validate"},
		} {
			if res := env.Do(t, tc.method, tc.path, "", WithoutAPIKey(), device); res.Status != http.StatusForbidden {
				t.Errorf("%s %s with a device token = %d, want 403", tc.method, tc.path, res.Status)
			}
		}
	})

	t.Run("never reaches an always-protected path", func(t *testing.T) {
		for _, tc := range []struct{ method, path string }{
			{http.MethodPost, "/api/version/shutdown"},
			{http.MethodPost, "/admin/health/reset"},
			{http.MethodGet, "/api/settings/database"},
		} {
			if res := env.Do(t, tc.method, tc.path, "", WithoutAPIKey(), device); res.Status != http.StatusUnauthorized {
				t.Errorf("%s %s with a device token = %d, want 401", tc.method, tc.path, res.Status)
			}
		}
	})

	t.Run("an unusable credential is unauthorized", func(t *testing.T) {
		for _, bad := range []string{"garbage", "n9d_deadbeef_00000000000000000000000000000000"} {
			res := env.Do(t, http.MethodGet, "/api/connections", nil, WithoutAPIKey(),
				WithHeader(auth.DeviceTokenHeader, bad))
			if res.Status != http.StatusUnauthorized {
				t.Errorf("device token %q = %d, want 401", bad, res.Status)
			}
		}
	})

	t.Run("stores and lists no usable secret", func(t *testing.T) {
		stored, err := env.Repo.GetKVScope(db.DeviceTokenScope)
		if err != nil {
			t.Fatalf("read device token scope: %v", err)
		}
		if !strings.Contains(stored[id], auth.HashDeviceToken(token)) {
			t.Errorf("stored value for %s does not hold the hash", id)
		}
		if strings.Contains(stored[id], token) {
			t.Errorf("stored value for %s holds the plaintext token", id)
		}
		listed := env.Do(t, http.MethodGet, "/api/device-tokens", nil, WithoutAPIKey(), env.AsSession())
		body := string(listed.Body)
		if strings.Contains(body, token) || strings.Contains(body, auth.HashDeviceToken(token)) {
			t.Errorf("the device list leaks the credential: %s", truncate(listed.Body))
		}
	})

	t.Run("revoking takes effect on the next request", func(t *testing.T) {
		if err := env.Repo.DeleteDeviceToken(id); err != nil {
			t.Fatalf("revoke device token: %v", err)
		}
		if res := env.Do(t, http.MethodGet, "/api/connections", nil, WithoutAPIKey(), device); res.Status != http.StatusUnauthorized {
			t.Errorf("revoked device token = %d, want 401", res.Status)
		}
	})

	t.Run("operator credentials keep their reach", func(t *testing.T) {
		res := env.Do(t, http.MethodPost, "/api/device-tokens", map[string]string{"name": "second phone"},
			WithoutAPIKey(), WithHeader(auth.DeviceTokenHeader, token), env.AsSession())
		if res.Status != http.StatusCreated {
			t.Errorf("POST /api/device-tokens with a session and a device header = %d, want 201: %s",
				res.Status, truncate(res.Body))
		}
	})
}
