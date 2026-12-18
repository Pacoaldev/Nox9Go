package tokensaver

import (
	"fmt"
	"math"
	"regexp"
	"strings"
)

// RTKConfig defines settings for RTK tool output compression.
type RTKConfig struct {
	Mode         string          `json:"mode,omitempty"`         // "simple" | "advance"
	Intensity    string          `json:"intensity,omitempty"`    // "minimal" | "standard" | "aggressive"
	MaxLines     int             `json:"maxLines,omitempty"`     // default 100
	MaxChars     int             `json:"maxChars,omitempty"`     // default 8000
	Deduplicate  bool            `json:"deduplicate,omitempty"`  // default true
	Categories   map[string]bool `json:"categories,omitempty"`   // git, build, test, package, docker, system
	Filters      map[string]bool `json:"filters,omitempty"`      // per-filter ID toggle overrides
	RawRetention string          `json:"rawRetention,omitempty"` // "never" | "failures" | "always"
}

// DefaultRTKConfig returns the default configuration for RTK.
func DefaultRTKConfig() RTKConfig {
	return RTKConfig{
		Mode:        "simple",
		Intensity:   "standard",
		MaxLines:    100,
		MaxChars:    8000,
		Deduplicate: true,
		Categories: map[string]bool{
			"git":     true,
			"build":   true,
			"test":    true,
			"package": true,
			"docker":  true,
			"system":  true,
		},
		RawRetention: "never",
	}
}

// RTKCompressResult contains compression metrics and the compressed text.
type RTKCompressResult struct {
	OriginalTokens   int      `json:"originalTokens"`
	CompressedTokens int      `json:"compressedTokens"`
	SavedTokens      int      `json:"savedTokens"`
	SavedPct         float64  `json:"savedPct"`
	Text             string   `json:"text"`
	DetectedCategory string   `json:"detectedCategory"`
	TechniquesUsed   []string `json:"techniquesUsed"`
}

var (
	reGitLogLine       = regexp.MustCompile(`^([a-f0-9]{7,40}\s|commit\s[a-f0-9]{7,})`)
	reTsError          = regexp.MustCompile(`error TS\d+:`)
	reEsLintError      = regexp.MustCompile(`\d+:\d+\s+error\s+`)
	reGoBuildError     = regexp.MustCompile(`(?m)^.*\.go:\d+:\d+: `)
	reCargoCompile     = regexp.MustCompile(`(?m)^\s*Compiling\s+[\w\-]+.*$`)
	rePipRequirement   = regexp.MustCompile(`(?m)^Requirement already satisfied:.*$`)
	reLsLine           = regexp.MustCompile(`^[dcbsp-][rwx-]{9}\s+`)
	rePsAuxHeader      = regexp.MustCompile(`(?i)^USER\s+PID\s+%(?:CPU|MEM)`)
	reDockerPsHeader   = regexp.MustCompile(`(?i)^CONTAINER ID\s+IMAGE`)
	reKubectlGetHeader = regexp.MustCompile(`(?i)^NAME\s+(?:READY\s+STATUS|TYPE\s+CLUSTER-IP)`)
)

func resolveLimits(cfg RTKConfig) (int, int) {
	maxLines := cfg.MaxLines
	if maxLines <= 0 {
		maxLines = 100
	}
	maxChars := cfg.MaxChars
	if maxChars <= 0 {
		maxChars = 8000
	}
	switch strings.ToLower(cfg.Intensity) {
	case "minimal":
		maxLines *= 2
		maxChars *= 2
	case "aggressive":
		maxLines /= 2
		if maxLines < 30 {
			maxLines = 30
		}
		maxChars /= 2
		if maxChars < 2000 {
			maxChars = 2000
		}
	}
	return maxLines, maxChars
}

func isCatEnabled(cfg RTKConfig, cat string) bool {
	if cfg.Categories == nil {
		return true
	}
	enabled, ok := cfg.Categories[cat]
	if !ok {
		return true
	}
	return enabled
}

