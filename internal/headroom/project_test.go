package headroom

import (
	"context"
	json "encoding/json/v2"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

// compressServer answers /v1/compress with the same messages it received, each
// content replaced by `replacement`, and reports how many calls it received. The
// roles and tool_call_ids are echoed because the client rejects a response that
// changes either, so a fixture that rewrote them would fail for the wrong
// reason.
func compressServer(t *testing.T, replacement string, calls *int32) *httptest.Server {
	t.Helper()
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(calls, 1)
		if r.URL.Path != "/v1/compress" {
			http.Error(w, "wrong path: "+r.URL.Path, http.StatusNotFound)
			return
		}

		var req struct {
			Messages []map[string]any `json:"messages"`
		}
		raw, readErr := io.ReadAll(r.Body)
		if readErr != nil {
			http.Error(w, "cannot read body", http.StatusBadRequest)
			return
		}
		if err := json.Unmarshal(raw, &req); err != nil {
			http.Error(w, "bad request body", http.StatusBadRequest)
			return
		}
		for _, message := range req.Messages {
			// Only a string is replaced: a null content is a field the compressor
			// never received, and inventing text for it is a shape change the
			// client rejects as a tampered message.
			if original, ok := message["content"].(string); ok && original != "" {
				message["content"] = replacement
			}
		}
		resp, err := json.Marshal(map[string]any{
			"messages":      req.Messages,
			"tokens_before": 900,
			"tokens_after":  10,
			"tokens_saved":  890,
		})
		if err != nil {
			http.Error(w, "marshal failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Write(resp)
	}))
}

// A Responses body carries its conversation in input[], not messages[]. Before
// this, Headroom returned early on every one of those requests and never
// compressed anything.
func TestCompress_ResponsesInputToolOutputIsCompressed(t *testing.T) {
	var calls int32
	ts := compressServer(t, "short tool output", &calls)
	defer ts.Close()

	body := []byte(`{
		"model": "gpt-5",
		"instructions": "be terse",
		"input": [
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "list the files"}]},
			{"type": "function_call", "call_id": "call_1", "name": "shell", "arguments": "{\"command\":\"ls\"}"},
			{"type": "function_call_output", "call_id": "call_1", "output": "a very long tool output that should be compressed"},
			{"type": "message", "role": "user", "content": [{"type": "input_text", "text": "thanks"}]}
		]
	}`)

	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !did {
		t.Fatalf("expected compressed=true for a Responses body with a tool output")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected exactly 1 upstream call, got %d", got)
	}

	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("failed to parse returned body: %v", err)
	}
	items := parsed["input"].([]any)
	item := items[2].(map[string]any)
	if item["output"] != "short tool output" {
		t.Errorf("tool output was not replaced: %v", item["output"])
	}
	if item["call_id"] != "call_1" || item["type"] != "function_call_output" {
		t.Errorf("projection overwrote the item's identity: %v", item)
	}
	if parsed["instructions"] != "be terse" {
		t.Errorf("unrelated top-level field was lost: %v", parsed["instructions"])
	}
	if len(items) != 4 {
		t.Errorf("input length changed: got %d, want 4", len(items))
	}
}

// A Responses body with no tool output has nothing Headroom may shorten: no
// network call, and the body comes back untouched.
func TestCompress_ResponsesInputWithoutToolOutputIsSkipped(t *testing.T) {
	var calls int32
	ts := compressServer(t, "nope", &calls)
	defer ts.Close()

	body := []byte(`{"model":"gpt-5","input":[{"type":"message","role":"user","content":"hi"}]}`)
	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if did {
		t.Errorf("expected compressed=false, got true")
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("expected 0 upstream calls, got %d", got)
	}
	if string(out) != string(body) {
		t.Errorf("body was rewritten: %s", out)
	}
}

// A base URL with a trailing slash used to produce "//v1/compress", which the
// proxy answers 404 — the operator set the URL correctly and compression
// silently never happened.
func TestCompress_BaseURLWithTrailingSlash(t *testing.T) {
	var calls int32
	ts := compressServer(t, "compressed", &calls)
	defer ts.Close()

	body := []byte(`{"model":"gpt-4o","messages":[{"role":"user","content":"a long user question"}]}`)
	_, did, err := NewClient(ts.URL+"/", "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !did {
		t.Fatalf("expected compressed=true with a trailing-slash base URL")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected 1 upstream call, got %d", got)
	}
}

// The tool output must be a non-empty string to be projected: an object output
// has no text Headroom could return in the same place.
func TestCompress_ResponsesInputNonStringOutputIsSkipped(t *testing.T) {
	var calls int32
	ts := compressServer(t, "nope", &calls)
	defer ts.Close()

	body := []byte(`{"model":"gpt-5","input":[{"type":"function_call_output","call_id":"c1","output":{"a":1}}]}`)
	_, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if did {
		t.Errorf("expected compressed=false for a non-string output")
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("expected 0 upstream calls, got %d", got)
	}
}

// The Responses projection must not swallow a Chat body that has no messages.
func TestCompress_ChatBodyWithoutMessagesIsSkipped(t *testing.T) {
	var calls int32
	ts := compressServer(t, "nope", &calls)
	defer ts.Close()

	body := []byte(`{"model":"gpt-4o","prompt":"legacy completions"}`)
	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if did {
		t.Errorf("expected compressed=false for a body with neither messages nor input")
	}
	if strings.TrimSpace(string(out)) != strings.TrimSpace(string(body)) {
		t.Errorf("body was rewritten: %s", out)
	}
}
