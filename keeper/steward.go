package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"

	"github.com/CharlesMod/beekeeper/engine"
)

const stewardKit = `You are the steward of a bee. You work one agenda item at a time, by proposing acts.

` + marks + `

How the work goes:
- Each message gives you the board, computed by code from the world, the item you hold, what was done on it so far, and what your last acts returned. Answer with one act.
- You cannot end an item by saying so. Code ends it: an objective when a check of the world says its goal passed, failed or stalled; an item that asks for a proposal when the store accepts one, or after a few refused; a review when the store takes your review. The act "done" asks code to check; if the check does not back it, you are told what is still owed.
- An item that asks for a proposal is answered with "propose". A review is answered with "review": the current objectives to keep and to drop, any to add (each judged as a proposal), or no change.
- A refusal names the rule, what lifts it, and what is valid. Read it and change what you propose.
- Your pad ("note") keeps a short note for later. It is not checked by anyone.`

// Steward works agenda items. It asks only when the agenda hands it an
// item, never asks the model whether to wake, and gives each item a clean
// window.
type Steward struct {
	// Kit is the role's kit text, read once at start (LoadKit). When set it is
	// laid as the first of the system block, the same bytes every call, so the
	// engine's cache keeps it. Empty: the window is what it always was.
	Kit string
	// Cards is a folder of character cards, <safe name>.json each. An item
	// whose Subject names one has that card's voice laid right after the
	// kit, so a change of character changes only what follows the kit.
	Cards  string
	cards  cardCache
	Mind   *Mind
	Agenda Agenda
	Hands  Hands
	Memory Memory // may be nil
	Acts   []Act  // the world's acts offered; keeper adds its own
	// Checks are the world's checks a goal may name, laid in propose's own
	// declaration and in a check refusal, each with its params and words,
	// so a mind can pick one and fill it in before it is refused.
	Checks   []CheckLine
	Settings Settings
	Slot     int
	// Situation is the situation recall is asked for, most general first;
	// the item's goal is added after it.
	Situation []Field
	// OnStep, if set, is told each step in words, for a person to read.
	OnStep func(string)
	// Now stamps calls; nil is time.Now.
	Now func() time.Time
	// Shelf, if set, keeps clipped results whole.
	Shelf *Shelf
	// Door, if set, is Call.Asked on every act: the door whose words the
	// agenda's item came from, as the host knows it; AskedFor, the keeper's
	// own words that began it (Call.AskedFor), when the host has them.
	Door, AskedFor string
	// Judges are the judge roles she has, each settling a goal by one
	// question to a model (keeper.One): "eye" for the artist's look,
	// "reader" for the writer's. A proposal may name one in place of a
	// check. None: every goal names a check.
	Judges []string
	// Sources is where the text of the window last laid came from; every
	// call's Sources is worked out from it. A host making its own calls on
	// the item may ask it too.
	Sources Sources
	// ContextKey optionally sets X-Context-Key / X-Hive-Session on fast-tier
	// calls so KV prefix affinity stays pinned across steps and deep escalations.
	ContextKey string
	// Escalate configures code-gated System 1 -> System 2 surprisal escalation.
	Escalate EscalateConfig
	// DeepEngine, when set, handles System 2 ("deep") deliberation calls.
	// When nil and Escalate.Enabled is true, escalation routes through Mind.Engine
	// with Model=Escalate.DeepModel and an isolated ContextKey.
	DeepEngine engine.Engine
	// OnEscalate, if set, is notified after each System 2 deliberation call.
	OnEscalate func(EscalationEvent)

	acts     []Act
	tools    []engine.Tool
	guard    *Guard
	record   []string
	results  []string    // what the last answer's acts returned, laid in the next message
	from     []string    // where each of results came from (Sources)
	recalled []Recalled  // the recall rows laid in the window, each with its source
	answered Turn        // her last answer, laid as the next step's assistant turn
	noted    bool        // a note was taken and no act on the world since
	heard    string      // what the last hand's act gave from the world (worldText)
	read     [][2]string // every result on this item, with where it came from: an argument copied from any of them says so
	seq      int
}

// ItemEnd is how an item ended, as code says.
type ItemEnd struct {
	Item   Item
	Status string // why code says it is over
	Steps  int
	Away   *engine.Away // set when the mind was away and nothing was coming
}

func (s *Steward) say(f string, a ...any) {
	if s.OnStep != nil {
		s.OnStep(fmt.Sprintf(f, a...))
	}
}

func (s *Steward) now() time.Time {
	if s.Now != nil {
		return s.Now()
	}
	return time.Now()
}

