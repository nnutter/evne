// Package udiff computes unified diffs and compact delta summaries between
// directory file maps.
package udiff

import (
	"bytes"
	"fmt"
	"maps"
	"slices"
	"strings"
)

const diffContextLines = 3

type diffOp byte

const (
	opEqual  diffOp = ' '
	opDelete diffOp = '-'
	opInsert diffOp = '+'
)

type diffLine struct {
	op   diffOp
	text string
}

type hunk struct {
	oldStart int
	oldCount int
	newStart int
	newCount int
	lines    []diffLine
}

// DeltaSummary reports file and line counts for changes between two directory
// snapshots.
type DeltaSummary struct {
	FilesAdded    int
	FilesModified int
	FilesDeleted  int
	LinesAdded    int
	LinesDeleted  int
	BinaryFiles   int
}

// FilesChanged returns the total number of added, modified, and deleted files.
func (d DeltaSummary) FilesChanged() int {
	return d.FilesAdded + d.FilesModified + d.FilesDeleted
}

// String formats d as a compact human-readable delta summary.
func (d DeltaSummary) String() string {
	total := d.FilesChanged()
	if total == 0 {
		return "no changes"
	}
	unit := "files"
	if total == 1 {
		unit = "file"
	}
	if d.BinaryFiles == total {
		return fmt.Sprintf("%d %s (binary)", total, unit)
	}
	if d.BinaryFiles > 0 {
		return fmt.Sprintf("%d %s (+%d -%d, %d binary)", total, unit, d.LinesAdded, d.LinesDeleted, d.BinaryFiles)
	}
	return fmt.Sprintf("%d %s (+%d -%d)", total, unit, d.LinesAdded, d.LinesDeleted)
}

// Summarize computes file and line change counts from oldFiles to newFiles.
func Summarize(oldFiles, newFiles map[string][]byte) DeltaSummary {
	var summary DeltaSummary
	for _, relPath := range unionSortedKeys(oldFiles, newFiles) {
		oldData, hasOld := oldFiles[relPath]
		newData, hasNew := newFiles[relPath]
		if isUnchanged(oldData, newData, hasOld, hasNew) {
			continue
		}
		recordFileDelta(&summary, oldData, newData, hasOld, hasNew)
	}
	return summary
}

// Render returns a git-style unified diff comparing expected (a/) against
// actual (b/) across all files in both maps.
func Render(expected, actual map[string][]byte) string {
	var out strings.Builder
	for _, relPath := range unionSortedKeys(expected, actual) {
		expData, hasExp := expected[relPath]
		actData, hasAct := actual[relPath]
		out.WriteString(formatFileDiff(relPath, expData, actData, hasExp, hasAct))
	}
	return out.String()
}

func recordFileDelta(summary *DeltaSummary, oldData, newData []byte, hasOld, hasNew bool) {
	switch {
	case !hasOld:
		summary.FilesAdded++
	case !hasNew:
		summary.FilesDeleted++
	default:
		summary.FilesModified++
	}
	if isBinary(oldData) || isBinary(newData) {
		summary.BinaryFiles++
		return
	}
	edits := computeDiffLines(splitLines(oldData, hasOld), splitLines(newData, hasNew))
	for _, e := range edits {
		switch e.op {
		case opInsert:
			summary.LinesAdded++
		case opDelete:
			summary.LinesDeleted++
		case opEqual:
		}
	}
}

func unionSortedKeys(a, b map[string][]byte) []string {
	pathSet := make(map[string]struct{}, len(a)+len(b))
	for p := range a {
		pathSet[p] = struct{}{}
	}
	for p := range b {
		pathSet[p] = struct{}{}
	}
	return slices.Sorted(maps.Keys(pathSet))
}

func formatFileDiff(relPath string, expected, actual []byte, hasExpected, hasActual bool) string {
	if isUnchanged(expected, actual, hasExpected, hasActual) {
		return ""
	}

	oldName := diffSideName("a", relPath, hasExpected)
	newName := diffSideName("b", relPath, hasActual)

	if isBinary(expected) || isBinary(actual) {
		return fmt.Sprintf("diff --git a/%s b/%s\nBinary files %s and %s differ\n", relPath, relPath, oldName, newName)
	}

	oldLines := splitLines(expected, hasExpected)
	newLines := splitLines(actual, hasActual)
	edits := computeDiffLines(oldLines, newLines)
	hunks := groupHunks(edits, diffContextLines)
	if len(hunks) == 0 {
		return ""
	}

	return renderHunks(relPath, oldName, newName, hunks)
}

func isUnchanged(expected, actual []byte, hasExpected, hasActual bool) bool {
	if !hasExpected {
		return false
	}
	if !hasActual {
		return false
	}
	return bytes.Equal(expected, actual)
}

