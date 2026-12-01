package executor

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"nox9go/proxy/internal/proxy"
)

// cursorAuthRequest builds an OpenAI request whose connection carries a Cursor
// user API key and points at a fake upstream that serves both the exchange and
// the Run RPC.
func cursorAuthRequest(apiKey, baseURL string, client *http.Client) *Request {
	req := cursorTestRequest(`{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, false, client)
	req.APIKey = apiKey
	req.Config.BaseURL = baseURL
	return req
}

// cursorExchangeHandler answers the exchange path with the given status and
// body, and every other path with the Run answer.
func cursorExchangeHandler(status int, body string, runCalls *atomic.Int32, run http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cursorAPIKeyExchangePath {
			w.WriteHeader(status)
			_, _ = io.WriteString(w, body)
			return
		}
		runCalls.Add(1)
		run(w, r)
	}
}

func TestForwardCursorExchangeRejectedKey(t *testing.T) {
	for _, status := range []int{http.StatusUnauthorized, http.StatusForbidden} {
		t.Run(http.StatusText(status), func(t *testing.T) {
			var runCalls atomic.Int32
			server := httptest.NewServer(cursorExchangeHandler(status, `{"error":"invalid api key"}`,
				&runCalls, func(w http.ResponseWriter, r *http.Request) {
					t.Errorf("Run was called after the exchange rejected the key")
				}))
			t.Cleanup(server.Close)

			key := fmt.Sprintf("crsr_rejected_%d_0123456789", status)
			err := forwardCursorProto(httptest.NewRecorder(), cursorAuthRequest(key, server.URL, server.Client()))

			var upstreamErr *proxy.UpstreamError
			if !errors.As(err, &upstreamErr) {
				t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
			}
			if upstreamErr.StatusCode != http.StatusUnauthorized {
				t.Errorf("status = %d, want 401", upstreamErr.StatusCode)
			}
			body := string(upstreamErr.Body)
			for _, want := range []string{"API key", "rejected"} {
				if !strings.Contains(body, want) {
					t.Errorf("body = %s, want it to name the rejected key (%q)", body, want)
				}
			}
			if strings.Contains(body, key) {
				t.Errorf("body = %s, leaks the API key", body)
			}
			if got := runCalls.Load(); got != 0 {
				t.Errorf("Run calls = %d, want 0", got)
			}
		})
	}
}

func TestForwardCursorExchangeWithoutAccessTokenIsAnError(t *testing.T) {
	for _, body := range []string{`{}`, `{"refreshToken":"only-refresh"}`, `not json`} {
		t.Run(body, func(t *testing.T) {
			var runCalls atomic.Int32
			server := httptest.NewServer(cursorExchangeHandler(http.StatusOK, body,
				&runCalls, func(w http.ResponseWriter, r *http.Request) {
					t.Errorf("Run was called without an exchanged access token")
				}))
			t.Cleanup(server.Close)

			key := "crsr_no_access_token_" + strings.ReplaceAll(body, " ", "_")
			err := forwardCursorProto(httptest.NewRecorder(), cursorAuthRequest(key, server.URL, server.Client()))

			var upstreamErr *proxy.UpstreamError
			if !errors.As(err, &upstreamErr) {
				t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
			}
			if upstreamErr.StatusCode != http.StatusBadGateway {
				t.Errorf("status = %d, want 502", upstreamErr.StatusCode)
			}
			if got := runCalls.Load(); got != 0 {
				t.Errorf("Run calls = %d, want 0", got)
			}
		})
	}
}

func TestForwardCursorExchangesAPIKey(t *testing.T) {
	var runCalls atomic.Int32
	var runAuth string
	server := httptest.NewServer(cursorExchangeHandler(http.StatusOK, `{"accessToken":"exchanged-session-token"}`,
		&runCalls, func(w http.ResponseWriter, r *http.Request) {
			runAuth = r.Header.Get("authorization")
			w.Header().Set("content-type", "application/connect+proto")
			_, _ = w.Write(cursorAnswerFrame("hello"))
		}))
	t.Cleanup(server.Close)

	rec := httptest.NewRecorder()
	err := forwardCursorProto(rec, cursorAuthRequest("crsr_exchange_ok_0123456789", server.URL, server.Client()))
	if err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if runAuth != "Bearer exchanged-session-token" {
		t.Errorf("Run authorization = %q, want the exchanged session token", runAuth)
	}
	if got := runCalls.Load(); got != 1 {
		t.Errorf("Run calls = %d, want 1", got)
	}
	if !strings.Contains(rec.Body.String(), "hello") {
		t.Errorf("body = %s, want the assistant text", rec.Body.String())
	}
}

func TestForwardCursorReExchangesOnceOnRun401(t *testing.T) {
	var exchangeCalls atomic.Int32
	var runCalls atomic.Int32
	var secondAuth string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cursorAPIKeyExchangePath {
			n := exchangeCalls.Add(1)
			fmt.Fprintf(w, `{"accessToken":"session-%d"}`, n)
			return
		}
		n := runCalls.Add(1)
		if n == 1 {
			w.WriteHeader(http.StatusUnauthorized)
			_, _ = io.WriteString(w, "expired session")
			return
		}
		secondAuth = r.Header.Get("authorization")
		w.Header().Set("content-type", "application/connect+proto")
		_, _ = w.Write(cursorAnswerFrame("after retry"))
	}))
	t.Cleanup(server.Close)

	rec := httptest.NewRecorder()
	err := forwardCursorProto(rec, cursorAuthRequest("crsr_retry_once_0123456789", server.URL, server.Client()))
	if err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	if exchangeCalls.Load() != 2 {
		t.Errorf("exchange calls = %d, want 2 (cache dropped, one re-exchange)", exchangeCalls.Load())
	}
	if runCalls.Load() != 2 {
		t.Errorf("Run calls = %d, want 2 (one retry)", runCalls.Load())
	}
	if secondAuth != "Bearer session-2" {
		t.Errorf("retry authorization = %q, want the re-exchanged token", secondAuth)
	}
	if !strings.Contains(rec.Body.String(), "after retry") {
		t.Errorf("body = %s, want the retried answer", rec.Body.String())
	}
}

func TestForwardCursorRepeatedRun401FailsWithoutLooping(t *testing.T) {
	var exchangeCalls atomic.Int32
	var runCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cursorAPIKeyExchangePath {
			n := exchangeCalls.Add(1)
			fmt.Fprintf(w, `{"accessToken":"session-%d"}`, n)
			return
		}
		runCalls.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = io.WriteString(w, "unauthorized")
	}))
	t.Cleanup(server.Close)

	key := "crsr_repeat_401_0123456789"
	err := forwardCursorProto(httptest.NewRecorder(), cursorAuthRequest(key, server.URL, server.Client()))

	var upstreamErr *proxy.UpstreamError
	if !errors.As(err, &upstreamErr) {
		t.Fatalf("error = %T %v, want *proxy.UpstreamError", err, err)
	}
	if upstreamErr.StatusCode != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", upstreamErr.StatusCode)
	}
	if exchangeCalls.Load() != 2 {
		t.Errorf("exchange calls = %d, want exactly 2", exchangeCalls.Load())
	}
	if runCalls.Load() != 2 {
		t.Errorf("Run calls = %d, want exactly 2", runCalls.Load())
	}
	if body := string(upstreamErr.Body); strings.Contains(body, key) {
		t.Errorf("body = %s, leaks the API key", body)
	}
}

func TestForwardCursorReusesExchangedSession(t *testing.T) {
	var exchangeCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == cursorAPIKeyExchangePath {
			exchangeCalls.Add(1)
			_, _ = io.WriteString(w, `{"accessToken":"cached-session-token"}`)
			return
		}
		w.Header().Set("content-type", "application/connect+proto")
		_, _ = w.Write(cursorAnswerFrame("ok"))
	}))
	t.Cleanup(server.Close)

	key := "crsr_cached_0123456789"
	for i := 0; i < 2; i++ {
		if err := forwardCursorProto(httptest.NewRecorder(), cursorAuthRequest(key, server.URL, server.Client())); err != nil {
			t.Fatalf("ForwardCursor call %d: %v", i+1, err)
		}
	}
	if got := exchangeCalls.Load(); got != 1 {
		t.Errorf("exchange calls = %d, want 1 (second call reuses the session)", got)
	}
}
