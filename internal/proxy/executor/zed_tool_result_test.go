package executor

import (
	"encoding/json"
	"testing"
)

// Zed re-serializes the Anthropic body through a strict Rust struct and
// answers "missing field `is_error`" when a tool_result omits it — a body
// Anthropic itself accepts. Every tool_result the converter emits therefore
// carries the field, defaulting to false.
func TestToolResultCarriesIsError(t *testing.T) {
	// Two exchanges so the converter has to pair tool_use with tool_result
	// rather than copying a single message verbatim.
	body := []byte(`{
		"model": "claude-haiku-5-5",
		"messages": [
			{"role": "user", "content": "list the files"},
			{"role": "assistant", "content": "", "tool_calls": [
				{"id": "call_1", "type": "function", "function": {"name": "ls", "arguments": "{}"}},
				{"id": "call_2", "type": "function", "function": {"name": "pwd", "arguments": "{}"}}
			]},
			{"role": "tool", "tool_call_id": "call_1", "content": "a.txt\nb.txt"},
			{"role": "tool", "tool_call_id": "call_2", "content": "boom", "is_error": true}
		],
		"tools": [{"type": "function", "function": {"name": "ls", "description": "list", "parameters": {"type": "object"}}}]
	}`)

	out := EnsureClaudeMessagesFor(body, "anthropic", "claude-haiku-5-5")
	var parsed map[string]any
	if err := json.Unmarshal(out, &parsed); err != nil {
		t.Fatalf("converted body is not JSON: %v", err)
	}

	msgs, _ := parsed["messages"].([]any)
	seen := 0
	for _, m := range msgs {
		mm, _ := m.(map[string]any)
		blocks, _ := mm["content"].([]any)
		for _, b := range blocks {
			bb, _ := b.(map[string]any)
			if bb["type"] != "tool_result" {
				continue
			}
			seen++
			val, ok := bb["is_error"]
			if !ok {
				t.Errorf("tool_result %v has no is_error field", bb["tool_use_id"])
				continue
			}
			if _, isBool := val.(bool); !isBool {
				t.Errorf("is_error is %T, want bool", val)
			}
		}
	}
	if seen != 2 {
		t.Fatalf("tool_result blocks = %d, want 2", seen)
	}
}

// zedPassthroughIsErrorTable checks the Claude→Zed passthrough lane
// (zedClaudeProviderRequest): every tool_result in a client Claude body must
// reach the envelope's provider_request carrying is_error, mapped exactly the
// way upstream openai-to-claude.js resolveToolResultIsError maps it — absent
// false, explicit false stays false, explicit true stays true, status "error"
// true. Unrelated blocks pass through byte-identical apart from the stamp.
func TestZedPassthroughToolResultIsError(t *testing.T) {
	cases := []struct {
		name      string
		blockJSON string
		want      bool
	}{
		{name: "absent is_error defaults to false", blockJSON: `{"type":"tool_result","tool_use_id":"call_1","content":"ok"}`, want: false},
		{name: "explicit false stays false", blockJSON: `{"type":"tool_result","tool_use_id":"call_2","content":"ok","is_error":false}`, want: false},
		{name: "explicit true stays true", blockJSON: `{"type":"tool_result","tool_use_id":"call_3","content":"boom","is_error":true}`, want: true},
		{name: "status error maps to true", blockJSON: `{"type":"tool_result","tool_use_id":"call_4","content":"boom","status":"error"}`, want: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			claudeBody := []byte(`{
				"model": "claude-haiku-5-5",
				"system": "you are a test",
				"max_tokens": 512,
				"messages": [
					{"role": "user", "content": [{"type": "tool_result_placeholder", "x": 1}]},
					{"role": "user", "content": [` + tc.blockJSON + `]}
				]
			}`)
			got, err := zedClaudeProviderRequest(claudeBody, "claude-haiku-5-5")
			if err != nil {
				t.Fatalf("zedClaudeProviderRequest: %v", err)
			}
			msgs, _ := got["messages"].([]any)
			var seen *bool
			for _, m := range msgs {
				mm, _ := m.(map[string]any)
				blocks, _ := mm["content"].([]any)
				for _, b := range blocks {
					bb, _ := b.(map[string]any)
					if bb["type"] == "tool_result" {
						v, ok := bb["is_error"].(bool)
						if !ok {
							t.Fatalf("tool_result forwarded without an is_error bool: %v", bb)
						}
						seen = &v
					}
				}
			}
			if seen == nil {
				t.Fatalf("no tool_result block in provider_request messages: %v", got["messages"])
			}
			if *seen != tc.want {
				t.Fatalf("is_error = %v, want %v", *seen, tc.want)
			}
		})
	}
}
