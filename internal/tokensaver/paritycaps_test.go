package tokensaver

import (
	"strings"
	"testing"
)

// Slice 1: LS_NOISE_DIRS + LS_EXT_SUMMARY_TOP parity with
// open-sse/rtk/constants.js.

func TestParityCaps_DropsNoiseDirsFromListing(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := strings.Join([]string{
		"src/a.ts",
		"node_modules/pkg/index.js",
		"dist/bundle.js",
		"src/b.ts",
		".venv/lib/x.py",
		"target/debug/app",
		"src/c.ts",
	}, "\n")

	got := CompressTextWithCommand(input, "ls -R", cfg)

	for _, dropped := range []string{"node_modules", "dist/bundle.js", ".venv", "target/debug"} {
		if contains(got, dropped) {
			t.Errorf("ls output kept noise path %q; got:\n%s", dropped, got)
		}
	}
	for _, kept := range []string{"src/a.ts", "src/b.ts", "src/c.ts"} {
		if !contains(got, kept) {
			t.Errorf("ls output dropped real path %q; got:\n%s", kept, got)
		}
	}
}

func TestParityCaps_DropsNoiseDirsFromTree(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := "├── src\n│   └── a.ts\n├── node_modules\n│   └── pkg/index.js\n└── .cache"

	got := CompressTextWithCommand(input, "tree", cfg)

	if contains(got, "node_modules") || contains(got, ".cache") {
		t.Errorf("tree output kept noise path; got:\n%s", got)
	}
	if contains(got, "pkg/index.js") {
		t.Errorf("tree output kept an orphan child of a dropped node; got:\n%s", got)
	}
	if !contains(got, "a.ts") {
		t.Errorf("tree output dropped real path; got:\n%s", got)
	}
}

// The extension summary exists to replace detail the noise drop removed. It is
// appended only when something was actually dropped, so a small clean listing
// is byte-identical to its input.
func TestParityCaps_ExtSummaryOnlyWhenNoiseDropped(t *testing.T) {
	cfg := DefaultRTKConfig()
	lines := []string{"node_modules/pkg/index.js"}
	for i := 0; i < 12; i++ {
		lines = append(lines, "src/f"+itoa(i)+".ts")
	}
	for i := 0; i < 5; i++ {
		lines = append(lines, "src/d"+itoa(i)+".json")
	}
	got := CompressTextWithCommand(strings.Join(lines, "\n"), "ls", cfg)

	if !contains(got, "extensions:") {
		t.Fatalf("expected an extension summary, got:\n%s", got)
	}
	if !contains(got, ".ts=12") {
		t.Errorf("summary missing .ts count; got:\n%s", got)
	}
	if !contains(got, ".json=5") {
		t.Errorf("summary missing .json count; got:\n%s", got)
	}
}

func TestParityCaps_ExtSummaryCapsAtTopFive(t *testing.T) {
	cfg := DefaultRTKConfig()
	lines := []string{"node_modules/pkg/index.js", "dist/x.js"}
	exts := []string{".ts", ".json", ".md", ".css", ".html", ".svg", ".go"}
	for _, ext := range exts {
		for i := 0; i < 3; i++ {
			lines = append(lines, "src/f"+itoa(i)+ext)
		}
	}
	got := CompressTextWithCommand(strings.Join(lines, "\n"), "ls", cfg)

	summary := got[strings.Index(got, "extensions:"):]
	if strings.Count(summary, "=") > LSExtSummaryTop {
		t.Errorf("summary lists more than %d extensions: %q", LSExtSummaryTop, summary)
	}
}

func TestParityCaps_LeavesCleanListingUnchanged(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := "src/a.ts\nsrc/b.ts\npackage.json"
	if got := CompressTextWithCommand(input, "ls", cfg); got != input {
		t.Errorf("clean listing changed:\n got: %q\nwant: %q", got, input)
	}
}

// A command outside the parity scope must not have its output rewritten: the
// noise directories are real paths in a build log.
func TestParityCaps_NoiseDropIsCommandScoped(t *testing.T) {
	cfg := DefaultRTKConfig()
	input := "errors in node_modules/pkg/index.js\nbuilt dist/bundle.js\nok"
	got := CompressTextWithCommand(input, "go build ./...", cfg)

	if !contains(got, "node_modules") {
		t.Errorf("build log lost a real path; got:\n%s", got)
	}
}

// Slice 3: git status, find and search-list caps parity with
// open-sse/rtk/constants.js.

func buildGitStatus(changed, untracked int) string {
	var b strings.Builder
	b.WriteString("On branch main\nChanges not staged for commit:\n")
	for i := 0; i < changed; i++ {
		b.WriteString("\tmodified: src/f" + itoa(i) + ".ts\n")
	}
	b.WriteString("\nUntracked files:\n")
	for i := 0; i < untracked; i++ {
		b.WriteString("\tu" + itoa(i) + ".ts\n")
	}
	return b.String()
}

