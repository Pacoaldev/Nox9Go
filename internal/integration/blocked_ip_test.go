//go:build integration

package integration

import (
	"net/http"
	"testing"
)

// The denylist is enforced by a middleware mounted on the real router, not by
// anything a handler does, so this suite is the only place that proves the mount
// exists. Every request in this suite reaches the gateway from loopback, which is
// exactly the trusted-proxy case the tunnel has: the client address arrives in
// CF-Connecting-IP and that is the address a ban applies to.
func TestBlockedIPIsRefusedBeforeTheHandler(t *testing.T) {
	env := newEnv(t)
	if _, err := env.Repo.BlockIP("203.0.113.7", "NL", "brute force"); err != nil {
		t.Fatalf("block ip: %v", err)
	}

	banned := WithHeader("CF-Connecting-IP", "203.0.113.7")
	res := env.Post(t, "/v1/chat/completions", ChatBody("gpt-4o", false), banned)
	if res.Status != http.StatusForbidden {
		t.Fatalf("expected 403 for a banned address, got %d: %s", res.Status, res.Body)
	}

	// An address nobody banned answers as it always did (no connection is
	// seeded, so the data plane reports the connection, never a 403).
	unbanned := WithHeader("CF-Connecting-IP", "198.51.100.9")
	res = env.Post(t, "/v1/chat/completions", ChatBody("gpt-4o", false), unbanned)
	if res.Status == http.StatusForbidden {
		t.Fatalf("expected an unbanned address not to be refused, got 403: %s", res.Body)
	}

	// The operator who banned their own address must still reach the way back in.
	for _, path := range []string{"/health", "/dashboard"} {
		res = env.Get(t, path, banned)
		if res.Status == http.StatusForbidden {
			t.Errorf("expected %s to stay reachable for a banned address, got 403", path)
		}
	}
}

func TestBlockedIPDoesNotBanLoopback(t *testing.T) {
	env := newEnv(t)
	if _, err := env.Repo.BlockIP("127.0.0.1", "", ""); err != nil {
		t.Fatalf("block ip: %v", err)
	}

	// The tray and the operator's own machine talk to the gateway over loopback.
	res := env.Post(t, "/v1/chat/completions", ChatBody("gpt-4o", false))
	if res.Status == http.StatusForbidden {
		t.Fatalf("expected loopback to stay exempt, got 403: %s", res.Body)
	}
}