func diffSideName(prefix, relPath string, present bool) string {
	if !present {
		return "/dev/null"
	}
	return prefix + "/" + relPath
}

func renderHunks(relPath, oldName, newName string, hunks []hunk) string {
	var b strings.Builder
	fmt.Fprintf(&b, "diff --git a/%s b/%s\n", relPath, relPath)
	fmt.Fprintf(&b, "--- %s\n", oldName)
	fmt.Fprintf(&b, "+++ %s\n", newName)
	for _, h := range hunks {
		fmt.Fprintf(&b, "@@ -%d,%d +%d,%d @@\n", h.oldStart, h.oldCount, h.newStart, h.newCount)
		for _, line := range h.lines {
			b.WriteByte(byte(line.op))
			b.WriteString(line.text)
			if !strings.HasSuffix(line.text, "\n") {
				b.WriteString("\n\\ No newline at end of file\n")
			}
		}
	}
	return b.String()
}

func isBinary(data []byte) bool {
	return bytes.IndexByte(data, 0) >= 0
}

func splitLines(data []byte, present bool) []string {
	if !present {
		return []string{}
	}
	if len(data) == 0 {
		return []string{}
	}
	s := string(data)
	lines := make([]string, 0)
	for len(s) > 0 {
		idx := strings.IndexByte(s, '\n')
		if idx < 0 {
			lines = append(lines, s)
			break
		}
		lines = append(lines, s[:idx+1])
		s = s[idx+1:]
	}
	return lines
}

func buildLCSTable(oldLines, newLines []string) [][]int {
	m, n := len(oldLines), len(newLines)
	dp := make([][]int, m+1)
	for i := range dp {
		dp[i] = make([]int, n+1)
	}
	for i := m - 1; i >= 0; i-- {
		for j := n - 1; j >= 0; j-- {
			if oldLines[i] == newLines[j] {
				dp[i][j] = dp[i+1][j+1] + 1
			} else {
				dp[i][j] = max(dp[i+1][j], dp[i][j+1])
			}
		}
	}
	return dp
}

// computeDiffLines computes a line-level edit script via bottom-up LCS.
func computeDiffLines(oldLines, newLines []string) []diffLine {
	m, n := len(oldLines), len(newLines)
	dp := buildLCSTable(oldLines, newLines)

	edits := make([]diffLine, 0, m+n)
	i, j := 0, 0
	for inBounds(i, m) && inBounds(j, n) {
		switch {
		case oldLines[i] == newLines[j]:
			edits = append(edits, diffLine{op: opEqual, text: oldLines[i]})
			i++
			j++
		case dp[i+1][j] >= dp[i][j+1]:
			edits = append(edits, diffLine{op: opDelete, text: oldLines[i]})
			i++
		default:
			edits = append(edits, diffLine{op: opInsert, text: newLines[j]})
			j++
		}
	}
	for ; i < m; i++ {
		edits = append(edits, diffLine{op: opDelete, text: oldLines[i]})
	}
	for ; j < n; j++ {
		edits = append(edits, diffLine{op: opInsert, text: newLines[j]})
	}
	return edits
}

func inBounds(idx, limit int) bool {
	return idx < limit
}

type editRange struct {
	start int
	end   int
}

func groupHunks(edits []diffLine, context int) []hunk {
	changes := make([]editRange, 0)

	for idx, e := range edits {
		if e.op == opEqual {
			continue
		}
		lo := max(0, idx-context)
		hi := min(len(edits), idx+context+1)
		if overlapsPrevious(changes, lo) {
			changes[len(changes)-1].end = hi
			continue
		}
		changes = append(changes, editRange{start: lo, end: hi})
	}

	hunks := make([]hunk, 0, len(changes))
	for _, r := range changes {
		hunks = append(hunks, buildHunk(edits, r.start, r.end))
	}
	return hunks
}

func overlapsPrevious(changes []editRange, lo int) bool {
	if len(changes) == 0 {
		return false
	}
	return lo <= changes[len(changes)-1].end
}

func buildHunk(edits []diffLine, start, end int) hunk {
	oldLine, newLine := 1, 1
	for _, e := range edits[:start] {
		if e.op != opInsert {
			oldLine++
		}
		if e.op != opDelete {
			newLine++
		}
	}

	var oldCount, newCount int
	slice := edits[start:end]
	for _, e := range slice {
		if e.op != opInsert {
			oldCount++
		}
		if e.op != opDelete {
			newCount++
		}
	}

	oldStart := oldLine
	if oldCount == 0 {
		oldStart = max(0, oldLine-1)
	}
	newStart := newLine
	if newCount == 0 {
		newStart = max(0, newLine-1)
	}
	return hunk{
		oldStart: oldStart,
		oldCount: oldCount,
		newStart: newStart,
		newCount: newCount,
		lines:    slice,
	}
}