// filterEnabledByID reports whether a Go-side stage filter that has no JSON
// rule file of its own (base64-blob, git-diff-lockfile) is enabled. The
// per-filter override is the only switch such a stage answers to, and it
// defaults to enabled.
func filterEnabledByID(cfg RTKConfig, id string) bool {
	if cfg.Filters == nil {
		return true
	}
	if enabled, ok := cfg.Filters[id]; ok {
		return enabled
	}
	return true
}

// DeduplicateLines collapses consecutive identical lines into a summary count.
func DeduplicateLines(s string) (string, bool) {
	lines := strings.Split(s, "\n")
	if len(lines) < 2 {
		return s, false
	}
	result := make([]string, 0, len(lines))
	changed := false
	i := 0
	for i < len(lines) {
		current := lines[i]
		trimmed := strings.TrimSpace(current)
		j := i + 1
		for j < len(lines) && (lines[j] == current || (trimmed != "" && strings.TrimSpace(lines[j]) == trimmed)) {
			j++
		}
		count := j - i
		result = append(result, current)
		if count >= 3 {
			result = append(result, fmt.Sprintf("... (repeated %d times)", count-1))
			changed = true
			i = j
		} else if count == 2 {
			result = append(result, lines[i+1])
			i = j
		} else {
			i++
		}
	}
	if !changed {
		return s, false
	}
	return strings.Join(result, "\n"), true
}

// DetectCategory identifies the command or tool domain of the given text.
func DetectCategory(s string) string {
	trimmed := strings.TrimSpace(s)
	// Git
	statusMarkers := strings.Contains(trimmed, "On branch ") ||
		strings.Contains(trimmed, "Changes to be committed:") ||
		strings.Contains(trimmed, "Changes not staged for commit:") ||
		strings.Contains(trimmed, "Untracked files:")
	if strings.HasPrefix(trimmed, "diff --git") || strings.HasPrefix(trimmed, "--- a/") ||
		reGitLogLine.MatchString(trimmed) ||
		(statusMarkers && !isMostlyNumberedView(trimmed)) {
		return "git"
	}
	// Build / Compiler
	if reTsError.MatchString(trimmed) || strings.Contains(trimmed, "Found ") && strings.Contains(trimmed, " error") ||
		reEsLintError.MatchString(trimmed) ||
		strings.Contains(trimmed, "[vite]") || strings.Contains(trimmed, "[webpack]") ||
		strings.Contains(trimmed, "Module build failed") || strings.Contains(trimmed, "Failed to compile") ||
		reGoBuildError.MatchString(trimmed) {
		return "build"
	}
	// Test Runners
	if (strings.Contains(trimmed, "PASS ") || strings.Contains(trimmed, "FAIL ")) && (strings.Contains(trimmed, "Test Suites:") || strings.Contains(trimmed, "Tests:")) ||
		strings.Contains(trimmed, "expect(received).to") ||
		strings.Contains(trimmed, "=== FAILURES ===") || strings.Contains(trimmed, "=== test session starts ===") ||
		strings.Contains(trimmed, "=== RUN ") || strings.Contains(trimmed, "--- FAIL: ") || strings.Contains(trimmed, "--- PASS: ") ||
		(strings.Contains(trimmed, "running ") && strings.Contains(trimmed, " tests\ntest ")) {
		return "test"
	}
	// Package Managers
	if strings.Contains(trimmed, "npm WARN") || strings.Contains(trimmed, "npm ERR!") ||
		strings.Contains(trimmed, "packages are looking for funding") || strings.Contains(trimmed, "added ") && strings.Contains(trimmed, "packages in") ||
		strings.Contains(trimmed, "Requirement already satisfied:") ||
		strings.Contains(trimmed, "Compiling ") && strings.Contains(trimmed, "crates") ||
		strings.Contains(trimmed, "[bun]") || strings.Contains(trimmed, "bun install") {
		return "package"
	}
	// Docker / System / Containers
	if reDockerPsHeader.MatchString(trimmed) || reKubectlGetHeader.MatchString(trimmed) ||
		strings.Contains(trimmed, "├──") || strings.Contains(trimmed, "└──") ||
		isGrepOutput(trimmed) ||
		reLsLine.MatchString(trimmed) || strings.HasPrefix(trimmed, "total ") ||
		rePsAuxHeader.MatchString(trimmed) ||
		strings.Contains(trimmed, "* Connected to ") || (strings.Contains(trimmed, "> GET ") && strings.Contains(trimmed, "< HTTP/")) {
		return "docker"
	}
	return "general"
}

