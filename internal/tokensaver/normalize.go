package tokensaver

import (
	"regexp"
	"strings"
)

// ClaudeCodeIdentityPrompt is upstream's CLAUDE_SYSTEM_PROMPT
// (open-sse/config/appConstants.js): the first system block an OAuth-backed
// Anthropic node requires. An OAuth node answers a bare 429 when system[0] is
// anything else.
const ClaudeCodeIdentityPrompt = "You are Claude Code, Anthropic's official CLI for Claude."

// The normalize stage, ported from open-sse/rtk/index.js. Upstream runs it on a
// tool result before the filter is chosen, so a filter sees the text the terminal
// actually displayed: styling escapes and progress redraws were never part of
// the model's bytes, and they are where a `git status` or `ls` shape hides.
var (
	// reAnsiOSC matches an OSC sequence: ESC ] ... terminated by BEL or ST.
	reAnsiOSC = regexp.MustCompile(`\x1b\][\s\S]*?(?:\x07|\x1b\\)`)
	// reAnsiCSI matches a CSI sequence: ESC [ params intermediates final.
	reAnsiCSI = regexp.MustCompile(`\x1b\[[0-?]*[ -/]*[@-~]`)
)

// normalizeToolResult removes bytes that were never displayed: ANSI styling,
// carriage-return progress redraws and trailing blanks. Every transform is
// inert, so the result is at most the input minus styling — the caller keeps the
// original when the normalized form is not shorter.
//
// A result under NORMALIZE_MIN_CHARS (upstream's NORMALIZE_MIN_CHARS) is
// returned byte for byte: there is nothing to gain from rewriting a short blob.
func normalizeToolResult(text string) string {
	if len(text) < NormalizeMinChars {
		return text
	}

	out := text
	if strings.Contains(out, "\x1b") {
		out = reAnsiOSC.ReplaceAllString(out, "")
		out = reAnsiCSI.ReplaceAllString(out, "")
	}
	lines := strings.Split(out, "\n")
	for i, line := range lines {
		lines[i] = normalizeLine(line)
	}
	out = strings.Join(lines, "\n")

	// Never hand back something longer than the original.
	if len(out) < len(text) {
		return out
	}
	return text
}

// normalizeLine keeps what the terminal displayed of one line.
//
// A progress redraw is a line containing \r: only what follows the last \r was
// ever visible. CRLF's trailing \r is a line ending, not a redraw, so it is
// dropped first.
func normalizeLine(line string) string {
	l := strings.TrimSuffix(line, "\r")
	if idx := strings.LastIndexByte(l, '\r'); idx >= 0 {
		l = l[idx+1:]
	}
	return strings.TrimRight(l, " \t\r\v\f")
}
