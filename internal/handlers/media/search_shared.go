package media

import (
	json "encoding/json/v2"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"nox9go/proxy/internal/handlerutil"
	"nox9go/proxy/internal/providers"
	"golang.org/x/text/unicode/norm"
)

// Search error envelope shared by handleAntigravitySearch and handleXquikSearch,
// mirroring upstream open-sse/handlers/search errorResult: the original upstream
// status is preserved in a typed error so media.go can map it to the right HTTP
// status instead of collapsing everything to 502.
const (
	defaultSearchMaxResults = 5
	maxSearchMaxResults     = 100
)

// searchUpstreamError carries an upstream search failure with its HTTP status
// and whether another account may be tried (upstream checkFallbackError:
// 4xx request-scoped errors like 400/405/409/422 must not lock the account).
type searchUpstreamError struct {
	Status    int
	Message   string
	Retryable bool
}

func (e *searchUpstreamError) Error() string { return e.Message }

// searchError builds a non-retryable request-scoped search error.
func searchError(status int, msg string) *searchUpstreamError {
	return &searchUpstreamError{Status: status, Message: msg}
}

// searchErrorParts extracts the message and HTTP status from a search error,
// defaulting to 502 for legacy plain errors.
func searchErrorParts(err error) (string, int) {
	var serr *searchUpstreamError
	if errors.As(err, &serr) && serr != nil {
		status := serr.Status
		if status == 0 {
			status = http.StatusBadGateway
		}
		return serr.Message, status
	}
	return err.Error(), http.StatusBadGateway
}

// writeSearchError writes a search failure with its original upstream status
// (upstream errorResult parity) instead of collapsing everything to 502.
func writeSearchError(w http.ResponseWriter, err error) {
	msg, status := searchErrorParts(err)
	handlerutil.WriteJSONError(w, status, msg)
}

// sanitizeSearchQuery mirrors upstream sanitizeQuery (open-sse/handlers/search):
// reject control characters, NFKC-normalize, trim and collapse whitespace.
// Returns "" when the query is empty after normalization.
func sanitizeSearchQuery(query string) string {
	if query == "" {
		return ""
	}
	for _, r := range query {
		if r < 0x20 && r != '\t' && r != '\n' || r == 0x7f {
			return ""
		}
	}
	clean := norm.NFKC.String(query)
	if clean == "" {
		clean = query
	}
	return strings.Join(strings.Fields(clean), " ")
}

// searchRequestTarget adapts a /v1/search request to the shape the provider's
// search API expects. Brave serves its web search as a GET with the term in the
// `q` URL parameter and answers 422 to the gateway's JSON body (issue #1561), so
// every mapped body field becomes a query parameter and the body is dropped.
// A provider that names no SearchMethod keeps the generic POST verbatim.
func searchRequestTarget(cfg *providers.ProviderConfig, endpoint, targetURL, method string, body []byte) (string, string, []byte) {
	if cfg == nil || endpoint != "/v1/search" || cfg.SearchMethod == "" {
		return targetURL, method, body
	}
	if !strings.EqualFold(cfg.SearchMethod, http.MethodGet) {
		return targetURL, cfg.SearchMethod, body
	}
	adapted, ok := searchURLWithParams(targetURL, body, cfg.SearchQueryParams)
	if !ok {
		return targetURL, method, body
	}
	return adapted, http.MethodGet, nil
}

// searchURLWithParams rebuilds targetURL with the mapped body fields as query
// parameters. A body it cannot read reports false, so the caller forwards the
// request as it came: the upstream then answers its own error instead of a
// request this process fabricated from nothing.
func searchURLWithParams(targetURL string, body []byte, params []providers.SearchParam) (string, bool) {
	var fields map[string]any
	if err := json.Unmarshal(body, &fields); err != nil {
		return targetURL, false
	}
	u, err := url.Parse(targetURL)
	if err != nil {
		return targetURL, false
	}
	if len(params) == 0 {
		return u.String(), true
	}
	q := u.Query()
	for _, p := range params {
		if v, ok := searchParamValue(fields[p.Body]); ok {
			q.Set(p.Query, v)
		}
	}
	u.RawQuery = q.Encode()
	return u.String(), true
}

// searchParamValue renders a JSON scalar as a query-parameter value. Objects and
// arrays have no query-string spelling, so they are left to the body.
func searchParamValue(raw any) (string, bool) {
	switch v := raw.(type) {
	case string:
		return v, v != ""
	case float64:
		return strconv.FormatFloat(v, 'f', -1, 64), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}
