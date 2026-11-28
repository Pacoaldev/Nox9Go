package middleware

import (
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"nox9go/proxy/internal/db"
)

func newBlockedIPTestRepo(t *testing.T) (*db.Repo, *sql.DB) {
	t.Helper()
	database, err := db.OpenDatabase(filepath.Join(t.TempDir(), "blocked-ip.sqlite"))
	if err != nil {
		t.Fatalf("open database: %v", err)
	}
	t.Cleanup(func() { _ = database.Close() })
	if _, err := database.Exec(`CREATE TABLE IF NOT EXISTS kv (
		scope TEXT NOT NULL,
		key TEXT NOT NULL,
		value TEXT NOT NULL,
		PRIMARY KEY (scope, key)
	)`); err != nil {
		t.Fatalf("create kv table: %v", err)
	}
	return db.NewRepo(database), database
}

func serveThroughBlockedIP(t *testing.T, repo *db.Repo, remoteAddr string, headers map[string]string, path string) *httptest.ResponseRecorder {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"ok":true}`))
	})
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	EnforceBlockedIP(repo)(next).ServeHTTP(rec, req)
	return rec
}

func TestEnforceBlockedIP_RefusesABannedAddress(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("203.0.113.7", "NL", "brute force"); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	rec := serveThroughBlockedIP(t, repo, "203.0.113.7:51000", nil, "/v1/chat/completions")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for a banned address, got %d: %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), "Access denied") {
		t.Errorf("expected the refusal to say Access denied, got %s", rec.Body.String())
	}
}

func TestEnforceBlockedIP_AllowsAnAddressThatIsNotBanned(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	rec := serveThroughBlockedIP(t, repo, "198.51.100.9:51000", nil, "/v1/chat/completions")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for an address nobody banned, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEnforceBlockedIP_KeepsTheWayBackIn(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	// The operator who banned their own address must still reach the dashboard,
	// the login form and the password reset.
	for _, path := range []string{"/dashboard", "/dashboard/", "/api/auth/login", "/api/auth/reset-password", "/health"} {
		rec := serveThroughBlockedIP(t, repo, "203.0.113.7:51000", nil, path)
		if rec.Code != http.StatusOK {
			t.Errorf("expected %s to stay reachable for a banned address, got %d", path, rec.Code)
		}
	}
}

func TestEnforceBlockedIP_NeverBansLoopback(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("127.0.0.1", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	// The tray and the operator's own machine reach the gateway over loopback;
	// banning it would cut the control surface the ban was issued from.
	rec := serveThroughBlockedIP(t, repo, "127.0.0.1:51000", nil, "/v1/chat/completions")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected loopback to be exempt, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEnforceBlockedIP_BansTheTunnelledClientNotTheTunnel(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	// cloudflared terminates on loopback; the real client address arrives in the
	// header, and that is the address the ban applies to.
	rec := serveThroughBlockedIP(t, repo, "127.0.0.1:51000",
		map[string]string{"CF-Connecting-IP": "203.0.113.7"}, "/v1/chat/completions")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected 403 for the tunnelled client, got %d: %s", rec.Code, rec.Body.String())
	}

	rec = serveThroughBlockedIP(t, repo, "127.0.0.1:51000",
		map[string]string{"CF-Connecting-IP": "198.51.100.9"}, "/v1/chat/completions")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected 200 for an unbanned tunnelled client, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEnforceBlockedIP_IgnoresAForwardingHeaderFromANetworkPeer(t *testing.T) {
	repo, _ := newBlockedIPTestRepo(t)
	if _, err := repo.BlockIP("203.0.113.7", "", ""); err != nil {
		t.Fatalf("BlockIP: %v", err)
	}

	// A client on the network cannot name its own address: believing the header
	// would let it present an unbanned one.
	rec := serveThroughBlockedIP(t, repo, "203.0.113.7:51000",
		map[string]string{"X-Forwarded-For": "198.51.100.9", "CF-Connecting-IP": "198.51.100.9"},
		"/v1/chat/completions")
	if rec.Code != http.StatusForbidden {
		t.Fatalf("expected the peer address to decide, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestEnforceBlockedIP_FailsOpenWhenTheDenylistIsUnreadable(t *testing.T) {
	repo, database := newBlockedIPTestRepo(t)
	// Drop the store the enforcer reads: a storage failure must not become an
	// outage for every client.
	if _, err := database.Exec(`DROP TABLE kv`); err != nil {
		t.Fatalf("drop kv: %v", err)
	}

	rec := serveThroughBlockedIP(t, repo, "203.0.113.7:51000", nil, "/v1/chat/completions")
	if rec.Code != http.StatusOK {
		t.Fatalf("expected an unreadable denylist to allow the request, got %d: %s", rec.Code, rec.Body.String())
	}
}

func TestClientAddr(t *testing.T) {
	tests := []struct {
		name       string
		remoteAddr string
		headers    map[string]string
		want       string
	}{
		{name: "network peer decides on its own", remoteAddr: "203.0.113.7:51000", want: "203.0.113.7"},
		{name: "ipv6 peer is canonicalized", remoteAddr: "[2001:DB8:0:0:0:0:0:1]:51000", want: "2001:db8::1"},
		{name: "loopback without a header is the local operator", remoteAddr: "127.0.0.1:51000", want: ""},
		{name: "tunnel client comes from the header", remoteAddr: "127.0.0.1:51000", headers: map[string]string{"CF-Connecting-IP": "203.0.113.7"}, want: "203.0.113.7"},
		{name: "first forwarded entry wins", remoteAddr: "[::1]:51000", headers: map[string]string{"X-Forwarded-For": "198.51.100.9, 10.0.0.1"}, want: "198.51.100.9"},
		{name: "a header on a network peer is ignored", remoteAddr: "203.0.113.7:51000", headers: map[string]string{"CF-Connecting-IP": "198.51.100.9"}, want: "203.0.113.7"},
		{name: "an unreadable peer cannot be banned", remoteAddr: "not-an-address", want: ""},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := httptest.NewRequest(http.MethodGet, "/v1/chat/completions", nil)
			req.RemoteAddr = tt.remoteAddr
			for k, v := range tt.headers {
				req.Header.Set(k, v)
			}
			if got := clientAddr(req); got != tt.want {
				t.Errorf("clientAddr(%q, %v) = %q, want %q", tt.remoteAddr, tt.headers, got, tt.want)
			}
		})
	}
}

func TestIsBlockedIPExemptPath(t *testing.T) {
	exempt := []string{"/dashboard", "/dashboard/models", "/api/auth/login", "/api/auth/reset-password", "/health"}
	for _, path := range exempt {
		if !isBlockedIPExemptPath(path) {
			t.Errorf("%s must stay exempt", path)
		}
	}
	enforced := []string{"/v1/chat/completions", "/v1/search", "/api/connections", "/dashboardfoo"}
	for _, path := range enforced {
		if isBlockedIPExemptPath(path) {
			t.Errorf("%s must be enforced", path)
		}
	}
}

// serveWithBlockedIP drives a middleware built over an explicit reader, so the
// test decides what the store answers.
func serveWithBlockedIP(t *testing.T, mw func(http.Handler) http.Handler, remoteAddr string, headers map[string]string, path string) *httptest.ResponseRecorder {
	t.Helper()
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
	})
	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.RemoteAddr = remoteAddr
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	rec := httptest.NewRecorder()
	mw(next).ServeHTTP(rec, req)
	return rec
}

func TestEnforceBlockedIP_StorageErrorKeepsAnInForceBan(t *testing.T) {
	var fail bool
	load := func() (map[string]struct{}, error) {
		if fail {
			return nil, errors.New("storage is down")
		}
		return map[string]struct{}{"203.0.113.7": {}}, nil
	}
	mw := enforceBlockedIPWith(load)

	if rec := serveWithBlockedIP(t, mw, "203.0.113.7:51000", nil, "/v1/chat/completions"); rec.Code != http.StatusForbidden {
		t.Fatalf("expected the ban to apply while the store reads, got %d", rec.Code)
	}

	// The ban this process already knows must survive a storage failure: a
	// refusal must never lift itself because a query broke.
	fail = true
	for i := 0; i < 3; i++ {
		if rec := serveWithBlockedIP(t, mw, "203.0.113.7:51000", nil, "/v1/chat/completions"); rec.Code != http.StatusForbidden {
			t.Fatalf("request %d after the storage failed: expected 403, got %d", i+1, rec.Code)
		}
	}
	if rec := serveWithBlockedIP(t, mw, "198.51.100.9:51000", nil, "/v1/chat/completions"); rec.Code != http.StatusOK {
		t.Errorf("an unbanned address must not be caught by a stale ban, got %d", rec.Code)
	}
}

func TestEnforceBlockedIP_AFailingReadIsRetriedOncePerWindow(t *testing.T) {
	var calls int
	mw := enforceBlockedIPWith(func() (map[string]struct{}, error) {
		calls++
		return nil, errors.New("storage is down")
	})

	// An unreadable store must not turn every request into a failing query: on a
	// one-core box that queues all traffic behind a broken SQL call.
	for i := 0; i < 5; i++ {
		serveWithBlockedIP(t, mw, "203.0.113.7:51000", nil, "/v1/chat/completions")
	}
	if calls != 1 {
		t.Fatalf("store was read %d times within one refresh window, want 1", calls)
	}
}

func TestBlockedIPEnforcer_SnapshotRetriesAfterTheWindow(t *testing.T) {
	var calls int
	enforcer := &blockedIPEnforcer{load: func() (map[string]struct{}, error) {
		calls++
		return nil, errors.New("storage is down")
	}}

	if _, err := enforcer.snapshot(); err == nil {
		t.Fatal("a cold enforcer with an unreadable store must report the failure")
	}
	if _, err := enforcer.snapshot(); err == nil {
		t.Fatal("the failure must be reported again inside the window without a second read")
	}
	if calls != 1 {
		t.Fatalf("store was read %d times inside the window, want 1", calls)
	}

	enforcer.mu.Lock()
	enforcer.lastRead = time.Now().Add(-blockedIPRefresh - time.Second)
	enforcer.mu.Unlock()
	if _, err := enforcer.snapshot(); err == nil {
		t.Fatal("the failure must be reported after the window too")
	}
	if calls != 2 {
		t.Fatalf("store was read %d times after the window, want 2", calls)
	}
}
