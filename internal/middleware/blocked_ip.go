package middleware

import (
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/log"
)

// blockedIPRefresh bounds how long an enforcement decision may rely on the set
// it already read. Every request would otherwise pay a query for a list that
// changes only when an operator bans someone, which is the wrong trade on the
// one-vCPU box this gateway is built for.
const blockedIPRefresh = 10 * time.Second

// blockedIPExemptPrefixes are the routes a ban must never cover. An operator who
// bans the address they are working from has to keep the way back in: the login
// page, the password reset and the dashboard shell itself stay reachable, and
// only the API and the data plane answer 403.
var blockedIPExemptPrefixes = []string{
	"/dashboard",
	"/api/auth/login",
	"/api/auth/reset-password",
	"/login",
	"/health",
	"/api/health",
}

// EnforceBlockedIP refuses requests from an address the operator banned.
//
// It fails open on purpose: a storage error must not turn into an outage for
// every client, so an unreadable denylist blocks nobody. Loopback is never
// banned — the operator's own machine and the tray talk to the gateway over it —
// unless the request arrived through the tunnel, where the real client address
// is carried by a trusted header and the loopback peer is only the tunnel.
func EnforceBlockedIP(repo *db.Repo) func(http.Handler) http.Handler {
	return enforceBlockedIPWith(repo.BlockedIPSet)
}

// enforceBlockedIPWith is EnforceBlockedIP over an explicit reader, so a test can
// make the store fail or count how often it was asked.
func enforceBlockedIPWith(load func() (map[string]struct{}, error)) func(http.Handler) http.Handler {
	enforcer := &blockedIPEnforcer{load: load}
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if addr, blocked := enforcer.decision(r); blocked {
				log.Warn("blocked-ip", "request refused", "ip", addr, "path", r.URL.Path)
				handlerutil.WriteJSONError(w, http.StatusForbidden, "Access denied")
				return
			}
			next.ServeHTTP(w, r)
		})
	}
}

// blockedIPEnforcer holds the last read denylist so enforcement costs a map
// lookup per request instead of a query.
type blockedIPEnforcer struct {
	// load reads the denylist. It is the repo's own read in production; the seam
	// exists so a test can count how often a failing read is attempted.
	load func() (map[string]struct{}, error)

	mu       sync.RWMutex
	set      map[string]struct{}
	lastErr  error
	lastRead time.Time
}

// decision reports the address this request came from and whether it is banned.
// It is safe to call from concurrent requests: it reads no shared field outside
// the snapshot's own lock.
func (e *blockedIPEnforcer) decision(r *http.Request) (string, bool) {
	if isBlockedIPExemptPath(r.URL.Path) {
		return "", false
	}
	addr := clientAddr(r)
	if addr == "" {
		return "", false
	}
	set, err := e.snapshot()
	if err != nil && set == nil {
		// Nothing was ever read, so there is no ban to apply: refusing here would
		// answer 403 to every client because storage broke.
		log.Warn("blocked-ip", "denylist unreadable, refusing nobody", "error", err)
		return addr, false
	}
	_, blocked := set[addr]
	return addr, blocked
}

// snapshot returns the cached denylist, reading it again only when the copy it
// holds is older than blockedIPRefresh.
//
// The timestamp advances on a failed read too, so an unreadable store costs one
// failing query per refresh window instead of one per request — a failing SQL
// call on the request path would otherwise queue every client behind it on the
// single-core box this gateway runs behind.
//
// A failure never discards the copy already held: the bans this process knows
// stay in force while the store is broken, and the error comes back alongside
// them so the caller can tell "no bans" from "could not read the bans".
//
// A process that starts while the store is unreadable enforces nothing until a
// read succeeds, which is the same fail-open. The alternative answers 403 to
// every client because storage broke, hiding the real failure behind a refusal
// the operator cannot diagnose from the response.
func (e *blockedIPEnforcer) snapshot() (map[string]struct{}, error) {
	e.mu.RLock()
	if !e.lastRead.IsZero() && time.Since(e.lastRead) < blockedIPRefresh {
		set, err := e.set, e.lastErr
		e.mu.RUnlock()
		return set, err
	}
	e.mu.RUnlock()

	e.mu.Lock()
	defer e.mu.Unlock()
	if !e.lastRead.IsZero() && time.Since(e.lastRead) < blockedIPRefresh {
		return e.set, e.lastErr
	}
	e.lastRead = time.Now()
	set, err := e.load()
	if err != nil {
		e.lastErr = err
		return e.set, err
	}
	e.set, e.lastErr = set, nil
	return set, nil
}

// isBlockedIPExemptPath reports whether path is one the denylist must not cover.
func isBlockedIPExemptPath(path string) bool {
	for _, prefix := range blockedIPExemptPrefixes {
		if path == prefix || strings.HasPrefix(path, prefix+"/") {
			return true
		}
	}
	return false
}

// clientAddr resolves the address a request came from, canonically. It returns
// an empty string for an address that must never be banned (loopback, reached
// directly or reported through the tunnel) or that cannot be read.
//
// A forwarding header is believed only when the TCP peer is loopback, because
// that is where the tunnel and the tray terminate: a client that reaches the
// gateway from anywhere else cannot name its own address, and a header it sent
// from a network peer would let it claim an address the operator did ban or one
// the operator did not.
func clientAddr(r *http.Request) string {
	peer := peerAddr(r.RemoteAddr)
	candidate := peer
	if peer != "" && peerIsLoopback(peer) {
		// A local caller with no forwarding header is the operator's own machine
		// or the tray; nothing to ban.
		candidate = forwardedAddr(r)
	}
	if candidate == "" {
		return ""
	}
	canonical, err := db.CanonicalIP(candidate)
	if err != nil {
		return ""
	}
	addr, err := netip.ParseAddr(canonical)
	if err != nil || addr.IsLoopback() {
		return ""
	}
	return canonical
}

// peerAddr extracts the host from a net/http RemoteAddr.
func peerAddr(remoteAddr string) string {
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		return strings.TrimSpace(remoteAddr)
	}
	return host
}

// peerIsLoopback reports whether one address is the local machine.
func peerIsLoopback(host string) bool {
	addr, err := netip.ParseAddr(host)
	if err != nil {
		return false
	}
	return addr.Unmap().IsLoopback()
}

// forwardedAddr reads the client address a trusted local proxy reports.
func forwardedAddr(r *http.Request) string {
	if cf := strings.TrimSpace(r.Header.Get("CF-Connecting-IP")); cf != "" {
		if canonical, err := db.CanonicalIP(cf); err == nil {
			return canonical
		}
	}
	// The first entry is the client the chain started from; the rest are the
	// proxies that appended to it.
	for _, part := range strings.Split(r.Header.Get("X-Forwarded-For"), ",") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		if canonical, err := db.CanonicalIP(part); err == nil {
			return canonical
		}
	}
	return ""
}
