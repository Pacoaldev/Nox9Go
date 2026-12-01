package tokensaver

import (
	"fmt"
	"regexp"
	"sort"
	"strings"
)

// Caps mirrored from upstream open-sse/rtk/constants.js.
//
// They are applied as a pre-pass in CompressTextDetailedWithCommand, before the
// JSON filter is matched. The JSON rule engine can only drop, keep and count
// lines; it cannot group by directory or summarise by file extension, so these
// caps live in Go and the JSON filters keep their formatting job.
const (
	// LSExtSummaryTop is upstream's LS_EXT_SUMMARY_TOP: how many extensions the
	// compact listing summary lists.
	LSExtSummaryTop = 5
	// StatusMaxFiles and StatusMaxUntracked are upstream's STATUS_MAX_FILES and
	// STATUS_MAX_UNTRACKED: a status listing shows at most this many entries per
	// section. Tracked and untracked are capped separately because a big branch
	// usually has one section that dwarfs the other.
	StatusMaxFiles     = 10
	StatusMaxUntracked = 10
	// FindPerDirMax and FindTotalDirMax are upstream's FIND_PER_DIR_MAX and
	// FIND_TOTAL_DIR_MAX, ported from the Rust pipe caps: at most this many paths
	// per directory and this many directories overall.
	FindPerDirMax   = 10
	FindTotalDirMax = 20
	// SearchListPerDirMax and SearchListTotalDirMax are upstream's
	// SEARCH_LIST_PER_DIR_MAX and SEARCH_LIST_TOTAL_DIR_MAX, for the
	// "Result of search in '...' (total N files):" listing a client emits.
	SearchListPerDirMax   = 10
	SearchListTotalDirMax = 20
)

// lsNoiseDirs is upstream's LS_NOISE_DIRS. A listing line whose path segment is
// one of these carries no information a reader needs: it is generated output,
// not source. `env` is kept for the Python legacy virtualenv; `.env` (dotenv) is
// deliberately absent from the upstream list and therefore from this one.
var lsNoiseDirs = map[string]bool{
	"node_modules":  true,
	".git":          true,
	"target":        true,
	"__pycache__":   true,
	".next":         true,
	"dist":          true,
	"build":         true,
	".cache":        true,
	".turbo":        true,
	".vercel":       true,
	".pytest_cache": true,
	".mypy_cache":   true,
	".tox":          true,
	".venv":         true,
	"venv":          true,
	"env":           true,
	"coverage":      true,
	".nyc_output":   true,
	".DS_Store":     true,
	"Thumbs.db":     true,
	".idea":         true,
	".vscode":       true,
	".vs":           true,
	".eggs":         true,
}

var (
	reListingCommand   = regexp.MustCompile(`^(?:ls|dir|tree)\b`)
	reFindCommand      = regexp.MustCompile(`^find\b`)
	reStatusCommand    = regexp.MustCompile(`^git\s+status\b`)
	reSearchListHeader = regexp.MustCompile(`(?m)^Result of search in .*\(total \d+ files?\):$`)
)

// applyParityCaps applies the upstream caps that belong to one command family.
// A command outside every family is returned untouched: the same path names are
// meaningful in a build log.
//
// The search-list cap is content-scoped instead of command-scoped, because that
// listing reaches the gateway as a tool result with no command behind it.
func applyParityCaps(text, command string) string {
	if text == "" {
		return text
	}
	if reSearchListHeader.MatchString(text) {
		text = capSearchList(text)
	}
	if command == "" {
		return text
	}
	switch {
	case reListingCommand.MatchString(command):
		return capListing(text)
	case reFindCommand.MatchString(command):
		return capFindOutput(text)
	case reStatusCommand.MatchString(command):
		return capGitStatusFiles(text)
	}
	return text
}

