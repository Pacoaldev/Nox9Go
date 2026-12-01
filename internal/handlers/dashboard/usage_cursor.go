package dashboard

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"math"
	"net/http"
	"strings"
	"sync"
	"time"

	"nox9go/proxy/internal/log"
)

const cursorUsagePlanLabel = "Cursor"

// cursorUsageSummaryURL is the web API the dashboard itself calls. It is a plain
// GET authenticated by the same session cookie, so it answers in one request
// where the RPC below needs a protocol envelope.
var cursorUsageSummaryURL = "https://cursor.com/api/usage-summary"

// cursorPeriodUsageURL is the dashboard RPC the Cursor IDE calls to draw the
// plan's current billing period. The public Cloud Agents API exposes no account
// quota — GET /v1/me is key identity and /v1/agents/{id}/usage is per-agent
// tokens — so this is the only source of a real allowance.
//
// It is a variable so tests can point the fetcher at a fake upstream.
var cursorPeriodUsageURL = "https://api2.cursor.sh/aiserver.v1.DashboardService/GetCurrentPeriodUsage"

// cursorUsageCookieKey is where the operator's WorkosCursorSessionToken lives
// inside providerSpecificData. The vault already seals this name, so the cookie
// is stored encrypted rather than as plaintext connection data.
const cursorUsageCookieKey = "usageCookie"

// fetchCursorUsage reads the billing period allowance using the session cookie
// the operator pasted from cursor.com.
//
// A failure never becomes an error on the card: the caller decorates a row-less
// response with the traffic this gateway routed, which is true whether or not
// Cursor would answer. Only the shape of the payload is uncertain here, and an
// unrecognized one is reported to the log rather than guessed at.
func fetchCursorUsage(ctx context.Context, apiKey, sessionCookie string) usageResult {
	cookie := strings.TrimSpace(sessionCookie)
	if cookie == "" {
		// No session cookie: no allowance to read. The gateway summary is the
		// honest content, so this is not a failure and carries no message.
		return usageResult{plan: cursorUsagePlanLabel}
	}
	if cursorUsageParked(cookie) {
		// The matrix was refused moments ago; repeating it every refresh would
		// spend the account's requests on an answer already known.
		return usageResult{plan: cursorUsagePlanLabel}
	}
	parsed, form, ok, unparsed := cursorFetchPeriodUsage(ctx, cookie)
	if !ok {
		// A refused or unreadable credential is not an account problem to show
		// on the card: the operator still gets the traffic the gateway routed.
		log.Warn("usage", "cursor period usage unavailable", "provider", "cursor", "form", form)
		return usageResult{plan: cursorUsagePlanLabel}
	}
	if parsed.quotas == nil {
		// An endpoint answered but the payload is a shape this parser does not
		// know. Record it rather than guess, so the next change starts from
		// evidence.
		log.Warn("usage", "cursor usage payload not recognized", "provider", "cursor", "form", form, "body", cursorUsageSnippet(unparsed))
		return usageResult{plan: cursorUsagePlanLabel}
	}
	return parsed
}

// cursorUsageAttempt is one way to read the allowance: an endpoint plus the
// credential form it accepts.
type cursorUsageAttempt struct {
	label  string
	method string
	url    string
	body   []byte
	extras map[string]string
}

// cursorUsageAttempts lists the forms the token can take. The value is a
// "<user>%3A%3A<jwt>" pair, so the forms differ in which half is sent and how
// the separator is encoded. Each entry is a distinct credential form rather
// than a repeated attempt; the one that answers is remembered.
func cursorUsageAttempts(cookie string) []cursorUsageAttempt {
	decoded := strings.ReplaceAll(strings.ReplaceAll(cookie, "%3A%3A", "::"), "%3a%3a", "::")
	jwt := cookie
	if _, after, ok := strings.Cut(decoded, "::"); ok && strings.TrimSpace(after) != "" {
		jwt = strings.TrimSpace(after)
	}
	rpc := func(label string, extras map[string]string) cursorUsageAttempt {
		return cursorUsageAttempt{label: label, method: http.MethodPost, url: cursorPeriodUsageURL, body: []byte("{}"), extras: extras}
	}
	return []cursorUsageAttempt{
		{label: "usage-summary", method: http.MethodGet, url: cursorUsageSummaryURL,
			extras: map[string]string{"Cookie": "WorkosCursorSessionToken=" + cookie}},
		{label: "usage-summary-decoded", method: http.MethodGet, url: cursorUsageSummaryURL,
			extras: map[string]string{"Cookie": "WorkosCursorSessionToken=" + decoded}},
		rpc("cookie-encoded", map[string]string{"Cookie": "WorkosCursorSessionToken=" + cookie}),
		rpc("cookie-decoded", map[string]string{"Cookie": "WorkosCursorSessionToken=" + decoded}),
		rpc("bearer-raw", map[string]string{"Authorization": "Bearer " + cookie}),
		rpc("bearer-jwt", map[string]string{"Authorization": "Bearer " + jwt}),
		rpc("cookie-and-bearer", map[string]string{
			"Cookie":        "WorkosCursorSessionToken=" + cookie,
			"Authorization": "Bearer " + jwt,
		}),
	}
}

