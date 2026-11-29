package middleware

import (
	"net/http"
	"strings"

	"nox9go/proxy/internal/auth"
	"nox9go/proxy/internal/db"
	"nox9go/proxy/internal/handlerutil"
)

// RequireDashboardAuth gates the dashboard REST API behind the login session
// when requireLogin is on. A request is let through when requireLogin is
// disabled, when it carries a valid auth_token cookie, or when it presents the
// local CLI token header. Anything else gets a flat { error: "Unauthorized" } 401.
//
// It diverges from upstream dashboardGuard on one point on purpose: a client
// API key does not administer the gateway. Upstream admits one "so CLI tools
// keep working", but those keys are handed to third-party apps and CI jobs, and
// admitting them put connection, API-key, settings, combo, proxy and vault
// management behind a credential that is meant to travel. See the comment at the
// bottom of the gate.
// IsAlwaysProtectedPath reports whether the path requires full admin session or CLI token,
// mirroring upstream ALWAYS_PROTECTED in src/dashboardGuard.js.
// Standard client API keys and requireLogin=false are forbidden here.

// PasswordHeaderCarriesOwnAuth names the one always-protected path whose handler
// re-verifies the dashboard password header itself.
//
// The header is a step-up credential the middleware cannot check on its own —
// verification needs the stored bcrypt hash, which lives in a repo the gate does
// not hold. So it is honoured only where the handler behind the gate validates
// the value: the backup download. Every other always-protected path keeps
// requiring a session or the CLI token, because none of them re-check it, and
// admitting the header by presence alone let any caller able to set one
// arbitrary header reach shutdown, self-update, health reset and the OAuth
// auto-imports.
const PasswordHeaderCarriesOwnAuth = "/api/settings/database"

// DashboardPasswordHeader is the step-up credential the backup download
// re-verifies itself. It lives here as well because the middleware has to let a
// request carrying it reach that verification.
const DashboardPasswordHeader = "x-9r-password"

// allowsPasswordHeader reports whether the password header should admit a
// request past the gate. This is a path check, not a credential check: only the
// handler that re-verifies the value can turn its presence into access.
func allowsPasswordHeader(path string) bool {
	return path == PasswordHeaderCarriesOwnAuth
}

func IsAlwaysProtectedPath(path string) bool {
	switch path {
	case "/api/shutdown",
		"/api/settings/database",
		"/api/settings/database/prune",
		"/api/settings/database/prune-usage",
		"/api/settings/database/vacuum",
		"/api/version/shutdown",
		"/api/version/update",
		"/admin/health/reset",
		"/api/oauth/cursor/auto-import",
		"/api/oauth/kiro/auto-import":
		return true
	default:
		return false
	}
}

// storageMaintenancePaths are the destructive storage actions the dashboard
// offers beside its storage numbers: prune the diagnostics, prune the billing
// ledger, and compact the file.
//
// They sit on the always-protected list because they delete rows. But the
// dashboard has to be able to run them, and an install that does not require a
// login has no session to run them with — the SPA authenticates with nothing
// at all in that mode, because there is nothing to authenticate against. A
// gate that refuses every credential there leaves the operator with buttons
// that cannot work: the storage card in the profile page reported "Unauthorized:
// admin session or CLI token required" on every press, and the only way to
// prune was a curl carrying the CLI token.
//
// So these three are the deliberate exception to the always-protected rule:
// with login off, the dashboard operator is admitted. That is the same trust
// the rest of the dashboard API already extends to an open install, where
// anyone reaching it can delete every API key and every connection — the
// storage card is not the sensitive surface. An install that does require a
// login keeps the full gate: a session cookie or the CLI token, never a client
// API key.
//
// The backup download is deliberately NOT in this set. It hands out the whole
// database, keys included, so it stays behind the session or the CLI token.
var storageMaintenancePaths = map[string]bool{
	"/api/settings/database/prune":       true,
	"/api/settings/database/prune-usage": true,
	"/api/settings/database/vacuum":      true,
}

// deviceTokenReadPaths is the complete set of dashboard routes a paired device
// may read. It is an allowlist on purpose: the gate fails closed, so a route
// added tomorrow is admin-only until someone decides it belongs to a phone.
//
// These six are what a phone shows: the status snapshot, the alert list the
// dashboard bell draws (a phone can only notify about what it can read), the
// connection list (to name what is offline), the combo definitions a live flow is
// drawn from, the provider quota table, and the SSE usage stream, which the SPA
// reads with fetch() and therefore with a header. The combo list carries names
// and model ids — configuration, never a credential.
var deviceTokenReadPaths = map[string]bool{
	"/api/dashboard/status": true,
	"/api/dashboard/alerts": true,
	"/api/connections":      true,
	"/api/combos":           true,
	"/api/usage/providers":  true,
	"/api/usage/stream":     true,
}

