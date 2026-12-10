package keeper

import (
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
)

var (
	pySymRe = regexp.MustCompile(`^([ \t]*)(async\s+def|def|class)\s+([A-Za-z_][A-Za-z0-9_]*)\s*(\([^)]*\))?`)
	goSymRe = regexp.MustCompile(`^(func\s+(?:\([^)]+\)\s*)?[A-Za-z_][A-Za-z0-9_]*|type\s+[A-Za-z_][A-Za-z0-9_]*\s+(?:struct|interface))`)
	jsSymRe = regexp.MustCompile(`^(?:export\s+)?(?:default\s+)?(?:async\s+)?(function\s+[A-Za-z_$][A-Za-z0-9_$]*|class\s+[A-Za-z_$][A-Za-z0-9_$]*|(?:const|let)\s+[A-Za-z_$][A-Za-z0-9_$]*\s*=\s*(?:async\s*)?\()`)
	rsSymRe = regexp.MustCompile(`^(?:pub(?:\([^)]*\))?\s+)?(?:async\s+)?(fn\s+[A-Za-z_][A-Za-z0-9_]*|struct\s+[A-Za-z_][A-Za-z0-9_]*|enum\s+[A-Za-z_][A-Za-z0-9_]*|trait\s+[A-Za-z_][A-Za-z0-9_]*|impl\b.*)`)
)

// SymbolEntry is one code symbol and its 1-based line number.
type SymbolEntry struct {
	Line int
	Sig  string
}

// ExtractSymbols scans source text and returns line-numbered definitions for
// Python, Go, JS/TS, and Rust files.
func ExtractSymbols(relPath, content string) []SymbolEntry {
	ext := strings.ToLower(filepath.Ext(relPath))
	var re *regexp.Regexp
	switch ext {
	case ".py":
		re = pySymRe
	case ".go":
		re = goSymRe
	case ".js", ".ts", ".tsx", ".jsx", ".mjs":
		re = jsSymRe
	case ".rs":
		re = rsSymRe
	default:
		return nil
	}
	lines := SplitLines(content)
	var out []SymbolEntry
	for i, line := range lines {
		trimmed := strings.TrimRight(line, " \t\r")
		if ext == ".py" {
			m := re.FindStringSubmatch(trimmed)
			if m != nil {
				indent := len(m[1])
				if indent <= 4 { // top-level and class methods
					prefix := ""
					if indent > 0 {
						prefix = "  "
					}
					sig := strings.TrimSpace(trimmed)
					if len(sig) > 100 {
						sig = sig[:97] + "..."
					}
					out = append(out, SymbolEntry{Line: i + 1, Sig: prefix + sig})
				}
			}
			continue
		}
		if re.MatchString(trimmed) {
			sig := strings.TrimSpace(trimmed)
			if len(sig) > 100 {
				sig = sig[:97] + "..."
			}
			out = append(out, SymbolEntry{Line: i + 1, Sig: sig})
		}
	}
	return out
}

// FormatSymbolMap builds a compact, actionable navigation outline for large files
// (ported from BEEKEEPER_SYMBOLMAP, which lifted SWE-rebench +5.9 pp and drove stalls to 0).
func FormatSymbolMap(relPath, content string, previewLines int) string {
	lines := SplitLines(content)
	syms := ExtractSymbols(relPath, content)
	var b strings.Builder
	fmt.Fprintf(&b, "%s (%d lines, %d bytes — large file; use read_file with start_line/end_line to inspect sections)\n",
		relPath, len(lines), len(content))
	if len(syms) > 0 {
		b.WriteString("\nSymbol map:\n")
		limit := len(syms)
		if limit > 120 {
			limit = 120
		}
		for i := 0; i < limit; i++ {
			fmt.Fprintf(&b, "  L%-5d %s\n", syms[i].Line, syms[i].Sig)
		}
		if len(syms) > limit {
			fmt.Fprintf(&b, "  ... (%d more symbols; use grep to jump directly)\n", len(syms)-limit)
		}
	}
	if previewLines > 0 {
		if previewLines > len(lines) {
			previewLines = len(lines)
		}
		fmt.Fprintf(&b, "\nHead preview (lines 1-%d):\n", previewLines)
		for i := 1; i <= previewLines; i++ {
			fmt.Fprintf(&b, "%5d | %s\n", i, lines[i-1])
		}
	}
	return b.String()
}

var failureLineRe = regexp.MustCompile(`(?i)(^FAIL[:\s]|^ERROR[:\s]|AssertionError|Traceback|panic:|DATA RACE|--- FAIL:|FAILED \(|syntax error|undefined:|cannot use|missing separator)`)

// ClipOutputHeadTail truncates long command outputs while preserving BOTH the
// head, extracted failure/error lines from the middle, and the tail (preventing
// traceback capture and ensuring test summaries are never cut off).
func ClipOutputHeadTail(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	headBudget := (maxBytes * 30) / 100
	tailBudget := (maxBytes * 45) / 100
	midBudget := maxBytes - headBudget - tailBudget - 120
	if midBudget < 0 {
		midBudget = 0
	}

	head := s[:headBudget]
	tailStart := len(s) - tailBudget
	if tailStart < headBudget {
		tailStart = headBudget
	}
	tail := s[tailStart:]
	middle := s[headBudget:tailStart]

	// Lift key failure lines out of the elided middle.
	var lifted []string
	liftedBytes := 0
	for _, line := range strings.Split(middle, "\n") {
		if failureLineRe.MatchString(line) {
			cl := clipString(strings.TrimSpace(line), 200)
			if liftedBytes+len(cl)+1 > midBudget {
				break
			}
			lifted = append(lifted, cl)
			liftedBytes += len(cl) + 1
		}
	}

	var b strings.Builder
	b.WriteString(head)
	fmt.Fprintf(&b, "\n... [%d bytes elided", len(middle))
	if len(lifted) > 0 {
		fmt.Fprintf(&b, "; %d key failure lines extracted] ...\n", len(lifted))
		b.WriteString(strings.Join(lifted, "\n"))
		b.WriteString("\n... [tail] ...\n")
	} else {
		b.WriteString("] ...\n")
	}
	b.WriteString(tail)
	return b.String()
}
