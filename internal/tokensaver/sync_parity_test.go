package tokensaver

import (
	"encoding/json"
	"strings"
	"testing"
)

// Parity sync against decolua/9router open-sse/rtk/ (task S3):
//
//   - 2328ec9 keep the Claude identity block first on OAuth nodes
//   - 590f766 don't mistake padded numbered lines for git-status porcelain
//   - 7f62168 upstream-safe normalization and exempt Read results
//   - 7fa30cc stop lossy filters from dropping content the model needs

// ----- commit 2328ec9: Claude identity block stays at system[0] -----

// OAuth-backed Anthropic nodes reject Opus/Sonnet unless system[0] is the
// Claude Code identity line. A single cached identity block used to be the
// splice target, which moved the identity to system[1] and produced a bare 429.
func TestSync_ClaudeIdentityBlockStaysFirst(t *testing.T) {
	body := []byte(`{"system":[{"type":"text","text":"` + ClaudeCodeIdentityPrompt +
		`","cache_control":{"type":"ephemeral","ttl":"1h"}}],"messages":[]}`)

	out, did := InjectSystemPromptClaude(body, "be terse")
	if !did {
		t.Fatal("expected the prompt to be injected")
	}
	var req map[string]any
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	blocks, _ := req["system"].([]any)
	if len(blocks) != 2 {
		t.Fatalf("expected 2 system blocks, got %d", len(blocks))
	}
	first, _ := blocks[0].(map[string]any)
	if text, _ := first["text"].(string); text != ClaudeCodeIdentityPrompt {
		t.Errorf("system[0] text = %q, want the Claude Code identity first", text)
	}
	if _, ok := first["cache_control"]; !ok {
		t.Error("system[0] lost its cache_control")
	}
	second, _ := blocks[1].(map[string]any)
	if text, _ := second["text"].(string); text != "be terse" {
		t.Errorf("system[1] text = %q, want the injected prompt", text)
	}
}

// The prompt lands before the last cached block (upstream's splice index),
// never after it: a cached prefix that stops being the prefix would be a cache
// miss on every request.
func TestSync_ClaudePromptInsertsBeforeLastCachedBlock(t *testing.T) {
	body := []byte(`{"system":[{"type":"text","text":"first"},{"type":"text","text":"cached","cache_control":{"type":"ephemeral"}}],"messages":[]}`)

	out, did := InjectSystemPromptClaude(body, "be terse")
	if !did {
		t.Fatal("expected the prompt to be injected")
	}
	var req map[string]any
	if err := json.Unmarshal(out, &req); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	blocks, _ := req["system"].([]any)
	if len(blocks) != 3 {
		t.Fatalf("expected 3 system blocks, got %d", len(blocks))
	}
	if text, _ := blocks[1].(map[string]any)["text"].(string); text != "be terse" {
		t.Errorf("system[1] text = %q, want the injected prompt before the cached block", text)
	}
	cached, _ := blocks[2].(map[string]any)
	if _, ok := cached["cache_control"]; !ok {
		t.Error("the cached block lost its cache_control")
	}
}

// ----- commit 590f766: padded numbered lines are not porcelain -----

// Crush's View tool emits a 6-wide right-padded gutter ("   200|content").
// The padding mimics the two porcelain status columns, so the status detector
// fired and replaced the whole result with a fabricated "clean" summary.
func paddedNumberedView() string {
	lines := make([]string, 0, 40)
	for i := 0; i < 40; i++ {
		lines = append(lines, "    "+itoa(200+i)+"|func foo() error { return nil }")
	}
	return strings.Join(lines, "\n")
}

func TestSync_PaddedNumberedViewIsNotGitStatus(t *testing.T) {
	text := paddedNumberedView()

	if got := DetectCategory(text); got == "git" {
		t.Errorf("padded numbered output detected as %q", got)
	}
	if got := CompressGitStatus(text); got != text {
		t.Errorf("CompressGitStatus rewrote padded numbered output:\n%s", got)
	}
	cfg := DefaultRTKConfig()
	if got := CompressTextWithCommand(text, "", cfg); got != text {
		t.Errorf("padded numbered output was rewritten:\n%s", got)
	}
}

func TestSync_GitStatusInputWithoutStatusContentIsUntouched(t *testing.T) {
	input := "  (use \"git add <file>...\" to include in what will be committed)\nplain prose line"
	if got := CompressGitStatus(input); got != input {
		t.Errorf("CompressGitStatus rewrote input with no status content:\n%s", got)
	}
}

