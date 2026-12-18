package tokensaver

import (
	"regexp"
	"strings"
)

// The read-numbered shape: a Cursor/Codex read_file result, where every line
// is prefixed with its line number ("  1|content").
//
// Upstream has no tool-name protection at all — it selects its filter by the
// shape of the content (open-sse/rtk/autodetect.js). This port keeps a
// tool-name protected list, so a read or a grep result reaches the model
// intact by default.
//
// Upstream's read-numbered filter and its smart-truncate sibling are both in
// DISABLED_FILTERS (open-sse/rtk/constants.js): truncating the middle of a file
// the model may quote back in a later Edit drops content it needs, so a
// line-numbered dump is now left untouched here too. The shape test below
// survives because two other rules read it: a padded numbered gutter must not
// be mistaken for `git status --porcelain` (#5957), and a disabled shape must
// not fall through to another filter.
//
// The thresholds are upstream's, unchanged
// (open-sse/rtk/constants.js, open-sse/rtk/filters/readNumbered.js):
//
//	SMART_TRUNCATE_MIN_LINES  = 250  — a shorter dump is not the shape
//	READ_NUMBERED_MIN_HIT_RATIO = 0.7 — share of sampled lines that must look
//	                                  like "  N|content"
const (
	// ReadNumberedMinLines is upstream's SMART_TRUNCATE_MIN_LINES. A dump
	// with fewer lines than this is not the shape.
	ReadNumberedMinLines = SmartTruncMin

	// ReadNumberedMinHitRatio is upstream's READ_NUMBERED_MIN_HIT_RATIO.
	ReadNumberedMinHitRatio = 0.7

	// ReadNumberedSampleLines is the number of leading lines the hit ratio
	// is computed over, and ReadNumberedMinNonEmptyLines the smallest
	// sample that can carry a meaningful ratio. Both mirror upstream's
	// isLineNumbered.
	ReadNumberedSampleLines      = 100
	ReadNumberedMinNonEmptyLines = 5

	// PorcelainNumberedMinRatio is the share of numbered lines above which a
	// sample is a numbered view and never a git-status porcelain listing. It
	// is upstream's 0.6 in isMostlyPorcelain (open-sse/rtk/autodetect.js).
	PorcelainNumberedMinRatio = 0.6

	// PorcelainNumberedMinLines is the smallest sample that can say a listing
	// is mostly numbered lines. It is upstream's `lines.length < 3` guard.
	PorcelainNumberedMinLines = 3
)

// reReadNumberedLine matches one "  N|content" line. It is upstream's
// READ_NUMBERED_LINE_RE.
var reReadNumberedLine = regexp.MustCompile(`^\s*\d+\|`)

// isLineNumberedDump reports whether s has the shape of a line-numbered file
// dump: at least ReadNumberedMinLines lines, and at least
// ReadNumberedMinHitRatio of the sampled leading lines look like "  N|content".
func isLineNumberedDump(s string) bool {
	lines := strings.Split(s, "\n")
	if len(lines) < ReadNumberedMinLines {
		return false
	}
	return isLineNumberedSample(lines)
}

// isLineNumberedSample applies upstream's shape test to the sampled lines.
//
// The sample is the first ReadNumberedSampleLines lines. Empty lines are
// skipped; every other line counts towards the denominator, and a line counts
// as a hit when it looks like "  N|content". A sample with fewer than
// ReadNumberedMinNonEmptyLines non-empty lines cannot carry a meaningful
// ratio, so it is not the shape.
func isLineNumberedSample(lines []string) bool {
	sample := lines
	if len(sample) > ReadNumberedSampleLines {
		sample = sample[:ReadNumberedSampleLines]
	}
	nonEmpty, hits := 0, 0
	for _, line := range sample {
		if line == "" {
			continue
		}
		nonEmpty++
		if reReadNumberedLine.MatchString(line) {
			hits++
		}
	}
	if nonEmpty < ReadNumberedMinNonEmptyLines {
		return false
	}
	return float64(hits)/float64(nonEmpty) >= ReadNumberedMinHitRatio
}

// isMostlyNumberedView reports whether the leading sample of a text is a
// line-numbered view ("   N|content") rather than the two-column porcelain
// format of `git status`. It is upstream's guard in isMostlyPorcelain
// (open-sse/rtk/autodetect.js): a right-padded gutter ("   200|...") mimics the
// two status columns, so without this check a Crush View result was replaced
// by a fabricated "clean" status (#5957).
func isMostlyNumberedView(text string) bool {
	head := text
	if len(head) > DetectWindow {
		head = head[:DetectWindow]
	}
	nonEmpty, hits := 0, 0
	for _, line := range strings.Split(head, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		nonEmpty++
		if reReadNumberedLine.MatchString(line) {
			hits++
		}
	}
	if nonEmpty < PorcelainNumberedMinLines {
		return false
	}
	return float64(hits)/float64(nonEmpty) >= PorcelainNumberedMinRatio
}
