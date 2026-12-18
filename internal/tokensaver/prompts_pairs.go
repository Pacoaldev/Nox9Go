package tokensaver

import (
	json "encoding/json/v2"
)

// ExamplePair is one few-shot user/assistant exchange prepended before the
// first real conversation turn.
type ExamplePair struct {
	User      string `json:"user"`
	Assistant string `json:"assistant"`
}

// InjectExamplePairs prepends example user/assistant pairs to the conversation
// history, dispatching on the body's own wire shape: OpenAI Chat or Claude
// messages[], or a Responses input string/array. Leading system/developer
// turns are kept in front of the pairs. Returns the body unchanged and false
// when the body has no supported shape, the pairs are already present, or the
// first real turn is a tool result — injecting into a tool chain would break
// the provider's tool contract. Chained conversations (previous_response_id
// or conversation) are never rewritten.
func InjectExamplePairs(body []byte, pairs []ExamplePair) ([]byte, bool) {
	if len(pairs) == 0 {
		return body, false
	}
	var req map[string]any
	if err := json.Unmarshal(body, &req); err != nil {
		return body, false
	}
	if req["previous_response_id"] != nil || req["conversation"] != nil {
		return body, false
	}
	if arr := toMessageArray(req["messages"]); arr != nil {
		return prependPairs(body, req, "messages", arr, pairs, chatPairMessage)
	}
	switch in := req["input"].(type) {
	case string:
		items := []any{responsesPairMessage("user", in)}
		return prependPairs(body, req, "input", items, pairs, responsesPairMessage)
	case []any:
		return prependPairs(body, req, "input", in, pairs, responsesPairMessage)
	}
	return body, false
}

// prependPairs inserts the pairs after any leading system turns but before the
// first real turn, then writes the new array back under key.
func prependPairs(body []byte, req map[string]any, key string, items []any, pairs []ExamplePair, mk func(role, text string) map[string]any) ([]byte, bool) {
	start := 0
	for start < len(items) && leadingSystemTurn(items[start]) {
		start++
	}
	if start < len(items) && abortsPairs(items[start]) {
		return body, false
	}

	prefix := make([]any, 0, len(pairs)*2)
	for _, p := range pairs {
		prefix = append(prefix, mk("user", p.User), mk("assistant", p.Assistant))
	}
	if pairsAlreadyPresent(items, start, prefix) {
		return body, false
	}

	out := make([]any, 0, len(items)+len(prefix))
	out = append(out, items[:start]...)
	out = append(out, prefix...)
	out = append(out, items[start:]...)
	req[key] = out
	return marshalBody(req)
}

// pairsAlreadyPresent reports whether the items at start already carry the
// exact role/text sequence, so repeated calls stay idempotent.
func pairsAlreadyPresent(items []any, start int, prefix []any) bool {
	for i, p := range prefix {
		idx := start + i
		if idx >= len(items) {
			return false
		}
		existing, ok := items[idx].(map[string]any)
		want, _ := p.(map[string]any)
		if !ok {
			return false
		}
		if roleOf(existing) != roleOf(want) {
			return false
		}
		gotText, gotOK := textOfTurn(existing)
		wantText, wantOK := textOfTurn(want)
		if gotOK != wantOK || gotText != wantText {
			return false
		}
	}
	return true
}

func leadingSystemTurn(item any) bool {
	turn, ok := item.(map[string]any)
	return ok && isSystemRole(turn["role"])
}

// abortsPairs reports whether the turn starts a tool-call chain: tool role,
// a Responses tool output item, or a Claude tool_result content block.
func abortsPairs(item any) bool {
	turn, ok := item.(map[string]any)
	if !ok {
		return false
	}
	role, _ := turn["role"].(string)
	if role == "tool" || role == "function" {
		return true
	}
	typ, _ := turn["type"].(string)
	if typ == "function_call_output" || typ == "custom_tool_call_output" {
		return true
	}
	if blocks, ok := turn["content"].([]any); ok && len(blocks) > 0 {
		if first, ok := blocks[0].(map[string]any); ok && first["type"] == "tool_result" {
			return true
		}
	}
	return false
}

func roleOf(turn map[string]any) string {
	role, _ := turn["role"].(string)
	return role
}

// textOfTurn reads the first text of a turn, accepting either a bare string or
// a single-block content/parts array, matching upstream's textOf helper.
func textOfTurn(turn map[string]any) (string, bool) {
	content := turn["content"]
	if content == nil {
		content = turn["parts"]
	}
	if s, ok := content.(string); ok {
		return s, true
	}
	blocks, ok := content.([]any)
	if !ok || len(blocks) != 1 {
		return "", false
	}
	block, ok := blocks[0].(map[string]any)
	if !ok {
		return "", false
	}
	text, ok := block["text"].(string)
	return text, ok
}

func chatPairMessage(role, text string) map[string]any {
	return map[string]any{"role": role, "content": text}
}

func responsesPairMessage(role, text string) map[string]any {
	blockType := "input_text"
	if role != "user" {
		blockType = "output_text"
	}
	return map[string]any{
		"type": "message",
		"role": role,
		"content": []any{
			map[string]any{"type": blockType, "text": text},
		},
	}
}
