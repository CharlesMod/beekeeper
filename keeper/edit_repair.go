package keeper

import (
	"bytes"
	"encoding/json"
	"fmt"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxWholeFileOverwriteLines and MaxWholeFileOverwriteBytes bound the size of an
// existing file that write_file may overwrite wholesale without append=true.
// Larger existing files must be edited surgically via edit_file.
const (
	MaxWholeFileOverwriteLines = 80
	MaxWholeFileOverwriteBytes = 2500
)

// CheckWriteGuard enforces BeeKeeper's mechanical anti-clobber rule: existing
// non-trivial files must be modified with edit_file (or write_file append=true)
// rather than rewritten wholesale from scratch.
func CheckWriteGuard(absPath, relPath string, appendMode bool) error {
	if appendMode {
		return nil
	}
	raw, err := os.ReadFile(absPath)
	if err != nil {
		return nil // new file or unreadable -> allow creation
	}
	lines := bytes.Count(raw, []byte("\n")) + 1
	if lines > MaxWholeFileOverwriteLines && len(raw) > MaxWholeFileOverwriteBytes {
		return fmt.Errorf("refusing whole-file overwrite of existing file %s (%d lines, %d bytes); use edit_file for targeted changes or write_file with append=true", relPath, lines, len(raw))
	}
	return nil
}

var linePrefixRe = regexp.MustCompile(`(?m)^[ \t]*\d+[ \t]*\|[ \t]?`)

// EditOutcome describes how ApplyEdit matched (or failed to match) target in oldText.
type EditOutcome struct {
	NewText     string
	RepairClass string // "exact", "prefix", "rtrim", "indent", "line"
	Note        string
}

// ApplyEdit applies a surgical replacement to oldText using a strict deterministic
// normalization ladder (never guessing via fuzzy similarity). When no unambiguous
// match exists, returns an error that includes a 1-line near-miss location hint
// ONLY if there is a single unambiguous closest block in the file.
func ApplyEdit(oldText, target, repl, relPath string) (EditOutcome, error) {
	if target == "" {
		return EditOutcome{}, fmt.Errorf("target must be non-empty")
	}

	// 1. Exact unique match.
	if c := strings.Count(oldText, target); c == 1 {
		return EditOutcome{
			NewText:     strings.Replace(oldText, target, repl, 1),
			RepairClass: "exact",
		}, nil
	} else if c > 1 {
		return EditOutcome{}, fmt.Errorf("target appears %d times in %s; include more surrounding lines to make it unique", c, relPath)
	}

	// 2. Strip accidentally copied display line-number prefixes (e.g. "   42 | " or "42|").
	o := stripLinePrefixes(target)
	w := stripLinePrefixes(repl)
	if o != target && o != "" {
		if c := strings.Count(oldText, o); c == 1 {
			return EditOutcome{
				NewText:     strings.Replace(oldText, o, w, 1),
				RepairClass: "prefix",
				Note:        "[edit_repair: stripped display line-number prefixes from target/replacement]",
			}, nil
		}
	}

	// 3. Trailing-whitespace-insensitive unique match.
	if matched, ok := replaceByLineNorm(oldText, o, w, trimRightLine, false); ok {
		return EditOutcome{
			NewText:     matched,
			RepairClass: "rtrim",
			Note:        "[edit_repair: matched after normalizing trailing whitespace]",
		}, nil
	}

	// 4. Indentation-shifted unique match (preserves the file's real indent delta).
	if matched, ok := replaceByIndentShift(oldText, o, w); ok {
		return EditOutcome{
			NewText:     matched,
			RepairClass: "indent",
			Note:        "[edit_repair: matched after normalizing indentation offset]",
		}, nil
	}

	// 5. Unique single-line trimmed fragment.
	frag := strings.TrimSpace(o)
	if frag != "" && frag != o && !strings.Contains(frag, "\n") && strings.Count(oldText, frag) == 1 {
		return EditOutcome{
			NewText:     strings.Replace(oldText, frag, strings.TrimSpace(w), 1),
			RepairClass: "line",
			Note:        "[edit_repair: matched as unique single-line fragment]",
		}, nil
	}

	// 6. Failure — compute an unambiguous near-miss location hint (never auto-applies).
	hint := nearMissHint(oldText, o, relPath)
	return EditOutcome{}, fmt.Errorf("target not found in %s; call read_file to inspect exact text%s", relPath, hint)
}

func stripLinePrefixes(s string) string {
	if !linePrefixRe.MatchString(s) {
		return s
	}
	return linePrefixRe.ReplaceAllString(s, "")
}

func trimRightLine(l string) string {
	return strings.TrimRight(l, " \t\r")
}

func replaceByLineNorm(oldText, target, repl string, norm func(string) string, preserveIndent bool) (string, bool) {
	origLines := strings.Split(oldText, "\n")
	tgtLines := strings.Split(target, "\n")
	if len(tgtLines) == 0 || len(tgtLines) > len(origLines) {
		return "", false
	}
	normTgt := make([]string, len(tgtLines))
	for i, l := range tgtLines {
		normTgt[i] = norm(l)
	}
	hits := []int{}
	for i := 0; i <= len(origLines)-len(tgtLines); i++ {
		ok := true
		for j := 0; j < len(tgtLines); j++ {
			if norm(origLines[i+j]) != normTgt[j] {
				ok = false
				break
			}
		}
		if ok {
			hits = append(hits, i)
			if len(hits) > 1 {
				return "", false
			}
		}
	}
	if len(hits) != 1 {
		return "", false
	}
	start := hits[0]
	replLines := strings.Split(repl, "\n")
	out := make([]string, 0, len(origLines)-len(tgtLines)+len(replLines))
	out = append(out, origLines[:start]...)
	out = append(out, replLines...)
	out = append(out, origLines[start+len(tgtLines):]...)
	return strings.Join(out, "\n"), true
}

func leadingIndent(s string) string {
	i := 0
	for i < len(s) && (s[i] == ' ' || s[i] == '\t') {
		i++
	}
	return s[:i]
}

// replaceByIndentShift matches when every line has identical trimmed content and
// a consistent indentation offset across all non-empty lines, shifting repl by
// the file's real leading indent.
func replaceByIndentShift(oldText, target, repl string) (string, bool) {
	origLines := strings.Split(oldText, "\n")
	tgtLines := strings.Split(target, "\n")
	if len(tgtLines) == 0 || len(tgtLines) > len(origLines) {
		return "", false
	}
	nonEmpty := false
	for _, l := range tgtLines {
		if strings.TrimSpace(l) != "" {
			nonEmpty = true
			break
		}
	}
	if !nonEmpty {
		return "", false
	}

	hits := []int{}
	for i := 0; i <= len(origLines)-len(tgtLines); i++ {
		ok := true
		for j := 0; j < len(tgtLines); j++ {
			if strings.TrimSpace(origLines[i+j]) != strings.TrimSpace(tgtLines[j]) {
				ok = false
				break
			}
		}
		if ok {
			hits = append(hits, i)
			if len(hits) > 1 {
				return "", false
			}
		}
	}
	if len(hits) != 1 {
		return "", false
	}
	start := hits[0]

	// Determine indent adjustment from the first non-empty line in target vs file.
	var fileIndent, tgtIndent string
	for j := 0; j < len(tgtLines); j++ {
		if strings.TrimSpace(tgtLines[j]) != "" {
			fileIndent = leadingIndent(origLines[start+j])
			tgtIndent = leadingIndent(tgtLines[j])
			break
		}
	}
	replLines := strings.Split(repl, "\n")
	adjusted := make([]string, len(replLines))
	for j, l := range replLines {
		if strings.TrimSpace(l) == "" {
			adjusted[j] = l
			continue
		}
		if tgtIndent != "" && strings.HasPrefix(l, tgtIndent) {
			adjusted[j] = fileIndent + l[len(tgtIndent):]
		} else if tgtIndent == "" && fileIndent != "" {
			adjusted[j] = fileIndent + l
		} else {
			adjusted[j] = l
		}
	}
	out := make([]string, 0, len(origLines)-len(tgtLines)+len(adjusted))
	out = append(out, origLines[:start]...)
	out = append(out, adjusted...)
	out = append(out, origLines[start+len(tgtLines):]...)
	return strings.Join(out, "\n"), true
}

func nearMissHint(oldText, target, relPath string) string {
	flines := strings.Split(oldText, "\n")
	olines := strings.Split(target, "\n")
	n := len(olines)
	if n == 0 || n > len(flines) || len(flines) > 25000 {
		return ""
	}
	normTgt := make([]string, n)
	nonEmpty := 0
	for i, l := range olines {
		normTgt[i] = strings.TrimSpace(l)
		if normTgt[i] != "" {
			nonEmpty++
		}
	}
	if nonEmpty == 0 {
		return ""
	}
	normFile := make([]string, len(flines))
	for i, l := range flines {
		normFile[i] = strings.TrimSpace(l)
	}

	bestScore := 0.0
	bestIdx := -1
	closeCount := 0
	for i := 0; i <= len(flines)-n; i++ {
		score := windowSimilarity(normFile[i:i+n], normTgt)
		if score >= 0.55 {
			if score > bestScore+0.08 {
				bestScore = score
				bestIdx = i
				closeCount = 1
			} else if score >= bestScore-0.08 {
				if score > bestScore {
					bestScore = score
					bestIdx = i
				}
				closeCount++
			}
		}
	}
	if closeCount == 1 && bestIdx >= 0 {
		end := bestIdx + n
		if end-bestIdx > 10 {
			end = bestIdx + 10
		}
		var sb strings.Builder
		fmt.Fprintf(&sb, " [closest block in %s is lines %d-%d — anchor your edit on these exact lines:\n", relPath, bestIdx+1, bestIdx+n)
		for i := bestIdx; i < end; i++ {
			fmt.Fprintf(&sb, "%5d | %s\n", i+1, clipHintLine(flines[i], 140))
		}
		sb.WriteString("]")
		return sb.String()
	}

	// No close match exists at all — tell the model plainly not to retry the
	// hallucinated target and give real anchor lines from the file.
	if looksLikeImportTarget(normTgt) {
		var sb strings.Builder
		fmt.Fprintf(&sb, " — that import/header text does NOT exist in %s; do NOT retry the same target. Anchor on one of the real top lines below:\n", relPath)
		shown := 0
		for i, l := range flines {
			if i >= 60 || shown >= 22 {
				break
			}
			if strings.TrimSpace(l) == "" {
				continue
			}
			fmt.Fprintf(&sb, "%5d | %s\n", i+1, clipHintLine(l, 140))
			shown++
		}
		return sb.String()
	}

	if anchors := findDistinctiveLineMatches(flines, target, 5); len(anchors) > 0 {
		var sb strings.Builder
		fmt.Fprintf(&sb, " — target text does NOT exist in %s; do NOT retry the same target. Related lines found:\n", relPath)
		for _, ln := range anchors {
			fmt.Fprintf(&sb, "%5d | %s\n", ln+1, clipHintLine(flines[ln], 140))
		}
		return sb.String()
	}
	return fmt.Sprintf(" — target text does NOT exist anywhere in %s; do NOT retry the same target", relPath)
}

func clipHintLine(s string, maxLen int) string {
	s = strings.TrimRight(s, "\r")
	if len(s) <= maxLen {
		return s
	}
	return s[:maxLen] + "..."
}

func looksLikeImportTarget(normTgt []string) bool {
	for _, l := range normTgt {
		if l == "" {
			continue
		}
		for _, pfx := range []string{"import ", "from ", "package ", "#include", "use ", "require(", "using "} {
			if strings.HasPrefix(l, pfx) {
				return true
			}
		}
		return false
	}
	return false
}

var identTokenRe = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]{5,}`)

func findDistinctiveLineMatches(flines []string, target string, maxHits int) []int {
	tokens := identTokenRe.FindAllString(target, -1)
	if len(tokens) == 0 {
		return nil
	}
	// Pick up to 3 longest distinctive identifiers (ignoring common keywords).
	skip := map[string]bool{
		"import": true, "return": true, "string": true, "object": true,
		"public": true, "private": true, "default": true, "function": true,
	}
	best := make([]string, 0, len(tokens))
	seen := map[string]bool{}
	for _, tok := range tokens {
		low := strings.ToLower(tok)
		if skip[low] || seen[tok] {
			continue
		}
		seen[tok] = true
		best = append(best, tok)
	}
	// Sort longest first (simple insertion sort — tiny slice).
	for i := 1; i < len(best); i++ {
		for j := i; j > 0 && len(best[j]) > len(best[j-1]); j-- {
			best[j], best[j-1] = best[j-1], best[j]
		}
	}
	if len(best) > 3 {
		best = best[:3]
	}
	for _, tok := range best {
		var hits []int
		for i, l := range flines {
			if strings.Contains(l, tok) {
				hits = append(hits, i)
				if len(hits) >= maxHits {
					break
				}
			}
		}
		if len(hits) > 0 {
			return hits
		}
	}
	return nil
}

func windowSimilarity(a, b []string) float64 {
	if len(a) != len(b) || len(a) == 0 {
		return 0
	}
	// Token-level Jaccard + exact line match hybrid (fast and order-sensitive).
	lineHits := 0.0
	for i := range a {
		if a[i] == b[i] {
			lineHits += 1.0
		} else if a[i] != "" && b[i] != "" {
			lineHits += tokenOverlap(a[i], b[i])
		}
	}
	return lineHits / float64(len(a))
}

func tokenOverlap(a, b string) float64 {
	ta := strings.Fields(a)
	tb := strings.Fields(b)
	if len(ta) == 0 || len(tb) == 0 {
		return 0
	}
	setA := make(map[string]int, len(ta))
	for _, t := range ta {
		setA[t]++
	}
	common := 0
	for _, t := range tb {
		if setA[t] > 0 {
			common++
			setA[t]--
		}
	}
	return 2.0 * float64(common) / float64(len(ta)+len(tb))
}

// CheckSyntax runs a fast, zero-risk syntax check on common source files right
// after an edit/write so broken syntax is caught on the same turn.
// Returns "" when valid or unsupported file type; returns an error message when invalid.
func CheckSyntax(absPath string, content []byte) string {
	ext := strings.ToLower(filepath.Ext(absPath))
	switch ext {
	case ".go":
		fset := token.NewFileSet()
		if _, err := parser.ParseFile(fset, absPath, content, parser.AllErrors); err != nil {
			return err.Error()
		}
		return ""
	case ".json":
		if !json.Valid(content) {
			var v any
			if err := json.Unmarshal(content, &v); err != nil {
				return err.Error()
			}
			return "invalid JSON"
		}
		return ""
	case ".py":
		cmd := exec.Command("python3", "-m", "py_compile", absPath)
		var buf bytes.Buffer
		cmd.Stdout = &buf
		cmd.Stderr = &buf
		if err := cmd.Run(); err != nil {
			msg := strings.TrimSpace(buf.String())
			if msg == "" {
				msg = err.Error()
			}
			return msg
		}
		return ""
	default:
		return ""
	}
}
