package proxy

import (
	"fmt"
	"net/http"
	"net/url"
	"strings"
)

// maxRedirectHops bounds a redirect chain on the inference path.
//
// Ten is net/http's own default. It is named here so the bound is a stated
// decision rather than an implicit one, and so a test can pin it.
const maxRedirectHops = 10

// credentialHeaders are the headers that carry a provider credential. A
// redirect may move them to another host only when the operator named that
// host, which is what the origin comparison below enforces.
var credentialHeaders = []string{"Authorization", "X-Api-Key", "Api-Key", "Cookie"}

// SafeRedirectPolicy is the CheckRedirect policy for the inference client.
//
// The inference client speaks to a host the operator configured, carrying an
// API key. net/http leaves three gaps that matter on that path:
//
//   - it follows an https -> http redirect, which puts the key on the wire in
//     clear text, and it follows a hop to another port or an unspecified
//     scheme;
//   - it follows a redirect target that carries userinfo, which is how Basic
//     credentials are smuggled into a host nobody named;
//   - it strips Authorization and Cookie only when the *hostname* changes, so a
//     hop to a subdomain, or to another port of the same host, keeps sending
//     them. Private-IP SSRF is already covered by the safe dialer
//     (NewSafeTransport), which guards every hop; this policy closes the
//     credential gaps the dialer cannot see.
//
// The allowed origin is derived from via[0].URL — the request the gateway
// itself built from the connection's baseUrl — so the policy needs no
// per-request state and the shared client can carry it.
//
// An http -> https upgrade on the same host is allowed: it is the common
// legitimate redirect and it strictly improves the connection. Every other
// change of origin is allowed only when the chain carries no credential.
//
// The policy's own error names hosts, never the full URL: a query string can
// hold a key. That is not enough on its own — net/http wraps this error in a
// *url.Error carrying the whole target URL — so the caller that renders or logs
// it must go through handlerutil.SanitizedUpstreamError, which is where the
// query, fragment and userinfo are actually removed.
func SafeRedirectPolicy(req *http.Request, via []*http.Request) error {
	if req == nil || req.URL == nil {
		return fmt.Errorf("redirect target is missing a URL")
	}
	if len(via) == 0 {
		return nil
	}
	if len(via) > maxRedirectHops {
		return fmt.Errorf("redirect stopped after %d hops", maxRedirectHops)
	}

	next := req.URL
	prev := via[len(via)-1]
	if prev != nil && prev.URL != nil &&
		strings.EqualFold(prev.URL.Scheme, "https") && !strings.EqualFold(next.Scheme, "https") {
		return fmt.Errorf("redirect refuses to downgrade https to %q on %s", strings.ToLower(next.Scheme), hostOf(next))
	}
	if next.User != nil {
		return fmt.Errorf("redirect target on %s carries userinfo", hostOf(next))
	}
	if !isHTTPFamily(next.Scheme) {
		return fmt.Errorf("redirect target on %s uses scheme %q, want http or https", hostOf(next), next.Scheme)
	}

	origin := via[0]
	if origin == nil || origin.URL == nil {
		return nil
	}
	if sameOrigin(origin.URL, next) || isSameHostUpgrade(origin.URL, next) {
		return nil
	}
	if carriesCredential(req) || carriesCredential(prev) || carriesCredential(origin) {
		return fmt.Errorf("redirect refuses to move a credential from %s to %s", hostOf(origin.URL), hostOf(next))
	}
	return nil
}

// isHTTPFamily reports whether scheme is one this gateway will follow.
func isHTTPFamily(scheme string) bool {
	return strings.EqualFold(scheme, "http") || strings.EqualFold(scheme, "https")
}

// hostOf renders a URL as host[:port] for an error message, never echoing the
// path or query.
func hostOf(u *url.URL) string {
	if u == nil {
		return "an unknown host"
	}
	return u.Host
}

// sameOrigin reports whether both URLs name the same scheme, host and port.
func sameOrigin(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) &&
		strings.EqualFold(hostnameOf(a), hostnameOf(b)) &&
		effectivePort(a) == effectivePort(b)
}

// isSameHostUpgrade reports whether b is a stays-on-the-same-host upgrade to
// https.
//
// Only the hostname is compared. The port moves with the scheme, and an operator
// may well name one on the http side ("http://host:8080"); an explicit port that
// changes on an http -> https hop is still the same owner's host, and the hop is
// the encrypted one, so refusing it would break the case the rule exists to
// allow. A hop that does not upgrade, or that changes the hostname, is not this
// case.
func isSameHostUpgrade(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, "http") &&
		strings.EqualFold(b.Scheme, "https") &&
		strings.EqualFold(hostnameOf(a), hostnameOf(b))
}

// hostnameOf lowercases the URL hostname and drops the trailing dot a fully
// qualified name may carry, so comparison is by name and not by spelling.
func hostnameOf(u *url.URL) string {
	if u == nil {
		return ""
	}
	return strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
}

// effectivePort returns the explicit port, or the scheme default when the URL
// omits one.
func effectivePort(u *url.URL) string {
	if u == nil {
		return ""
	}
	if port := u.Port(); port != "" {
		return port
	}
	return defaultPort(u)
}

// defaultPort returns the default port for the URL's scheme.
func defaultPort(u *url.URL) string {
	if u == nil {
		return ""
	}
	switch {
	case strings.EqualFold(u.Scheme, "https"):
		return "443"
	case strings.EqualFold(u.Scheme, "http"):
		return "80"
	}
	return ""
}

// carriesCredential reports whether the request still holds a credential
// header. net/http removes some of them before calling CheckRedirect, which is
// why the caller inspects the previous requests in the chain as well.
func carriesCredential(req *http.Request) bool {
	if req == nil {
		return false
	}
	for _, name := range credentialHeaders {
		if req.Header.Get(name) != "" {
			return true
		}
	}
	return false
}
