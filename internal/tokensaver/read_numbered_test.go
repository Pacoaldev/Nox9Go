package tokensaver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// The read-numbered shape: a Cursor/Codex read_file result, where every line
// is prefixed with its line number ("  1|content").
//
// Upstream put read-numbered and smart-truncate in DISABLED_FILTERS
// (open-sse/rtk/constants.js) and exempted Read results from every lossy
// transform (open-sse/rtk/index.js): truncating the middle of a file the model
// may quote back in a later Edit drops content it needs. The shape test stays
// because two other rules read it — a padded numbered gutter must not be
// mistaken for `git status --porcelain` (#5957), and a disabled shape must not
// fall through to another filter.

// numberedDump builds a Cursor/Codex read_file result: every line is prefixed
// with its line number.
func numberedDump(lines int) string {
	parts := make([]string, 0, lines)
	for i := 1; i <= lines; i++ {
		parts = append(parts, fmt.Sprintf("%3d|content line %d with some text", i, i))
	}
	return strings.Join(parts, "\n")
}

// plainDump builds a result of the same size whose content is not
// line-numbered.
func plainDump(lines int) string {
	parts := make([]string, 0, lines)
	for i := 1; i <= lines; i++ {
		parts = append(parts, fmt.Sprintf("plain content line %d with some text", i))
	}
	return strings.Join(parts, "\n")
}

// toolBody builds an OpenAI Chat Completions body whose tool result belongs
// to a tool with the given name.
//
// The tool name is on the assistant's tool_calls, which is where the OpenAI
// wire format puts it — the protected-tool list is keyed on that name, so the
// name has to travel through the tool_call id for the test to exercise the
// real path.
func toolBody(t *testing.T, toolName string, content string) []byte {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"messages": []any{
			map[string]any{
				"role": "assistant",
				"tool_calls": []any{
					map[string]any{
						"id":   "call_1",
						"type": "function",
						"function": map[string]any{
							"name":      toolName,
							"arguments": `{"path":"/tmp/example.txt"}`,
						},
					},
				},
			},
			map[string]any{
				"role":         "tool",
				"tool_call_id": "call_1",
				"content":      content,
			},
		},
	})
	if err != nil {
		t.Fatalf("marshal: %v", err)
	}
	return body
}

// toolContent extracts the tool result's content from a compressed body.
func toolContent(t *testing.T, body []byte) string {
	t.Helper()
	var decoded struct {
		Messages []struct {
			Role    string `json:"role"`
			Content string `json:"content"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(body, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	for _, msg := range decoded.Messages {
		if msg.Role == "tool" {
			return msg.Content
		}
	}
	t.Fatal("no tool message in the compressed body")
	return ""
}

// A Read result is never rewritten, whatever its shape: the agent asked for
// those bytes, and a later Edit may quote them back verbatim.
func TestReadResultIsNeverTruncated(t *testing.T) {
	content := numberedDump(400)
	for _, name := range []string{"read", "Read", "read_file", "view"} {
		t.Run(name, func(t *testing.T) {
			out, changed := CompressMessagesWithConfig(toolBody(t, name, content), DefaultRTKConfig())
			if changed {
				t.Error("a Read result was rewritten")
			}
			if got := toolContent(t, out); got != content {
				t.Errorf("Read result changed (%d -> %d bytes)", len(content), len(got))
			}
		})
	}
}

// The numbered-dump shape is disabled for every tool, not only Read: the
// middle of such a dump is content the model may need.
func TestNumberedDumpIsNotTruncatedOnTheGenericPath(t *testing.T) {
	content := numberedDump(300)
	out, changed := CompressMessagesWithConfig(toolBody(t, "shell", content), DefaultRTKConfig())
	if changed {
		t.Error("a line-numbered dump was rewritten")
	}
	if got := toolContent(t, out); got != content {
		t.Errorf("numbered dump changed (%d -> %d bytes)", len(content), len(got))
	}
}

// The shape test is upstream's: at least 250 lines, and at least 70% of the
// sampled leading lines look like "  N|content".
func TestLineNumberedShapeThresholds(t *testing.T) {
	tests := []struct {
		name    string
		content string
		want    bool
	}{
		{
			name:    "a 300 line dump is the shape",
			content: numberedDump(300),
			want:    true,
		},
		{
			name:    "a 249 line dump is below the line threshold",
			content: numberedDump(249),
			want:    false,
		},
		{
			name:    "a 250 line dump is at the line threshold",
			content: numberedDump(250),
			want:    true,
		},
		{
			name:    "a dump without line numbers is not the shape",
			content: plainDump(300),
			want:    false,
		},
		{
			name:    "a dump with a pipe but no line number is not the shape",
			content: strings.Repeat("not a number | just a pipe\n", 300),
			want:    false,
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isLineNumberedDump(tc.content); got != tc.want {
				t.Errorf("isLineNumberedDump() = %v, want %v", got, tc.want)
			}
		})
	}
}

// The numbered-view guard is upstream's: at least 3 non-empty sampled lines,
// and at least 60% of them look like "  N|content". A padded line-number gutter
// ("   200|...") mimics the two porcelain status columns, so this guard is what
// stops a View result being read as `git status` (#5957).
func TestIsMostlyNumberedView(t *testing.T) {
	tests := []struct {
		name string
		text string
		want bool
	}{
		{
			name: "a padded numbered gutter is a numbered view",
			text: strings.Join([]string{
				"   200|func foo() error { return nil }",
				"   201|func bar() error { return nil }",
				"   202|func baz() error { return nil }",
			}, "\n"),
			want: true,
		},
		{
			name: "git porcelain is not a numbered view",
			text: "## main\n M src/a.js\n?? new.txt\nA  src/b.js",
			want: false,
		},
		{
			name: "two lines cannot say",
			text: "   200|one\n   201|two",
			want: false,
		},
		{
			name: "a mostly plain sample is not a numbered view",
			text: "1|only one numbered\nplain two\nplain three\nplain four",
			want: false,
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isMostlyNumberedView(tc.text); got != tc.want {
				t.Errorf("isMostlyNumberedView() = %v, want %v", got, tc.want)
			}
		})
	}
}