// deviceTokenReadable reports whether a device credential may read this request.
// Read means GET on an allowlisted path; everything else is refused, so the
// credential can never change gateway state. HEAD is not in the set: chi mounts
// no HEAD route, so every path answers 405 to one whatever the credential, and
// allowing it here would only advertise an access this router does not have.
func deviceTokenReadable(r *http.Request) bool {
	if r.Method != http.MethodGet {
		return false
	}
	return deviceTokenReadPaths[r.URL.Path]
}

// deviceTokenCredential returns the device credential the request presents.
//
// The header wins because it is what the SPA sends on every API call; the
// cookie is the fallback because a browser navigation cannot set a header, and
// without it a phone holding only a device token never reaches the SPA at all.
func deviceTokenCredential(r *http.Request) string {
	if value := r.Header.Get(auth.DeviceTokenHeader); value != "" {
		return value
	}
	cookie, err := r.Cookie(auth.DeviceTokenCookie)
	if err != nil {
		return ""
	}
	return strings.TrimSpace(cookie.Value)
}

// validDeviceToken reports whether the request carries a stored device
// credential. The token names its own row, so a malformed value is refused
// without touching storage.
func validDeviceToken(repo *db.Repo, r *http.Request) bool {
	raw := deviceTokenCredential(r)
	id, ok := auth.ParseDeviceToken(raw)
	if !ok {
		return false
	}
	storedHash, found, err := repo.DeviceTokenHash(id)
	if err != nil || !found {
		return false
	}
	return auth.DeviceTokenHashMatches(raw, storedHash)
}

// RequireConsoleLogAuth gates console-log APIs to dashboard sessions or the
// local CLI token. Engine client API keys never grant access to operational
// logs, and requireLogin=false still allows an unauthenticated local dashboard.
func RequireConsoleLogAuth(repo *db.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !auth.RequireLogin(repo) ||
				auth.SessionValid(r) ||
				auth.ValidCLIToken(r.Header.Get(auth.CLITokenHeader)) {
				next.ServeHTTP(w, r)
				return
			}
			handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: dashboard session required")
		})
	}
}

// CallerIsDashboardPrivileged reports whether the request should be served
// secret material, as opposed to an engine client key.
//
// The dashboard gate admits three kinds of caller: a valid session cookie, the
// local CLI token, and — when requireLogin is off — anything at all. The first
// two are operator credentials. The third is not a credential, but it is the
// default local install reaching its own dashboard over loopback and the only
// way that install could manage keys at all; excluding it would show an
// operator with login disabled a table of masks and no way to reveal one.
// An engine client key is the single excluded caller: it is handed to a client
// app, and F-6 existed so it could not dump the rest of the key set.
func CallerIsDashboardPrivileged(repo *db.Repo, r *http.Request) bool {
	if !auth.RequireLogin(repo) {
		return true
	}
	return auth.SessionValid(r) ||
		auth.ValidCLIToken(r.Header.Get(auth.CLITokenHeader))
}

// RequireAdminAuth ensures that only requests with a valid dashboard session
// (auth_token cookie) or local CLI token (x-9r-cli-token) can proceed. Client
// API keys are rejected.
//
// The password header is admitted on exactly one path — the backup download —
// whose handler re-verifies it against the stored hash before exporting.
// Without that exception the re-check was unreachable over HTTP, so the step-up
// path existed only in tests mounting the handler directly, and an operator
// scripting a backup had no credential that worked from outside the process.
// The scoping is load-bearing: this gate fronts /api/version/shutdown,
// /api/version/update and /admin/health/reset, whose handlers verify no
// credential of their own, so accepting the header by presence there turned an
// arbitrary header into remote shutdown, remote self-update, and a health reset.
func RequireAdminAuth() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.SessionValid(r) ||
				auth.ValidCLIToken(r.Header.Get(auth.CLITokenHeader)) ||
				allowsPasswordHeader(r.URL.Path) && r.Header.Get(DashboardPasswordHeader) != "" {
				next.ServeHTTP(w, r)
				return
			}
			handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: admin session or CLI token required")
		})
	}
}

