package chat

import (
	json "encoding/json/v2"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"nox9go/proxy/internal/constants"
)

// brief429RetryTolerance is the longest wait a rate-limited upstream may ask
// for and still be worth repeating on the same client turn. It is the router's
// own base backoff (providers.BackoffConfig.BaseMs): at or under it the account
// is very likely free again by the time the next attempt runs, so an ordinary
// burst is absorbed instead of surfacing a 429. Above it the quota window is
// spent, and re-sending to the same account only deepens Google's backoff
// instead of letting the next account serve the turn.
const brief429RetryTolerance = 2 * time.Second

// comboRetryWaitCap bounds how long a fully-failed combo pass will hold the
// request before retrying. Longer upstream Retry-After values are surfaced via
// the Retry-After header instead so the client decides. A 429 is held to the
// stricter brief429RetryTolerance: unlike a transient 5xx, a long Retry-After
// on a 429 names a quota window that waiting out here cannot shorten.
const comboRetryWaitCap = 8 * time.Second

// comboPassRetryWait returns how long to hold a fully-failed combo pass before
// repeating it, or 0 when the pass must not be repeated.
//
// earliest is the smallest Retry-After any candidate asked for; rateLimited
// reports whether a 429 was among the failures. When it was, only a wait
// inside brief429RetryTolerance earns another pass — a longer one means every
// candidate in the pool is out of quota, and retrying is what kept the same
// limited accounts absorbing the client's retries.
func comboPassRetryWait(earliest time.Duration, rateLimited bool) time.Duration {
	limit := comboRetryWaitCap
	if rateLimited {
		limit = brief429RetryTolerance
	}
	if earliest <= 0 || earliest > limit {
		return 0
	}
	return earliest
}

// mistral429CooldownFloor is how long a Mistral account stays out of rotation
// after a 429 that announced no window of its own.
//
// Mistral's free tier answers a 1 RPS burst, while the classifier's base
// backoff for a 429 is two seconds. That put the account back in the pool
// before the burst that exhausted it had drained, so the next request re-picked
// it and earned another 429 — the same account, visibly "rate limited" over and
// over. An announced Retry-After is still honoured exactly: this floor only
// covers the case where the upstream said nothing.
const mistral429CooldownFloor = 10 * time.Second

// retryableCooldownSec returns how long a failed account must stay out of
// rotation, in seconds, given the classifier's own backoff as the baseline.
//
// A 429 names the window the account is out for, in either direction: honour a
// long one and the next request no longer re-picks an exhausted account (the
// old code locked it for the classifier's 2s base, so the same limited account
// came back two seconds later and absorbed another failing request), and
// honour a short one and the bounded second pass below actually finds the
// account again instead of waiting out a lock it set itself. Every other
// status keeps the quota-reset reading it has always had. maxResetCooldown
// stops a hostile or nonsensical duration from parking an account forever.
//
// CodeBuddy is the exception: its 429 body names an absolute reset instant
// ("... reset at 2026-10-28 11:29:25 UTC+8 ..."). That instant is honoured
// exactly — no 2h clamp — because the account is genuinely unusable until
// then. provider names the failing provider so the CodeBuddy branch can be
// scoped without touching other providers.
func retryableCooldownSec(provider string, statusCode int, base time.Duration, ue *upstreamError) int {
	cooldown := base
	dailyLimit := false
	if ue != nil && len(ue.Body) > 0 {
		dailyLimit = isDailyLimitError(extractErrorText(ue.Body)) || isDailyLimitError(string(ue.Body))
	}
	if isXKiroProvider(provider) && (statusCode == http.StatusTooManyRequests || statusCode == http.StatusPaymentRequired || dailyLimit) {
		dailyLimit = true
		if wait, ok := retryAfterWait(ue); ok {
			cooldown = wait
		} else if dur, ok := extractResetDuration(ue.Body); ok {
			cooldown = dur
		} else {
			cooldown = dailyLimitFallbackCooldown
		}
	} else if statusCode == http.StatusTooManyRequests {
		if wait, ok := retryAfterWait(ue); ok {
			cooldown = wait
		} else if isMistralProvider(provider) && cooldown < mistral429CooldownFloor {
			// The upstream named no window, so the classifier's base is the
			// only answer left — and for Mistral it is shorter than the
			// burst that earned the 429, which is how one account kept
			// absorbing the next request and earning another one.
			cooldown = mistral429CooldownFloor
		} else if dailyLimit {
			// A daily free-tier window announced no reset: park for a full
			// day instead of the backoff ladder's minutes.
			cooldown = dailyLimitFallbackCooldown
		}
	} else if dur, ok := extractResetDuration(ue.Body); ok {
		cooldown = dur
	}
	// CodeBuddy reports an absolute reset instant in the 429 message body.
	// Honour it exactly: the account stays locked until then, not 2h.
	if isCodebuddyProvider(provider) && statusCode == http.StatusTooManyRequests && ue != nil {
		if resetAt, ok := codebuddyResetAt(ue.Body); ok && resetAt.After(time.Now()) {
			return ceilSeconds(time.Until(resetAt))
		}
	}
	// A daily window is legitimately longer than the 2h clamp that guards
	// against a hostile duration; only daily limits earn the wider cap.
	if dailyLimit {
		return ceilSeconds(min(cooldown, maxDailyResetCooldown))
	}
	return ceilSeconds(min(cooldown, maxResetCooldown))
}