// cursorFetchPeriodUsage issues the RPC and returns the payload plus the form
// that answered.
func cursorFetchPeriodUsage(ctx context.Context, cookie string) (usageResult, string, bool, []byte) {
	var lastUnparsed, lastBody = "", []byte(nil)
	attempts := cursorUsageAttempts(cookie)
	if known, ok := cursorUsageMemoLookup(cookie); ok && known != "" {
		attempts = cursorUsageOrderFirst(attempts, known)
	}
	base := map[string]string{
		"Content-Type":             "application/json",
		"Accept":                   "application/json",
		"connect-protocol-version": "1",
		"Origin":                   "https://cursor.com",
		"Referer":                  "https://cursor.com/",
	}
	for _, attempt := range attempts {
		headers := make(map[string]string, len(base)+len(attempt.extras))
		for k, v := range base {
			headers[k] = v
		}
		for k, v := range attempt.extras {
			headers[k] = v
		}
		status, _, body, err := usageDo(ctx, attempt.method, attempt.url, headers, attempt.body)
		if err != nil {
			return usageResult{}, attempt.label, false, nil
		}
		if status >= 200 && status < 300 {
			// A 200 whose payload this parser does not know is not an answer:
			// keep going, so an unfamiliar web shape cannot hide the RPC.
			if parsed, ok := parseCursorUsage(usageJSON(body), body); ok {
				cursorUsageMemoStore(cookie, attempt.label)
				return parsed, attempt.label, true, nil
			}
			lastUnparsed, lastBody = attempt.label, body
			continue
		}
		if status != http.StatusUnauthorized && status != http.StatusForbidden {
			return usageResult{}, attempt.label, false, nil
		}
	}
	cursorUsageMemoStore(cookie, "")
	if lastUnparsed != "" {
		// Reached an endpoint but not a shape this code can read.
		return usageResult{}, lastUnparsed, true, lastBody
	}
	return usageResult{}, "all-rejected", false, nil
}

// cursorUsageOrderFirst puts the form that already answered at the head, so a
// settled connection costs one request instead of the whole matrix.
func cursorUsageOrderFirst(attempts []cursorUsageAttempt, label string) []cursorUsageAttempt {
	for i := range attempts {
		if attempts[i].label != label {
			continue
		}
		ordered := make([]cursorUsageAttempt, 0, len(attempts))
		ordered = append(ordered, attempts[i])
		ordered = append(ordered, attempts[:i]...)
		ordered = append(ordered, attempts[i+1:]...)
		return ordered
	}
	return attempts
}

// cursorUsageMemo remembers, per session cookie, which credential form answered
// and when a refusal may be retried. The dashboard refreshes every 60s, so
// without it a refused cookie would pay for the whole form matrix every minute.
var cursorUsageMemo = struct {
	sync.Mutex
	entries map[string]cursorUsageMemoEntry
}{entries: map[string]cursorUsageMemoEntry{}}

type cursorUsageMemoEntry struct {
	form    string
	retryAt time.Time
}

// cursorUsageMemoTTL bounds how long a refusal is trusted before the matrix is
// tried again. The session cookie rotates on its own schedule, so this only has
// to keep the auto cycle from repeating work a human would not.
const cursorUsageMemoTTL = 10 * time.Minute

// cursorUsageMemoMax bounds the map: it holds at most one entry per distinct
// cookie pasted on this gateway.
const cursorUsageMemoMax = 32

