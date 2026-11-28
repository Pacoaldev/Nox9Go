package handlerutil

import (
	"errors"
	"net/url"
	"strings"
)

// SanitizedUpstreamError renders an upstream error for a response body or a log
// line with the query string, fragment and userinfo of its URL removed.
//
// A redirect refusal is returned by net/http as a *url.Error that carries the
// whole target URL, so the key a caller put in a query parameter would otherwise
// reach the dashboard body and the log even when the refusal itself names only
// hosts. The redaction belongs here rather than in the redirect policy: the
// policy never sees the wrapper net/http builds around its error.
//
// The URL keeps its scheme, host and path, which is what an operator needs to
// see which endpoint failed. An error that carries no URL, or a URL with nothing
// to redact, is returned exactly as it always was.
func SanitizedUpstreamError(err error) string {
	if err == nil {
		return ""
	}
	var urlErr *url.Error
	if !errors.As(err, &urlErr) || urlErr == nil || urlErr.URL == "" {
		return err.Error()
	}
	clean := withoutSecrets(urlErr.URL)
	if clean == urlErr.URL {
		return err.Error()
	}
	// Rewrite inside the rendered message instead of rebuilding the error: a
	// wrapper such as "upstream error: %v" keeps its own wording, and url.Error
	// keeps its `Op "URL": cause` shape.
	return strings.ReplaceAll(err.Error(), urlErr.URL, clean)
}

// withoutSecrets drops the parts of a URL that can carry a credential: the query
// string, the fragment, and any userinfo. It never adds or reorders anything.
func withoutSecrets(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u == nil {
		return "the upstream endpoint"
	}
	if u.RawQuery == "" && u.Fragment == "" && u.User == nil {
		return raw
	}
	u.RawQuery = ""
	u.Fragment = ""
	u.User = nil
	return u.String()
}