func (s *Steward) setup() {
	if s.tools != nil {
		return
	}
	s.acts = append(append([]Act{}, s.Acts...),
		Act{Name: "done", Own: true, Says: "Ask code to check whether the item you hold is done. Code answers; your word does not end it.",
			Params: []Param{{Name: "why", Kind: "text", Says: "what you believe is now so", MaxLen: 300}}},
		Act{Name: "note", Own: true, Says: "Write a short note on your pad for later. It is kept unchecked.",
			Params: []Param{{Name: "text", Kind: "text", Says: "the note", Required: true, MaxLen: 600}}},
		Act{Name: "propose", Own: true, Says: "Propose a goal for an item that asks for one. Pick its check from the world's list by name; code refuses a check not on it and lists what is. A goal only a judge can settle names the judge instead.",
			Params: []Param{{Name: "says", Kind: "text", Says: "what the goal is, in words", Required: true, MaxLen: 200},
				{Name: "check", Kind: "text", Says: s.checkSays("the name of a check on the world's list"), Valid: s.checkNames},
				{Name: "params", Kind: "text", Says: "the check's params as name=value, comma separated, such as: path=/a/b.txt, text=the words"},
				{Name: "kind", Kind: "text", Says: "objective or idle"},
				{Name: "leans", Kind: "text", Says: "the world's values it leans on, each one a listed value, separated by commas or spaces (they order the agenda)"},
				{Name: "last", Kind: "bool", Says: "only on an item that asks for an order's objectives: false while parts of the order remain to propose; true, or left out, on its last part"}}},
		Act{Name: "review", Own: true, Says: "Answer a review of the whole board: the current objectives to keep and to drop, by id, and new objectives to add, each judged by the store as a proposal. Or say no change.",
			Params: []Param{{Name: "keep", Kind: "text", Says: "ids to keep, comma separated"},
				{Name: "drop", Kind: "text", Says: "ids to drop, comma separated"},
				{Name: "add", Kind: "objects", Says: "new objectives to add, each judged by the store as a proposal, in order",
					Items: []Param{{Name: "says", Kind: "text", Says: "the objective, in words", Required: true, MaxLen: 200},
						{Name: "check", Kind: "text", Says: s.checkSays("its check: the name of a check on the world's list"), Valid: s.checkNames},
						{Name: "params", Kind: "text", Says: "the check's params as name=value, comma separated"},
						{Name: "leans", Kind: "text", Says: "the world's values it leans on, comma separated"}}},
				{Name: "no_change", Kind: "bool", Says: "true: the board stands as it is"}}},
	)
	// judge is offered only when she has judges: in place of a check, one
	// of them (code holds a goal to one of the two).
	for i, a := range s.acts {
		if !a.Own || (a.Name != "propose" && a.Name != "review") {
			continue
		}
		if len(s.Judges) == 0 {
			if a.Name == "propose" {
				a.Says = strings.TrimSuffix(a.Says, " A goal only a judge can settle names the judge instead.")
			}
			s.acts[i] = a
			continue
		}
		j := Param{Name: "judge", Kind: "text", Says: "in place of a check, only where no check can tell: one of her judges, " + QuoteList(s.Judges) + "; leave it out when you name a check"}
		if a.Name == "propose" {
			a.Params = append(append(append([]Param{}, a.Params[:2]...), j), a.Params[2:]...)
		} else {
			ps := append([]Param{}, a.Params...)
			for k := range ps {
				if ps[k].Name == "add" {
					ps[k].Items = append(append(append([]Param{}, ps[k].Items[:2]...), j), ps[k].Items[2:]...)
				}
			}
			a.Params = ps
		}
		s.acts[i] = a
	}
	// An act that has checks on the world's list fitting it is offered
	// "expect": the check the model predicts the act will make hold.
	for i, a := range s.acts {
		if len(a.Expects) == 0 || a.Own {
			continue
		}
		var names []string
		for _, e := range a.Expects {
			names = append(names, e.Check)
		}
		a.Params = append(append([]Param{}, a.Params...),
			Param{Name: "expect", Kind: "text", Says: "what you expect this act to make hold: a check named for it in the item's notes; leave it out if none fits", Valid: func() []string { return names }},
			Param{Name: "expect_params", Kind: "text", Says: "that check's params as name=value, comma separated"})
		s.acts[i] = a
	}
	for _, a := range s.acts {
		s.tools = append(s.tools, a.Tool())
	}
	s.guard = NewGuard(s.Settings)
}

// over asks the store whether the item is over.
func (s *Steward) over(it Item, end *ItemEnd) bool {
	if done, why := s.Agenda.ItemEnd(it.ID); done {
		end.Status = why
		s.say("item %s ended: code says %s", it.ID, why)
		return true
	}
	return false
}

// Work takes items from the agenda and works each until code ends it, up
// to max items (0 is no bound) or until ctx ends.
func (s *Steward) Work(ctx context.Context, max int) ([]ItemEnd, error) {
	var out []ItemEnd
	for n := 0; max == 0 || n < max; n++ {
		it, err := s.Agenda.Next()
		if err != nil {
			return out, err
		}
		end, err := s.WorkItem(ctx, it)
		out = append(out, end)
		if err != nil || end.Away != nil || ctx.Err() != nil || it.Kind == "rest" {
			return out, err
		}
	}
	return out, nil
}