func RequireDashboardAuth(repo *db.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// Always-protected routes strictly require valid session cookie or CLI token (upstream parity).
			// API keys and requireLogin=false are forbidden here. The dashboard
			// password header is admitted only on the backup download, which
			// re-verifies it against the stored hash — without that the step-up
			// credential could never reach the handler over HTTP, so a scripted
			// backup had no working credential (issue #47). The other
			// always-protected paths verify no credential themselves, so a header
			// present on them must not count as anything (see allowsPasswordHeader).
			if IsAlwaysProtectedPath(r.URL.Path) {
				if auth.SessionValid(r) ||
					auth.ValidCLIToken(r.Header.Get(auth.CLITokenHeader)) ||
					allowsPasswordHeader(r.URL.Path) && r.Header.Get(DashboardPasswordHeader) != "" {
					next.ServeHTTP(w, r)
					return
				}
				// The three storage-maintenance actions are the one exception:
				// with login off the dashboard operator has no session to
				// present, and refusing them there leaves the profile page
				// with buttons that can only ever answer 401. An install that
				// requires a login keeps the full gate above.
				if storageMaintenancePaths[r.URL.Path] && !auth.RequireLogin(repo) {
					next.ServeHTTP(w, r)
					return
				}
				handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: admin session or CLI token required")
				return
			}

			if !auth.RequireLogin(repo) || auth.SessionValid(r) {
				next.ServeHTTP(w, r)
				return
			}
			if auth.ValidCLIToken(r.Header.Get(auth.CLITokenHeader)) {
				next.ServeHTTP(w, r)
				return
			}
			// A paired device is a credential of its own, and a read-only one: it
			// reaches the panel routes and nothing else. It is checked after the
			// operator credentials so a phone can never shadow a session, and the
			// two refusals are distinct on purpose — an unusable token is 401 (fix
			// the pairing), a valid token on a write route is 403 (that route is
			// not for this credential).
			if deviceTokenCredential(r) != "" {
				if !validDeviceToken(repo, r) {
					handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: device token not recognised")
					return
				}
				if !deviceTokenReadable(r) {
					handlerutil.WriteJSONError(w, http.StatusForbidden, "Forbidden: a device token is read-only")
					return
				}
				next.ServeHTTP(w, r)
				return
			}
			// A client API key is deliberately NOT an admin credential here.
			// It used to be, for "CLI and built-in dashboard key" compatibility,
			// which meant every engine key pasted into Cursor, Claude Code or a
			// CI job also managed the gateway: create and delete connections and
			// keys, rewrite settings, edit combos and proxies, rotate the vault.
			// Those keys are made to leave this machine, so a leak turned a
			// consumer credential into full control of the panel. Administration
			// is now the session cookie or the local CLI token, and nothing else.
			handlerutil.WriteJSONError(w, http.StatusUnauthorized, "Unauthorized: dashboard session or CLI token required")
		})
	}
}

// RequireDashboardPage redirects browser navigations to /login when login is
// required and the session cookie is missing, mirroring upstream's
// dashboardGuard redirect for /dashboard routes. A tunnel/tailscale host with
// dashboard access disabled is also bounced to /login (upstream parity).
func RequireDashboardPage(repo *db.Repo) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if auth.RequireLogin(repo) && tunnelPageBlocked(repo, r) {
				http.Redirect(w, r, "/login", http.StatusFound)
				return
			}
			if !auth.RequireLogin(repo) || auth.SessionValid(r) {
				next.ServeHTTP(w, r)
				return
			}
			// A paired phone holds a read-only device credential and no session,
			// and a page navigation cannot send a header — so the credential is
			// read from its cookie here. Admitting the shell grants nothing on
			// its own: RequireDashboardAuth still decides what the page may read,
			// and a device token reaches only the allowlisted reads (S5).
			if validDeviceToken(repo, r) {
				next.ServeHTTP(w, r)
				return
			}
			http.Redirect(w, r, "/login", http.StatusFound)
		})
	}
}

// tunnelPageBlocked reports whether the navigation arrives via a
// tunnel/tailscale hostname whose dashboard access is disabled.
func tunnelPageBlocked(repo *db.Repo, r *http.Request) bool {
	raw, err := repo.GetSettingsRaw()
	if err != nil || raw == nil {
		return false
	}
	return auth.TunnelLoginBlocked(r, raw)
}