func cursorUsageMemoKey(cookie string) string {
	sum := sha256.Sum256([]byte(cookie))
	return hex.EncodeToString(sum[:8])
}

// cursorUsageMemoLookup returns the settled form, or "" with ok=false when the
// matrix still needs to run.
func cursorUsageMemoLookup(cookie string) (string, bool) {
	key := cursorUsageMemoKey(cookie)
	cursorUsageMemo.Lock()
	defer cursorUsageMemo.Unlock()
	entry, ok := cursorUsageMemo.entries[key]
	if !ok {
		return "", false
	}
	if entry.form == "" {
		if time.Now().Before(entry.retryAt) {
			return "", true
		}
		delete(cursorUsageMemo.entries, key)
		return "", false
	}
	return entry.form, true
}

// cursorUsageMemoStore records the settled form, or "" to park the matrix for
// the TTL after a refusal.
func cursorUsageMemoStore(cookie, form string) {
	entry := cursorUsageMemoEntry{form: form}
	if form == "" {
		entry.retryAt = time.Now().Add(cursorUsageMemoTTL)
	}
	cursorUsageMemo.Lock()
	defer cursorUsageMemo.Unlock()
	if len(cursorUsageMemo.entries) >= cursorUsageMemoMax {
		cursorUsageMemo.entries = map[string]cursorUsageMemoEntry{}
	}
	cursorUsageMemo.entries[cursorUsageMemoKey(cookie)] = entry
}

// cursorUsageParked reports whether the matrix is currently parked. It is a
// separate read so the caller skips the upstream entirely instead of issuing a
// request it already knows the answer to.
func cursorUsageParked(cookie string) bool {
	form, ok := cursorUsageMemoLookup(cookie)
	return ok && form == ""
}

// parseCursorUsage maps the billing-period payload into the quota rows the
// dashboard draws. It reports false when the payload carries no allowance this
// code can read, so the caller can fall back instead of showing zeros.
func parseCursorUsage(report map[string]any, raw []byte) (usageResult, bool) {
	if report == nil {
		return usageResult{}, false
	}
	// The web summary groups the allowances per user, the RPC exposes them flat.
	// Both describe the same billing period, so whichever endpoint answers
	// decides the shape here rather than the endpoint being guessed at.
	if individual, ok := report["individualUsage"].(map[string]any); ok {
		return parseCursorUsageSummary(individual, report)
	}
	plan := cursorUsagePlanLabel
	if info, ok := report["planInfo"].(map[string]any); ok {
		if name := strings.TrimSpace(usageStr(info["planName"])); name != "" {
			plan = name
		}
	}
	resetAt := usageResetTimeToNil(usageResetTime(firstNonEmptyStr(
		usageStr(report["billingCycleEnd"]),
		usageStr(report["billingCycleEndMs"]),
	)))
	quotas := map[string]any{}
	for _, candidate := range []struct{ key, label string }{
		{key: "planUsage", label: "Included"},
		{key: "spendLimitUsage", label: "On-demand"},
	} {
		bucket, ok := report[candidate.key].(map[string]any)
		if !ok {
			continue
		}
		limit, hasLimit := usageFiniteNum(bucket["limit"])
		if !hasLimit || limit <= 0 {
			continue
		}
		spent, hasSpent := usageFiniteNum(bucket["totalSpend"])
		if !hasSpent {
			continue
		}
		quotas[candidate.label] = cursorUsageRow(spent, limit, resetAt)
	}
	if len(quotas) == 0 {
		return usageResult{}, false
	}
	return usageResult{plan: plan, quotas: quotas}, true
}

// cursorUsageRow renders one allowance as a spent/limit row.
func cursorUsageRow(spent, limit float64, resetAt any) map[string]any {
	spent = math.Max(0, spent)
	remaining := math.Max(0, limit-spent)
	remainingPct := 0.0
	if limit > 0 {
		remainingPct = math.Round(remaining/limit*10000) / 100
	}
	return map[string]any{
		"used":                spent,
		"total":               limit,
		"remainingPercentage": remainingPct,
		"resetAt":             resetAt,
		"unlimited":           false,
	}
}

