package docsync

import (
	"slices"
	"strings"
)

const (
	// maxDiff3LCSCells bounds the LCS DP matrix to ~4 MiB (1M int32 cells) so
	// adversarial 4 MiB inputs degrade safely to clean=false instead of OOMing.
	maxDiff3LCSCells = 1_000_000
	// maxDiff3Lines caps line counts for automatic diff3 computation.
	maxDiff3Lines = 20_000
)

type lineHunk struct {
	baseStart int
	baseEnd   int
	lines     []string
}

// Diff3Merge attempts a strict, zero-overlap 3-way line merge of LOCAL and
// REMOTE relative to their common ancestor BASE.
//
// Invariants:
//   - Never guesses or emits conflict markers into a teleprompter script.
//   - Returns (merged, true) ONLY when all hunks from LOCAL and REMOTE are
//     strictly non-overlapping and non-touching, or identically convergent.
//   - Any overlapping or touching divergent hunk returns ("", false).
func Diff3Merge(base, local, remote string) (string, bool) {
	if local == remote {
		return local, true
	}
	if local == base {
		return remote, true
	}
	if remote == base {
		return local, true
	}

	baseLines := splitPreservingLines(base)
	localLines := splitPreservingLines(local)
	remoteLines := splitPreservingLines(remote)
	if len(baseLines) > maxDiff3Lines || len(localLines) > maxDiff3Lines || len(remoteLines) > maxDiff3Lines {
		return "", false
	}

	localHunks, ok := computeHunks(baseLines, localLines)
	if !ok {
		return "", false
	}
	remoteHunks, ok := computeHunks(baseLines, remoteLines)
	if !ok {
		return "", false
	}

	var merged []string
	basePos := 0
	emit := func(h lineHunk) {
		if h.baseStart > basePos {
			merged = append(merged, baseLines[basePos:h.baseStart]...)
		}
		merged = append(merged, h.lines...)
		basePos = h.baseEnd
	}

	li, ri := 0, 0
	for li < len(localHunks) || ri < len(remoteHunks) {
		var lh, rh *lineHunk
		if li < len(localHunks) {
			lh = &localHunks[li]
		}
		if ri < len(remoteHunks) {
			rh = &remoteHunks[ri]
		}

		// Both have remaining hunks: check overlap / adjacency.
		if lh != nil && rh != nil {
			if hunksOverlapOrTouch(*lh, *rh) {
				// Identical convergent edit at the exact same base span is safe.
				if lh.baseStart == rh.baseStart && lh.baseEnd == rh.baseEnd && slices.Equal(lh.lines, rh.lines) {
					emit(*lh)
					li++
					ri++
					continue
				}
				return "", false
			}
			if lh.baseEnd < rh.baseStart {
				emit(*lh)
				li++
				continue
			}
			emit(*rh)
			ri++
			continue
		}

		if lh != nil {
			emit(*lh)
			li++
			continue
		}

		emit(*rh)
		ri++
	}

	if basePos < len(baseLines) {
		merged = append(merged, baseLines[basePos:]...)
	}
	return strings.Join(merged, ""), true
}

// hunksOverlapOrTouch returns true when two edits overlap in base line space,
// insert at the exact same insertion point, or touch at the same boundary
// where teleprompter prose ordering would be ambiguous.
func hunksOverlapOrTouch(a, b lineHunk) bool {
	if a.baseStart == a.baseEnd && b.baseStart == b.baseEnd {
		return a.baseStart == b.baseStart
	}
	if a.baseStart == a.baseEnd {
		return a.baseStart >= b.baseStart && a.baseStart <= b.baseEnd
	}
	if b.baseStart == b.baseEnd {
		return b.baseStart >= a.baseStart && b.baseStart <= a.baseEnd
	}
	return a.baseStart <= b.baseEnd && b.baseStart <= a.baseEnd
}

// splitPreservingLines splits text into lines retaining each line's trailing
// '\n' so trailing newline differences are tracked accurately and losslessly.
func splitPreservingLines(s string) []string {
	if s == "" {
		return nil
	}
	var lines []string
	start := 0
	for i := 0; i < len(s); i++ {
		if s[i] == '\n' {
			lines = append(lines, s[start:i+1])
			start = i + 1
		}
	}
	if start < len(s) {
		lines = append(lines, s[start:])
	}
	return lines
}

// computeHunks computes minimal contiguous edit hunks transforming base into
// target using O(N) prefix/suffix trimming + line interning + bounded LCS DP.
func computeHunks(base, target []string) ([]lineHunk, bool) {
	prefix := 0
	minLen := min(len(base), len(target))
	for prefix < minLen && base[prefix] == target[prefix] {
		prefix++
	}
	suffix := 0
	for suffix < minLen-prefix && base[len(base)-1-suffix] == target[len(target)-1-suffix] {
		suffix++
	}

	midBase := base[prefix : len(base)-suffix]
	midTarget := target[prefix : len(target)-suffix]
	m, n := len(midBase), len(midTarget)
	if m == 0 && n == 0 {
		return nil, true
	}
	if m == 0 {
		return []lineHunk{{baseStart: prefix, baseEnd: prefix, lines: slices.Clone(midTarget)}}, true
	}
	if n == 0 {
		return []lineHunk{{baseStart: prefix, baseEnd: prefix + m, lines: nil}}, true
	}

	if int64(m)*int64(n) > maxDiff3LCSCells {
		return nil, false
	}

	// Intern strings to uint32 IDs so the O(m*n) inner loop compares integers
	// instead of scanning multi-kilobyte lines with shared prefixes.
	ids := make(map[string]uint32, m+n)
	nextID := uint32(1)
	intern := func(lines []string) []uint32 {
		out := make([]uint32, len(lines))
		for idx, line := range lines {
			id, ok := ids[line]
			if !ok {
				id = nextID
				nextID++
				ids[line] = id
			}
			out[idx] = id
		}
		return out
	}
	baseIDs := intern(midBase)
	targetIDs := intern(midTarget)

	cols := n + 1
	dp := make([]int32, (m+1)*cols)
	for i := m - 1; i >= 0; i-- {
		row := i * cols
		nextRow := (i + 1) * cols
		bID := baseIDs[i]
		for j := n - 1; j >= 0; j-- {
			if bID == targetIDs[j] {
				dp[row+j] = dp[nextRow+j+1] + 1
			} else if dp[nextRow+j] >= dp[row+j+1] {
				dp[row+j] = dp[nextRow+j]
			} else {
				dp[row+j] = dp[row+j+1]
			}
		}
	}

	var hunks []lineHunk
	i, j := 0, 0
	for i < m || j < n {
		if i < m && j < n && baseIDs[i] == targetIDs[j] {
			i++
			j++
			continue
		}
		hStartB := i
		hStartT := j
		for i < m || j < n {
			if i < m && j < n && baseIDs[i] == targetIDs[j] {
				break
			}
			if i < m && (j == n || dp[(i+1)*cols+j] >= dp[i*cols+j+1]) {
				i++
			} else {
				j++
			}
		}
		hunks = append(hunks, lineHunk{
			baseStart: prefix + hStartB,
			baseEnd:   prefix + i,
			lines:     slices.Clone(midTarget[hStartT:j]),
		})
	}
	return hunks, true
}
