package dashboard

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// cursorUsageServer points every endpoint the fetcher knows at one fake server,
// so no test can reach a real host, and resets the memo so a cookie used by one
// test cannot park the matrix for the next one.
func cursorUsageServer(t *testing.T, handler http.HandlerFunc) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(handler)
	previousSummary, previousPeriod := cursorUsageSummaryURL, cursorPeriodUsageURL
	// Distinct paths keep a per-test handler able to tell the two apart.
	cursorUsageSummaryURL = server.URL + "/api/usage-summary"
	cursorPeriodUsageURL = server.URL + "/aiserver.v1.DashboardService/GetCurrentPeriodUsage"
	cursorUsageMemo.Lock()
	cursorUsageMemo.entries = map[string]cursorUsageMemoEntry{}
	cursorUsageMemo.Unlock()
	t.Cleanup(func() {
		cursorUsageSummaryURL, cursorPeriodUsageURL = previousSummary, previousPeriod
		cursorUsageMemo.Lock()
		cursorUsageMemo.entries = map[string]cursorUsageMemoEntry{}
		cursorUsageMemo.Unlock()
		server.Close()
	})
	return server
}

// TestFetchCursorUsageReadsTheCookieAllowance proves the cookie form is what the
// RPC accepts and that both allowances become rows.
func TestFetchCursorUsageReadsTheCookieAllowance(t *testing.T) {
	var gotCookie string
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		gotCookie = r.Header.Get("Cookie")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{
			"billingCycleEnd": "2026-12-31T00:00:00Z",
			"planInfo": {"planName": "Pro"},
			"planUsage": {"totalSpend": 25, "limit": 100},
			"spendLimitUsage": {"totalSpend": 5, "limit": 50}
		}`))
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_abc%3A%3Ajwt")
	if gotCookie != "WorkosCursorSessionToken=user_abc%3A%3Ajwt" {
		t.Errorf("cookie header = %q, want the WorkosCursorSessionToken form", gotCookie)
	}
	if res.plan != "Pro" {
		t.Errorf("plan = %q, want the plan name from planInfo", res.plan)
	}
	if res.message != "" {
		t.Errorf("a successful read must not carry a message, got %q", res.message)
	}
	included, ok := res.quotas["Included"].(map[string]any)
	if !ok {
		t.Fatalf("missing the included allowance: %v", res.quotas)
	}
	if included["used"] != float64(25) || included["total"] != float64(100) {
		t.Errorf("included row = %v, want 25 of 100", included)
	}
	if included["remainingPercentage"] != float64(75) {
		t.Errorf("remainingPercentage = %v, want 75", included["remainingPercentage"])
	}
	if _, ok := res.quotas["On-demand"]; !ok {
		t.Errorf("the on-demand allowance was dropped: %v", res.quotas)
	}
}

// TestFetchCursorUsageFallsBackToBearer keeps the second credential form
// reachable without repeating a request that already succeeded.
func TestFetchCursorUsageFallsBackToBearer(t *testing.T) {
	var bearer string
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Cookie") != "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		bearer = r.Header.Get("Authorization")
		_, _ = w.Write([]byte(`{"planUsage":{"totalSpend":1,"limit":10}}`))
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_abc")
	if bearer != "Bearer user_abc" {
		t.Errorf("authorization = %q, want the bearer fallback", bearer)
	}
	if _, ok := res.quotas["Included"]; !ok {
		t.Errorf("bearer form did not produce a row: %v", res.quotas)
	}
}

// TestFetchCursorUsageWithoutCookieIsNotAnError pins the behaviour the card
// depends on: no session cookie means no allowance to read, not a failure.
func TestFetchCursorUsageWithoutCookieIsNotAnError(t *testing.T) {
	called := false
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		called = true
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "  ")
	if called {
		t.Error("the RPC was called with no session cookie")
	}
	if len(res.quotas) != 0 {
		t.Errorf("quotas = %v, want none", res.quotas)
	}
	if res.message != "" {
		t.Errorf("message = %q, want none: the card shows observed usage instead", res.message)
	}
}

// TestFetchCursorUsageRefusedCredentialIsSilent keeps a stale cookie from
// reading as an account problem on the card.
func TestFetchCursorUsageRefusedCredentialIsSilent(t *testing.T) {
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"code":"unauthenticated","message":"Error"}`))
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_stale")
	if len(res.quotas) != 0 {
		t.Errorf("quotas = %v, want none", res.quotas)
	}
	if res.message != "" {
		t.Errorf("message = %q, want none: a stale cookie is not an account failure", res.message)
	}
}

// TestParseCursorUsageRejectsAnUnknownShape proves the parser reports what it
// cannot read instead of inventing rows.
func TestParseCursorUsageRejectsAnUnknownShape(t *testing.T) {
	raw := []byte(`{"somethingElse":{"value":1}}`)
	var report map[string]any
	if err := json.Unmarshal(raw, &report); err != nil {
		t.Fatalf("decode fixture: %v", err)
	}
	if _, ok := parseCursorUsage(report, raw); ok {
		t.Error("an unknown payload must not produce rows")
	}
}

// TestCursorUsageSnippetIsBounded keeps one log line readable.
func TestCursorUsageSnippetIsBounded(t *testing.T) {
	snippet := cursorUsageSnippet([]byte(strings.Repeat("a", 5000)))
	// 400 bytes kept plus the three-byte ellipsis.
	if len(snippet) > 403 {
		t.Errorf("snippet length = %d, want it bounded", len(snippet))
	}
}