// cursorUsageSnippet bounds a diagnostic body so one log line stays readable.
func cursorUsageSnippet(body []byte) string {
	text := strings.TrimSpace(string(body))
	if len(text) > 400 {
		text = text[:400] + "…"
	}
	if text == "" {
		return "empty body"
	}
	return fmt.Sprint(text)
}

// parseCursorUsageSummary maps the web summary shape:
//
//	{"billingCycleEnd":..., "membershipType":"pro_student", "isUnlimited":false,
//	 "individualUsage":{"plan":{"enabled":true,"used":2000,"limit":2000,
//	   "remaining":0,"breakdown":{"included":2000,"bonus":3752,"total":5752}},
//	   "onDemand":{"enabled":false,"used":0,"limit":null}}}
//
// The plan bucket splits the allowance into what the plan includes plus any
// bonus, so the row reports the whole consumed total against the whole
// allowance: "5752 / 5752" is the truth, "5752 / 2000" is not.
func parseCursorUsageSummary(individual, report map[string]any) (usageResult, bool) {
	plan := cursorUsagePlanLabel
	if membership := strings.TrimSpace(usageStr(report["membershipType"])); membership != "" {
		plan = cursorUsageTitleCase(membership)
	}
	resetAt := usageResetTimeToNil(usageResetTime(usageStr(report["billingCycleEnd"])))

	quotas := map[string]any{}
	if bucket, ok := individual["plan"].(map[string]any); ok && usageTruthy(bucket["enabled"]) {
		if unlimited := usageTruthy(report["isUnlimited"]) || usageTruthy(bucket["unlimited"]); unlimited {
			quotas["Included"] = cursorUsageUnlimitedRow(resetAt)
		} else if row, ok := cursorUsageSummaryRow(bucket, resetAt); ok {
			quotas["Included"] = row
		}
	}
	if bucket, ok := individual["onDemand"].(map[string]any); ok && usageTruthy(bucket["enabled"]) {
		if row, ok := cursorUsageSummaryRow(bucket, resetAt); ok {
			quotas["On-demand"] = row
		}
	}
	if len(quotas) == 0 {
		return usageResult{}, false
	}
	return usageResult{plan: plan, quotas: quotas}, true
}

// cursorUsageSummaryRow renders one summary bucket. The allowance is the plan
// limit plus whatever bonus the period granted, so a spent total above the plain
// limit still lands inside a full bar instead of overflowing it.
func cursorUsageSummaryRow(bucket map[string]any, resetAt any) (map[string]any, bool) {
	limit, hasLimit := usageFiniteNum(bucket["limit"])
	bonus := 0.0
	if breakdown, ok := bucket["breakdown"].(map[string]any); ok {
		if value, ok := usageFiniteNum(breakdown["bonus"]); ok {
			bonus = value
		}
	}
	used, hasUsed := usageFiniteNum(bucket["used"])
	if breakdown, ok := bucket["breakdown"].(map[string]any); ok {
		if value, ok := usageFiniteNum(breakdown["total"]); ok {
			used, hasUsed = value, true
		}
	}
	if !hasUsed && !hasLimit {
		return nil, false
	}
	total := limit + bonus
	if total <= 0 {
		return nil, false
	}
	return cursorUsageRow(used, total, resetAt), true
}

// cursorUsageUnlimitedRow is the shape a plan with no ceiling reports.
func cursorUsageUnlimitedRow(resetAt any) map[string]any {
	return map[string]any{
		"used":                0,
		"total":               0,
		"remainingPercentage": 100,
		"resetAt":             resetAt,
		"unlimited":           true,
	}
}

// cursorUsageTitleCase turns a membership id into a label a human reads:
// "pro_student" becomes "Pro Student".
func cursorUsageTitleCase(value string) string {
	parts := strings.FieldsFunc(value, func(r rune) bool { return r == '_' || r == '-' })
	for i, part := range parts {
		if part == "" {
			continue
		}
		parts[i] = strings.ToUpper(part[:1]) + part[1:]
	}
	if len(parts) == 0 {
		return cursorUsagePlanLabel
	}
	return strings.Join(parts, " ")
}

// usageTruthy reads a JSON boolean that may arrive as a bool or a string.
func usageTruthy(value any) bool {
	switch v := value.(type) {
	case bool:
		return v
	case string:
		return strings.EqualFold(strings.TrimSpace(v), "true")
	}
	return false
}
