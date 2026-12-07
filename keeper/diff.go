package keeper

import (
	"fmt"
	"strings"
)

// UnifiedDiff produces a compact unified diff between oldText and newText with
// up to ctx lines of surrounding context. Pure stdlib.
func UnifiedDiff(path, oldText, newText string, ctx int) string {
	if oldText == newText {
		return ""
	}
	if ctx <= 0 {
		ctx = 3
	}
	a := SplitLines(oldText)
	b := SplitLines(newText)
	ops := diffLines(a, b)
	if len(ops) == 0 {
		return ""
	}
	type hunk struct{ start, end int }
	var hunks []hunk
	for i, op := range ops {
		if op.kind == '=' {
			continue
		}
		lo := max(0, i-ctx)
		hi := min(len(ops), i+ctx+1)
		if len(hunks) > 0 && lo <= hunks[len(hunks)-1].end {
			hunks[len(hunks)-1].end = max(hunks[len(hunks)-1].end, hi)
		} else {
			hunks = append(hunks, hunk{lo, hi})
		}
	}
	if len(hunks) == 0 {
		return ""
	}
	var out strings.Builder
	fmt.Fprintf(&out, "--- a/%s\n+++ b/%s\n", path, path)
	for _, h := range hunks {
		oldStart, oldCount, newStart, newCount := 0, 0, 0, 0
		for i := h.start; i < h.end; i++ {
			op := ops[i]
			switch op.kind {
			case '=':
				if oldStart == 0 {
					oldStart = op.aIdx + 1
				}
				if newStart == 0 {
					newStart = op.bIdx + 1
				}
				oldCount++
				newCount++
			case '-':
				if oldStart == 0 {
					oldStart = op.aIdx + 1
				}
				oldCount++
			case '+':
				if newStart == 0 {
					newStart = op.bIdx + 1
				}
				newCount++
			}
		}
		if oldStart == 0 {
			oldStart = 1
		}
		if newStart == 0 {
			newStart = 1
		}
		fmt.Fprintf(&out, "@@ -%d,%d +%d,%d @@\n", oldStart, oldCount, newStart, newCount)
		for i := h.start; i < h.end; i++ {
			op := ops[i]
			out.WriteByte(op.kind)
			out.WriteString(op.text)
			out.WriteByte('\n')
		}
	}
	return out.String()
}

type diffOp struct {
	kind byte // '=', '-', '+'
	aIdx int
	bIdx int
	text string
}

// SplitLines splits s into lines without a trailing empty element after a final newline.
func SplitLines(s string) []string {
	if s == "" {
		return nil
	}
	s = strings.TrimSuffix(s, "\n")
	return strings.Split(s, "\n")
}

// diffLines computes a line-level diff using prefix/suffix trimming + bounded
// LCS DP fallback (linear memory for large identical files, exact LCS for edits).
func diffLines(a, b []string) []diffOp {
	pre := 0
	for pre < len(a) && pre < len(b) && a[pre] == b[pre] {
		pre++
	}
	suf := 0
	for suf < len(a)-pre && suf < len(b)-pre && a[len(a)-1-suf] == b[len(b)-1-suf] {
		suf++
	}
	ma := a[pre : len(a)-suf]
	mb := b[pre : len(b)-suf]

	var ops []diffOp
	for i := 0; i < pre; i++ {
		ops = append(ops, diffOp{'=', i, i, a[i]})
	}

	if len(ma)*len(mb) <= 400000 {
		m, n := len(ma), len(mb)
		dp := make([][]int, m+1)
		for i := range dp {
			dp[i] = make([]int, n+1)
		}
		for i := m - 1; i >= 0; i-- {
			for j := n - 1; j >= 0; j-- {
				if ma[i] == mb[j] {
					dp[i][j] = dp[i+1][j+1] + 1
				} else if dp[i+1][j] >= dp[i][j+1] {
					dp[i][j] = dp[i+1][j]
				} else {
					dp[i][j] = dp[i][j+1]
				}
			}
		}
		i, j := 0, 0
		for i < m && j < n {
			if ma[i] == mb[j] {
				ops = append(ops, diffOp{'=', pre + i, pre + j, ma[i]})
				i++
				j++
			} else if dp[i+1][j] >= dp[i][j+1] {
				ops = append(ops, diffOp{'-', pre + i, -1, ma[i]})
				i++
			} else {
				ops = append(ops, diffOp{'+', -1, pre + j, mb[j]})
				j++
			}
		}
		for ; i < m; i++ {
			ops = append(ops, diffOp{'-', pre + i, -1, ma[i]})
		}
		for ; j < n; j++ {
			ops = append(ops, diffOp{'+', -1, pre + j, mb[j]})
		}
	} else {
		for i, line := range ma {
			ops = append(ops, diffOp{'-', pre + i, -1, line})
		}
		for j, line := range mb {
			ops = append(ops, diffOp{'+', -1, pre + j, line})
		}
	}

	for k := 0; k < suf; k++ {
		ai := len(a) - suf + k
		bi := len(b) - suf + k
		ops = append(ops, diffOp{'=', ai, bi, a[ai]})
	}
	return ops
}