// rePorcelainStatusLine matches a `git status --porcelain` entry: two status
// columns and a space.
var rePorcelainStatusLine = regexp.MustCompile(`^[ MADRCU?!][ MADRCU?!] `)

// reLongFormStatus matches an entry of the long `git status` form.
var reLongFormStatus = regexp.MustCompile(`^(?:modified|new file|deleted|renamed|both modified|both added|both deleted|copied):`)

// reNothingToCommit matches the explicit clean marker a status listing prints.
var reNothingToCommit = regexp.MustCompile(`(?i)nothing to commit`)

// hasGitStatusSignal reports whether the text carries anything a git status
// listing prints: a branch line, at least one status entry, or the explicit
// clean marker. Upstream's gitStatus returns its input untouched when nothing
// parsed and there is no clean marker, instead of fabricating a summary
// (open-sse/rtk/filters/gitStatus.js, #5957).
func hasGitStatusSignal(s string) bool {
	if reNothingToCommit.MatchString(s) {
		return true
	}
	for _, line := range strings.Split(s, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "On branch "), strings.HasPrefix(trimmed, "## "),
			strings.HasPrefix(trimmed, "Your branch "), strings.HasPrefix(trimmed, "Changes "),
			strings.HasPrefix(trimmed, "Untracked files:"), strings.HasPrefix(trimmed, "Unmerged paths:"):
			return true
		}
		if rePorcelainStatusLine.MatchString(line) || reLongFormStatus.MatchString(trimmed) {
			return true
		}
		if strings.HasPrefix(line, "\t") && trimmed != "" {
			return true
		}
	}
	return false
}

// CompressGitStatus strips verbose explanatory tips from git status output.
//
// A text that is not a status listing is returned byte for byte: a padded
// line-numbered view is never porcelain (#5957), and neither is prose that
// merely quotes one of the hint lines.
func CompressGitStatus(s string) string {
	if isMostlyNumberedView(s) || !hasGitStatusSignal(s) {
		return s
	}
	lines := strings.Split(s, "\n")
	result := make([]string, 0, len(lines))
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.HasPrefix(trimmed, "(use \"git add") ||
			strings.HasPrefix(trimmed, "(use \"git restore") ||
			strings.HasPrefix(trimmed, "(use \"git push") ||
			strings.HasPrefix(trimmed, "(commit or discard") {
			continue
		}
		result = append(result, l)
	}
	return strings.Join(result, "\n")
}

// buildDeprecationKeep and buildWarnKeep are upstream's DEPRECATION_KEEP and
// NPM_WARN_KEEP (open-sse/rtk/filters/buildOutput.js): the first lines of each
// kind stay verbatim and the rest are counted in one line at the position of
// the first dropped one.
const (
	buildDeprecationKeep = 3
	buildWarnKeep        = 5
)

type buildProgressKind struct {
	re      *regexp.Regexp
	summary func(n int) string
}

// buildProgressKinds are the consecutive progress runs upstream collapses, in
// place, into a single count line.
var buildProgressKinds = []buildProgressKind{
	{
		re:      regexp.MustCompile(`(?i)^Compiling\s+\S+`),
		summary: func(n int) string { return "Compiled " + itoa(n) + " packages" },
	},
	{
		re:      regexp.MustCompile(`(?i)^(?:(?:Downloading|Downloaded)\s+\S+|Fetching\s+)`),
		summary: func(n int) string { return "Downloaded " + itoa(n) + " packages" },
	},
	{
		re:      regexp.MustCompile(`(?i)^(?:Collecting\s+\S+|Using cached\s+\S+|Requirement already satisfied:)`),
		summary: func(n int) string { return "Resolved " + itoa(n) + " pip requirement lines" },
	},
}

var (
	reBuildDeprecatedLine = regexp.MustCompile(`(?i)^npm warn deprecated`)
	reBuildWarnLine       = regexp.MustCompile(`(?i)^(?:npm|yarn) warn`)
)