// WorkItem works one item until code ends it. Its window is one stable
// prefix (the kit and the item, with its recall) and one last message, built
// afresh at every step from the board and the record of what was done on
// this item. Nothing above the last message changes while the item is
// worked, so every step after the first reads the prefix from the cache.
func (s *Steward) WorkItem(ctx context.Context, it Item) (ItemEnd, error) {
	s.setup()
	s.record, s.results, s.from, s.read = nil, nil, nil, nil
	end := ItemEnd{Item: it}
	if it.Kind == "rest" {
		end.Status = "nothing to do: " + it.Says
		s.say("item %s: %s; the mind is not asked", it.ID, it.Says)
		return end, nil
	}
	if s.over(it, &end) {
		return end, nil
	}
	w := s.cleanWindow(it)
	s.noted = false
	s.say("item %s taken (%s): %s; a clean window", it.ID, it.Tier, it.Says)
	steps := 0
	var feedback []string
	obs := &stewardSurprisal{}
	for ctx.Err() == nil {
		steps++
		end.Steps = steps
		board, err := s.Agenda.Wake()
		if err != nil {
			return end, err
		}
		s.lay(w, it, board, feedback)
		feedback = nil
		// Not passed on as it comes: the steward's answer is one required
		// call, read whole once made, and no person reads it as it is made
		// (the call to the mind still streams).
		rep, err := s.Mind.ask(ctx, "steward", it.ID, steps, engine.Request{Messages: w.Messages(), Tools: s.toolsFor(it),
			ToolChoice: "required", Sampler: "structured", MaxTokens: s.Settings.ReplyTokens, Slot: s.Slot, ContextKey: s.ContextKey}, nil)
		if err != nil {
			if a, ok := err.(*engine.Away); ok {
				end.Away = a
				return end, nil
			}
			return end, err
		}
		ans := Read(rep, s.acts, s.Settings)
		s.answered = Turn{Role: "assistant", Text: ans.Text, Calls: callsOf(ans)}
		if len(s.answered.Calls) > 0 {
			s.answered.Text = ""
		}
		fresh := false
		s.results, s.from = nil, nil
		if len(ans.Proposals) == 0 {
			r := &Refusal{Rule: "words", Why: "an answer in words does not end an item; only code's check does",
				Lifts: "propose an act, or ask code to check with done", Owed: s.owed(it)}
			feedback = append(feedback, RefusalText("a plain answer", r))
			s.record = append(s.record, "an answer in words -> refused by rule words")
			s.say("model answered in words: refused, owed %v", r.Owed)
		}
		for _, p := range ans.Proposals {
			res, stop, again := s.one(ctx, it, p, obs)
			s.results = append(s.results, fmt.Sprintf("[beeKeeper] %s:\n%s", p.Signature(), res.Text))
			s.from = append(s.from, readFrom(Call{Act: p.Act, Args: p.Args}))
			s.read = append(s.read, [2]string{readFrom(Call{Act: p.Act, Args: p.Args}), resultText(Call{Act: p.Act, Args: p.Args}, s.heard)})
			if again {
				fresh = true
			}
			if stop {
				break
			}
		}
		if s.over(it, &end) {
			return end, nil
		}
		// Code-gated surprisal escalation: recruit deep deliberation for ONE
		// bounded step on code-observed verification failure or stall, keeping
		// fast's KV prefix and ContextKey untouched.
		if ok, reason := ShouldEscalate(s.Escalate, EscalationSignals{
			StallCount:        obs.stallCount,
			VerifyFailedCount: obs.verifyFailed,
			PriorEscalations:  obs.priorEscalations,
		}); ok {
			deepEng := s.DeepEngine
			if deepEng == nil && s.Mind != nil {
				deepEng = s.Mind.Engine
			}
			deepKey := DeepContextKey(s.ContextKey, it.ID, obs.priorEscalations+1)
			pktIn := PacketInput{
				Bee:            s.beeName(),
				Reason:         reason,
				Goal:           it.Says,
				WorldPicture:   board.Text,
				FailedAttempts: obs.failedAttempts,
				Constraints:    s.owed(it),
			}
			delib, pkt, derr := Deliberate(ctx, deepEng, s.Escalate, deepKey, pktIn)
			if s.OnEscalate != nil {
				s.OnEscalate(EscalationEvent{
					Reason:       reason,
					Model:        s.Escalate.Normalized().DeepModel,
					ContextKey:   deepKey,
					Packet:       pkt,
					Deliberation: delib,
					Err:          derr,
				})
			}
			if derr == nil {
				obs.priorEscalations++
				obs.verifyFailed = 0
				obs.stallCount = 0
				s.guard.Reset()
				feedback = append(feedback, delib.FormatGuidance())
				s.say("surprisal escalation (%s) -> deep guidance from %s", reason, delib.Model)
			} else {
				s.say("surprisal escalation (%s) skipped: %v", reason, derr)
			}
		}
		// Events come first, taken at a step boundary: an event that came
		// while this item was worked ends the step here, and the item comes
		// back when the agenda hands it on again.
		if it.Tier != "event" {
			if n := s.Agenda.Peek(); n.Tier == "event" && n.ID != it.ID {
				end.Status = "an event is taken at this step boundary: " + n.Says
				s.say("item %s set down at a step boundary: an event waits (%s)", it.ID, n.Says)
				return end, nil
			}
		}
		if fresh || steps%s.Settings.MaxSteps == 0 {
			if err := s.Agenda.Pass(); err != nil {
				return end, err
			}
			if s.over(it, &end) {
				return end, nil
			}
			s.guard.Reset()
			feedback = append(feedback, "[beeKeeper] The same act kept coming back: one pass on this item was ended on the store, and every act is offered again. What was done is in the record below.")
			s.say("loop control: one pass ended on the store; withdrawn acts offered again")
		}
	}
	return end, ctx.Err()
}