func TestSync_CleanGitStatusStillCompacts(t *testing.T) {
	clean := "On branch main\nnothing to commit, working tree clean"
	got := CompressGitStatus(clean)
	if !strings.Contains(got, "nothing to commit") {
		t.Errorf("clean status lost its marker: %q", got)
	}
}

// ----- commit 7f62168: normalization stage -----

func padForNormalize() string {
	lines := make([]string, 0, 20)
	for i := 0; i < 20; i++ {
		lines = append(lines, "unique output line "+itoa(i)+" with some padding text")
	}
	return strings.Join(lines, "\n")
}

func TestSync_NormalizeToolResult(t *testing.T) {
	pad := padForNormalize()
	tests := []struct {
		name   string
		input  string
		want   string
		reject string
	}{
		{
			name:   "strips ANSI CSI and OSC and trailing blanks",
			input:  "\x1b[32mGREEN\x1b[0m ok\x1b]0;title\x07   \n" + pad,
			want:   "GREEN ok\n" + pad,
			reject: "\x1b",
		},
		{
			name:  "keeps only the final segment of a carriage-return redraw",
			input: "progress 10%\rprogress 50%\rprogress 100%\n" + pad,
			want:  "progress 100%\n" + pad,
		},
		{
			name:  "turns CRLF into LF and trims trailing blanks",
			input: "line one   \r\nline two\r\n" + pad,
			want:  "line one\nline two\n" + pad,
		},
		{
			name:  "leaves sub-floor text untouched",
			input: "\x1b[31mred\x1b[0m  ",
			want:  "\x1b[31mred\x1b[0m  ",
		},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got := normalizeToolResult(tc.input)
			if got != tc.want {
				t.Errorf("normalizeToolResult() mismatch\nwant: %q\ngot:  %q", truncateForMessage(tc.want), truncateForMessage(got))
			}
			if tc.reject != "" && strings.Contains(got, tc.reject) {
				t.Errorf("normalized output still contains %q", tc.reject)
			}
		})
	}
}

func TestSync_ReadResultsAreNeverRewritten(t *testing.T) {
	stained := "\x1b[32m" + strings.Repeat("x", 600) + "\x1b[0m"
	for _, name := range []string{"Read", "read", "read_file", "readfile", "read_file_v2", "view", "view_file"} {
		t.Run(name, func(t *testing.T) {
			body := toolBody(t, name, stained)
			out, changed := CompressMessagesWithConfig(body, DefaultRTKConfig())
			if changed {
				t.Error("a Read tool result was rewritten")
			}
			if got := toolContent(t, out); got != stained {
				t.Errorf("Read result changed:\n%q", truncateForMessage(got))
			}
		})
	}
}

func TestSync_KnownNonReadToolIsNormalized(t *testing.T) {
	pad := padForNormalize()
	stained := "\x1b[32m" + strings.ReplaceAll(pad, "\n", "\x1b[0m\n\x1b[32m") + "\x1b[0m"
	body := toolBody(t, "Bash", stained)
	out, changed := CompressMessagesWithConfig(body, DefaultRTKConfig())
	if !changed {
		t.Fatal("normalizing a known non-Read tool result was not applied")
	}
	if got := toolContent(t, out); strings.Contains(got, "\x1b") {
		t.Errorf("ANSI escapes survived normalization: %q", truncateForMessage(got))
	}
}

func TestSync_UnknownToolNameIsNotNormalized(t *testing.T) {
	stained := "\x1b[32m" + padForNormalize() + "\x1b[0m"
	body := toolBody(t, "", stained)
	out, _ := CompressMessagesWithConfig(body, DefaultRTKConfig())
	if got := toolContent(t, out); got != stained {
		t.Errorf("a result with no known tool name was normalized:\n%q", truncateForMessage(got))
	}
}

// ----- commit 7fa30cc: lossy filters stop dropping content -----

