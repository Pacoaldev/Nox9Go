package tokensaver

import (
	"encoding/json"
	"strings"
	"testing"
)

// Consecutive duplicate lines still collapse on the OpenAI Responses
// tool-output shape: the dedup stage is not one of the filters upstream
// disabled, so this is the path that keeps shrinking a repetitive log.
func TestSync_RepeatedLinesStillCollapseOnResponsesShape(t *testing.T) {
	repeated := strings.Repeat("repeated log line\n", 300)
	body, err := json.Marshal(map[string]any{
		"input": []any{
			map[string]any{"type": "function_call_output", "call_id": "call_1", "output": repeated},
		},
	})
	if err != nil {
		t.Fatalf("marshal body: %v", err)
	}

	out, did := CompressMessagesWithConfig(body, DefaultRTKConfig())
	if !did {
		t.Fatal("a repetitive tool output was not compressed")
	}
	if len(out) >= len(body) {
		t.Fatalf("compressed body (%d) is not smaller than the original (%d)", len(out), len(body))
	}
	var decoded struct {
		Input []struct {
			Output string `json:"output"`
		} `json:"input"`
	}
	if err := json.Unmarshal(out, &decoded); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if len(decoded.Input) != 1 {
		t.Fatalf("expected 1 input item, got %d", len(decoded.Input))
	}
	if !strings.Contains(decoded.Input[0].Output, "... (repeated 299 times)") {
		t.Errorf("output = %q, want the duplicate-run marker", decoded.Input[0].Output)
	}
}
