package executor

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

// cursorSSEFrames splits an OpenAI SSE body into its data payloads.
func cursorSSEFrames(t *testing.T, body string) []string {
	t.Helper()
	var frames []string
	for _, event := range strings.Split(body, "\n\n") {
		event = strings.TrimSpace(event)
		if event == "" {
			continue
		}
		if !strings.HasPrefix(event, "data: ") {
			t.Fatalf("event %q is not a data frame", event)
		}
		frames = append(frames, strings.TrimPrefix(event, "data: "))
	}
	return frames
}

func TestForwardCursorStream(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		flusher, _ := w.(http.Flusher)
		for _, part := range []string{"Hel", "lo"} {
			_, _ = w.Write(cursorAnswerFrame(part))
			if flusher != nil {
				flusher.Flush()
			}
		}
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, true)

	rec := httptest.NewRecorder()
	if err := forwardCursorProto(rec, req); err != nil {
		t.Fatalf("ForwardCursor: %v", err)
	}
	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200", rec.Code)
	}
	if ct := rec.Header().Get("Content-Type"); ct != "text/event-stream" {
		t.Fatalf("content-type = %q, want text/event-stream", ct)
	}

	frames := cursorSSEFrames(t, rec.Body.String())
	if len(frames) != 4 {
		t.Fatalf("got %d frames, want 4 (role, content, finish, [DONE]): %q", len(frames), frames)
	}
	if frames[3] != "[DONE]" {
		t.Errorf("last frame = %q, want [DONE]", frames[3])
	}
	checks := []struct {
		frame string
		want  string
	}{
		{frame: frames[0], want: `"role":"assistant"`},
		{frame: frames[0], want: `"content":"Hel"`},
		{frame: frames[0], want: `"object":"chat.completion.chunk"`},
		{frame: frames[1], want: `"content":"lo"`},
		{frame: frames[2], want: `"finish_reason":"stop"`},
	}
	for _, check := range checks {
		if !strings.Contains(check.frame, check.want) {
			t.Errorf("frame %s missing %s", check.frame, check.want)
		}
	}
	// The role travels on the first chunk only, so a client that joins the
	// deltas does not repeat it.
	if strings.Contains(frames[1], `"role"`) {
		t.Errorf("second frame repeats the role: %s", frames[1])
	}
}

func TestForwardCursorStreamUpstreamErrorFrame(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write(cursorAnswerFrame("partial"))
		if flusher != nil {
			flusher.Flush()
		}
		_, _ = w.Write(cursorTestErrorFrame("unauthenticated", "Error"))
		if flusher != nil {
			flusher.Flush()
		}
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, true)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	req.Ctx = ctx

	rec := httptest.NewRecorder()
	err := forwardCursorProto(rec, req)
	if err == nil {
		t.Fatal("ForwardCursor hid the upstream stream error")
	}

	frames := cursorSSEFrames(t, rec.Body.String())
	if len(frames) < 2 {
		t.Fatalf("got %d frame(s), want the answer and an error frame: %q", len(frames), frames)
	}
	if frames[len(frames)-1] != "[DONE]" {
		t.Errorf("last frame = %q, want [DONE] so the client stops waiting", frames[len(frames)-1])
	}
	errorFrame := frames[len(frames)-2]
	for _, want := range []string{`"error"`, "unauthenticated"} {
		if !strings.Contains(errorFrame, want) {
			t.Errorf("error frame %s missing %s", errorFrame, want)
		}
	}
	if strings.Contains(errorFrame, cursorTestToken) {
		t.Errorf("error frame %s leaks the access token", errorFrame)
	}
}

func TestForwardCursorStreamTruncatedFrame(t *testing.T) {
	req := cursorTestUpstream(t, func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("content-type", "application/connect+proto")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write(cursorAnswerFrame("partial"))
		if flusher != nil {
			flusher.Flush()
		}
		// A frame header claiming more bytes than the body carries: the
		// stream ends mid-frame instead of closing cleanly.
		_, _ = w.Write([]byte{0x00, 0x00, 0x00, 0x00, 0x40})
		if flusher != nil {
			flusher.Flush()
		}
	}, `{"model":"gpt-5.2","messages":[{"role":"user","content":"hi"}]}`, true)

	rec := httptest.NewRecorder()
	if err := forwardCursorProto(rec, req); err == nil {
		t.Fatal("ForwardCursor hid the truncated frame")
	}

	frames := cursorSSEFrames(t, rec.Body.String())
	if len(frames) == 0 || frames[len(frames)-1] != "[DONE]" {
		t.Fatalf("frames = %q, want the stream closed with [DONE]", frames)
	}
}