func buildProgressKindOf(trimmed string) *buildProgressKind {
	if trimmed == "" {
		return nil
	}
	for i := range buildProgressKinds {
		if buildProgressKinds[i].re.MatchString(trimmed) {
			return &buildProgressKinds[i]
		}
	}
	return nil
}

// reBuildOutputShape is upstream's RE_BUILD_OUTPUT (open-sse/rtk/autodetect.js):
// the shape autodetect recognises as build tool output.
var reBuildOutputShape = regexp.MustCompile(`(?im)^(?:npm (?:warn|error|ERR!)|yarn (?:warn|error)|\s*Compiling\s+\S+|\s*Downloading\s+\S+|added \d+ package|\[ERROR\]|BUILD (?:SUCCESS|FAILED)|\s*Finished\s+|Successfully (?:installed|built)|ERROR:)`)

// isBuildOutputShape reports whether the leading window of the text looks like
// build tool output (upstream peeks DETECT_WINDOW chars).
func isBuildOutputShape(text string) bool {
	head := text
	if len(head) > DetectWindow {
		head = head[:DetectWindow]
	}
	return reBuildOutputShape.MatchString(head)
}

// CompressBuildOutput compresses build tool output the way upstream's
// buildOutput filter does: order-preserving and conservative. Every line is
// kept verbatim except
//
//   - consecutive progress lines (Compiling / Downloading / pip resolve) → one count line
//   - `npm warn deprecated` beyond the first buildDeprecationKeep → one count line
//   - `npm warn` / `yarn warn` beyond the first buildWarnKeep → one count line
//   - runs of blank lines → a single blank line
//
// Unrecognized lines (test failures, stack traces, assertion diffs) are never
// dropped. The maxLines argument is unused: upstream's buildOutput has no line
// cap, and a cap here is what used to drop the failure detail that follows an
// npm warn header (open-sse/rtk/filters/buildOutput.js).
func CompressBuildOutput(s string, maxLines int) string {
	_ = maxLines
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))

	var runKind *buildProgressKind
	var runLines []string
	flushRun := func() {
		if runKind == nil {
			return
		}
		if len(runLines) > 1 {
			out = append(out, runKind.summary(len(runLines)))
		} else {
			out = append(out, runLines...)
		}
		runKind = nil
		runLines = nil
	}

	// Overflow counters are rendered at the position of the first dropped line.
	deprecations := 0
	deprecationSlot := -1
	npmWarnings := 0
	npmWarnSlot := -1
	prevBlank := false

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)

		if kind := buildProgressKindOf(trimmed); kind != nil {
			if runKind != kind {
				flushRun()
			}
			runKind = kind
			runLines = append(runLines, line)
			prevBlank = false
			continue
		}
		flushRun()

		if trimmed == "" {
			if !prevBlank {
				out = append(out, line)
			}
			prevBlank = true
			continue
		}
		prevBlank = false

		if reBuildDeprecatedLine.MatchString(trimmed) {
			deprecations++
			if deprecations <= buildDeprecationKeep {
				out = append(out, line)
			} else if deprecationSlot == -1 {
				deprecationSlot = len(out)
				out = append(out, "")
			}
			continue
		}

		if reBuildWarnLine.MatchString(trimmed) {
			npmWarnings++
			if npmWarnings <= buildWarnKeep {
				out = append(out, line)
			} else if npmWarnSlot == -1 {
				npmWarnSlot = len(out)
				out = append(out, "")
			}
			continue
		}

		out = append(out, line)
	}
	flushRun()

	if deprecationSlot != -1 {
		out[deprecationSlot] = "... +" + itoa(deprecations-buildDeprecationKeep) + " more deprecated packages"
	}
	if npmWarnSlot != -1 {
		out[npmWarnSlot] = "... +" + itoa(npmWarnings-buildWarnKeep) + " more warnings"
	}

	result := strings.TrimRight(strings.Join(out, "\n"), "\n")
	if result == "" {
		return s
	}
	return result
}

