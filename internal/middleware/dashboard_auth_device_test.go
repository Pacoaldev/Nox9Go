package middleware

import (
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"nox9go/proxy/internal/auth"
	"nox9go/proxy/internal/db"
)

// TestRequireDashboardPageDeviceToken pins the page half of S9: a browser
// navigation cannot send a header, so the paired credential travels as a cookie
// and admits the SPA shell. The API gate still decides what the page may read.
func TestRequireDashboardPageDeviceToken(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-device-page-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	page := RequireDashboardPage(repo)(okHandler())
	servePage := func(cookieValue string, withCookie bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodGet, "/dashboard/panel", nil)
		if withCookie {
			req.AddCookie(&http.Cookie{Name: auth.DeviceTokenCookie, Value: cookieValue})
		}
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, req)
		return rec
	}

	id, token, err := auth.NewDeviceToken()
	if err != nil {
		t.Fatalf("new device token: %v", err)
	}
	record := db.DeviceToken{ID: id, Name: "Desk phone", CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := repo.SaveDeviceToken(record, auth.HashDeviceToken(token)); err != nil {
		t.Fatalf("save device token: %v", err)
	}

	t.Run("a valid device cookie is admitted without a session", func(t *testing.T) {
		if rec := servePage(token, true); rec.Code != http.StatusOK {
			t.Errorf("GET /dashboard/panel with a device cookie = %d, want 200", rec.Code)
		}
	})

	t.Run("every unusable cookie keeps redirecting to the login page", func(t *testing.T) {
		unknownID, unknownToken, err := auth.NewDeviceToken()
		if err != nil {
			t.Fatalf("new unknown device token: %v", err)
		}
		_ = unknownID
		cases := []struct {
			name       string
			value      string
			withCookie bool
		}{
			{name: "no cookie", withCookie: false},
			{name: "empty cookie", value: "", withCookie: true},
			{name: "malformed cookie", value: "not-a-token", withCookie: true},
			{name: "unknown cookie", value: unknownToken, withCookie: true},
		}
		for _, tc := range cases {
			rec := servePage(tc.value, tc.withCookie)
			if rec.Code != http.StatusFound {
				t.Errorf("GET /dashboard/panel with %s = %d, want 302", tc.name, rec.Code)
				continue
			}
			if location := rec.Header().Get("Location"); location != "/login" {
				t.Errorf("GET /dashboard/panel with %s redirected to %q, want /login", tc.name, location)
			}
		}
	})

	t.Run("a revoked device cookie is redirected on the next navigation", func(t *testing.T) {
		if err := repo.DeleteDeviceToken(id); err != nil {
			t.Fatalf("revoke device token: %v", err)
		}
		if rec := servePage(token, true); rec.Code != http.StatusFound {
			t.Errorf("GET /dashboard/panel with a revoked device cookie = %d, want 302", rec.Code)
		}
	})

	t.Run("a valid session still reaches the page", func(t *testing.T) {
		session, err := auth.Sign(auth.Secret(), time.Now())
		if err != nil {
			t.Fatalf("sign session: %v", err)
		}
		req := httptest.NewRequest(http.MethodGet, "/dashboard/panel", nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: session})
		rec := httptest.NewRecorder()
		page.ServeHTTP(rec, req)
		if rec.Code != http.StatusOK {
			t.Errorf("GET /dashboard/panel with a session = %d, want 200", rec.Code)
		}
	})
}