func TestParityCaps_GitStatusCapsFilesPerSection(t *testing.T) {
	cfg := DefaultRTKConfig()
	got := CompressTextWithCommand(buildGitStatus(15, 12), "git status", cfg)

	if !contains(got, "src/f9.ts") {
		t.Errorf("status dropped a file inside the %d-file cap; got:\n%s", StatusMaxFiles, got)
	}
	if contains(got, "src/f10.ts") {
		t.Errorf("status kept file past the %d-file cap; got:\n%s", StatusMaxFiles, got)
	}
	if !contains(got, "5 more files") {
		t.Errorf("status did not report the 5 omitted changed files; got:\n%s", got)
	}
	if contains(got, "u10.ts") {
		t.Errorf("status kept untracked file past the %d-file cap; got:\n%s", StatusMaxUntracked, got)
	}
	if !contains(got, "2 more files") {
		t.Errorf("status did not report the 2 omitted untracked files; got:\n%s", got)
	}
	if !contains(got, "On branch main") || !contains(got, "Untracked files:") {
		t.Errorf("status lost its headings; got:\n%s", got)
	}
}

func TestParityCaps_FindCapsPerDirectory(t *testing.T) {
	cfg := DefaultRTKConfig()
	lines := make([]string, 0, 15)
	for i := 0; i < 15; i++ {
		lines = append(lines, "./src/f"+itoa(i)+".ts")
	}
	got := CompressTextWithCommand(strings.Join(lines, "\n"), "find ./src", cfg)

	if !contains(got, "./src/f9.ts") {
		t.Errorf("find dropped a path inside the %d-per-directory cap; got:\n%s", FindPerDirMax, got)
	}
	if contains(got, "./src/f10.ts") {
		t.Errorf("find kept a path past the %d-per-directory cap; got:\n%s", FindPerDirMax, got)
	}
	if !contains(got, "5 paths omitted") {
		t.Errorf("find did not report the 5 omitted paths; got:\n%s", got)
	}
}

func TestParityCaps_FindCapsTotalDirectories(t *testing.T) {
	cfg := DefaultRTKConfig()
	lines := make([]string, 0, 25)
	for i := 0; i < 25; i++ {
		lines = append(lines, "./d"+itoa(i)+"/file.ts")
	}
	got := CompressTextWithCommand(strings.Join(lines, "\n"), "find .", cfg)

	if !contains(got, "./d19/file.ts") {
		t.Errorf("find dropped a directory inside the %d-directory cap; got:\n%s", FindTotalDirMax, got)
	}
	if contains(got, "./d20/file.ts") {
		t.Errorf("find kept a directory past the %d-directory cap; got:\n%s", FindTotalDirMax, got)
	}
	if !contains(got, "5 paths omitted") {
		t.Errorf("find did not report the 5 omitted directories; got:\n%s", got)
	}
}

func TestParityCaps_SearchListCapsPerDirectory(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	b.WriteString("Result of search in 'src' (total 15 files):\n")
	for i := 0; i < 15; i++ {
		b.WriteString("  src/f" + itoa(i) + ".ts\n")
	}
	b.WriteString("Result of search in 'lib' (total 3 files):\n")
	b.WriteString("  lib/a.ts\n  lib/b.ts\n  lib/c.ts\n")

	got := CompressTextWithCommand(b.String(), "", cfg)

	if !contains(got, "src/f9.ts") {
		t.Errorf("search list dropped a file inside the %d-file cap; got:\n%s", SearchListPerDirMax, got)
	}
	if contains(got, "src/f10.ts") {
		t.Errorf("search list kept a file past the %d-file cap; got:\n%s", SearchListPerDirMax, got)
	}
	if !contains(got, "lib/c.ts") {
		t.Errorf("search list truncated a directory that fitted; got:\n%s", got)
	}
}

func TestParityCaps_SearchListCapsTotalDirectories(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	for i := 0; i < 22; i++ {
		b.WriteString("Result of search in 'd" + itoa(i) + "' (total 1 files):\n  d" + itoa(i) + "/a.ts\n")
	}
	got := CompressTextWithCommand(b.String(), "", cfg)

	if contains(got, "in 'd20'") {
		t.Errorf("search list kept a directory past the %d-directory cap; got:\n%s", SearchListTotalDirMax, got)
	}
	if !contains(got, "d19") {
		t.Errorf("search list dropped a directory inside the cap; got:\n%s", got)
	}
}

// A diff is a git command too, and its line count is the point of the output.
// The status cap must not touch it.
func TestParityCaps_GitDiffUntouched(t *testing.T) {
	cfg := DefaultRTKConfig()
	var b strings.Builder
	b.WriteString("diff --git a/src/a.ts b/src/a.ts\n")
	for i := 0; i < 20; i++ {
		b.WriteString("+added line " + itoa(i) + "\n")
	}
	input := b.String()
	if got := CompressTextWithCommand(input, "git diff", cfg); strings.Contains(got, "more files") {
		t.Errorf("git diff was capped as a status listing; got:\n%s", got)
	}
}
