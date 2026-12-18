package tokensaver

import (
	json "encoding/json/v2"
	"testing"
)

func TestInjectExamplePairs(t *testing.T) {
	pairs := []ExamplePair{{User: "ex-user", Assistant: "ex-assistant"}}

	tests := []struct {
		name     string
		body     string
		pairs    []ExamplePair
		wantDid  bool
		wantKept bool // true: body bytes must come back untouched
		check    func(t *testing.T, body []byte)
	}{
		{
			name:    "chat prepends pairs after leading system turns",
			body:    `{"messages":[{"role":"system","content":"base"},{"role":"developer","content":"more"},{"role":"user","content":"hi"}]}`,
			pairs:   pairs,
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				items := messagesOf(t, body, "messages")
				assertRoles(t, items, []string{"system", "developer", "user", "assistant", "user"})
				assertText(t, items[2], "ex-user")
				assertText(t, items[3], "ex-assistant")
				assertText(t, items[4], "hi")
			},
		},
		{
			name:    "chat without system prepends at index 0",
			body:    `{"messages":[{"role":"user","content":"hi"}]}`,
			pairs:   pairs,
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				items := messagesOf(t, body, "messages")
				assertRoles(t, items, []string{"user", "assistant", "user"})
				assertText(t, items[0], "ex-user")
				assertText(t, items[1], "ex-assistant")
				assertText(t, items[2], "hi")
			},
		},
		{
			name:    "claude body keeps top-level system and prepends to messages",
			body:    `{"system":"base","messages":[{"role":"user","content":"hi"}]}`,
			pairs:   pairs,
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				req := decodeBody(t, body)
				if req["system"] != "base" {
					t.Errorf("system = %v, want base", req["system"])
				}
				items := messagesOf(t, body, "messages")
				assertRoles(t, items, []string{"user", "assistant", "user"})
				assertText(t, items[0], "ex-user")
				assertText(t, items[1], "ex-assistant")
				assertText(t, items[2], "hi")
			},
		},
		{
			name:    "responses prepends message items after leading system item",
			body:    `{"instructions":"base","input":[{"type":"message","role":"system","content":[{"type":"input_text","text":"sys"}]},{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
			pairs:   pairs,
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				items := messagesOf(t, body, "input")
				if len(items) != 4 {
					t.Fatalf("input len = %d, want 4: %s", len(items), body)
				}
				assertRoles(t, items, []string{"system", "user", "assistant", "user"})
				assertResponsesBlock(t, items[1], "message", "user", "input_text", "ex-user")
				assertResponsesBlock(t, items[2], "message", "assistant", "output_text", "ex-assistant")
				assertResponsesBlock(t, items[3], "message", "user", "input_text", "hi")
			},
		},
		{
			name:    "responses string input becomes an item array",
			body:    `{"input":"hi"}`,
			pairs:   pairs,
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				items := messagesOf(t, body, "input")
				if len(items) != 3 {
					t.Fatalf("input len = %d, want 3: %s", len(items), body)
				}
				assertResponsesBlock(t, items[0], "message", "user", "input_text", "ex-user")
				assertResponsesBlock(t, items[1], "message", "assistant", "output_text", "ex-assistant")
				assertResponsesBlock(t, items[2], "message", "user", "input_text", "hi")
			},
		},
		{
			name: "multiple pairs keep order",
			body: `{"messages":[{"role":"user","content":"hi"}]}`,
			pairs: []ExamplePair{
				{User: "u1", Assistant: "a1"},
				{User: "u2", Assistant: "a2"},
			},
			wantDid: true,
			check: func(t *testing.T, body []byte) {
				items := messagesOf(t, body, "messages")
				assertRoles(t, items, []string{"user", "assistant", "user", "assistant", "user"})
				assertText(t, items[0], "u1")
				assertText(t, items[1], "a1")
				assertText(t, items[2], "u2")
				assertText(t, items[3], "a2")
				assertText(t, items[4], "hi")
			},
		},
		{
			name:     "already injected pairs are a no-op",
			body:     `{"messages":[{"role":"system","content":"base"},{"role":"user","content":"ex-user"},{"role":"assistant","content":"ex-assistant"},{"role":"user","content":"hi"}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "empty pairs are a no-op",
			body:     `{"messages":[{"role":"user","content":"hi"}]}`,
			pairs:    nil,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "abort on chat tool turn after system",
			body:     `{"messages":[{"role":"system","content":"base"},{"role":"tool","tool_call_id":"1","content":"out"}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "abort on chat legacy function role",
			body:     `{"messages":[{"role":"function","name":"f","content":"out"}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "abort on claude tool_result block",
			body:     `{"system":"base","messages":[{"role":"user","content":[{"type":"tool_result","tool_use_id":"1","content":"ok"}]}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "abort on responses function_call_output",
			body:     `{"input":[{"type":"function_call_output","call_id":"1","output":"ok"}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "abort on responses custom_tool_call_output",
			body:     `{"input":[{"type":"custom_tool_call_output","call_id":"1","output":"ok"}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "skip when previous_response_id chains the conversation",
			body:     `{"previous_response_id":"resp_1","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "skip when conversation state owns the history",
			body:     `{"conversation":"conv_1","input":[{"type":"message","role":"user","content":[{"type":"input_text","text":"hi"}]}]}`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
		{
			name:     "non-json body is left alone",
			body:     `not json`,
			pairs:    pairs,
			wantDid:  false,
			wantKept: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, did := InjectExamplePairs([]byte(tt.body), tt.pairs)
			if did != tt.wantDid {
				t.Fatalf("InjectExamplePairs() did = %v, want %v", did, tt.wantDid)
			}
			if tt.wantKept && string(got) != tt.body {
				t.Fatalf("body changed:\ngot:  %s\nwant: %s", got, tt.body)
			}
			if tt.check != nil {
				tt.check(t, got)
			}
		})
	}
}

func decodeBody(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		t.Fatalf("unmarshal: %v\nbody: %s", err, body)
	}
	return req
}

func messagesOf(t *testing.T, body []byte, key string) []map[string]any {
	t.Helper()
	req := decodeBody(t, body)
	arr, ok := req[key].([]any)
	if !ok {
		t.Fatalf("%s is not an array: %s", key, body)
	}
	out := make([]map[string]any, 0, len(arr))
	for _, v := range arr {
		m, ok := v.(map[string]any)
		if !ok {
			t.Fatalf("%s item is not an object: %v", key, v)
		}
		out = append(out, m)
	}
	return out
}

func assertRoles(t *testing.T, items []map[string]any, want []string) {
	t.Helper()
	if len(items) != len(want) {
		t.Fatalf("len = %d, want %d", len(items), len(want))
	}
	for i, w := range want {
		if items[i]["role"] != w {
			t.Errorf("items[%d].role = %v, want %q", i, items[i]["role"], w)
		}
	}
}

func assertText(t *testing.T, item map[string]any, want string) {
	t.Helper()
	if item["content"] != want {
		t.Errorf("content = %v, want %q", item["content"], want)
	}
}

func assertResponsesBlock(t *testing.T, item map[string]any, typ, role, blockType, text string) {
	t.Helper()
	if item["type"] != typ {
		t.Errorf("type = %v, want %q", item["type"], typ)
	}
	if item["role"] != role {
		t.Errorf("role = %v, want %q", item["role"], role)
	}
	blocks, ok := item["content"].([]any)
	if !ok || len(blocks) != 1 {
		t.Fatalf("content = %v, want one block", item["content"])
	}
	block, ok := blocks[0].(map[string]any)
	if !ok {
		t.Fatalf("block = %v, want object", blocks[0])
	}
	if block["type"] != blockType || block["text"] != text {
		t.Errorf("block = %v, want {type:%q text:%q}", block, blockType, text)
	}
}
