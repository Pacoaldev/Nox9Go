package handlerutil

import (
	"errors"
	"net/url"
	"strings"
	"testing"
)

// fetchErr builds the error net/http actually hands a caller whose redirect was
// refused: a *url.Error carrying the full target URL, query included.
func fetchErr(t *testing.T, raw string, inner error) error {
	t.Helper()
	return &url.Error{Op: "Post", URL: raw, Err: inner}
}

func TestSanitizedUpstreamErrorDropsTheQueryString(t *testing.T) {
	const secret = "sk-query-SECRET"
	err := fetchErr(t, "https://provider.example/v1/chat/completions?key="+secret+"&alt=sse",
		errors.New("redirect refuses to move a credential from provider.example to other.example"))

	got := SanitizedUpstreamError(err)
	if strings.Contains(got, secret) {
		t.Fatalf("SanitizedUpstreamError echoed the query string: %q", got)
	}
	if !strings.Contains(got, "https://provider.example/v1/chat/completions") {
		t.Errorf("SanitizedUpstreamError = %q, want the scheme, host and path kept so the operator can see which endpoint failed", got)
	}
	if !strings.Contains(got, "refuses to move a credential") {
		t.Errorf("SanitizedUpstreamError = %q, want the underlying reason kept", got)
	}
}

func TestSanitizedUpstreamErrorDropsUserinfo(t *testing.T) {
	err := fetchErr(t, "https://user:pass@provider.example/v1/models", errors.New("boom"))
	got := SanitizedUpstreamError(err)
	if strings.Contains(got, "pass") {
		t.Fatalf("SanitizedUpstreamError echoed the password: %q", got)
	}
}

// A plain error with no URL must survive untouched: the helper is a redactor,
// not a reformatter, and upstream errors are what the operator debugs with.
func TestSanitizedUpstreamErrorLeavesPlainErrorsAlone(t *testing.T) {
	if got, want := SanitizedUpstreamError(errors.New("dial tcp: connection refused")), "dial tcp: connection refused"; got != want {
		t.Errorf("SanitizedUpstreamError = %q, want %q", got, want)
	}
	if got := SanitizedUpstreamError(nil); got != "" {
		t.Errorf("SanitizedUpstreamError(nil) = %q, want empty", got)
	}
}

// A url.Error with no query must render the same message it always did, so the
// redaction cannot be what breaks an operator's usual diagnosis.
func TestSanitizedUpstreamErrorKeepsPlainURLErrorsReadable(t *testing.T) {
	err := fetchErr(t, "https://provider.example/v1/models", errors.New("context deadline exceeded"))
	want := `Post "https://provider.example/v1/models": context deadline exceeded`
	if got := SanitizedUpstreamError(err); got != want {
		t.Errorf("SanitizedUpstreamError = %q, want %q", got, want)
	}
}