// CompressTestOutput filters test output to highlight failures and summarize passes.
func CompressTestOutput(s string, maxLines int) string {
	lines := strings.Split(s, "\n")
	hasFailures := strings.Contains(s, "FAIL") || strings.Contains(s, "failed")
	if !hasFailures && len(lines) > maxLines {
		// Summarize all-passed output
		summaryLines := make([]string, 0, 5)
		for _, l := range lines {
			if strings.Contains(l, "passed") || strings.Contains(l, "PASS") || strings.Contains(l, "Tests:") || strings.Contains(l, "test result:") {
				summaryLines = append(summaryLines, l)
			}
		}
		if len(summaryLines) > 0 {
			return strings.Join(summaryLines, "\n") + fmt.Sprintf("\n... (all tests passed; %d verbose lines omitted)", len(lines)-len(summaryLines))
		}
		return smartTruncateLines(lines, maxLines, nil)
	}

	if hasFailures {
		// Filter out internal node_modules/vendor stack traces and pass lines
		filtered := make([]string, 0, len(lines))
		for _, l := range lines {
			trimmed := strings.TrimSpace(l)
			if strings.HasPrefix(trimmed, "at ") && strings.Contains(l, "node_modules/") {
				continue
			}
			if strings.HasPrefix(trimmed, "PASS ") || strings.HasPrefix(trimmed, "--- PASS:") {
				continue
			}
			filtered = append(filtered, l)
		}
		if len(filtered) > maxLines {
			return smartTruncateLines(filtered, maxLines, nil)
		}
		return strings.Join(filtered, "\n")
	}
	return smartTruncateLines(lines, maxLines, nil)
}

// CompressPackageOutput collapses verbose package manager output.
func CompressPackageOutput(s string, maxLines int) string {
	// Collapse Requirement already satisfied
	if rePipRequirement.MatchString(s) {
		lines := strings.Split(s, "\n")
		var nonReq []string
		reqCount := 0
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "Requirement already satisfied:") {
				reqCount++
			} else {
				nonReq = append(nonReq, l)
			}
		}
		if reqCount > 2 {
			s = fmt.Sprintf("... (%d packages already satisfied)\n", reqCount) + strings.Join(nonReq, "\n")
		}
	}
	// Collapse cargo Compiling
	if reCargoCompile.MatchString(s) {
		lines := strings.Split(s, "\n")
		var nonComp []string
		compCount := 0
		for _, l := range lines {
			if strings.HasPrefix(strings.TrimSpace(l), "Compiling ") {
				compCount++
			} else {
				nonComp = append(nonComp, l)
			}
		}
		if compCount > 3 {
			s = fmt.Sprintf("... (%d crates compiled)\n", compCount) + strings.Join(nonComp, "\n")
		}
	}
	// Strip funding messages
	lines := strings.Split(s, "\n")
	filtered := make([]string, 0, len(lines))
	for _, l := range lines {
		trimmed := strings.TrimSpace(l)
		if strings.Contains(trimmed, "packages are looking for funding") || strings.Contains(trimmed, "run `npm fund`") {
			continue
		}
		filtered = append(filtered, l)
	}
	if len(filtered) > maxLines {
		return smartTruncateLines(filtered, maxLines, nil)
	}
	return strings.Join(filtered, "\n")
}

// CompressContainerOutput truncates tabular docker/kubectl/system outputs while preserving column headers.
func CompressContainerOutput(s string, maxLines int) string {
	lines := strings.Split(s, "\n")
	if len(lines) <= maxLines {
		return s
	}
	header := lines[0]
	rows := lines[1:]
	if len(rows) > maxLines {
		keep := maxLines - 2
		if keep < 5 {
			keep = 5
		}
		result := []string{header}
		result = append(result, rows[:keep]...)
		result = append(result, fmt.Sprintf("... (%d table entries truncated)", len(rows)-keep))
		return strings.Join(result, "\n")
	}
	return smartTruncateLines(lines, maxLines, nil)
}