// capListing drops noise directories from a directory listing and, when it
// dropped something, appends a summary of what the remaining files are by
// extension. The summary exists to replace the detail the drop removed, so a
// listing that lost nothing is returned byte for byte.
func capListing(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	dropped := 0
	// droppedDepth is the depth of a dropped tree node whose children still
	// follow in the stream, or -1. Dropping a tree header without its subtree
	// would leave orphan branches that look like they belong to the entry above.
	droppedDepth := -1

	for _, line := range lines {
		depth, isTree := treeDepth(line)
		if isTree && droppedDepth >= 0 {
			if depth > droppedDepth {
				dropped++
				continue
			}
			droppedDepth = -1
		}
		if isNoiseLine(line) {
			if isTree {
				droppedDepth = depth
			}
			dropped++
			continue
		}
		out = append(out, line)
	}

	if dropped == 0 {
		return text
	}
	out = append(out, fmt.Sprintf("... (%d noisy paths omitted)", dropped))
	if summary := extSummary(out); summary != "" {
		out = append(out, summary)
	}
	return strings.Join(out, "\n")
}

// treeDepth reports how deep a tree listing node sits, and whether the line is a
// tree node at all. A `tree` branch is drawn with "──", and every four columns
// before it is one level of nesting.
func treeDepth(line string) (int, bool) {
	idx := strings.Index(line, "──")
	if idx < 0 {
		return 0, false
	}
	return idx / 4, true
}

// boxDrawing are the characters a tree listing draws its branches with. They are
// stripped before a path segment is compared, so "│   └── node_modules" is seen
// as "node_modules".
const boxDrawing = "│├└─┌┐┘┬┴┼│ "

// isNoiseLine reports whether any path segment on the line is a noise directory.
// It checks every segment, not just the last one, so "./node_modules/pkg/x.js"
// is caught as well as a bare "node_modules" entry.
func isNoiseLine(line string) bool {
	fields := strings.FieldsFunc(line, func(r rune) bool {
		return r == '/' || r == '\\' || r == ' ' || r == '\t' || strings.ContainsRune(boxDrawing, r)
	})
	for _, field := range fields {
		if isNoiseSegment(field) {
			return true
		}
	}
	return false
}

func isNoiseSegment(segment string) bool {
	if segment == "" || segment == "." || segment == ".." {
		return false
	}
	if lsNoiseDirs[segment] {
		return true
	}
	// Upstream lists "*.egg-info" as a glob rather than a literal.
	return strings.HasSuffix(segment, ".egg-info")
}

// extSummary counts the file extensions in a listing and reports the most common
// ones, at most LSExtSummaryTop, ordered by count then name so the same listing
// always produces the same summary.
func extSummary(lines []string) string {
	counts := make(map[string]int, 8)
	for _, line := range lines {
		name := lastPathToken(line)
		ext := extensionOf(name)
		if ext == "" {
			continue
		}
		counts[ext]++
	}
	if len(counts) == 0 {
		return ""
	}

	type extCount struct {
		ext string
		n   int
	}
	pairs := make([]extCount, 0, len(counts))
	for ext, n := range counts {
		pairs = append(pairs, extCount{ext, n})
	}
	sort.Slice(pairs, func(i, j int) bool {
		if pairs[i].n != pairs[j].n {
			return pairs[i].n > pairs[j].n
		}
		return pairs[i].ext < pairs[j].ext
	})
	if len(pairs) > LSExtSummaryTop {
		pairs = pairs[:LSExtSummaryTop]
	}

	parts := make([]string, 0, len(pairs))
	for _, p := range pairs {
		parts = append(parts, p.ext+"="+itoa(p.n))
	}
	return "... (extensions: " + strings.Join(parts, ", ") + ")"
}

// lastPathToken returns the file name at the end of a listing line, ignoring the
// tree branches and the long-listing columns that precede it.
func lastPathToken(line string) string {
	trimmed := strings.Trim(line, boxDrawing)
	if trimmed == "" {
		return ""
	}
	if idx := strings.LastIndexAny(trimmed, "/\\"); idx >= 0 {
		trimmed = trimmed[idx+1:]
	}
	return strings.TrimSpace(trimmed)
}