// isMistralProvider reports whether provider is Mistral. Scoping the 429 floor
// by provider keeps every other provider on the classifier's own reading of its
// error; there is no cross-provider aliasing here, only" mistral" itself.
func isMistralProvider(provider string) bool {
	return strings.EqualFold(provider, "mistral")
}

// isXKiroProvider reports whether provider is xKiro (xkiro or xk).
func isXKiroProvider(provider string) bool {
	return strings.EqualFold(provider, "xkiro") || strings.EqualFold(provider, "xk")
}

// passRetry is the rate-limit bookkeeping for one combo pass. The OpenAI and
// Claude combo loops need the same three answers — how long to hold before
// repeating the pass, what to tell the client, and whether a 429 was among the
// failures — and keeping them together stops the two endpoints from drifting
// apart on a contract only one of them would enforce.
type passRetry struct {
	earliest    time.Duration
	rateLimited bool
}

// note folds an upstream failure into the pass-wide wait.
func (p *passRetry) note(ue *upstreamError) {
	if ue.StatusCode == http.StatusTooManyRequests {
		p.rateLimited = true
	}
	if wait, ok := retryAfterWait(ue); ok && (p.earliest == 0 || wait < p.earliest) {
		p.earliest = wait
	}
}

// reset starts a fresh pass: the previous one's exclusions and waits do not
// carry over.
func (p *passRetry) reset() { *p = passRetry{} }

// wait returns how long to hold before repeating the pass, or 0 when the pass
// must not be repeated.
func (p *passRetry) wait() time.Duration { return comboPassRetryWait(p.earliest, p.rateLimited) }

// writeError answers the client with lastErr, publishing the earliest
// Retry-After the pass collected three ways: the Retry-After header, the
// human-readable suffix on the error message, and the reset_at / retry_after
// pair in the JSON error object. The body fields exist because a client that
// never surfaces headers — a browser SDK, a log-only integration — has no
// other way to learn when the combo becomes usable again.
//
// Without a usable reset the upstream body is forwarded untouched: an invented
// reset instant would send clients into a retry loop against a quota with no
// known end.
func (p *passRetry) writeError(cw *committedResponseWriter, lastErr *upstreamError) {
	// Set before any branch so the pass-through path below is a JSON body
	// too. The upstream content type is not trusted here: a 429 served as
	// text/html is what makes an SDK report a parse crash instead of a quota.
	cw.Header().Set(constants.HeaderContentType, constants.ContentTypeJSON)
	if p.earliest > 0 {
		sec := max(ceilSeconds(p.earliest), 1)
		cw.Header().Set("Retry-After", strconv.Itoa(sec))
		retryAt := time.Now().UTC().Add(p.earliest)
		retryHuman := formatRetryAfter(retryAt.Format(time.RFC3339))
		var errBody map[string]any
		if err := json.Unmarshal(lastErr.Body, &errBody); err == nil {
			if errObj, ok := errBody["error"].(map[string]any); ok {
				if msg, _ := errObj["message"].(string); msg != "" {
					errObj["message"] = msg + " (" + retryHuman + ")"
					// The instant has to travel as data, not only as prose:
					// only a human reads "reset after 2m 30s", and a client
					// that never surfaces the header has nothing else left.
					errObj["reset_at"] = retryAt.Format(time.RFC3339)
					errObj["retry_after"] = sec
					updated, _ := json.Marshal(errBody)
					cw.WriteHeader(lastErr.StatusCode)
					cw.Write(updated)
					return
				}
			}
		}
	}
	cw.WriteHeader(lastErr.StatusCode)
	cw.Write(lastErr.Body)
}