// smartTruncateLines keeps the head and the tail of a body and drops the
// middle.
//
// The middle is where a single failure line usually sits — a run that looked
// fine for two hundred lines and then broke once — so the diagnostic lines
// are recovered instead of dropped. The matched filter is what says which
// lines are diagnostics: its own error and summary patterns first, the
// severity vocabulary as the fallback for a body no filter claimed.
func smartTruncateLines(lines []string, maxLines int, f *RTKFilter) string {
	if len(lines) <= maxLines {
		return strings.Join(lines, "\n")
	}
	headCount := (maxLines * 6) / 10
	tailCount := maxLines - headCount
	if headCount < 1 {
		headCount = 1
	}
	if tailCount < 1 {
		tailCount = 1
	}
	if headCount+tailCount >= len(lines) {
		headCount = len(lines) / 2
		tailCount = len(lines) - headCount
	}
	head, preserved, tail, dropped := splitForTruncation(lines, headCount, tailCount, f)
	result := make([]string, 0, len(head)+len(preserved)+len(tail)+1)
	result = append(result, head...)
	result = append(result, fmt.Sprintf("... (%d lines truncated)", dropped))
	result = append(result, preserved...)
	result = append(result, tail...)
	return strings.Join(result, "\n")
}

// CompressTextWithConfig compresses text according to RTKConfig settings.
func CompressTextWithConfig(text string, cfg RTKConfig) string {
	return CompressTextDetailed(text, cfg).Text
}

// CompressTextWithCommand compresses text that is known to be the output of
// the given command.
//
// The command is what identifies the output. A filter's rules are written for
// one command's output, so the command decides which filter may apply; the
// content alone cannot, because content matches text that merely mentions
// what the filter keys on. A text that merely mentions it is a different
// command's output.
func CompressTextWithCommand(text string, command string, cfg RTKConfig) string {
	return CompressTextDetailedWithCommand(text, command, cfg).Text
}

// CompressTextDetailed runs RTK compression and returns comprehensive metrics and metadata.
func CompressTextDetailed(text string, cfg RTKConfig) RTKCompressResult {
	return CompressTextDetailedWithCommand(text, "", cfg)
}

