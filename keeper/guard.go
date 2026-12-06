package keeper

import (
	"fmt"
	"strconv"
	"strings"
)

// Step is what loop control decides about one proposed act.
type Step int

const (
	Go       Step = iota // do it
	Nudged               // do it, and lay a nudge
	Withhold             // the act is withdrawn: refuse it in code
	Afresh               // start the window afresh
)

// Guard is loop control, in code. It counts a signature of the act and its
// arguments; after repeats it nudges, then withdraws the act, then starts
// the window afresh. It also counts identical refusals, so the second can
// say it is the second.
type Guard struct {
	s         Settings
	seen      map[string]int
	withdrawn map[string]string // act -> the signature that withdrew it
	refused   map[string]int
	Notes     []string // what the next bottom band must say
}

func NewGuard(s Settings) *Guard {
	g := &Guard{s: s}
	g.Reset()
	return g
}

// Reset is a clean window: counts start again.
func (g *Guard) Reset() {
	g.seen, g.withdrawn, g.refused, g.Notes = map[string]int{}, map[string]string{}, map[string]int{}, nil
}

// See decides about one well-formed proposal.
func (g *Guard) See(p Proposed) Step {
	sig := p.Signature()
	if _, out := g.withdrawn[p.Act]; out {
		// A withdrawn act proposed again: the window starts afresh.
		return Afresh
	}
	g.seen[sig]++
	n := g.seen[sig]
	switch {
	case n >= g.s.Fresh:
		return Afresh
	case n >= g.s.Withdraw:
		g.withdrawn[p.Act] = sig
		g.Notes = append(g.Notes, fmt.Sprintf("[beeKeeper] %s is withdrawn from this window: %s was proposed %d times. It comes back in a clean window.", p.Act, sig, n))
		return Withhold
	case n >= g.s.Nudge:
		g.Notes = append(g.Notes, fmt.Sprintf("[beeKeeper] You have proposed %s %d times now. Its result is in front of you. Doing it again will not change it; do something else.", sig, n))
		return Nudged
	}
	return Go
}

// Withdrawn says whether an act is withdrawn in this window.
func (g *Guard) Withdrawn(act string) bool { _, ok := g.withdrawn[act]; return ok }

// Refused counts a refusal of this very call by this rule and sets the
// refusal's count.
func (g *Guard) Refused(p Proposed, r *Refusal) {
	k := p.Signature() + "\x00" + r.Rule
	g.refused[k]++
	if r.Count < g.refused[k] {
		r.Count = g.refused[k]
	}
}

// TakeNotes returns the notes for the next bottom band and clears them.
func (g *Guard) TakeNotes() []string { n := g.Notes; g.Notes = nil; return n }

// ordinal words a count.
func ordinal(n int) string {
	switch n {
	case 1:
		return "first"
	case 2:
		return "second"
	case 3:
		return "third"
	}
	return fmt.Sprintf("%dth", n)
}

// QuoteList says a list of values plainly for a mind: each quoted, never a
// raw Go slice. One value is "a"; two are "a" or "b"; more are one of "a",
// "b" or "c".
func QuoteList(v []string) string {
	q := make([]string, len(v))
	for i, x := range v {
		q[i] = strconv.Quote(x)
	}
	switch len(q) {
	case 0:
		return ""
	case 1:
		return q[0]
	case 2:
		return q[0] + " or " + q[1]
	}
	return "one of " + strings.Join(q[:len(q)-1], ", ") + " or " + q[len(q)-1]
}

// RefusalText renders a refusal as the harness's own words: the real rule,
// what lifts it, what is valid, what is owed, and how many times this very
// call has met it.
func RefusalText(what string, r *Refusal) string {
	s := fmt.Sprintf("[beeKeeper] refused: %s. Rule %q: %s. It lifts when you %s.", what, r.Rule, r.Why, r.Lifts)
	if len(r.Valid) > 0 {
		s += " Valid: " + QuoteList(r.Valid) + "."
	}
	if len(r.Owed) > 0 {
		s += " Still owed:"
		for _, o := range r.Owed {
			s += "\n  - " + o
		}
	}
	if r.Count > 1 {
		s += fmt.Sprintf("\nThis is the %s time this very call has been refused by this rule.", ordinal(r.Count))
	}
	return s
}