func (s *Steward) next() int { s.seq++; return s.seq }

// toolsFor is what she is offered on an item: on an objective, her acts
// work it, so propose is not offered (a goal is proposed on an item that
// asks for one).
func (s *Steward) toolsFor(it Item) []engine.Tool {
	if it.Kind != "objective" {
		return s.tools
	}
	var out []engine.Tool
	for _, t := range s.tools {
		if t.Function.Name != "propose" {
			out = append(out, t)
		}
	}
	return out
}

func (s *Steward) judges() []string { return s.Judges }

// CheckLine is one check on the world's list: its name, its params, and its
// words with {param} holes.
type CheckLine struct {
	Name   string
	Params []string
	Says   string
}

// Line is the check as a mind reads it: file_holds(path, text): {path} holds {text}.
func (c CheckLine) Line() string {
	return c.Name + "(" + strings.Join(c.Params, ", ") + "): " + c.Says
}

func (s *Steward) checkNames() []string {
	var out []string
	for _, c := range s.Checks {
		out = append(out, c.Name)
	}
	return out
}

// line is a check as a mind reads it here: a param named act is shown
// with the acts offered in this window, the only ones it can name.
func (s *Steward) line(c CheckLine) string {
	l := c.Line()
	for _, p := range c.Params {
		if p != "act" {
			continue
		}
		var acts []string
		for _, a := range s.Acts {
			acts = append(acts, a.Name)
		}
		if len(acts) > 0 {
			l += " (act is one of the acts offered: " + strings.Join(acts, ", ") + "; for example act=" + acts[0] + ")"
		}
	}
	return l
}

// checkSays is propose's check param in words, with the world's list.
func (s *Steward) checkSays(lead string) string {
	if len(s.Checks) == 0 {
		return lead
	}
	var ls []string
	for _, c := range s.Checks {
		ls = append(ls, s.line(c))
	}
	return lead + ", the name alone (such as " + s.Checks[0].Name + "); one of: " + strings.Join(ls, "; ") + ". Its params go in params, by these names, never inside the name"
}

// checkName reads a check named with its own signature, "file_holds(path,
// text)", as its name, when the name before "(" is on the world's list;
// anything else is left as it was given.
func (s *Steward) checkName(c string) string {
	n, _, ok := strings.Cut(c, "(")
	if !ok {
		return c
	}
	n = strings.TrimSpace(n)
	for _, k := range s.Checks {
		if k.Name == n {
			return n
		}
	}
	return c
}

// checkLines puts each valid check's params and words in a check refusal.
func (s *Steward) checkLines(r *Refusal, props ...Proposal) *Refusal {
	if r == nil || r.Rule != "check" || len(s.Checks) == 0 {
		return r
	}
	by := map[string]CheckLine{}
	for _, c := range s.Checks {
		by[c.Name] = c
	}
	x := *r
	// say which params the named check wants and the proposal left out, in
	// the words the mind reads next step (and the log shows)
	for _, p := range props {
		c, ok := by[p.Check]
		if !ok {
			continue
		}
		var missing []string
		for _, n := range c.Params {
			if _, has := p.Args[n]; !has && n != "act" {
				missing = append(missing, n)
			}
		}
		if len(missing) > 0 {
			var got []string
			for k := range p.Args {
				got = append(got, k)
			}
			sort.Strings(got)
			x.Why += fmt.Sprintf("; check %s wants params %s, and params gave %s: missing %s", c.Name, QuoteList(c.Params), QuoteList(got), QuoteList(missing))
			x.Lifts = "give params as name=value for each of: " + QuoteList(c.Params)
			break
		}
	}
	if strings.Contains(r.Why, "is not on this world's list") {
		x.Lifts += " (name only, e.g. " + s.Checks[0].Name + "; params separately)"
	}
	x.Valid = nil
	for _, v := range r.Valid {
		if c, ok := by[v]; ok {
			x.Valid = append(x.Valid, s.line(c))
		} else {
			x.Valid = append(x.Valid, v)
		}
	}
	return &x
}