// CompressTextDetailedWithCommand is CompressTextDetailed for text whose
// originating command is known. An empty command means the command could not
// be resolved, and only the content-scoped filters apply in that case.
func CompressTextDetailedWithCommand(text string, command string, cfg RTKConfig) RTKCompressResult {
	origLen := len(text)
	if origLen == 0 {
		return RTKCompressResult{
			OriginalTokens:   0,
			CompressedTokens: 0,
			SavedTokens:      0,
			SavedPct:         0,
			Text:             "",
			DetectedCategory: "general",
			TechniquesUsed:   []string{"none"},
		}
	}

	maxLines, maxChars := resolveLimits(cfg)
	techniques := make([]string, 0, 4)
	curr := text

	// 0. Shapes upstream disables pass through untouched:
	// DISABLED_FILTERS in open-sse/rtk/constants.js names git-log, git-diff,
	// grep, read-numbered and smart-truncate, because a lossy filter on one of
	// them can silently drop the middle of a read file, the context of a diff,
	// or the ERROR line of a log the detector mistook for grep output. No
	// fall-through to another filter either: a later detector would mangle the
	// text differently.
	if shape := disabledFilterShape(text); shape != "" && commandFilter(command, cfg) == nil {
		if shape == "git-diff" {
			if c, did := applyGitDiffLockfile(strings.TrimSpace(text), command, cfg); did {
				return newCompressResult(origLen, c, "git", []string{"git-diff-lockfile"})
			}
		}
		return newCompressResult(origLen, text, DetectCategory(text), []string{"none"})
	}

	// 1. Line deduplication
	if cfg.Deduplicate {
		if deduped, did := DeduplicateLines(curr); did {
			curr = deduped
			techniques = append(techniques, "line-deduplication")
		}
	}

	trimmed := strings.TrimSpace(curr)
	if capped := applyParityCaps(trimmed, command); capped != trimmed {
		curr = capped
		trimmed = capped
		techniques = append(techniques, "parity-caps")
	}
	cat := DetectCategory(trimmed)

	// 2. Command-gated Go stages: cross-line collapses the JSON rule schema
	// cannot express (coverage tables, hexdump row runs) run before filter
	// matching; when they decline, the JSON filters apply as before.
	var matchedFilter *RTKFilter
	skipTruncate := false
	if c, did := applyCoverageStage(trimmed, command, cfg); did {
		curr = c
		cat = "test"
		techniques = append(techniques, "test-coverage")
	} else if c, did := applyHexdumpStage(trimmed, command, cfg); did {
		curr = c
		cat = "system"
		techniques = append(techniques, "hexdump")
	} else {
		matchedFilter = MatchFilter(trimmed, command, cfg)
		// Min-save floor: a stream under the filter's minLines passes through
		// untouched. The count is of the stream as it arrived — the line-dedup
		// step above has already collapsed identical runs by the time the
		// filter sees the text.
		if matchedFilter != nil && matchedFilter.MinLines > 0 && strings.Count(text, "\n")+1 < matchedFilter.MinLines {
			matchedFilter = nil
		}
		// Build output is recognised before the generic fallback, as upstream's
		// autodetect orders it (RE_BUILD_OUTPUT): the generic fallback only
		// dedupes, it never collapses a progress run.
		if matchedFilter != nil && matchedFilter.ID == "generic-output" && isBuildOutputShape(trimmed) {
			if c := CompressBuildOutput(trimmed, maxLines); c != trimmed {
				curr = c
				techniques = append(techniques, "build-output")
			}
			cat = "build"
			skipTruncate = true
			matchedFilter = nil
		}
		if matchedFilter != nil {
			cat = matchedFilter.Category
			// Cross-line rewrites the JSON rule schema cannot express: a lockfile
			// hunk counter needs file state across lines, request collapsing needs
			// a per-(method,path) counter, depth elision needs tree depth. They run
			// before the filter's own rules, so the collapsed body — not the raw
			// flood — is what the filter's line cap then sees.
			body := trimmed
			switch matchedFilter.ID {
			case "devserver-requests":
				if c, did := collapseDevserverRequests(body); did {
					body = c
					techniques = append(techniques, "devserver-requests")
				}
			case "npm-ls":
				if c, did := collapseNpmLs(body); did {
					body = c
					techniques = append(techniques, "npm-ls")
				}
			}
			filtered, filterTechs := ApplyRTKFilter(matchedFilter, body, maxLines)
			if filtered != trimmed {
				curr = filtered
				techniques = append(techniques, filterTechs...)
			} else if body != trimmed {
				curr = body
			}
		} else if isCatEnabled(cfg, cat) && !skipTruncate {
			switch cat {
			case "git":
				if isGitDiff(trimmed) {
					c := compressGitDiff(trimmed)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "git-diff-filter")
					}
				} else if isGitLog(trimmed) {
					c := compressGitLog(trimmed)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "git-log-filter")
					}
				} else if strings.Contains(trimmed, "On branch ") || strings.Contains(trimmed, "Changes to be committed:") {
					c := CompressGitStatus(trimmed)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "git-status-filter")
					}
				}
			case "build":
				c := CompressBuildOutput(trimmed, maxLines)
				if c != trimmed {
					curr = c
					techniques = append(techniques, "build-filter")
				}
			case "test":
				c := CompressTestOutput(trimmed, maxLines)
				if c != trimmed {
					curr = c
					techniques = append(techniques, "test-filter")
				}
			case "package":
				c := CompressPackageOutput(trimmed, maxLines)
				if c != trimmed {
					curr = c
					techniques = append(techniques, "package-filter")
				}
			case "docker", "system":
				if isTreeOutput(trimmed) {
					c := compressTree(trimmed)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "tree-filter")
					}
				} else if isGrepOutput(trimmed) {
					c := compressGrep(trimmed)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "grep-filter")
					}
				} else if reDockerPsHeader.MatchString(trimmed) || reKubectlGetHeader.MatchString(trimmed) || rePsAuxHeader.MatchString(trimmed) || reLsLine.MatchString(trimmed) {
					c := CompressContainerOutput(trimmed, maxLines)
					if c != trimmed {
						curr = c
						techniques = append(techniques, "system-table-filter")
					}
				}
			default:
				// General fallback
				if len(trimmed) >= MinCompressSize {
					if isGitDiff(trimmed) {
						curr = compressGitDiff(trimmed)
						techniques = append(techniques, "git-diff-filter")
					} else if isGitLog(trimmed) {
						curr = compressGitLog(trimmed)
						techniques = append(techniques, "git-log-filter")
					} else if isGrepOutput(trimmed) {
						curr = compressGrep(trimmed)
						techniques = append(techniques, "grep-filter")
					} else if isTreeOutput(trimmed) {
						curr = compressTree(trimmed)
						techniques = append(techniques, "tree-filter")
					}
				}
			}
		}
	}

	// 2.5 Base64 blobs are mid-line runs no line-based filter can reach. They
	// ride the command-known lane: an empty command is a Read of a saved body,
	// never rewritten. The marker keeps JSON parseable, so the rewrite never
	// fights the isStructuredOutput guard.
	if command != "" && filterEnabledByID(cfg, "base64-blob") {
		if c, did := collapseBase64Blobs(curr); did {
			curr = c
			techniques = append(techniques, "base64-blob")
		}
	}

	// 3. Smart line truncation if still over maxLines. A filter that declares
	// noTruncate (git-status, listings, the generic fallback) keeps every line:
	// upstream removed those caps because the dropped middle is the content.
	lines := strings.Split(curr, "\n")
	if len(lines) > maxLines && len(curr) >= MinCompressSize && !filterNoTruncate(matchedFilter) && !skipTruncate {
		curr = smartTruncateLines(lines, maxLines, matchedFilter)
		techniques = append(techniques, "smart-truncation")
	}

	// 4. Character truncation if still over maxChars
	if len(curr) > maxChars {
		// Cut at newline boundary near maxChars if possible
		cutIdx := maxChars
		if idx := strings.LastIndex(curr[:maxChars], "\n"); idx > maxChars/2 {
			cutIdx = idx
		}
		curr = curr[:cutIdx] + fmt.Sprintf("\n... (output truncated at %d chars)", maxChars)
		techniques = append(techniques, "char-truncation")
	}

	if len(techniques) == 0 {
		techniques = append(techniques, "none")
	}

	return newCompressResult(origLen, curr, cat, techniques)
}

