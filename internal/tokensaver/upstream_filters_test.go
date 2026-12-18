package tokensaver

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
)

// ----- fixtures for the 7 upstream filters (S1) -----

func upstreamBase64Blob(chars int) string {
	return strings.Repeat("QUJD", chars/4)
}

func upstreamLockfileDiff() string {
	var b strings.Builder
	b.WriteString("diff --git a/package-lock.json b/package-lock.json\n")
	b.WriteString("index 1111111..2222222 100644\n")
	b.WriteString("--- a/package-lock.json\n")
	b.WriteString("+++ b/package-lock.json\n")
	b.WriteString("@@ -100,201 +100,201 @@\n")
	for i := 0; i < 100; i++ {
		fmt.Fprintf(&b, "-        \"version\": \"1.2.%d\",\n", i)
		fmt.Fprintf(&b, "+        \"version\": \"1.3.%d\",\n", i)
	}
	b.WriteString("diff --git a/src/index.ts b/src/index.ts\n")
	b.WriteString("index 3333333..4444444 100644\n")
	b.WriteString("--- a/src/index.ts\n")
	b.WriteString("+++ b/src/index.ts\n")
	b.WriteString("@@ -12,6 +12,7 @@\n")
	b.WriteString(" import { old } from \"./old\"\n")
	b.WriteString("+import { newClient } from \"./client\"\n")
	b.WriteString(" export function main() {\n")
	b.WriteString("-  old()\n")
	b.WriteString("+  newClient().run()\n")
	b.WriteString(" }\n")
	return b.String()
}

func upstreamNextDevLog() string {
	var b strings.Builder
	b.WriteString("> next dev --port 3000\n")
	b.WriteString("  ▲ Next.js 15.1.0\n")
	b.WriteString("  - Local:  http://localhost:3000\n")
	b.WriteString("  ✓ Ready in 1.2s\n")
	b.WriteString(" ✓ Compiled / in 214ms\n")
	b.WriteString("GET / 200 45ms\n")
	b.WriteString("GET /_next/static/css/app.css 200 3ms\n")
	b.WriteString("GET /api/items 200 12ms\n")
	b.WriteString("GET /api/broken 500 22ms\n")
	for i := 0; i < 400; i++ {
		switch i % 3 {
		case 0:
			b.WriteString("GET / 200 9ms\n")
		case 1:
			b.WriteString("GET /_next/static/css/app.css 200 4ms\n")
		default:
			fmt.Fprintf(&b, "GET /api/items 200 %dms\n", 7+i%13)
		}
	}
	b.WriteString(" ⨯ Error: Object not found\n")
	b.WriteString("    at handler (app/api/items/route.ts:12:5)")
	return b.String()
}

func upstreamNpmLsListing(deep int) string {
	var b strings.Builder
	b.WriteString("my-app@1.0.0 /repo\n")
	b.WriteString("├─┬ pkg@1.0.0\n")
	b.WriteString("│ ├── dep@2.0.0\n")
	for i := 0; i < deep; i++ {
		fmt.Fprintf(&b, "│ │ └── deep%03d@3.0.0\n", i)
	}
	b.WriteString("├── UNMET DEPENDENCY react@^18.0.0\n")
	b.WriteString("npm ERR! code ELSPROBLEMS")
	return b.String()
}

func upstreamPytestCovReport(covered, under int) string {
	var b strings.Builder
	b.WriteString("========== test session starts ==========\n")
	b.WriteString("collected 500 items\n\n")
	b.WriteString("src/test_app.py ..........................................          [100%]\n")
	b.WriteString("\n======================== 500 passed in 2.11s ========================\n")
	b.WriteString("\n---------- coverage: platform linux, python 3.12 ----------\n")
	b.WriteString("Name                          Stmts   Miss  Cover   Missing\n")
	b.WriteString("-----------------------------------------------------------\n")
	for i := 0; i < covered; i++ {
		fmt.Fprintf(&b, "src/pkg/mod_%03d.py               42      0   100%%\n", i)
	}
	for i := 0; i < under; i++ {
		fmt.Fprintf(&b, "src/pkg/weak_%03d.py              40     12    70%%   8-14, 33-40\n", i)
	}
	b.WriteString("TOTAL                         9123    211    98%")
	return b.String()
}

