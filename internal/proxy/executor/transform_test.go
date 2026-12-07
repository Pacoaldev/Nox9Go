package executor

import (
	"reflect"
	"testing"
)

// S3 (trouter-wire-fixes): NVIDIA NIM treats assistant `reasoning` and
// `reasoning_content` as aliases for one field; sending both makes its
// deserializer report a duplicate field, and `reasoning` alone is an unknown
// field. Port TRouter's renameMessageFields rule
// (open-sse/translator/concerns/paramSupport.js): the canonical
// `reasoning_content` spelling is kept on assistant history — an absent or
// empty target is filled from the alias, an already-present value wins, and
// the alias key never survives. Providers not flagged for the NIM-style
// normalization keep their fields untouched.
func TestStripStrictReasoningFields_NIMReasoningAliasRename(t *testing.T) {
	msgs := func(items ...map[string]any) []any {
		out := make([]any, len(items))
		for i, m := range items {
			out[i] = m
		}
		return out
	}

	tests := []struct {
		name     string
		provider string
		body     string
		want     []any
		wantNil  bool
	}{
		{
			name:     "only reasoning is renamed to reasoning_content on assistant messages",
			provider: "nvidia",
			body: `{"model":"nvidia/nemotron-3.5-super-vl","messages":[
				{"role":"user","content":"hi"},
				{"role":"assistant","content":"hello","reasoning":"secret thought"}]}`,
			want: msgs(
				map[string]any{"role": "user", "content": "hi"},
				map[string]any{"role": "assistant", "content": "hello", "reasoning_content": "secret thought"},
			),
		},
		{
			name:     "only reasoning_content present is left exactly as sent",
			provider: "nvidia",
			body: `{"model":"nvidia/nemotron-3.5-super-vl","messages":[
				{"role":"user","content":"hi"},
				{"role":"assistant","content":"hi","reasoning_content":"already canonical"}]}`,
			wantNil: true,
		},
		{
			name:     "both fields merge into one reasoning_content with no reasoning key",
			provider: "nvidia",
			body: `{"messages":[
				{"role":"assistant","content":"hi","reasoning":"duplicate","reasoning_content":"kept value"}]}`,
			want: msgs(
				map[string]any{"role": "assistant", "content": "hi", "reasoning_content": "kept value"},
			),
		},
		{
			name:     "both fields with an empty reasoning_content takes the alias value",
			provider: "nvidia",
			body: `{"messages":[
				{"role":"assistant","content":"hi","reasoning":"the real thought","reasoning_content":""}]}`,
			want: msgs(
				map[string]any{"role": "assistant", "content": "hi", "reasoning_content": "the real thought"},
			),
		},
		{
			name:     "reasoning on non-assistant messages is not renamed for nvidia",
			provider: "nvidia",
			body: `{"messages":[
				{"role":"user","content":"hi","reasoning":"not assistant"}]}`,
			wantNil: true,
		},
		{
			name:     "providers not flagged for NIM keep their fields untouched",
			provider: "openrouter",
			body: `{"messages":[
				{"role":"assistant","content":"hi","reasoning":"kept","reasoning_content":"also kept"}]}`,
			wantNil: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := StripStrictReasoningFields([]byte(tt.body), tt.provider)

			if tt.wantNil {
				if got != nil {
					t.Fatalf("StripStrictReasoningFields(%s) = %s, want nil (body untouched)", tt.provider, got)
				}
				return
			}

			parsed := decodeBody(t, got)
			gotMsgs, ok := parsed["messages"].([]any)
			if !ok {
				t.Fatalf("messages missing or not an array: %#v", parsed["messages"])
			}
			if !reflect.DeepEqual(gotMsgs, tt.want) {
				t.Errorf("StripStrictReasoningFields(%s)\n got messages: %s\nwant messages: %s", tt.provider, got, mustMarshal(t, tt.want))
			}
		})
	}
}