// extensionOf returns the lowered extension of a file name, or "" when the name
// has none. A dotfile (".env") has no extension, and neither does a trailing dot.
func extensionOf(name string) string {
	idx := strings.LastIndex(name, ".")
	if idx <= 0 || idx == len(name)-1 {
		return ""
	}
	ext := name[idx:]
	if len(ext) > 9 {
		return ""
	}
	for _, r := range ext[1:] {
		isAlnum := (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9')
		if !isAlnum {
			return ""
		}
	}
	return strings.ToLower(ext)
}

// capGitStatusFiles bounds each section of a `git status` listing to the
// upstream per-section cap and reports how many entries it omitted. Headings,
// hint lines and the branch line are never counted as entries.
func capGitStatusFiles(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	section := ""
	count := 0
	omitted := 0

	flush := func() {
		if omitted == 0 {
			return
		}
		out = append(out, fmt.Sprintf("... (%d more files)", omitted))
		omitted = 0
	}

	for _, line := range lines {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "Changes "):
			flush()
			section = "changes"
			count = 0
			out = append(out, line)
			continue
		case strings.HasPrefix(trimmed, "Untracked files:"):
			flush()
			section = "untracked"
			count = 0
			out = append(out, line)
			continue
		case trimmed == "" || strings.HasPrefix(trimmed, "(") ||
			strings.HasPrefix(trimmed, "On branch") || strings.HasPrefix(trimmed, "Your branch"):
			out = append(out, line)
			continue
		}
		if section == "" {
			out = append(out, line)
			continue
		}

		limit := StatusMaxFiles
		if section == "untracked" {
			limit = StatusMaxUntracked
		}
		count++
		if count > limit {
			omitted++
			continue
		}
		out = append(out, line)
	}
	flush()
	return strings.Join(out, "\n")
}

// capFindOutput bounds a `find` listing per directory and by directory count,
// and reports the total it omitted.
func capFindOutput(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	perDir := make(map[string]int, 8)
	dirs := 0
	omitted := 0

	for _, line := range lines {
		if strings.TrimSpace(line) == "" {
			out = append(out, line)
			continue
		}
		dir := dirOfPath(line)
		kept, seen := perDir[dir]
		if !seen {
			if dirs >= FindTotalDirMax {
				omitted++
				continue
			}
			dirs++
			kept = 0
		}
		if kept >= FindPerDirMax {
			omitted++
			continue
		}
		perDir[dir] = kept + 1
		out = append(out, line)
	}

	if omitted > 0 {
		out = append(out, fmt.Sprintf("... (%d paths omitted)", omitted))
	}
	return strings.Join(out, "\n")
}

// capSearchList bounds the "Result of search in '...' (total N files):" listing
// per directory and by directory count. A directory past the total cap is
// dropped with its entries and counted in a closing note.
func capSearchList(text string) string {
	lines := strings.Split(text, "\n")
	out := make([]string, 0, len(lines))
	dirs := 0
	skippedDirs := 0
	kept := 0
	omitted := 0
	skipBlock := false

	flush := func() {
		if omitted == 0 {
			return
		}
		out = append(out, fmt.Sprintf("... (%d more files in this directory)", omitted))
		omitted = 0
	}

	for _, line := range lines {
		if reSearchListHeader.MatchString(line) {
			flush()
			dirs++
			kept = 0
			skipBlock = dirs > SearchListTotalDirMax
			if skipBlock {
				skippedDirs++
				continue
			}
			out = append(out, line)
			continue
		}
		if skipBlock {
			continue
		}
		if dirs == 0 {
			out = append(out, line)
			continue
		}
		if strings.TrimSpace(line) == "" {
			continue
		}
		kept++
		if kept > SearchListPerDirMax {
			omitted++
			continue
		}
		out = append(out, line)
	}
	flush()

	if skippedDirs > 0 {
		out = append(out, fmt.Sprintf("... (%d more directories)", skippedDirs))
	}
	return strings.Join(out, "\n")
}

// dirOfPath returns the directory part of a listed path, or "" for a bare name.
func dirOfPath(line string) string {
	trimmed := strings.TrimSpace(line)
	if idx := strings.LastIndexAny(trimmed, `/\`); idx >= 0 {
		return trimmed[:idx]
	}
	return ""
}