// which routes a paired phone may read, which it must never reach, and that the
// operator credentials keep the reach they had.
func TestRequireDashboardAuthDeviceToken(t *testing.T) {
	t.Setenv("JWT_SECRET", "middleware-device-test-secret")
	t.Setenv("DATA_DIR", t.TempDir())
	database, cleanup := setupTestDB(t)
	defer cleanup()
	repo := db.NewRepo(database)
	gate := RequireDashboardAuth(repo)(okHandler())
	serve := func(req *http.Request) int {
		rec := httptest.NewRecorder()
		gate.ServeHTTP(rec, req)
		return rec.Code
	}

	id, token, err := auth.NewDeviceToken()
	if err != nil {
		t.Fatalf("new device token: %v", err)
	}
	record := db.DeviceToken{ID: id, Name: "Desk phone", CreatedAt: time.Now().UTC().Format(time.RFC3339)}
	if err := repo.SaveDeviceToken(record, auth.HashDeviceToken(token)); err != nil {
		t.Fatalf("save device token: %v", err)
	}
	withDevice := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.Header.Set(auth.DeviceTokenHeader, token)
		return serve(req)
	}

	t.Run("reads every panel route it is allowlisted for", func(t *testing.T) {
		for _, path := range []string{
			"/api/dashboard/status",
			"/api/dashboard/alerts",
			"/api/connections",
			"/api/combos",
			"/api/usage/providers",
			"/api/usage/stream",
		} {
			if code := withDevice(http.MethodGet, path); code != http.StatusOK {
				t.Errorf("GET %s with a device token = %d, want 200", path, code)
			}
		}
	})

	withCookie := func(method, path string) int {
		req := httptest.NewRequest(method, path, nil)
		req.AddCookie(&http.Cookie{Name: auth.DeviceTokenCookie, Value: token})
		return serve(req)
	}

	t.Run("reads every panel route with the device cookie", func(t *testing.T) {
		for _, path := range []string{
			"/api/dashboard/status",
			"/api/dashboard/alerts",
			"/api/connections",
			"/api/combos",
			"/api/usage/providers",
			"/api/usage/stream",
		} {
			if code := withCookie(http.MethodGet, path); code != http.StatusOK {
				t.Errorf("GET %s with a device cookie = %d, want 200", path, code)
			}
		}
	})

	t.Run("a device cookie cannot write or read outside the allowlist", func(t *testing.T) {
		cases := []struct {
			method string
			path   string
			want   int
		}{
			{http.MethodPost, "/api/connections", http.StatusForbidden},
			{http.MethodDelete, "/api/connections/abc", http.StatusForbidden},
			{http.MethodGet, "/api/settings", http.StatusForbidden},
			{http.MethodGet, "/api/device-tokens", http.StatusForbidden},
			{http.MethodGet, "/api/shutdown", http.StatusUnauthorized},
		}
		for _, tc := range cases {
			if code := withCookie(tc.method, tc.path); code != tc.want {
				t.Errorf("%s %s with a device cookie = %d, want %d", tc.method, tc.path, code, tc.want)
			}
		}
	})

	t.Run("the header still wins over the cookie", func(t *testing.T) {
		req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
		req.Header.Set(auth.DeviceTokenHeader, token)
		req.AddCookie(&http.Cookie{Name: auth.DeviceTokenCookie, Value: "n9d_deadbeef_deadbeef"})
		if code := serve(req); code != http.StatusOK {
			t.Errorf("valid header plus an unusable cookie = %d, want 200", code)
		}
	})

	t.Run("a request with no credential stays refused", func(t *testing.T) {
		if code := serve(httptest.NewRequest(http.MethodGet, "/api/connections", nil)); code != http.StatusUnauthorized {
			t.Errorf("GET /api/connections with no credential = %d, want 401", code)
		}
	})

	t.Run("cannot write anywhere", func(t *testing.T) {
		cases := []struct {
			method string
			path   string
		}{
			{http.MethodPost, "/api/connections"},
			{http.MethodDelete, "/api/connections/abc"},
			{http.MethodPut, "/api/settings"},
			{http.MethodPost, "/api/device-tokens"},
			{http.MethodDelete, "/api/device-tokens/" + id},
		}
		for _, tc := range cases {
			if code := withDevice(tc.method, tc.path); code != http.StatusForbidden {
				t.Errorf("%s %s with a device token = %d, want 403", tc.method, tc.path, code)
			}
		}
	})

	t.Run("cannot read routes outside the allowlist", func(t *testing.T) {
		for _, path := range []string{
			"/api/device-tokens",
			"/api/api-keys",
			"/api/settings",
			"/api/usage/stats",
			"/api/usage/abc",
		} {
			if code := withDevice(http.MethodGet, path); code != http.StatusForbidden {
				t.Errorf("GET %s with a device token = %d, want 403", path, code)
			}
		}
	})

	t.Run("cannot reach an always-protected path", func(t *testing.T) {
		for _, path := range []string{"/api/settings/database", "/api/shutdown"} {
			if code := withDevice(http.MethodGet, path); code != http.StatusUnauthorized {
				t.Errorf("GET %s with a device token = %d, want 401", path, code)
			}
		}
	})

	t.Run("a revoked token is refused on the next request", func(t *testing.T) {
		if code := withDevice(http.MethodGet, "/api/connections"); code != http.StatusOK {
			t.Fatalf("device token before revoking = %d, want 200", code)
		}
		if err := repo.DeleteDeviceToken(id); err != nil {
			t.Fatalf("revoke device token: %v", err)
		}
		if code := withDevice(http.MethodGet, "/api/connections"); code != http.StatusUnauthorized {
			t.Errorf("device token after revoking = %d, want 401", code)
		}
		if code := withCookie(http.MethodGet, "/api/connections"); code != http.StatusUnauthorized {
			t.Errorf("device cookie after revoking = %d, want 401", code)
		}
	})

	t.Run("an unusable cookie is refused", func(t *testing.T) {
		for name, value := range map[string]string{
			"not a token":         "not-a-token",
			"empty":               "",
			"other prefix":        "n9x_" + id + "_0123456789abcdef0123456789abcdef",
			"wrong secret length": "n9d_" + id + "_deadbeef",
		} {
			req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
			req.AddCookie(&http.Cookie{Name: auth.DeviceTokenCookie, Value: value})
			if code := serve(req); code != http.StatusUnauthorized {
				t.Errorf("%s = %d, want 401", name, code)
			}
		}
	})

	t.Run("an unusable token is refused", func(t *testing.T) {
		unknownID, unknownToken, err := auth.NewDeviceToken()
		if err != nil {
			t.Fatalf("new unknown device token: %v", err)
		}
		_ = unknownID
		for name, value := range map[string]string{
			"not a token":         "not-a-token",
			"unknown id":          unknownToken,
			"other prefix":        "n9x_" + id + "_0123456789abcdef0123456789abcdef",
			"wrong secret length": "n9d_" + id + "_deadbeef",
		} {
			req := httptest.NewRequest(http.MethodGet, "/api/connections", nil)
			req.Header.Set(auth.DeviceTokenHeader, value)
			if code := serve(req); code != http.StatusUnauthorized {
				t.Errorf("%s = %d, want 401", name, code)
			}
		}
	})

	t.Run("operator credentials keep their reach", func(t *testing.T) {
		session, err := auth.Sign(auth.Secret(), time.Now())
		if err != nil {
			t.Fatalf("sign session: %v", err)
		}
		req := httptest.NewRequest(http.MethodPost, "/api/connections", nil)
		req.AddCookie(&http.Cookie{Name: auth.CookieName, Value: session})
		if code := serve(req); code != http.StatusOK {
			t.Errorf("POST /api/connections with a session = %d, want 200", code)
		}
		cliReq := httptest.NewRequest(http.MethodPost, "/api/device-tokens", nil)
		cliReq.Header.Set(auth.CLITokenHeader, auth.CLIToken())
		if code := serve(cliReq); code != http.StatusOK {
			t.Errorf("POST /api/device-tokens with the CLI token = %d, want 200", code)
		}
	})
}