// newCompressResult computes the token accounting of one compression pass.
func newCompressResult(origLen int, curr, cat string, techniques []string) RTKCompressResult {
	origTokens := (origLen + 3) / 4
	compLen := len(curr)
	compTokens := (compLen + 3) / 4
	savedTokens := origTokens - compTokens
	if savedTokens < 0 {
		savedTokens = 0
	}
	var savedPct float64
	if origTokens > 0 && savedTokens > 0 {
		savedPct = math.Round((float64(savedTokens)/float64(origTokens)*100.0)*10) / 10
	}
	return RTKCompressResult{
		OriginalTokens:   origTokens,
		CompressedTokens: compTokens,
		SavedTokens:      savedTokens,
		SavedPct:         savedPct,
		Text:             curr,
		DetectedCategory: cat,
		TechniquesUsed:   techniques,
	}
}

// disabledFilterShape returns the source filter of a shape upstream disables
// (DISABLED_FILTERS in open-sse/rtk/constants.js), or "" when the text is not
// one of them.
func disabledFilterShape(text string) string {
	trimmed := strings.TrimSpace(text)
	switch {
	case isGitDiff(trimmed):
		return "git-diff"
	case isGitLog(trimmed):
		return "git-log"
	case isGrepOutput(trimmed):
		return "grep"
	case isLineNumberedDump(trimmed):
		return "read-numbered"
	}
	return ""
}

// applyGitDiffLockfile runs the lockfile hunk collapse on the git-diff lane,
// which is otherwise passed through untouched. It elides only lockfile hunks
// behind a marker and leaves every other diff line verbatim.
func applyGitDiffLockfile(text, command string, cfg RTKConfig) (string, bool) {
	if !filterEnabledByID(cfg, "git-diff-lockfile") {
		return text, false
	}
	if commandGatedFilter("git-diff", command, cfg) == nil {
		return text, false
	}
	return collapseGitDiffLockfile(text)
}

// filterNoTruncate reports whether the matched filter keeps every line.
func filterNoTruncate(f *RTKFilter) bool {
	return f != nil && f.NoTruncate
}