// settledBy refuses a proposal that names no way to be settled, or two,
// or a judge she has not: a goal is settled by a check on the world's
// list or by one of her judges, one of the two.
// strayJudge drops a judge that is not one of hers from a proposal that
// names a check: the check settles it. It says so, for the receipt.
func (s *Steward) strayJudge(p *Proposal) string {
	if p.Check == "" || p.Judge == "" || slices.Contains(s.Judges, p.Judge) {
		return ""
	}
	j := p.Judge
	p.Judge = ""
	return fmt.Sprintf(" Its judge %q was let be: it is not one of her judges, and the check %s settles it.", j, p.Check)
}

func (s *Steward) settledBy(p Proposal) *Refusal {
	switch {
	case p.Check != "" && p.Judge != "":
		return &Refusal{Rule: "settled", Why: "a goal names a check or a judge, not both", Lifts: "drop one of the two", Count: 1}
	case p.Check == "" && p.Judge == "":
		why := "a goal names how it is settled: a check from the world's list, or a judge"
		if names := s.checkNames(); len(names) > 0 {
			why += ". The checks are " + QuoteList(names)
		}
		lifts := "name a check from the world's list in check"
		if len(s.Judges) > 0 {
			lifts += ", or a judge in judge (" + QuoteList(s.Judges) + ") where only looking or reading can tell"
		}
		return &Refusal{Rule: "settled", Why: why, Lifts: lifts, Count: 1, Valid: s.Judges}
	case p.Judge != "" && !slices.Contains(s.Judges, p.Judge):
		return &Refusal{Rule: "settled", Why: p.Judge + " is not one of her judges", Lifts: "name one of hers", Count: 1, Valid: s.Judges}
	}
	return nil
}

// itemFrom is the source the store carried for an item's words, or "".
func (s *Steward) itemFrom(it Item) string { return it.From }

func (s *Steward) owed(it Item) []string { return s.Agenda.Owed(it.ID) }

func (s *Steward) cleanWindow(it Item) *Window {
	mid := fmt.Sprintf("[beeKeeper] The item you hold: %s (%s, %s).", it.Says, it.ID, it.Tier)
	var ex []string
	for _, a := range s.acts {
		for _, e := range a.Expects {
			ex = append(ex, fmt.Sprintf("  - %s: expect=%s (%s), expect_params %s", a.Name, e.Check, e.Says, strings.Join(e.Params, ", ")))
		}
	}
	if len(ex) > 0 {
		mid += "\n[beeKeeper] Checks you may expect of an act (give one in \"expect\" where it fits; code runs it at the next reading of what it reads):\n" + strings.Join(ex, "\n")
	}
	s.recalled = nil
	if s.Memory != nil {
		sit := append(append([]Field{}, s.Situation...), Field{"objective", it.Goal})
		s.recalled = s.Memory.Recall(sit, it.Goal)
		if r := recallLines(s.recalled); r != "" {
			mid += "\n" + r
		}
	}
	top := stewardKit
	if v := s.voiceOf(it); v != "" {
		top = v + "\n\n" + top
	}
	if s.Kit != "" {
		top = s.Kit + "\n\n" + top
	}
	return &Window{Top: top, Middle: mid}
}

// Window is the messages the model is shown for an item: the system block,
// then the item's opening message.
func (s *Steward) Window(it Item) []engine.Message { return s.cleanWindow(it).Messages() }

// lay builds the one last message: the board, the record of what was done
// on this item, what the last acts returned, what is owed, what loop
// control says, and the question, last. It replaces the last message of the
// step before; the prefix above it never changes.
func (s *Steward) lay(w *Window, it Item, b Board, feedback []string) {
	// The window grows at its end: the step before, her answer, and this
	// step's message after it, every earlier turn as it was laid, so the
	// engine reads all but this message from its cache. The record is then
	// in the turns themselves. Past keptChars (a size, not a clock) the
	// window starts afresh with this one message, the record laid in it.
	grow := w.Results != ResultsAsTool && len(w.Turns) > 0 && s.answered.Role != "" && windowChars(w) < keptChars
	var x strings.Builder
	x.WriteString("[beeKeeper] The board, computed now from the world:\n")
	x.WriteString(strings.TrimRight(b.Text, "\n"))
	if len(s.record) > 0 && !grow {
		x.WriteString("\n[beeKeeper] Done on this item so far (from the record):")
		rec := s.record
		if len(rec) > 30 {
			fmt.Fprintf(&x, "\n  - (%d earlier acts are in the record)", len(rec)-29)
			rec = rec[len(rec)-29:]
		}
		for _, r := range rec {
			x.WriteString("\n  - " + r)
		}
	}
	if len(s.results) > 0 {
		x.WriteString("\n[beeKeeper] What your last acts returned:\n" + strings.Join(s.results, "\n"))
	}
	for _, f := range append(feedback, s.guard.TakeNotes()...) {
		x.WriteString("\n" + f)
	}
	q := fmt.Sprintf("[beeKeeper] You hold: %s. What is your next act?", it.Says)
	if grow {
		a := s.answered
		a.Seq = s.next()
		w.Turns = append(w.Turns, a, Turn{Seq: s.next(), Role: "user", Text: q, Extra: x.String()})
	} else {
		w.Turns = []Turn{{Seq: s.next(), Role: "user", Text: q, Extra: x.String()}}
	}
	w.Kept = w.Results != ResultsAsTool
	s.answered = Turn{}
	// Where the text now in the window came from, for the next calls'
	// Sources: the board and the item are the world's, as code computed
	// them; the record and the results, what the hands gave.
	// The board, the agenda and recall are not sources (the spec's
	// refinement 14): each is laid with the source the store carried for
	// it (Through), or its label alone, which the gate reads by the order
	// the task serves. Each recall row carries its own. The rest of the
	// middle band is her card and her acts' declarations.
	s.Sources.Reset()
	s.Sources.Run = s.Settings.SourceRun
	from := s.itemFrom(it)
	bfrom := b.From
	if bfrom == "" {
		bfrom = from
	}
	s.Sources.Read("card", w.Middle)
	for _, r := range s.recalled {
		s.Sources.Read(Through("recall", RecallFrom(r)), r.Text)
	}
	s.Sources.Read(Through("board", bfrom), b.Text)
	s.Sources.Read(Through("agenda", from), it.Says)
	s.Sources.Read("record", strings.Join(s.record, "\n"))
	for _, r := range s.read { // every result on this item, not only those in view
		s.Sources.Read(r[0], r[1])
	}
}

