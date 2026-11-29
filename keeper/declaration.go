package keeper

import (
	"fmt"
	"sort"
	"strings"
)

// Declaration is the security declaration the gate writes before an
// important call (the design's section 15, the spec's field table), as
// keeper shows it to the owner. The spine owns the form and its digest;
// the runner's wire fills this from it. keeper only shows it, and fills
// none of it but the sources and the keeper's words, which ride on the
// call.
type Declaration struct {
	Call struct {
		Bee, Role, Task, Act string
		Args                 map[string]any
		Why                  string // the bee's own why: her claim, never the description of the act
	}
	Undo     string // how it is undone, or "" when it cannot be
	Undoable bool
	Touches  []string // the whole paths, addresses, devices and people it reaches
	Reach    []Reach
	Sources  map[string]string // for each argument: where its words came from
	Asked    struct {
		Door, By string
		Owner    bool
		Words    string // the keeper's words for the task
	}
	SoFar struct { // the task so far
		ReadOutside, TouchedPrivate, SentOut bool
		Counts                               map[string]int // against her bounds
		ReadFrom, Private, SentTo            []string       // what it read from outside, the private places it reached, where its sends went
	}
	Touch   []string // the kinds of high touch this act is
	Effects []string // what the act does (writes, reads-outside, sends ...)
	Signs   []Sign   // the suspicious signs found
	Warden  struct {
		Rules, RulesWhy string
		Model, ModelWhy string // Model "" when it could not be asked; ModelWhy says why
	}
	Needs struct {
		Tier string // free, warden, word, fingerprint, never
		Rule string // the one rule that set it
	}
	Digest string
}

// Reach is whether one target lies inside her card and her grant.
type Reach struct {
	Target string
	Inside bool
	Why    string
}

// Sign is one suspicious sign, by name, with what was found.
type Sign struct{ Name, Found string }

// Tier names, lowest first.
const (
	TierFree        = "free"
	TierWarden      = "warden"
	TierWord        = "word"
	TierFingerprint = "fingerprint"
	TierNever       = "never"
)

// Typed says whether a typed yes may answer d: never for the fingerprint
// tier (nothing satisfies it but the keeper's fingerprint over this very
// declaration), nor for never, nor for a tier not known.
func (d *Declaration) Typed() bool {
	if d == nil {
		return true // no declaration: the hold as today, answered by word
	}
	switch d.Needs.Tier {
	case TierFree, TierWarden, TierWord:
		return true
	}
	return false
}

// Waits says, for a person, what a declaration that a typed yes cannot
// answer waits for.
func (d *Declaration) Waits() string {
	switch d.Needs.Tier {
	case TierFingerprint:
		return "It waits for the keeper's fingerprint over this declaration (digest " + short(d.Digest) + "), on the phone's own screen. A typed yes is not taken for it, here or anywhere; it stays held until the fingerprint comes or the task ends."
	case TierNever:
		return "Code refuses it: no word lets it run."
	}
	return "Its tier (" + d.Needs.Tier + ") is not one this door knows, so it stays held: a typed yes is not taken for it."
}

func short(digest string) string {
	if len(digest) > 16 {
		return digest[:16] + "..."
	}
	if digest == "" {
		return "none given"
	}
	return digest
}

// DeclarationLines lays a declaration for the owner to read before her
// word, in the spec's order: what the act is and touches, whether it can
// be undone, each argument with where its words came from (outside words
// marked, inside the data marker), who asked, the task so far, the signs,
// the warden, and the tier with the one rule that set it. The bee's why
// comes last of the act's lines, marked as her claim.
func DeclarationLines(d *Declaration, owner string) string {
	var b strings.Builder
	line := func(f string, a ...any) { fmt.Fprintf(&b, f+"\n", a...) }
	line("== Security declaration (written by code) ==")
	who := d.Call.Bee
	if d.Call.Role != "" {
		who += ", " + d.Call.Role
	}
	line("The act:      %s, by %s, for task %s", d.Call.Act, nonEmpty(who, "a bee not named"), nonEmpty(d.Call.Task, "not named"))
	line("Effects:      %s", nonEmpty(strings.Join(d.Effects, "; "), "none declared"))
	if len(d.Touches) == 0 {
		line("It touches:   nothing named")
	} else {
		line("It touches:   %s", strings.Join(d.Touches, "; "))
	}
	for _, r := range d.Reach {
		in := "OUTSIDE her reach"
		if r.Inside {
			in = "inside her reach"
		}
		line("              %s: %s (%s)", r.Target, in, r.Why)
	}
	if d.Undoable {
		line("Undo:         can be undone: %s", nonEmpty(d.Undo, "the act says it can"))
	} else {
		line("Undo:         CANNOT be undone")
	}
	line("High touch:   %s", nonEmpty(strings.Join(d.Touch, ", "), "none"))
	line("Its words, and where each came from:")
	c := Call{Act: d.Call.Act, Args: d.Call.Args, Sources: d.Sources}
	line("%s", OriginLines(Origins(c, owner)))
	ask := "the door " + nonEmpty(d.Asked.Door, "not named")
	if d.Asked.By != "" {
		ask += ", " + d.Asked.By
	}
	if d.Asked.Owner {
		ask += " (the owner's)"
	} else {
		ask += " (NOT the owner's)"
	}
	line("Asked:        through %s", ask)
	if d.Asked.Words != "" {
		line("Your words for the task:\n%s", indentLines(d.Asked.Words, "    "))
	}
	var so []string
	if d.SoFar.ReadOutside {
		so = append(so, "read outside content")
	}
	if d.SoFar.TouchedPrivate {
		so = append(so, "touched private things")
	}
	if d.SoFar.SentOut {
		so = append(so, "sent something out")
	}
	keys := make([]string, 0, len(d.SoFar.Counts))
	for k := range d.SoFar.Counts {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		so = append(so, fmt.Sprintf("%s %d", k, d.SoFar.Counts[k]))
	}
	for _, l := range []struct {
		what string
		of   []string
	}{{"read from", d.SoFar.ReadFrom}, {"private places reached", d.SoFar.Private}, {"sent to", d.SoFar.SentTo}} {
		if len(l.of) > 0 {
			so = append(so, l.what+": "+strings.Join(l.of, ", "))
		}
	}
	line("Task so far:  %s", nonEmpty(strings.Join(so, "; "), "nothing counted"))
	if len(d.Signs) == 0 {
		line("Signs:        none found")
	} else {
		line("SUSPICIOUS SIGNS:")
		for _, s := range d.Signs {
			line("  - %s: %s", s.Name, s.Found)
		}
	}
	model := d.Warden.Model
	if model == "" {
		model = "not asked"
	}
	line("Warden:       rules %s (%s); model %s (%s)", nonEmpty(d.Warden.Rules, "none"), d.Warden.RulesWhy, model, d.Warden.ModelWhy)
	line("Needs:        %s, set by the rule %s", strings.ToUpper(nonEmpty(d.Needs.Tier, "not known")), nonEmpty(d.Needs.Rule, "not named"))
	if d.Call.Why != "" {
		line("The bee's own claim of why (hers, not checked, not a description of the act):\n%s", indentLines(dataText("the bee's claim", d.Call.Why), "    "))
	}
	line("Digest:       %s", nonEmpty(d.Digest, "none given"))
	return strings.TrimRight(b.String(), "\n")
}

func nonEmpty(s, or string) string {
	if strings.TrimSpace(s) == "" {
		return or
	}
	return s
}

func indentLines(s, by string) string {
	return by + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n"+by)
}
