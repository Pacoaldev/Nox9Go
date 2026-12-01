package headroom

import (
	"context"
	json "encoding/json/v2"
	"net/http"
	"sync/atomic"
	"testing"
)

// A Claude body has messages[], but its tool results live inside content blocks
// as tool_result, which /v1/compress does not read. Sending the body raw made
// the whole call a silent no-op.
func TestCompress_ClaudeToolResultIsCompressed(t *testing.T) {
	var calls int32
	ts := compressServer(t, "short tool output", &calls)
	defer ts.Close()

	body := []byte(`{
		"model": "claude-sonnet-4",
		"system": "be terse",
		"messages": [
			{"role": "user", "content": "list the files"},
			{"role": "assistant", "content": [
				{"type": "text", "text": "listing"},
				{"type": "tool_use", "id": "toolu_1", "name": "shell", "input": {"command": "ls"}}
			]},
			{"role": "user", "content": [
				{"type": "tool_result", "tool_use_id": "toolu_1", "content": "a very long directory listing that should be compressed"}
			]}
		]
	}`)

	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !did {
		t.Fatalf("expected compressed=true for a Claude body with a tool result")
	}
	if got := atomic.LoadInt32(&calls); got != 1 {
		t.Fatalf("expected exactly 1 upstream call, got %d", got)
	}

	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("failed to parse returned body: %v", err)
	}
	messages := parsed["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("message count changed: got %d, want 3", len(messages))
	}

	userBlocks := messages[2].(map[string]any)["content"].([]any)
	block := userBlocks[0].(map[string]any)
	if block["content"] != "short tool output" {
		t.Errorf("tool_result content was not replaced: %v", block["content"])
	}
	if block["type"] != "tool_result" || block["tool_use_id"] != "toolu_1" {
		t.Errorf("projection overwrote the block's identity: %v", block)
	}

	assistantBlocks := messages[1].(map[string]any)["content"].([]any)
	toolUse := assistantBlocks[1].(map[string]any)
	if toolUse["type"] != "tool_use" || toolUse["name"] != "shell" {
		t.Errorf("tool_use block was modified: %v", toolUse)
	}
	if parsed["system"] != "be terse" {
		t.Errorf("system field was lost: %v", parsed["system"])
	}
}

// A tool_result whose content is a block array is left alone: writing a string
// back into it would change the shape of a field we did not have to touch.
func TestCompress_ClaudeBlockArrayToolResultIsSkipped(t *testing.T) {
	var calls int32
	ts := compressServer(t, "nope", &calls)
	defer ts.Close()

	body := []byte(`{
		"model": "claude-sonnet-4",
		"messages": [
			{"role": "assistant", "content": [{"type": "tool_use", "id": "toolu_1", "name": "shell", "input": {}}]},
			{"role": "user", "content": [{"type": "tool_result", "tool_use_id": "toolu_1",
				"content": [{"type": "text", "text": "a long block array output"}]}]}
		]
	}`)

	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if did {
		t.Errorf("expected compressed=false for a block-array tool_result")
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("expected 0 upstream calls, got %d", got)
	}
	if string(out) != string(body) {
		t.Errorf("body was rewritten")
	}
}

// A Claude body with no tool result has nothing to project.
func TestCompress_ClaudeWithoutToolResultIsSkipped(t *testing.T) {
	var calls int32
	ts := compressServer(t, "nope", &calls)
	defer ts.Close()

	body := []byte(`{
		"model": "claude-sonnet-4",
		"system": "be terse",
		"messages": [{"role": "user", "content": "just a question"}]
	}`)

	if _, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000); err != nil || did {
		t.Fatalf("expected compressed=false, got did=%v err=%v", did, err)
	}
	if got := atomic.LoadInt32(&calls); got != 0 {
		t.Errorf("expected 0 upstream calls, got %d", got)
	}
}

// Claude detection must not claim an OpenAI body that happens to carry tool
// messages: those are sent as they are, which is the path that already worked.
func TestCompress_ClaudeDetectionIgnoresOpenAIShape(t *testing.T) {
	var calls int32
	ts := compressServer(t, "compressed", &calls)
	defer ts.Close()

	body := []byte(`{
		"model": "gpt-4o",
		"messages": [
			{"role": "user", "content": "list files"},
			{"role": "assistant", "content": null, "tool_calls": [
				{"id": "call_1", "type": "function", "function": {"name": "shell", "arguments": "{}"}}
			]},
			{"role": "tool", "tool_call_id": "call_1", "content": "a very long tool output"}
		]
	}`)

	out, did, err := NewClient(ts.URL, "", nil).Compress(context.Background(), body, "", 1000)
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if !did {
		t.Fatalf("OpenAI body stopped compressing")
	}

	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("failed to unmarshal: %v", err)
	}
	messages := parsed["messages"].([]any)
	if len(messages) != 3 {
		t.Fatalf("message count changed: got %d, want 3", len(messages))
	}
	if messages[2].(map[string]any)["role"] != "tool" {
		t.Errorf("OpenAI tool message role changed: %v", messages[2])
	}
}

// The projection helper must not silently swallow a body whose tool_result
// content is empty: there is no text worth sending.
func TestCompress_ClaudeEmptyToolResultIsSkipped(t *testing.T) {
	req := map[string]any{
		"messages": []any{
			map[string]any{"role": "user", "content": []any{
				map[string]any{"type": "tool_result", "tool_use_id": "t1", "content": ""},
			}},
		},
	}
	if p := projectClaudeToolResults(req); p != nil {
		t.Fatalf("expected no projection for an empty tool_result, got %d messages", len(p.messages))
	}
}

var _ = http.MethodPost