// TestCursorUsageMemoParksARefusal keeps a refused matrix from being retried on
// every 60s dashboard refresh: one refusal, then silence until the TTL.
func TestCursorUsageMemoParksARefusal(t *testing.T) {
	calls := 0
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusUnauthorized)
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_park_me")
	if len(res.quotas) != 0 || res.message != "" {
		t.Fatalf("first refusal must be silent, got %+v", res)
	}
	first := calls
	if first == 0 {
		t.Fatal("the matrix did not run on the first call")
	}
	fetchCursorUsage(context.Background(), "grok_key", "user_park_me")
	if calls != first {
		t.Errorf("calls = %d after a second refresh, want %d: the matrix must stay parked", calls, first)
	}
}

// TestCursorUsageMemoRemembersTheWinningForm keeps a settled connection at one
// request per refresh instead of the whole matrix.
func TestCursorUsageMemoRemembersTheWinningForm(t *testing.T) {
	var attempts int
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		attempts++
		// Only the last form answers, so the winning one is unambiguous.
		if r.Header.Get("Authorization") == "" || r.Header.Get("Cookie") == "" {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		_, _ = w.Write([]byte(`{"planUsage":{"totalSpend":1,"limit":10}}`))
	})

	if res := fetchCursorUsage(context.Background(), "grok_key", "user_winner"); len(res.quotas) == 0 {
		t.Fatalf("expected a row from the combined form: %+v", res)
	}
	before := attempts
	if res := fetchCursorUsage(context.Background(), "grok_key", "user_winner"); len(res.quotas) == 0 {
		t.Fatalf("second read lost the row: %+v", res)
	}
	if got := attempts - before; got != 1 {
		t.Errorf("second refresh made %d attempt(s), want 1 with the known form first", got)
	}
}

// TestCursorUsageSummaryAnswersInOneRequest pins the web endpoint as the first
// choice and the payload shape it really returns: one GET with the session
// cookie, no protocol envelope, no matrix. The body is the observed response of
// cursor.com/api/usage-summary, not a shape invented here.
func TestCursorUsageSummaryAnswersInOneRequest(t *testing.T) {
	const body = `{"billingCycleStart":"2026-11-12T21:38:44.000Z","billingCycleEnd":"2026-12-12T21:38:44.000Z",` +
		`"membershipType":"pro_student","limitType":"user","isUnlimited":false,` +
		`"autoModelSelectedDisplayMessage":"You've used 64% of your included total usage",` +
		`"namedModelSelectedDisplayMessage":"You've used 28% of your included API usage",` +
		`"individualUsage":{"plan":{"enabled":true,"used":2000,"limit":2000,"remaining":0,` +
		`"breakdown":{"included":2000,"bonus":3752,"total":5752},` +
		`"autoPercentUsed":100,"apiPercentUsed":27.666666666666668,"totalPercentUsed":63.911111111111104},` +
		`"onDemand":{"enabled":false,"used":0,"limit":null,"remaining":null}},"teamUsage":{}}`

	var requests int
	var method, path, cookie string
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		requests++
		method, path, cookie = r.Method, r.URL.Path, r.Header.Get("Cookie")
		_, _ = w.Write([]byte(body))
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_web%3A%3Ajwt")
	if requests != 1 {
		t.Errorf("requests = %d, want 1: the summary endpoint answers alone", requests)
	}
	if method != http.MethodGet || !strings.HasSuffix(path, "/usage-summary") {
		t.Errorf("request = %s %s, want GET .../usage-summary", method, path)
	}
	if !strings.HasPrefix(cookie, "WorkosCursorSessionToken=") {
		t.Errorf("cookie header = %q, want the session cookie", cookie)
	}
	if res.plan != "Pro Student" {
		t.Errorf("plan = %q, want the membership rendered for a human", res.plan)
	}
	row, ok := res.quotas["Included"].(map[string]any)
	if !ok {
		t.Fatalf("quotas = %+v, want an Included row", res.quotas)
	}
	// The period granted 2000 included plus 3752 bonus and all of it is spent,
	// so the row is the whole allowance, not "5752 of 2000".
	if row["used"] != 5752.0 || row["total"] != 5752.0 {
		t.Errorf("row = %+v, want used 5752 of 5752", row)
	}
	if row["remainingPercentage"] != 0.0 {
		t.Errorf("remainingPercentage = %v, want 0", row["remainingPercentage"])
	}
	if _, ok := res.quotas["On-demand"]; ok {
		t.Errorf("quotas = %+v, want no On-demand row while it is disabled", res.quotas)
	}
}

// TestCursorUsageSummaryUnknownShapeFallsThrough keeps an unfamiliar web payload
// from hiding the RPC that this code does know how to read.
func TestCursorUsageSummaryUnknownShapeFallsThrough(t *testing.T) {
	var summaryCalls, rpcCalls int
	cursorUsageServer(t, func(w http.ResponseWriter, r *http.Request) {
		if strings.Contains(r.URL.Path, "usage-summary") {
			summaryCalls++
			_, _ = w.Write([]byte(`{"somethingNew":true}`))
			return
		}
		rpcCalls++
		_, _ = w.Write([]byte(`{"planUsage":{"totalSpend":3,"limit":9}}`))
	})

	res := fetchCursorUsage(context.Background(), "grok_key", "user_fall%3A%3Ajwt")
	if summaryCalls == 0 || rpcCalls == 0 {
		t.Fatalf("summaryCalls=%d rpcCalls=%d, want both tried", summaryCalls, rpcCalls)
	}
	if _, ok := res.quotas["Included"]; !ok {
		t.Errorf("quotas = %+v, want the RPC row", res.quotas)
	}
}