// retryAfterWait reports how long the upstream asked the client to wait before
// re-sending. It reads both carriers a rate limit uses — the Retry-After
// response header and the google.rpc.RetryInfo payload in the JSON body — plus
// the quota-reset forms extractRetryAfter already knows. The longest value wins,
// because a wait is only over when every source's window has passed.
func retryAfterWait(ue *upstreamError) (time.Duration, bool) {
	if ue == nil {
		return 0, false
	}
	var longest time.Duration
	found := false
	note := func(d time.Duration, ok bool) {
		if ok && d > longest {
			longest, found = d, true
		}
	}
	note(parseRetryAfterHeader(ue.Header.Get("Retry-After")))
	note(parseRetryAfterMS(ue.Header.Get("retry-after-ms")))
	note(parseRateLimitReset(ue.Header.Get("X-RateLimit-Reset")))
	note(rateLimitResetInBody(ue.Body))
	note(resetsAtClock(ue.Body))
	note(retryInfoDelay(ue.Body))
	// extractRetryAfter already resolves quotaResetDelay, "Resets in X" and the
	// retryAfter/retry_after/resetsAt/resets_at fields; re-reading its string
	// keeps one owner of the field names.
	note(parseRetryAfterValue(extractRetryAfter(ue.Body)))
	note(anthropicUnifiedResetWait(ue))
	return longest, found
}

// anthropicMaxRateLimitWindow is the longest wait Anthropic's unified rate
// limit may legitimately name: its widest window is 7 days and the hourly
// window can add one hour on top, so anything beyond that is a broken or
// hostile header rather than a reset.
const anthropicMaxRateLimitWindow = 7*24*time.Hour + time.Hour

// anthropicUnifiedResetWait reads Anthropic's native unified rate-limit reset
// headers (anthropic-ratelimit-unified-*). The gate must pass first: a
// "rejected" status on the 5h or 7d window means the credential is spent, and
// the reset headers only then name a window worth honouring. A reset is read
// when its own window is rejected, and the always-on unified-reset header adds
// itself; the longest future value wins, clamped to 7d+1h so no reset can
// publish a wait past Anthropic's own widest window.
func anthropicUnifiedResetWait(ue *upstreamError) (time.Duration, bool) {
	if ue == nil || !anthropicUnifiedRateLimitRejection(ue.Header) {
		return 0, false
	}
	var longest time.Duration
	found := false
	note := func(v string, gate bool) {
		if !gate {
			return
		}
		if d, ok := parseAnthropicUnifiedResetValue(v); ok && d > longest {
			longest, found = d, true
		}
	}
	note(ue.Header.Get("anthropic-ratelimit-unified-reset"), true)
	note(ue.Header.Get("anthropic-ratelimit-unified-5h-reset"), anthropicStatusIs(ue.Header.Get("anthropic-ratelimit-unified-5h-status"), "rejected"))
	note(ue.Header.Get("anthropic-ratelimit-unified-7d-reset"), anthropicStatusIs(ue.Header.Get("anthropic-ratelimit-unified-7d-status"), "rejected"))
	note(ue.Header.Get("anthropic-ratelimit-unified-7d_oi-reset"), anthropicStatusIs(ue.Header.Get("anthropic-ratelimit-unified-7d_oi-status"), "rejected"))
	if found && longest > anthropicMaxRateLimitWindow {
		longest = anthropicMaxRateLimitWindow
	}
	return longest, found
}

// anthropicUnifiedRateLimitRejection reports whether Anthropic's unified
// rate-limit gate is closed for this response: one of the 5h or 7d shared
// windows answered "rejected" and no overage-only rejection is masking it.
// An overage rejection alone means the credential is still healthy for
// ordinary traffic, so the wait must not open for it.
func anthropicUnifiedRateLimitRejection(h http.Header) bool {
	status5h := strings.TrimSpace(h.Get("anthropic-ratelimit-unified-5h-status"))
	status7d := strings.TrimSpace(h.Get("anthropic-ratelimit-unified-7d-status"))
	if anthropicStatusIs(status5h, "rejected") || anthropicStatusIs(status7d, "rejected") {
		return !anthropicOverageOnly(h)
	}
	// The base unified status carries the rejection when the per-window
	// statuses spell nothing out.
	if !anthropicStatusIs(h.Get("anthropic-ratelimit-unified-status"), "rejected") {
		return false
	}
	return !anthropicOverageOnly(h)
}

