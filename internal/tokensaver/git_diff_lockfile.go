package tokensaver

import (
	"fmt"
	"path"
	"regexp"
	"strings"
)

// lockfileMinBodyLines is the longest hunk body the filter leaves verbatim:
// hunks with more body lines than this collapse to the +/- counter.
const lockfileMinBodyLines = 20

// lockfileBasenames are the dependency lockfiles whose diff bodies are never
// actionable line by line — only the shape (+N/−M) is.
var lockfileBasenames = map[string]bool{
	"package-lock.json":   true,
	"npm-shrinkwrap.json": true,
	"cargo.lock":          true,
	"go.sum":              true,
	"yarn.lock":           true,
	"pnpm-lock.yaml":      true,
	"gemfile.lock":        true,
	"poetry.lock":         true,
	"composer.lock":       true,
	"uv.lock":             true,
}

var (
	reDiffFilePath = regexp.MustCompile(`^diff --git a/(.+?) b/(.+)$`)
	reHunkHeader   = regexp.MustCompile(`^@@`)
)

func isLockfilePath(p string) bool {
	if p == "" {
		return false
	}
	return lockfileBasenames[strings.ToLower(path.Base(p))]
}

// lockfileHunkState tracks one open hunk while the diff is scanned.
type lockfileHunkState struct {
	open      bool
	start     int
	added     int
	removed   int
	bodyLines int
}

// collapseGitDiffLockfile replaces the body of every lockfile hunk longer than
// lockfileMinBodyLines lines with one counter per hunk:
//
//	... (lockfile: +N −M lines elided)
//
// diff --git headers, @@ hunk headers and every hunk of a non-lockfile file
// pass through verbatim; hunks at or under the threshold pass through
// untouched, and a diff with no qualifying lockfile hunk is returned
// byte-identical.
func collapseGitDiffLockfile(s string) (string, bool) {
	if !strings.Contains(s, "diff --git ") {
		return s, false
	}
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	inLockfile := false
	var hunk lockfileHunkState
	changed := false

	flushHunk := func(endIdx int) {
		if !hunk.open {
			return
		}
		if inLockfile && hunk.bodyLines > lockfileMinBodyLines {
			out = append(out, lines[hunk.start],
				fmt.Sprintf("... (lockfile: +%d −%d lines elided)", hunk.added, hunk.removed))
			changed = true
		} else {
			out = append(out, lines[hunk.start:endIdx]...)
		}
		hunk = lockfileHunkState{}
	}

	for i, line := range lines {
		switch {
		case strings.HasPrefix(line, "diff --git "):
			flushHunk(i)
			out = append(out, line)
			if m := reDiffFilePath.FindStringSubmatch(line); m != nil {
				inLockfile = isLockfilePath(m[2])
			}
		case reHunkHeader.MatchString(line):
			flushHunk(i)
			hunk = lockfileHunkState{open: true, start: i}
		case hunk.open && strings.HasPrefix(line, `\`):
			// "\ No newline at end of file" rides the hunk span.
		case hunk.open && (line == "" || line[0] == '+' || line[0] == '-' || line[0] == ' '):
			// An empty split tail (input ending in a newline) rides the hunk
			// span like a context line; only non-empty lines carry a sign.
			hunk.bodyLines++
			if line != "" && line[0] == '+' {
				hunk.added++
			} else if line != "" && line[0] == '-' {
				hunk.removed++
			}
		default:
			flushHunk(i)
			out = append(out, line)
		}
	}
	flushHunk(len(lines))
	if !changed {
		return s, false
	}
	joined := strings.Join(out, "\n")
	if len(joined) >= len(s) {
		return s, false
	}
	return joined, true
}