func upstreamKubectlLogs(infos int) string {
	var b strings.Builder
	for i := 0; i < infos; i++ {
		if i == 60 {
			b.WriteString("2026-12-17T09:12:44.001Z ERROR db query failed: context deadline exceeded\n")
		}
		if i == 90 {
			b.WriteString("2026-12-17T09:12:55.900Z WARN connection pool exhausted\n")
		}
		fmt.Fprintf(&b, "2026-12-17T09:12:%02d.234Z INFO http GET /api/v1/items 200 3ms\n", i%60)
	}
	return strings.TrimSuffix(b.String(), "\n")
}

func upstreamXxdDump(head, zero, tail int) string {
	var b strings.Builder
	row := func(off int, firstWord string) {
		words := strings.Fields(firstWord)
		for len(words) < 8 {
			words = append(words, "0000")
		}
		fmt.Fprintf(&b, "%08x: %s  %s\n", off, strings.Join(words, " "), strings.Repeat(".", 16))
	}
	off := 0
	for i := 0; i < head; i++ {
		row(off, fmt.Sprintf("00ff 01%02x", i))
		off += 0x10
	}
	for i := 0; i < zero; i++ {
		row(off, "0000")
		off += 0x10
	}
	for i := 0; i < tail; i++ {
		row(off, fmt.Sprintf("0%xfe 02%02x", i%10, i))
		off += 0x10
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ----- exact compressed output, one representative sample per filter -----

func TestUpstreamFilters_ExactCompressedOutput(t *testing.T) {
	cfg := DefaultRTKConfig()
	base64Blob := upstreamBase64Blob(40000)
	pytestWant := strings.Join([]string{
		"========== test session starts ==========",
		"collected 500 items",
		"",
		"src/test_app.py ..........................................          [100%]",
		"",
		"======================== 500 passed in 2.11s ========================",
		"",
		"---------- coverage: platform linux, python 3.12 ----------",
		"Name                          Stmts   Miss  Cover   Missing",
		"-----------------------------------------------------------",
		"src/pkg/mod_000.py               42      0   100%",
		"... (34 files ≥ 90% elided)",
		"src/pkg/weak_000.py              40     12    70%   8-14, 33-40",
		"src/pkg/weak_001.py              40     12    70%   8-14, 33-40",
		"src/pkg/weak_002.py              40     12    70%   8-14, 33-40",
		"TOTAL                         9123    211    98%",
	}, "\n")
	xddWant := strings.Join([]string{
		"00000000: 00ff 0100 0000 0000 0000 0000 0000 0000  ................",
		"00000010: 00ff 0101 0000 0000 0000 0000 0000 0000  ................",
		"00000020: 00ff 0102 0000 0000 0000 0000 0000 0000  ................",
		"00000030: 00ff 0103 0000 0000 0000 0000 0000 0000  ................",
		"00000040: 0000 0000 0000 0000 0000 0000 0000 0000  ................",
		"... (rows 0x40-0x1930 identical to previous)",
		"00001940: 00fe 0200 0000 0000 0000 0000 0000 0000  ................",
		"00001950: 01fe 0201 0000 0000 0000 0000 0000 0000  ................",
		"00001960: 02fe 0202 0000 0000 0000 0000 0000 0000  ................",
		"00001970: 03fe 0203 0000 0000 0000 0000 0000 0000  ................",
	}, "\n")
	lockfileWant := strings.Join([]string{
		"diff --git a/package-lock.json b/package-lock.json",
		"index 1111111..2222222 100644",
		"--- a/package-lock.json",
		"+++ b/package-lock.json",
		"@@ -100,201 +100,201 @@",
		"... (lockfile: +100 −100 lines elided)",
		"diff --git a/src/index.ts b/src/index.ts",
		"index 3333333..4444444 100644",
		"--- a/src/index.ts",
		"+++ b/src/index.ts",
		"@@ -12,6 +12,7 @@",
		" import { old } from \"./old\"",
		"+import { newClient } from \"./client\"",
		" export function main() {",
		"-  old()",
		"+  newClient().run()",
		" }",
	}, "\n")
	nextDevWant := strings.Join([]string{
		"> next dev --port 3000",
		"  ▲ Next.js 15.1.0",
		"  - Local:  http://localhost:3000",
		"  ✓ Ready in 1.2s",
		" ✓ Compiled / in 214ms",
		"GET / 200 45ms",
		"GET /_next/static/css/app.css 200 3ms",
		"GET /api/items 200 12ms",
		"GET /api/broken 500 22ms",
		"... (400 more requests; last: GET / 200 9ms)",
		" ⨯ Error: Object not found",
		"    at handler (app/api/items/route.ts:12:5)",
	}, "\n")
	npmLsWant := strings.Join([]string{
		"my-app@1.0.0 /repo",
		"├─┬ pkg@1.0.0",
		"│ ├── dep@2.0.0",
		"... (250 deeper levels elided under dep@2.0.0)",
		"├── UNMET DEPENDENCY react@^18.0.0",
		"npm ERR! code ELSPROBLEMS",
	}, "\n")

	tests := []struct {
		name    string
		command string
		input   string
		want    string
	}{
		{
			name:    "base64-blob data URI",
			command: "curl -s https://example.com/logo",
			input:   `{"name":"logo","mime":"image/png","data":"data:image/png;base64,` + base64Blob + `"}`,
			want:    `{"name":"logo","mime":"image/png","data":"data:image/png;base64,… (40000 base64 chars elided)"}`,
		},
		{
			name:    "base64-blob bare run in JSON",
			command: "curl -s https://example.com/thumb",
			input:   `{"ok":true,"thumbnail":"` + upstreamBase64Blob(20000) + `"}`,
			want:    `{"ok":true,"thumbnail":"… (20000 base64 chars elided)"}`,
		},
		{
			name:    "git-diff-lockfile",
			command: "git diff",
			input:   upstreamLockfileDiff(),
			want:    lockfileWant,
		},
		{
			name:    "devserver-requests",
			command: "npm run dev",
			input:   upstreamNextDevLog(),
			want:    nextDevWant,
		},
		{
			name:    "npm-ls",
			command: "npm ls --all",
			input:   upstreamNpmLsListing(250),
			want:    npmLsWant,
		},
		{
			name:    "test-coverage pytest",
			command: "pytest --cov=src",
			input:   upstreamPytestCovReport(34, 3),
			want:    pytestWant,
		},
		{
			name:    "kubectl-logs",
			command: "kubectl logs api-pod --tail=5000",
			input:   upstreamKubectlLogs(120),
			want: "2026-12-17T09:12:44.001Z ERROR db query failed: context deadline exceeded\n" +
				"2026-12-17T09:12:55.900Z WARN connection pool exhausted",
		},
		{
			name:    "hexdump",
			command: "xxd payload.bin",
			input:   upstreamXxdDump(4, 400, 4),
			want:    xddWant,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := CompressTextWithCommand(tt.input, tt.command, cfg)
			if got != tt.want {
				t.Fatalf("compressed output mismatch\nwant:\n%s\ngot:\n%s", tt.want, got)
			}
		})
	}
}

// ----- selection: the command picks the filter for its output type -----

func TestUpstreamFilters_SelectionByCommand(t *testing.T) {
	cfg := DefaultRTKConfig()
	tests := []struct {
		name    string
		command string
		text    string
		wantID  string
	}{
		{name: "next dev", command: "next dev", text: "GET / 200 3ms\nGET / 200 3ms", wantID: "devserver-requests"},
		{name: "vite", command: "vite", text: "GET / 200 3ms", wantID: "devserver-requests"},
		{name: "npm run dev", command: "npm run dev", text: "GET / 200 3ms", wantID: "devserver-requests"},
		{name: "uvicorn", command: "uvicorn app:app", text: "GET / 200 3ms", wantID: "devserver-requests"},
		{name: "npm ls", command: "npm ls", text: "my-app@1.0.0 /repo", wantID: "npm-ls"},
		{name: "pnpm ls", command: "pnpm ls -r --depth 10", text: "my-app@1.0.0 /repo", wantID: "npm-ls"},
		{name: "yarn why", command: "yarn why react", text: "my-app@1.0.0 /repo", wantID: "npm-ls"},
		{name: "bun ls", command: "bun ls", text: "my-app@1.0.0 /repo", wantID: "npm-ls"},
		{name: "kubectl logs", command: "kubectl logs api-pod", text: "2026-12-17T09:12:44.001Z ERROR boom", wantID: "kubectl-logs"},
		{name: "xxd", command: "xxd payload.bin", text: "00000000: 0000 0000", wantID: "hexdump"},
		{name: "od", command: "od -A x -t x1 core", text: "000000 00 00", wantID: "hexdump"},
		{name: "vite build stays build-vite", command: "vite build", text: "GET / 200 3ms", wantID: "build-vite"},
		{name: "kubectl get stays kubectl", command: "kubectl get pods", text: "NAME READY STATUS", wantID: "kubectl"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := MatchFilter(tt.text, tt.command, cfg)
			if got == nil || got.ID != tt.wantID {
				t.Fatalf("MatchFilter(%q) = %v, want %s", tt.command, got, tt.wantID)
			}
		})
	}
}