// A timestamped log is not grep output. The line the model needs — the ERROR —
// survives, and the log is not classified as grep output. (The local
// content-scoped filter lane may still pick another filter that keeps the
// error lines; what the commit forbids is losing the diagnostic.)
func TestSync_TimestampedLogIsNotGrepOutput(t *testing.T) {
	var b strings.Builder
	for i := 0; i < 40; i++ {
		b.WriteString("2026-11-13 10:22:" + itoa(i) + " INFO worker step " + itoa(i) + " ok\n")
	}
	b.WriteString("2026-11-13 10:23:59 ERROR database connection refused")
	log := b.String()

	cfg := DefaultRTKConfig()
	if got := CompressTextWithCommand(log, "", cfg); !strings.Contains(got, "2026-11-13 10:23:59 ERROR database connection refused") {
		t.Errorf("timestamped log lost its ERROR line:\n%s", truncateForMessage(got))
	}
	if cat := DetectCategory(log); cat == "docker" {
		t.Errorf("timestamped log detected as %q", cat)
	}
	if disabledFilterShape(log) == "grep" {
		t.Error("a timestamped log was classified as grep output")
	}
}

func TestSync_StackTraceIsNotGrepOutput(t *testing.T) {
	trace := strings.Join([]string{
		"TypeError: Cannot read properties of undefined (reading 'id')",
		"    at getUser (/app/src/user.js:42:17)",
		"    at main (/app/src/index.js:10:3)",
		strings.Repeat("padding ", 80),
	}, "\n")
	cfg := DefaultRTKConfig()
	if got := CompressTextWithCommand(trace, "", cfg); got != trace {
		t.Errorf("stack trace was rewritten:\n%s", truncateForMessage(got))
	}
}

func TestSync_GrepAndGitDiffStayUntouched(t *testing.T) {
	cfg := DefaultRTKConfig()
	grepOut := longGrepOutput()
	if got := CompressTextWithCommand(grepOut, "", cfg); got != grepOut {
		t.Errorf("real grep output was rewritten:\n%s", truncateForMessage(got))
	}
	diff := longGitDiff()
	if got := CompressTextWithCommand(diff, "git diff", cfg); got != diff && strings.Contains(got, "more lines") {
		t.Errorf("long git diff was truncated:\n%s", truncateForMessage(got))
	}
}

func TestSync_LongNumberedFileKeepsItsMiddle(t *testing.T) {
	parts := make([]string, 0, 400)
	for i := 0; i < 400; i++ {
		parts = append(parts, "  "+itoa(i+1)+"|const v"+itoa(i)+" = "+itoa(i)+";")
	}
	numbered := strings.Join(parts, "\n")
	out, changed := CompressMessagesWithConfig(toolBody(t, "shell", numbered), DefaultRTKConfig())
	if changed {
		t.Errorf("the middle of a long numbered file was dropped:\n%s", truncateForMessage(toolContent(t, out)))
	}
}

func TestSync_GenericBlobKeepsItsMiddle(t *testing.T) {
	parts := make([]string, 0, 400)
	for i := 0; i < 400; i++ {
		parts = append(parts, "unique line "+itoa(i))
	}
	blob := strings.Join(parts, "\n")
	if got := CompressTextWithCommand(blob, "", DefaultRTKConfig()); got != blob {
		t.Errorf("a long generic blob was truncated:\n%s", truncateForMessage(got))
	}
}

// buildOutput became order-preserving: unrecognized lines are never dropped.
func TestSync_BuildOutputIsOrderPreserving(t *testing.T) {
	t.Run("keeps jest failure details after an npm warn header", func(t *testing.T) {
		input := strings.Join([]string{
			"npm warn config production Use --omit=dev instead.",
			"",
			"> app@1.0.0 test",
			"> jest",
			"",
			"FAIL src/user.test.js",
			"  ● getUser › returns id",
			"    expect(received).toBe(expected)",
			"    Expected: 42",
			"    Received: undefined",
			"      at Object.<anonymous> (src/user.test.js:12:20)",
			"",
			"Tests: 1 failed, 9 passed, 10 total",
		}, "\n")
		if got := CompressBuildOutput(input, 100); got != input {
			t.Errorf("build output dropped unrecognized lines:\nwant:\n%s\ngot:\n%s", input, got)
		}
	})

	t.Run("collapses progress runs in place without reordering errors", func(t *testing.T) {
		lines := make([]string, 0, 30)
		for i := 0; i < 20; i++ {
			lines = append(lines, "   Compiling dep"+itoa(i)+" v0.1.0")
		}
		lines = append(lines,
			"warning: unused variable: `x`",
			" --> src/lib.rs:3:9",
			"   Compiling app v0.1.0",
			"error[E0308]: mismatched types",
			" --> src/main.rs:4:5",
			"    Finished dev [unoptimized] target(s) in 1.2s",
		)
		want := strings.Join([]string{
			"Compiled 20 packages",
			"warning: unused variable: `x`",
			" --> src/lib.rs:3:9",
			"   Compiling app v0.1.0",
			"error[E0308]: mismatched types",
			" --> src/main.rs:4:5",
			"    Finished dev [unoptimized] target(s) in 1.2s",
		}, "\n")
		if got := CompressBuildOutput(strings.Join(lines, "\n"), 100); got != want {
			t.Errorf("build output\nwant:\n%s\ngot:\n%s", want, got)
		}
	})

	t.Run("keeps every compiler warning", func(t *testing.T) {
		lines := make([]string, 0, 8)
		for i := 0; i < 8; i++ {
			lines = append(lines, "warning: unused import `m"+itoa(i)+"`")
		}
		input := strings.Join(lines, "\n")
		if got := CompressBuildOutput(input, 100); got != input {
			t.Errorf("compiler warnings were dropped:\n%s", got)
		}
	})
}