// anthropicOverageOnly reports whether the rejection comes from the overage
// lane alone while both shared windows are fine: 7d_oi or overage status
// rejected, an overage-disabled reason, or a representative claim naming
// overage — with 5h and 7d allowed or merely warning.
func anthropicOverageOnly(h http.Header) bool {
	overage := anthropicStatusIs(h.Get("anthropic-ratelimit-unified-7d_oi-status"), "rejected") ||
		anthropicStatusIs(h.Get("anthropic-ratelimit-unified-overage-status"), "rejected") ||
		strings.TrimSpace(h.Get("anthropic-ratelimit-unified-overage-disabled-reason")) != "" ||
		strings.Contains(strings.ToLower(h.Get("anthropic-ratelimit-unified-representative-claim")), "overage")
	if !overage {
		return false
	}
	safe := func(v string) bool { return anthropicStatusIs(v, "allowed") || anthropicStatusIs(v, "allowed_warning") }
	return safe(h.Get("anthropic-ratelimit-unified-5h-status")) && safe(h.Get("anthropic-ratelimit-unified-7d-status"))
}

// anthropicStatusIs compares an anthropic-ratelimit-*-status value
// case-insensitively.
func anthropicStatusIs(v, want string) bool {
	return strings.EqualFold(strings.TrimSpace(v), want)
}

// parseAnthropicUnifiedResetValue reads one Anthropic unified reset header.
// A plain number under 1e9 is relative seconds from now; a larger number is a
// unix epoch in seconds; anything else is parsed as an HTTP date. Only a
// reset strictly in the future counts.
func parseAnthropicUnifiedResetValue(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if n, err := strconv.ParseInt(v, 10, 64); err == nil {
		if n < 1_000_000_000 {
			return time.Duration(n) * time.Second, n > 0
		}
		d := time.Until(time.Unix(n, 0))
		return d, d > 0
	}
	if t, err := http.ParseTime(v); err == nil {
		d := time.Until(t)
		return d, d > 0
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		d := time.Until(t)
		return d, d > 0
	}
	return 0, false
}

// parseRetryAfterMS reads a Retry-After expressed in milliseconds
// (retry-after-ms). OpenCode's free-tier gate announces its window this way;
// the seconds-based Retry-After header is parsed separately.
func parseRetryAfterMS(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	ms, err := strconv.ParseInt(v, 10, 64)
	if err != nil || ms <= 0 {
		return 0, false
	}
	return time.Duration(ms) * time.Millisecond, true
}

// parseRateLimitReset reads an X-RateLimit-Reset value, which upstreams spell as
// a unix epoch in seconds (10 digits) or milliseconds (13 digits). OpenRouter's
// daily-limit 429 carries the reset this way (~00:00 UTC of the next day) both
// as an HTTP header and inside error.metadata.headers, which is why a plain
// Retry-After reading left the pair to the backoff ladder's minutes.
func parseRateLimitReset(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n <= 0 {
		return 0, false
	}
	var reset time.Time
	if n >= 1e12 {
		reset = time.UnixMilli(n)
	} else {
		reset = time.Unix(n, 0)
	}
	d := time.Until(reset)
	if d <= 0 {
		return 0, false
	}
	return d, true
}