// ----- per-filter no-op, toggle, and lane discipline -----

func TestUpstreamFilters_Guards(t *testing.T) {
	cfg := DefaultRTKConfig()

	t.Run("base64 short token stays verbatim", func(t *testing.T) {
		jwt := strings.Repeat("eyJhbGciOi", 10)
		in := "Authorization: Bearer " + jwt + "\n" + strings.Repeat("filler line\n", 80)
		got := CompressTextWithCommand(in, "cat notes.txt", cfg)
		if !strings.Contains(got, jwt) {
			t.Fatalf("a short token was rewritten: %q", got)
		}
	})

	t.Run("base64 content lane untouched", func(t *testing.T) {
		in := "blob: " + upstreamBase64Blob(4000)
		got := CompressTextWithCommand(in, "", cfg)
		if got != in {
			t.Fatalf("content-lane blob was rewritten: %q", got)
		}
	})

	t.Run("base64 toggle off", func(t *testing.T) {
		off := DefaultRTKConfig()
		off.Filters = map[string]bool{"base64-blob": false}
		in := "blob: " + upstreamBase64Blob(4000)
		got := CompressTextWithCommand(in, "cat blob.txt", off)
		if strings.Contains(got, "base64 chars elided") || !strings.Contains(got, upstreamBase64Blob(4000)) {
			t.Fatalf("base64-blob=false did not disable the rewrite: %q", got)
		}
	})

	t.Run("lockfile small hunk untouched", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("diff --git a/go.sum b/go.sum\n")
		b.WriteString("@@ -1,11 +1,11 @@\n")
		for i := 0; i < 10; i++ {
			fmt.Fprintf(&b, "+cloud.google.com/go/compute v0.%d.0 h1:abc%d=\n", i, i)
		}
		in := strings.TrimSuffix(b.String(), "\n")
		got := CompressTextWithCommand(in, "git diff", cfg)
		if strings.Contains(got, "lockfile:") {
			t.Fatalf("a 10-line hunk was collapsed: %q", got)
		}
		if !strings.Contains(got, "+cloud.google.com/go/compute v0.9.0") {
			t.Fatalf("small hunk body was lost: %q", got)
		}
	})

	t.Run("lockfile toggle off", func(t *testing.T) {
		off := DefaultRTKConfig()
		off.Filters = map[string]bool{"git-diff-lockfile": false}
		got := CompressTextWithCommand(upstreamLockfileDiff(), "git diff", off)
		if strings.Contains(got, "lockfile:") {
			t.Fatalf("git-diff-lockfile=false did not disable the collapse: %q", got)
		}
	})

	t.Run("devserver under 100 lines untouched", func(t *testing.T) {
		var b strings.Builder
		for i := 0; i < 90; i++ {
			fmt.Fprintf(&b, "GET / 200 %dms\n", i)
		}
		in := strings.TrimSuffix(b.String(), "\n")
		got := CompressTextWithCommand(in, "npm run dev", cfg)
		if got != in {
			t.Fatalf("a 90-line stream was rewritten:\n%s", got)
		}
	})

	t.Run("devserver toggle off", func(t *testing.T) {
		off := DefaultRTKConfig()
		off.Filters = map[string]bool{"devserver-requests": false}
		m := MatchFilter(strings.Repeat("GET / 200 3ms\n", 150), "npm run dev", off)
		if m != nil && m.ID == "devserver-requests" {
			t.Fatal("devserver-requests=false did not disable the filter")
		}
	})

	t.Run("npm ls under 200 lines untouched", func(t *testing.T) {
		var b strings.Builder
		b.WriteString("my-app@1.0.0 /repo\n")
		for i := 0; i < 50; i++ {
			fmt.Fprintf(&b, "├── pkg%02d@1.0.0\n", i)
		}
		in := strings.TrimSuffix(b.String(), "\n")
		got := CompressTextWithCommand(in, "npm ls", cfg)
		if got != in {
			t.Fatalf("a 50-line listing was rewritten:\n%s", got)
		}
	})

	t.Run("npm ls toggle off", func(t *testing.T) {
		off := DefaultRTKConfig()
		off.Filters = map[string]bool{"npm-ls": false}
		m := MatchFilter("my-app@1.0.0 /repo\n├── pkg@1.0.0", "npm ls", off)
		if m != nil && m.ID == "npm-ls" {
			t.Fatal("npm-ls=false did not disable the filter")
		}
	})

	t.Run("kubectl logs short stream untouched", func(t *testing.T) {
		in := "2026-05-28T10:00:00 INFO request handled\n2026-05-28T10:00:01 INFO request handled"
		got := CompressTextWithCommand(in, "kubectl logs api-pod", cfg)
		if got != in {
			t.Fatalf("a short stream was rewritten:\n%s", got)
		}
	})

	t.Run("kubectl get unaffected", func(t *testing.T) {
		in := "NAME       READY   STATUS             RESTARTS   AGE\n" +
			"api-7d8    1/1     Running            0          2h\n" +
			"web-2c4    0/1     CrashLoopBackOff   5          12m\n" +
			"db-9f1     1/1     Running            0          2h"
		got := CompressTextWithCommand(in, "kubectl get pods", cfg)
		for _, want := range []string{"NAME       READY   STATUS", "web-2c4    0/1     CrashLoopBackOff   5          12m"} {
			if !strings.Contains(got, want) {
				t.Fatalf("kubectl get output was mangled, missing %q:\n%s", want, got)
			}
		}
	})

	t.Run("coverage short table untouched", func(t *testing.T) {
		got := CompressTextWithCommand(upstreamPytestCovReport(14, 2), "pytest --cov=src", cfg)
		if strings.Contains(got, "elided") {
			t.Fatalf("a 16-row table was collapsed:\n%s", got)
		}
		if !strings.Contains(got, "src/pkg/mod_013.py") {
			t.Fatalf("an under-threshold table row was lost:\n%s", got)
		}
	})

	t.Run("coverage content lane untouched", func(t *testing.T) {
		lines := []string{
			"Name                          Stmts   Miss  Cover   Missing",
			"-----------------------------------------------------------",
		}
		for i := 0; i < 35; i++ {
			lines = append(lines, fmt.Sprintf("src/pkg/mod_%03d.py               42      0   100%%", i))
		}
		lines = append(lines, "TOTAL                          1470      0   100%")
		in := strings.Join(lines, "\n")
		got := CompressTextWithCommand(in, "", cfg)
		if got != in {
			t.Fatalf("content-lane coverage report was rewritten:\n%s", got)
		}
	})

	t.Run("go cover one-liners stay verbatim", func(t *testing.T) {
		in := "ok  \texample.com/api\t0.5s\tcoverage: 83.3% of statements\n" +
			"ok  \texample.com/web\t0.2s\tcoverage: 95.0% of statements\n" +
			"ok  \texample.com/cli\t0.1s\tcoverage: 71.4% of statements"
		got := CompressTextWithCommand(in, "go test -cover ./...", cfg)
		if got != in {
			t.Fatalf("go cover one-liners were rewritten:\n%s", got)
		}
	})

	t.Run("hexdump short run untouched", func(t *testing.T) {
		in := upstreamXxdDump(8, 4, 4)
		got := CompressTextWithCommand(in, "xxd payload.bin", cfg)
		if got != in {
			t.Fatalf("a dump without a >=10 run was rewritten:\n%s", got)
		}
	})

	t.Run("hexdump content lane untouched", func(t *testing.T) {
		in := upstreamXxdDump(4, 20, 4)
		got := CompressTextWithCommand(in, "", cfg)
		if got != in {
			t.Fatalf("content-lane dump was rewritten:\n%s", got)
		}
	})
}

// The base64 rewrite must keep a JSON document parseable.
func TestUpstreamFilters_Base64KeepsJSONParseable(t *testing.T) {
	in := `{"ok":true,"thumbnail":"` + upstreamBase64Blob(20000) + `"}`
	got := CompressTextWithCommand(in, "curl -s https://example.com/thumb", DefaultRTKConfig())
	var decoded map[string]any
	if err := json.Unmarshal([]byte(got), &decoded); err != nil {
		t.Fatalf("rewritten document no longer parses: %v\n%s", err, got)
	}
	if s, _ := decoded["thumbnail"].(string); !strings.Contains(s, "base64 chars elided") {
		t.Fatalf("thumbnail lost its marker: %v", decoded["thumbnail"])
	}
}
