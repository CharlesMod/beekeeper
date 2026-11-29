package keeper

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
)

// Shelf keeps whole results by reference, so a window can hold a preview
// and the record stays whole.
type Shelf struct {
	Dir string
	mu  sync.Mutex
	n   int
}

// Keep writes text to the shelf and returns where it is.
func (s *Shelf) Keep(name, text string) string {
	if s == nil || s.Dir == "" {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.n == 0 {
		ents, _ := os.ReadDir(s.Dir)
		s.n = len(ents)
	}
	s.n++
	_ = os.MkdirAll(s.Dir, 0o755)
	p := filepath.Join(s.Dir, fmt.Sprintf("%04d-%s.txt", s.n, safe(name)))
	if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
		return ""
	}
	return p
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == ' ' || r == '\\' {
			return '_'
		}
		return r
	}, s)
}

var failLine = regexp.MustCompile(`(?i)\b(error|fail(ed|ure)?|panic|exception|traceback|fatal|denied|not found)\b`)

// Clip cuts a large result where it enters the window, by structure: the
// head, the lines that say something failed, and the tail, within limit
// bytes, with a pointer to the whole. A result within clipAt is untouched.
func Clip(text string, clipAt, limit int, where string) (string, bool) {
	if len(text) <= clipAt {
		return text, false
	}
	lines := strings.Split(text, "\n")
	head, tail, fails := limit*2/5, limit*2/5, limit/5
	var hb, tb, fb []string
	used := 0
	hi := 0
	for ; hi < len(lines) && used+len(lines[hi])+1 <= head; hi++ {
		hb = append(hb, lines[hi])
		used += len(lines[hi]) + 1
	}
	used = 0
	ti := len(lines)
	for ; ti > hi && used+len(lines[ti-1])+1 <= tail; ti-- {
		tb = append([]string{lines[ti-1]}, tb...)
		used += len(lines[ti-1]) + 1
	}
	used = 0
	for i := hi; i < ti; i++ {
		if failLine.MatchString(lines[i]) && used+len(lines[i])+1 <= fails {
			fb = append(fb, lines[i])
			used += len(lines[i]) + 1
		}
	}
	if len(hb) == 0 && len(lines) > 0 { // one long line: cut by bytes
		h := limit / 2
		if h > len(text) {
			h = len(text)
		}
		hb = []string{text[:h]}
	}
	var b strings.Builder
	b.WriteString(strings.Join(hb, "\n"))
	gone := ti - hi
	fmt.Fprintf(&b, "\n[beeKeeper: clipped. %d of %d lines left out", gone, len(lines))
	if len(fb) > 0 {
		fmt.Fprintf(&b, "; %d lines that say something failed are kept below", len(fb))
	}
	fmt.Fprintf(&b, ". The whole result, %d bytes, is kept at %s]\n", len(text), where)
	if len(fb) > 0 {
		b.WriteString(strings.Join(fb, "\n"))
		b.WriteString("\n[beeKeeper: ... the tail]\n")
	}
	b.WriteString(strings.Join(tb, "\n"))
	return b.String(), true
}
