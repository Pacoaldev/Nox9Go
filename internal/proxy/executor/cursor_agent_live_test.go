package executor

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"
)

// TestCursorRunOnceLive sends one real AgentService/Run turn. It is opt-in:
// without CURSOR_ACCESS_TOKEN in the environment it skips, so the standard
// suite stays offline. The token is never logged, printed, or persisted.
func TestCursorRunOnceLive(t *testing.T) {
	accessToken := strings.TrimSpace(os.Getenv("CURSOR_ACCESS_TOKEN"))
	if accessToken == "" {
		t.Skip("CURSOR_ACCESS_TOKEN is not set")
	}

	model := strings.TrimSpace(os.Getenv("CURSOR_MODEL"))
	if model == "" {
		model = "default"
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	text, err := cursorRunOnce(ctx, accessToken, model, "say hi in one short sentence")
	if err != nil {
		t.Fatalf("cursorRunOnce: %v", err)
	}
	if strings.TrimSpace(text) == "" {
		t.Fatal("cursorRunOnce returned empty assistant text")
	}
	t.Logf("cursor agent replied with %d bytes of text", len(text))
}