// keptChars is how large a kept window may grow before an item's window
// starts afresh (about 12,000 tokens).
const keptChars = 48000

func windowChars(w *Window) int {
	n := len(w.Top) + len(w.Middle)
	for _, t := range w.Turns {
		n += len(t.Text) + len(t.Extra)
		for _, c := range t.Calls {
			n += len(c.Function.Arguments) + len(c.Function.Name)
		}
	}
	return n
}

func callsOf(a Answer) []engine.ToolCall {
	var out []engine.ToolCall
	for _, p := range a.Proposals {
		var c engine.ToolCall
		c.ID, c.Type = p.CallID, "function"
		c.Function.Name = p.Act
		b, _ := json.Marshal(p.Args)
		if p.Args == nil {
			b = []byte("{}")
		}
		c.Function.Arguments = string(b)
		out = append(out, c)
	}
	return out
}

type stewardSurprisal struct {
	verifyFailed     int
	stallCount       int
	priorEscalations int
	failedAttempts   []FailedAttempt
}

func (s *Steward) beeName() string {
	for _, f := range s.Situation {
		if f.Name == "bee" && strings.TrimSpace(f.Value) != "" {
			return f.Value
		}
	}
	return "steward"
}

// one handles one proposal: it is checked, guarded, and done through the
// gate or by keeper's own act. It returns the tool turn, whether to stop
// this answer's acts, and whether the window must start afresh.
func (s *Steward) one(ctx context.Context, it Item, p Proposed, obs *stewardSurprisal) (Turn, bool, bool) {
	t := Turn{Seq: s.next(), Role: "tool", CallID: p.CallID, Act: p.Act}
	s.heard = "" // what a hand gives from the world, if this is a hand's act
	refuse := func(what string, r *Refusal) (Turn, bool, bool) {
		s.guard.Refused(p, r)
		if obs != nil && r.Count >= 2 {
			obs.stallCount++
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: "refused:" + r.Rule,
				Receipt: r.Why,
			})
		}
		t.Text = RefusalText(what, r)
		t.Stub = fmt.Sprintf("[beeKeeper] earlier: %s -> refused (%s)", p.Signature(), r.Rule)
		s.record = append(s.record, fmt.Sprintf("%s -> refused by rule %s", p.Signature(), r.Rule))
		s.say("proposed %s: refused (%s: %s), count %d", p.Signature(), r.Rule, r.Why, r.Count)
		return t, false, false
	}
	if p.Refused != nil {
		return refuse(p.Act, p.Refused)
	}
	if p.Repaired != "" {
		s.say("repair pass on %s: %s", p.Act, p.Repaired)
	}
	switch s.guard.See(p) {
	case Afresh:
		if obs != nil {
			obs.stallCount++
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: "stall/afresh",
				Receipt: p.Act + " was proposed repeatedly while withdrawn",
			})
		}
		t.Text = "[beeKeeper] " + p.Act + " is withdrawn; the window starts afresh."
		t.Stub = t.Text
		s.say("proposed %s again while withdrawn: the window starts afresh", p.Signature())
		return t, true, true
	case Withhold:
		if obs != nil {
			obs.stallCount++
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: "stall/withdrawn",
				Receipt: p.Act + " was withdrawn after repeated identical proposals",
			})
		}
		r := &Refusal{Rule: "withdrawn", Why: p.Act + " is withdrawn from this window after repeats",
			Lifts: "do something else; it comes back in a clean window", Count: 1}
		s.say("proposed %s a third time: the act is withdrawn", p.Signature())
		return refuse(p.Act, r)
	case Nudged:
		if obs != nil {
			obs.stallCount++
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: "stall/repeat",
				Receipt: "repeated identical proposal " + p.Signature(),
			})
		}
		s.say("proposed %s again: nudged", p.Signature())
	}
	switch p.Act {
	case "done":
		if done, why := s.Agenda.ItemEnd(it.ID); done {
			t.Text = "[beeKeeper] Code says " + it.ID + " is over: " + why + "."
			t.Stub = t.Text
			return t, true, false
		}
		st := StatusOwed
		if it.Goal != "" {
			st = s.Agenda.Status(it.Goal)
		}
		owed := s.owed(it)
		return refuse("done", &Refusal{Rule: "not-done", Why: fmt.Sprintf("code has not ended %s: it is %s", it.ID, st),
			Lifts: "change the world so the check holds", Owed: owed, Count: 1})
	case "note":
		text, _ := p.Args["text"].(string)
		if s.noted {
			// A note, then reads and notes and no act on the world: what she
			// said she would do, she does.
			return refuse("note", &Refusal{Rule: "noted", Why: "you have noted what you will do, and done nothing on the world since",
				Lifts: "do what the note says, with an act that changes the world", Count: 1, Owed: s.owed(it)})
		}
		s.noted = true
		if s.Memory != nil {
			if _, err := s.Memory.Note(text, append(append([]Field{}, s.Situation...), Field{"objective", it.Goal})); err != nil {
				return refuse("note", &Refusal{Rule: "memory", Why: err.Error(), Lifts: "a shorter note", Count: 1})
			}
		}
		t.Text = "[beeKeeper] noted on the pad, unchecked."
		t.Stub = t.Text
		s.record = append(s.record, "note -> kept on the pad")
		return t, false, false
	case "propose":
		pr := Proposal{Kind: str(p.Args["kind"], "objective"), Says: str(p.Args["says"], ""), Check: s.checkName(str(p.Args["check"], "")),
			Args: kv(str(p.Args["params"], "")), Order: orderOf(it), Leans: idsOf(p.Args["leans"]), Judge: str(p.Args["judge"], "")}
		// Unsaid is the last part (a mind that never says it ends the ask as
		// before); false is what she says on purpose while parts remain.
		last := p.Args["last"] != false && str(p.Args["last"], "") != "false"
		pr.Last = &last
		ignored := s.strayJudge(&pr)
		if r := s.settledBy(pr); r != nil {
			return refuse("propose", r)
		}
		g, ref, err := s.Agenda.Propose(pr)
		if err != nil {
			return refuse("propose", &Refusal{Rule: "store", Why: err.Error(), Lifts: "try again", Count: 1})
		}
		if ref != nil {
			return refuse("propose", s.checkLines(ref, pr))
		}
		t.Text = "[beeKeeper] the store accepted the proposal as goal " + g + "." + ignored
		t.Stub = t.Text
		s.record = append(s.record, p.Signature()+" -> accepted as "+g)
		return t, true, false
	case "review":
		rv := Review{Keep: ids(str(p.Args["keep"], "")), Drop: ids(str(p.Args["drop"], ""))}
		rv.NoChange, _ = p.Args["no_change"].(bool)
		adds, _ := p.Args["add"].([]map[string]any)
		for _, a := range adds {
			add := Proposal{Kind: "objective", Says: str(a["says"], ""), Check: s.checkName(str(a["check"], "")), Args: kv(str(a["params"], "")), Leans: idsOf(a["leans"]), Judge: str(a["judge"], "")}
			s.strayJudge(&add)
			if r := s.settledBy(add); r != nil {
				return refuse("review", r)
			}
			rv.Add = append(rv.Add, add)
		}
		added, ref, err := s.Agenda.Review(rv)
		if err != nil {
			return refuse("review", &Refusal{Rule: "store", Why: err.Error(), Lifts: "try again", Count: 1})
		}
		if ref != nil {
			return refuse("review", s.checkLines(ref, rv.Add...))
		}
		t.Text = "[beeKeeper] the store took the review."
		for _, a := range added {
			t.Text += "\n[beeKeeper] add: " + a
		}
		t.Stub = "[beeKeeper] earlier: the review was taken"
		s.record = append(s.record, p.Signature()+" -> taken")
		return t, true, false
	}
	act, _ := find(s.acts, p.Act)
	args := p.Args
	var expect *Check
	if e := str(args["expect"], ""); e != "" {
		expect = &Check{Kind: e, Args: kv(str(args["expect_params"], ""))}
		// A param the check wants and expect_params left out is the act's own
		// argument of that name, when it has one.
		for _, x := range act.Expects {
			if x.Check != e {
				continue
			}
			for _, n := range x.Params {
				if v, ok := args[n]; ok && expect.Args[n] == "" {
					if expect.Args == nil {
						expect.Args = map[string]string{}
					}
					expect.Args[n] = fmt.Sprint(v)
				}
			}
		}
	}
	if _, ok := args["expect"]; ok || args["expect_params"] != nil {
		args = map[string]any{}
		for k, v := range p.Args {
			if k != "expect" && k != "expect_params" {
				args[k] = v
			}
		}
	}
	call := Call{ID: fmt.Sprintf("%s-%d", it.ID, t.Seq), Item: it.Goal, Order: it.Order, Act: p.Act, Realm: act.Realm, Args: args, Why: it.Says, Expect: expect,
		Asked: s.Door, AskedFor: s.AskedFor, Sources: s.Sources.Of(args)}
	// The order for a mind's act: what she proposes, with what she expects,
	// goes to the goal store first, which logs the prediction; then through
	// the gate. The call's expect is the same check as the record's.
	if expect != nil {
		if ref, err := s.Agenda.ProposeAct(call); err != nil || ref != nil {
			if ref == nil {
				ref = &Refusal{Rule: "store", Why: err.Error(), Lifts: "try again", Count: 1}
			}
			return refuse(p.Act, ref)
		}
		s.say("prediction logged with the store: %s expects %s %v", p.Act, expect.Kind, expect.Args)
	}
	for _, a := range s.acts {
		if a.Name == p.Act && !a.Reads {
			s.noted = false // an act on the world since her note
		}
	}
	r := s.Hands.Act(ctx, call)
	if r.At.IsZero() {
		r.At = s.now()
	}
	filled, err := s.Agenda.Receipt(r)
	if err != nil {
		s.say("the store did not take the receipt: %v", err)
	}
	if filled != nil {
		r.Refusal = filled
	}
	if r.Refusal != nil {
		s.guard.Refused(p, r.Refusal)
	}
	if obs != nil {
		verify := isVerifyAct(p.Act) || call.Expect != nil
		failed := r.Outcome == "failed" || r.Exit != 0
		switch {
		case verify && failed:
			obs.verifyFailed++
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: r.Outcome,
				Receipt: receiptSummary(r),
			})
		case verify && r.Worked() && r.Exit == 0:
			obs.verifyFailed = 0
			obs.stallCount = 0
		case failed:
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: r.Outcome,
				Receipt: receiptSummary(r),
			})
			obs.stallCount++
		case r.Refusal != nil:
			obs.failedAttempts = append(obs.failedAttempts, FailedAttempt{
				Act:     p.Act,
				Args:    p.Signature(),
				Outcome: "refused:" + r.Refusal.Rule,
				Receipt: receiptSummary(r),
			})
			if r.Refusal.Count >= 2 {
				obs.stallCount++
			}
		case r.Worked() && !act.Reads:
			obs.stallCount = 0
		}
	}
	body := receiptText(r)
	s.heard = worldText(r)
	where := ""
	if len(body) > s.Settings.ClipBytes {
		where = s.shelfKeep(p.Act, body)
		body, _ = Clip(body, s.Settings.ClipBytes, s.Settings.PreviewBytes, where)
	}
	t.Text = body
	t.Stub = stubOf(p.Signature(), r, len(r.Said), where)
	line := fmt.Sprintf("%s -> %s", p.Signature(), r.Outcome)
	if r.Said != "" {
		line += ": " + firstLine(r.Said)
	}
	s.record = append(s.record, line)
	s.say("act %s through the gate: %s (%s)", p.Signature(), r.Outcome, firstLine(r.Said))
	return t, false, false
}