// rateLimitResetInBody reads the reset OpenRouter nests under
// error.metadata.headers.X-RateLimit-Reset.
func rateLimitResetInBody(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}
	var parsed struct {
		Error struct {
			Metadata struct {
				Headers struct {
					XRateLimitReset string `json:"X-RateLimit-Reset"`
				} `json:"headers"`
			} `json:"metadata"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &parsed); err != nil {
		return 0, false
	}
	return parseRateLimitReset(parsed.Error.Metadata.Headers.XRateLimitReset)
}

// resetsAtClock handles the "They reset at 21:00" notice OpenCode's session
// message shows when the reset is named as a wall-clock time rather than an
// epoch. The time is read as UTC and rolled to the next day when it has already
// passed today. CodeBuddy's "reset at <date> <time>" is not matched: its time
// is preceded by a date, not the bare HH:MM this pattern requires.
var resetsAtClockRegex = regexp.MustCompile(`(?i)resets?\s+at\s+(\d{1,2}):(\d{2})`)

func resetsAtClock(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}
	matches := resetsAtClockRegex.FindStringSubmatch(extractErrorText(body))
	if len(matches) < 3 {
		return 0, false
	}
	hh, err1 := strconv.Atoi(matches[1])
	mm, err2 := strconv.Atoi(matches[2])
	if err1 != nil || err2 != nil || hh < 0 || hh > 23 || mm < 0 || mm > 59 {
		return 0, false
	}
	now := time.Now().UTC()
	next := time.Date(now.Year(), now.Month(), now.Day(), hh, mm, 0, 0, time.UTC)
	if !next.After(now) {
		next = next.Add(24 * time.Hour)
	}
	d := time.Until(next)
	if d <= 0 {
		return 0, false
	}
	return d, true
}

// isDailyLimitError reports whether the error text names a spent daily free-tier
// window. OpenRouter spells it "free-models-per-day" and OpenCode
// "FreeUsageLimitError" / "rate limit exceeded for today"; both reset after
// roughly a day, so the router must not treat them like the per-second burst
// limit the backoff ladder is built for.
func isDailyLimitError(errorText string) bool {
	if errorText == "" {
		return false
	}
	lower := strings.ToLower(errorText)
	for _, marker := range dailyLimitMarkers {
		if strings.Contains(lower, marker) {
			return true
		}
	}
	return false
}

// dailyLimitMarkers are the phrases that mark a daily quota. Deliberately
// specific: "rate limit" and "too many requests" alone must NOT qualify, or the
// per-second burst limits those name would be parked for a day.
var dailyLimitMarkers = []string{
	"free-models-per-day",
	"freeusagelimiterror",
	"free usage limit",
	"daily limit",
	"daily quota",
	"per day",
	"usage limit reached",
	"usage limit has been reached",
	"free allowance",
	"resets at",
	"reset at",
	"1m token",
	"daily token",
}

// retryInfoDelay reads the google.rpc.RetryInfo detail a rate-limited Gemini
// request carries. retryDelay sits on the detail itself, not inside ErrorInfo
// metadata, so extractResetDuration (which only looks for quotaResetDelay there)
// never sees it — and Google's most common carrier of the wait was therefore
// invisible to the whole cooldown/failover path.
func retryInfoDelay(body []byte) (time.Duration, bool) {
	if len(body) == 0 {
		return 0, false
	}
	var rpcErr struct {
		Error struct {
			Details []struct {
				Type        string `json:"@type"`
				RetryDelay  string `json:"retryDelay"`
				MetadataMap struct {
					RetryDelay string `json:"retryDelay"`
				} `json:"metadata"`
			} `json:"details"`
		} `json:"error"`
	}
	if err := json.Unmarshal(body, &rpcErr); err != nil {
		return 0, false
	}
	for _, d := range rpcErr.Error.Details {
		if !strings.Contains(d.Type, "RetryInfo") && d.RetryDelay == "" && d.MetadataMap.RetryDelay == "" {
			continue
		}
		if dur, ok := parseDurationString(d.RetryDelay); ok {
			return dur, true
		}
		if dur, ok := parseDurationString(d.MetadataMap.RetryDelay); ok {
			return dur, true
		}
	}
	return 0, false
}

// parseRetryAfterHeader reads an RFC 9110 Retry-After value: delta-seconds or
// an HTTP-date. Anything else — an empty header, a bare word, a date already in
// the past — carries no usable wait.
func parseRetryAfterHeader(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs <= 0 {
			return 0, false
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
	}
	return 0, false
}

// parseRetryAfterValue reads a Retry-After carried in a JSON body, which
// upstreams spell as an RFC3339 timestamp, a Go duration ("120s") or bare
// seconds ("120").
func parseRetryAfterValue(v string) (time.Duration, bool) {
	v = strings.TrimSpace(v)
	if v == "" {
		return 0, false
	}
	if t, err := time.Parse(time.RFC3339, v); err == nil {
		if d := time.Until(t); d > 0 {
			return d, true
		}
		return 0, false
	}
	return parseDurationString(v)
}

func parseDurationString(v string) (time.Duration, bool) {
	v = strings.TrimRight(strings.TrimSpace(v), ".")
	if v == "" {
		return 0, false
	}
	if d, err := time.ParseDuration(v); err == nil {
		return d, d > 0
	}
	if secs, err := strconv.Atoi(v); err == nil {
		return time.Duration(secs) * time.Second, secs > 0
	}
	return 0, false
}

func ceilSeconds(d time.Duration) int {
	if d <= 0 {
		return 0
	}
	return int((d + time.Second - 1) / time.Second)
}
