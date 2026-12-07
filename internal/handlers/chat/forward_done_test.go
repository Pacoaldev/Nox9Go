package chat

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// TestPassthroughDoneSentinel pins the [DONE] sentinel contract on the OpenAI
// passthrough stream lane: adjacent sentinel frames collapse to exactly one
// properly framed terminator, a completion content that merely mentions
// "[DONE]" is relayed verbatim, and a stream without a sentinel gets exactly
// one appended at end-of-stream (TRouter fix: strict SSE clients errored on a
// doubled sentinel).
func TestPassthroughDoneSentinel(t *testing.T) {
	h, cleanup := setupHandlerForForward(t)
	defer cleanup()

	sentinel := "data: [DONE]\n\n"
	chunk := func(id, content string) string {
		return `data: {"id":"` + id + `","choices":[{"delta":{"content":` + quote(content) + `}}]}` + "\n\n"
	}

	tests := []struct {
		name     string
		upstream string
		// exact body expected on the client side
		body string
		// maxSentinels bounds the sentinel frame count: 2 for the
		// interleaved case (one per run), 1 everywhere else.
		maxSentinels int
	}{
		{
			name:         "adjacent duplicate sentinels collapse to one",
			upstream:     chunk("c1", "hi") + sentinel + sentinel,
			body:         chunk("c1", "hi") + sentinel,
			maxSentinels: 1,
		},
		{
			name:         "content mentioning [DONE] forwarded verbatim",
			upstream:     chunk("c2", "marker [DONE] still streaming") + sentinel,
			body:         chunk("c2", "marker [DONE] still streaming") + sentinel,
			maxSentinels: 1,
		},
		{
			name:         "missing sentinel gets exactly one appended",
			upstream:     chunk("c3", "hi"),
			body:         chunk("c3", "hi") + sentinel,
			maxSentinels: 1,
		},
		{
			name:         "interleaved content between sentinel runs keeps content and one sentinel per run",
			upstream:     chunk("c4", "a") + sentinel + sentinel + chunk("c5", "b") + sentinel + sentinel,
			body:         chunk("c4", "a") + sentinel + chunk("c5", "b") + sentinel,
			maxSentinels: 2,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			rec := httptest.NewRecorder()
			metrics := &streamMetrics{}
			err := h.handleStreamResponse(context.Background(), rec, strings.NewReader(tt.upstream), false, time.Now(), metrics)
			if err != nil {
				t.Fatalf("handleStreamResponse: %v", err)
			}
			if got := rec.Body.String(); got != tt.body {
				t.Fatalf("client body mismatch\n got: %q\nwant: %q", got, tt.body)
			}
			if n := strings.Count(rec.Body.String(), sentinel); n > tt.maxSentinels {
				t.Errorf("expected at most %d sentinel frame(s), got %d: %s", tt.maxSentinels, n, rec.Body.String())
			}
			if got := metrics.ResponseBuf.String(); got != tt.body {
				t.Errorf("response buffer mismatch\n got: %q\nwant: %q", got, tt.body)
			}
			if metrics.TTFT < 0 {
				t.Errorf("expected non-negative ttft, got %d", metrics.TTFT)
			}
		})
	}
}