func (s *Steward) shelfKeep(name, text string) string {
	if s.Shelf == nil {
		return "(not kept)"
	}
	return s.Shelf.Keep(name, text)
}

func orderOf(it Item) string { return it.Order }

// idsOf reads a list of ids a mind may give as a JSON array or as text
// separated by commas or spaces; each item stands alone.
func idsOf(v any) []string {
	switch x := v.(type) {
	case []any:
		var out []string
		for _, e := range x {
			out = append(out, idsOf(e)...)
		}
		return out
	case []string:
		var out []string
		for _, e := range x {
			out = append(out, idsOf(e)...)
		}
		return out
	case string:
		// A list sent to a text param arrives written as JSON text.
		if t := strings.TrimSpace(x); strings.HasPrefix(t, "[") {
			var l []any
			if json.Unmarshal([]byte(t), &l) == nil {
				return idsOf(l)
			}
		}
		var out []string
		for _, f := range strings.FieldsFunc(x, func(r rune) bool { return r == ',' || unicode.IsSpace(r) }) {
			if f = strings.Trim(f, `"'`); f != "" {
				out = append(out, f)
			}
		}
		return out
	}
	return nil
}

func ids(s string) []string {
	var out []string
	for _, x := range strings.Split(s, ",") {
		if x = strings.TrimSpace(x); x != "" {
			out = append(out, x)
		}
	}
	return out
}

func str(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func kv(s string) map[string]string {
	out := map[string]string{}
	last := ""
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		switch {
		case ok && !strings.Contains(strings.TrimSpace(k), " "):
			last = strings.TrimSpace(k)
			out[last] = strings.TrimSpace(v)
		case last != "":
			// a comma inside a value: "text=bins, then milk"
			out[last] += "," + part
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
