package chat

import (
	"net/http"
	"net/textproto"
	"strconv"
	"testing"
	"time"
)

// anthropicUnifiedResetHeader builds a header map without canonicalisation
// surprises: header names are lower-cased the way a real response would be.
func anthropicUnifiedResetHeader(pairs map[string]string) http.Header {
	h := http.Header{}
	for k, v := range pairs {
		h.Set(textproto.CanonicalMIMEHeaderKey(k), v)
	}
	return h
}

func TestAnthropicUnifiedResetWait(t *testing.T) {
	now := time.Now().UTC()
	futureRFC3339 := now.Add(90 * time.Minute).Format(time.RFC3339)
	pastRFC3339 := now.Add(-time.Hour).Format(time.RFC3339)
	farFuture := now.Add(60 * 24 * time.Hour).Format(time.RFC3339)
	maxClamp := 7*24*time.Hour + time.Hour

	tests := []struct {
		name    string
		header  map[string]string
		wantOK  bool
		minWant time.Duration
		maxWant time.Duration
	}{
		{
			name: "future RFC3339 in unified-reset with base status rejected",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":  futureRFC3339,
				"anthropic-ratelimit-unified-status": "rejected",
			},
			wantOK:  true,
			minWant: 85 * time.Minute,
			maxWant: 95 * time.Minute,
		},
		{
			name: "unix-epoch seconds",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":  formatUnix(now.Add(2 * time.Hour)),
				"anthropic-ratelimit-unified-status": "rejected",
			},
			wantOK:  true,
			minWant: 115 * time.Minute,
			maxWant: 125 * time.Minute,
		},
		{
			name: "relative seconds under 1e9",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":  "600",
				"anthropic-ratelimit-unified-status": "rejected",
			},
			wantOK:  true,
			minWant: 9 * time.Minute,
			maxWant: 11 * time.Minute,
		},
		{
			name:   "unified-reset alone with no status opens no gate",
			header: map[string]string{"anthropic-ratelimit-unified-reset": futureRFC3339},
		},
		{
			name:   "past value ignored",
			header: map[string]string{"anthropic-ratelimit-unified-reset": pastRFC3339},
		},
		{
			name: "gate closed: statuses allowed, no reset honoured",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":     futureRFC3339,
				"anthropic-ratelimit-unified-5h-status": "allowed",
				"anthropic-ratelimit-unified-7d-status": "allowed",
			},
		},
		{
			name: "overage-only rejection with shared windows allowed",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":        futureRFC3339,
				"anthropic-ratelimit-unified-5h-status":    "allowed",
				"anthropic-ratelimit-unified-7d-status":    "allowed",
				"anthropic-ratelimit-unified-7d_oi-status": "rejected",
				"anthropic-ratelimit-unified-7d_oi-reset":  futureRFC3339,
			},
		},
		{
			name: "5h rejected adds 5h-reset, 7d-reset ignored when 7d allowed",
			header: map[string]string{
				"anthropic-ratelimit-unified-5h-status": "rejected",
				"anthropic-ratelimit-unified-5h-reset":  formatUnix(now.Add(30 * time.Minute)),
				"anthropic-ratelimit-unified-7d-reset":  futureRFC3339,
				"anthropic-ratelimit-unified-7d-status": "allowed",
			},
			wantOK:  true,
			minWant: 25 * time.Minute,
			maxWant: 35 * time.Minute,
		},
		{
			name: "clamped at 7d+1h when reset is far future",
			header: map[string]string{
				"anthropic-ratelimit-unified-reset":  farFuture,
				"anthropic-ratelimit-unified-status": "rejected",
			},
			wantOK:  true,
			minWant: maxClamp - time.Minute,
			maxWant: maxClamp,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ue := &upstreamError{
				StatusCode: http.StatusTooManyRequests,
				Body:       []byte(`{"error":{"message":"rate limited"}}`),
				Header:     anthropicUnifiedResetHeader(tt.header),
			}
			d, ok := anthropicUnifiedResetWait(ue)
			if ok != tt.wantOK {
				t.Fatalf("anthropicUnifiedResetWait() ok = %v, want %v (d=%v)", ok, tt.wantOK, d)
			}
			if !tt.wantOK {
				return
			}
			if d < tt.minWant || d > tt.maxWant {
				t.Fatalf("anthropicUnifiedResetWait() = %v, want between %v and %v", d, tt.minWant, tt.maxWant)
			}
		})
	}
}

func formatUnix(t time.Time) string {
	return strconv.FormatInt(t.Unix(), 10)
}

func TestAnthropicUnifiedResetWaitNil(t *testing.T) {
	if _, ok := anthropicUnifiedResetWait(nil); ok {
		t.Fatal("nil upstreamError must not report a wait")
	}
}

// TestAnthropicUnifiedResetWaitLongestWins checks the helper is folded into
// retryAfterWait's longest-wins composition alongside Retry-After.
func TestAnthropicUnifiedResetWaitLongestWins(t *testing.T) {
	reset := time.Now().UTC().Add(3 * time.Hour).Format(time.RFC3339)
	ue := &upstreamError{
		StatusCode: http.StatusTooManyRequests,
		Body:       []byte(`{"error":{"message":"rate limited"}}`),
		Header: anthropicUnifiedResetHeader(map[string]string{
			"Retry-After":                           "60",
			"anthropic-ratelimit-unified-reset":     reset,
			"anthropic-ratelimit-unified-5h-status": "rejected",
			"anthropic-ratelimit-unified-5h-reset":  reset,
		}),
	}
	d, ok := retryAfterWait(ue)
	if !ok {
		t.Fatal("retryAfterWait lost the unified-reset wait entirely")
	}
	if d < 175*time.Minute {
		t.Fatalf("retryAfterWait() = %v, want the ~3h unified-reset value to win over 60s", d)
	}
}
