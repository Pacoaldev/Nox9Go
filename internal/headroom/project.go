package headroom

import "strconv"

// projection holds the tool-result texts lifted out of a body, plus the places
// they came from.
//
// Two shapes carry their conversation where /v1/compress does not look: a
// Responses body keeps it in input[], and a Claude body nests tool results inside
// content blocks. Both spell a tool result as a plain text field, and that is
// enough to make Headroom useful there: the tool output is the large text, it has
// a natural OpenAI representation (a tool message), and the compressed text goes
// back into the same field it came from, so the rest of the body — tool calls,
// reasoning items, system prompt — is never re-serialised through a shape
// conversion.
//
// field names the target field the compressed text is written back to: "output"
// for a Responses item, "content" for a Claude tool_result block.
type projection struct {
	messages []any
	targets  []map[string]any
	field    string
}

// projectResponsesInput returns the projection for a Responses body, or nil when
// the body has no tool output Headroom may shorten.
func projectResponsesInput(req map[string]any) *projection {
	items := itemsOf(req["input"])
	if len(items) == 0 {
		return nil
	}

	p := &projection{field: "output"}
	for _, item := range items {
		// Only the item type the guard already inspects is projected: an output this
		// pass compressed but the guard never looked at could carry an error the
		// compressor was supposed to skip.
		if fmtType(item["type"]) != "function_call_output" {
			continue
		}
		output, ok := item["output"].(string)
		if !ok || output == "" {
			continue
		}
		p.targets = append(p.targets, item)
		p.messages = append(p.messages, map[string]any{
			"role":         "tool",
			"tool_call_id": "headroom-tool-" + strconv.Itoa(len(p.messages)),
			"content":      output,
		})
	}

	if len(p.messages) == 0 {
		return nil
	}
	return p
}

// projectClaudeToolResults returns the projection for a Claude body, or nil when
// no tool result carries text Headroom may shorten.
func projectClaudeToolResults(req map[string]any) *projection {
	p := &projection{field: "content"}
	for _, msg := range messagesOf(req) {
		m, ok := msg.(map[string]any)
		if !ok {
			continue
		}
		for _, block := range blocksOf(m["content"]) {
			if fmtType(block["type"]) != "tool_result" {
				continue
			}
			// Only a string is projected. A block array is skipped rather than
			// converted: writing a string into it would reshape a field this pass
			// has no reason to touch.
			text, ok := block["content"].(string)
			if !ok || text == "" {
				continue
			}
			p.targets = append(p.targets, block)
			p.messages = append(p.messages, map[string]any{
				"role":         "tool",
				"tool_call_id": "headroom-tool-" + strconv.Itoa(len(p.messages)),
				"content":      text,
			})
		}
	}

	if len(p.messages) == 0 {
		return nil
	}
	return p
}

// isClaudeBody reports whether the body is Claude-shaped.
//
// It decides between the two projections and, more importantly, keeps an OpenAI
// body on the raw path that already worked: a `system` string and tool_use /
// tool_result blocks are Claude's spelling of a tool exchange, while an OpenAI
// body carries role "tool" messages and tool_calls and matches neither.
func isClaudeBody(req map[string]any) bool {
	if req["system"] != nil {
		return true
	}
	for _, msg := range messagesOf(req) {
		m, ok := msg.(map[string]any)
		if !ok {
			continue
		}
		if hasType(m["content"], "tool_use") || hasType(m["content"], "tool_result") {
			return true
		}
	}
	return false
}

// apply writes each compressed text back into the field it came from. It reports
// false when the response cannot be placed, in which case the caller keeps the
// original body: a projection that cannot be undone must not be half undone.
func (p *projection) apply(compressed []any) bool {
	if len(compressed) != len(p.targets) {
		return false
	}
	for i, target := range p.targets {
		message, ok := compressed[i].(map[string]any)
		if !ok {
			return false
		}
		content, ok := message["content"].(string)
		if !ok || content == "" {
			return false
		}
		target[p.field] = content
	}
	return true
}