// gitStatus keeps every file: upstream's pipe formatter has no per-section cap.
func TestSync_GitStatusKeepsEveryFile(t *testing.T) {
	cfg := DefaultRTKConfig()
	got := CompressTextWithCommand(buildGitStatus(15, 12), "git status", cfg)
	if !strings.Contains(got, "src/f0.ts") || !strings.Contains(got, "src/f14.ts") {
		t.Errorf("git status lost changed file entries:\n%s", got)
	}
	if !strings.Contains(got, "u11.ts") {
		t.Errorf("git status lost untracked file entries:\n%s", got)
	}
	if strings.Contains(got, "more files") {
		t.Errorf("git status still reports an omission:\n%s", got)
	}
}

func TestSync_GitStatusKeepsLongFormUntrackedAndConflicts(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := strings.Join([]string{
		"On branch main",
		"",
		"Unmerged paths:",
		"  (fix conflicts and run \"git commit\")",
		"\tboth modified:   src/conflict.js",
		"",
		"Untracked files:",
		"  (use \"git add <file>...\" to include in what will be committed)",
		"\tsrc/new1.js",
		"\tsrc/new2.js",
		"",
		"no changes added to commit",
	}, "\n")
	got := CompressTextWithCommand(input, "git status", cfg)
	for _, want := range []string{"src/conflict.js", "src/new1.js", "src/new2.js"} {
		if !strings.Contains(got, want) {
			t.Errorf("git status lost %q:\n%s", want, got)
		}
	}
}

// dedupLog has no line cap: the tail of a long block survives.
func TestSync_DedupLogKeepsTheTail(t *testing.T) {
	lines := make([]string, 0, 2500)
	for i := 0; i < 2500; i++ {
		lines = append(lines, "log line "+itoa(i))
	}
	// Three identical lines make the deduplicator run; the tail must survive.
	lines = append(lines, "tail line", "tail line", "tail line")
	out, _ := DeduplicateLines(strings.Join(lines, "\n"))
	if !strings.Contains(out, "log line 2499") || !strings.Contains(out, "tail line") {
		t.Errorf("dedup dropped the tail of a long log:\n%s", truncateForMessage(out))
	}
}

// tree has no line cap: only the trailing summary line is removed.
func TestSync_TreeKeepsEveryEntry(t *testing.T) {
	lines := make([]string, 0, 300)
	for i := 0; i < 300; i++ {
		lines = append(lines, "├── file"+itoa(i)+".js")
	}
	input := strings.Join(lines, "\n")
	if got := compressTree(input); got != input {
		t.Errorf("tree output was truncated (%d -> %d bytes)", len(input), len(got))
	}
}

// ls keeps a noise directory name visible; only its contents are skipped.
func TestSync_LSNoiseDirStaysVisibleByName(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := strings.Join([]string{
		"node_modules",
		"node_modules/pkg/index.js",
		"src/a.ts",
		"src/b.ts",
		".git",
	}, "\n")
	got := CompressTextWithCommand(input, "ls", cfg)
	if !strings.Contains(got, "node_modules") {
		t.Errorf("noise directory name was dropped:\n%s", got)
	}
	if strings.Contains(got, "pkg/index.js") {
		t.Errorf("noise directory contents were kept:\n%s", got)
	}
	if !strings.Contains(got, "src/a.ts") {
		t.Errorf("real path was dropped:\n%s", got)
	}
}
