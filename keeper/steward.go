package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

const stewardKit = `You are the steward of a bee. You work one agenda item at a time, by proposing acts.

` + marks + `

How the work goes:
- Each message gives you the board, computed by code from the world, and the item you hold. Answer with one act.
- You cannot end an item by saying so. Code ends it when a check of the world says its goal passed, failed or stalled. The act "done" asks code to check; if the check does not back it, you are told what is still owed.
- A refusal names the rule, what lifts it, and what is valid. Read it and change what you propose.
- Your pad ("note") keeps a short note for later. It is not checked by anyone.`

// Steward works agenda items. It asks only when the agenda hands it an
// item, never asks the model whether to wake, and gives each item a clean
// window.
type Steward struct {
	Mind     *Mind
	Agenda   Agenda
	Hands    Hands
	Memory   Memory // may be nil
	Acts     []Act  // the world's acts offered; keeper adds its own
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

	acts     []Act
	tools    []engine.Tool
	guard    *Guard
	record   []string
	seq      int
	accepted string
}

// ItemEnd is how an item ended, as code says.
type ItemEnd struct {
	Item   Item
	Status string // the goal's status at the end, or "accepted" / "passed" for an item with no goal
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
			Params: []Param{{Name: "text", Kind: "text", Says: "the note", Required: true, MaxLen: 240}}},
		Act{Name: "propose", Own: true, Says: "Propose a goal for an item that asks for one. Pick its check from the world's list by name; code refuses a check not on it and lists what is.",
			Params: []Param{{Name: "says", Kind: "text", Says: "what the goal is, in words", Required: true, MaxLen: 200},
				{Name: "check", Kind: "text", Says: "the name of a check on the world's list", Required: true},
				{Name: "params", Kind: "text", Says: "the check's params as name=value, comma separated"},
				{Name: "kind", Kind: "text", Says: "objective or idle"}}},
	)
	for _, a := range s.acts {
		s.tools = append(s.tools, a.Tool())
	}
	s.guard = NewGuard(s.Settings)
}

func ended(status string) bool {
	switch status {
	case StatusBacked, StatusFailed, StatusNoAttempt, StatusStalled:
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
		if err != nil || end.Away != nil || ctx.Err() != nil {
			return out, err
		}
	}
	return out, nil
}

// WorkItem works one item, in a clean window, until code ends it.
func (s *Steward) WorkItem(ctx context.Context, it Item) (ItemEnd, error) {
	s.setup()
	s.record = nil
	end := ItemEnd{Item: it}
	if it.Goal != "" && ended(s.Agenda.Status(it.Goal)) {
		end.Status = s.Agenda.Status(it.Goal)
		return end, nil
	}
	w := s.cleanWindow(it)
	s.say("item %s taken (%s): %s; a clean window", it.ID, it.Tier, it.Says)
	steps := 0
	var feedback []string
	for ctx.Err() == nil {
		steps++
		end.Steps = steps
		board, err := s.Agenda.Wake()
		if err != nil {
			return end, err
		}
		s.lay(w, it, board, feedback)
		feedback = nil
		budget := BudgetFor(s.Mind.Engine.Share().Context, w.Fixed(&s.Mind.Meter, s.tools), s.Settings)
		if s.Mind.Meter.Tokens(w.Messages(), s.tools) > budget.High {
			n := w.clearOld(&s.Mind.Meter, budget.Tail)
			s.say("window past its high mark: %d old results cleared to one-line stubs", n)
		}
		rep, err := s.Mind.ask(ctx, "steward", it.ID, steps, engine.Request{Messages: w.Messages(), Tools: s.tools,
			ToolChoice: "required", Sampler: "structured", MaxTokens: s.Settings.ReplyTokens, Slot: s.Slot}, nil)
		if err != nil {
			if a, ok := err.(*engine.Away); ok {
				end.Away = a
				return end, nil
			}
			return end, err
		}
		ans := Read(rep, s.acts)
		fresh := false
		if len(ans.Proposals) == 0 {
			w.Turns = append(w.Turns, Turn{Seq: s.next(), Role: "assistant", Text: rep.Content})
			r := &Refusal{Rule: "words", Why: "an answer in words does not end an item; only code's check does",
				Lifts: "propose an act, or ask code to check with done", Owed: s.owed(it)}
			feedback = append(feedback, RefusalText("a plain answer", r))
			s.say("model answered in words: refused, owed %v", r.Owed)
		} else {
			w.Turns = append(w.Turns, Turn{Seq: s.next(), Role: "assistant", Text: ans.Text, Calls: callsOf(ans)})
		}
		for _, p := range ans.Proposals {
			res, stop, again := s.one(ctx, it, p)
			w.Turns = append(w.Turns, res)
			if again {
				fresh = true
			}
			if stop {
				break
			}
		}
		if it.Goal != "" {
			if st := s.Agenda.Status(it.Goal); ended(st) {
				end.Status = st
				s.say("item %s ended: code says %s", it.ID, st)
				return end, nil
			}
		} else if st := s.itemDone(); st != "" {
			end.Status = st
			s.say("item %s ended: %s", it.ID, st)
			return end, nil
		}
		if fresh || steps%s.Settings.MaxSteps == 0 {
			if err := s.Agenda.Pass(); err != nil {
				return end, err
			}
			if it.Goal != "" && ended(s.Agenda.Status(it.Goal)) {
				end.Status = s.Agenda.Status(it.Goal)
				s.say("item %s ended: code says %s", it.ID, end.Status)
				return end, nil
			}
			w = s.cleanWindow(it)
			s.guard.Reset()
			feedback = append(feedback, "[beeKeeper] The window was started afresh because the same act kept coming back. The record of what was done is below; the earlier turns are gone.")
			s.say("window started afresh; one pass ended on the store")
		}
	}
	return end, ctx.Err()
}

func (s *Steward) next() int { s.seq++; return s.seq }

func (s *Steward) owed(it Item) []string { return s.Agenda.Owed(it.ID) }

func (s *Steward) itemDone() string {
	if s.accepted != "" {
		g := s.accepted
		s.accepted = ""
		return "accepted as " + g
	}
	return ""
}

func (s *Steward) cleanWindow(it Item) *Window {
	mid := fmt.Sprintf("[beeKeeper] The item you hold: %s (%s, %s).", it.Says, it.ID, it.Tier)
	if s.Memory != nil {
		sit := append(append([]Field{}, s.Situation...), Field{"objective", it.Goal})
		if r := recallLines(s.Memory.Recall(sit, it.Goal)); r != "" {
			mid += "\n" + r
		}
	}
	return &Window{Top: stewardKit, Middle: mid}
}

// lay puts the bottom band on a new user turn: the board, the record of
// what was done, what is owed, what loop control says, and the question,
// last. The board laid before is superseded by a stub.
func (s *Steward) lay(w *Window, it Item, b Board, feedback []string) {
	var x strings.Builder
	x.WriteString("[beeKeeper] The board, computed now from the world:\n")
	x.WriteString(strings.TrimRight(b.Text, "\n"))
	if len(s.record) > 0 {
		x.WriteString("\n[beeKeeper] Done on this item so far (from the record):")
		for _, r := range s.record {
			x.WriteString("\n  - " + r)
		}
	}
	for _, f := range append(feedback, s.guard.TakeNotes()...) {
		x.WriteString("\n" + f)
	}
	q := fmt.Sprintf("[beeKeeper] You hold: %s. What is your next act?", it.Says)
	step := 0
	for _, t := range w.Turns {
		if t.Role == "user" {
			step++
		}
	}
	w.Turns = append(w.Turns, Turn{Seq: s.next(), Role: "user", Text: q, Extra: x.String(),
		Stale: fmt.Sprintf("[beeKeeper] (the board of step %d stood here; it is superseded below)", step+1)})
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

// one handles one proposal: it is checked, guarded, and done through the
// gate or by keeper's own act. It returns the tool turn, whether to stop
// this answer's acts, and whether the window must start afresh.
func (s *Steward) one(ctx context.Context, it Item, p Proposed) (Turn, bool, bool) {
	t := Turn{Seq: s.next(), Role: "tool", CallID: p.CallID, Act: p.Act}
	refuse := func(what string, r *Refusal) (Turn, bool, bool) {
		s.guard.Refused(p, r)
		t.Text = RefusalText(what, r)
		t.Stub = fmt.Sprintf("[beeKeeper] earlier: %s -> refused (%s)", p.Signature(), r.Rule)
		s.record = append(s.record, fmt.Sprintf("%s -> refused by rule %s", p.Signature(), r.Rule))
		s.say("proposed %s: refused (%s), count %d", p.Signature(), r.Rule, r.Count)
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
		t.Text = "[beeKeeper] " + p.Act + " is withdrawn; the window starts afresh."
		t.Stub = t.Text
		s.say("proposed %s again while withdrawn: the window starts afresh", p.Signature())
		return t, true, true
	case Withhold:
		r := &Refusal{Rule: "withdrawn", Why: p.Act + " is withdrawn from this window after repeats",
			Lifts: "do something else; it comes back in a clean window", Count: 1}
		s.say("proposed %s a third time: the act is withdrawn", p.Signature())
		return refuse(p.Act, r)
	case Nudged:
		s.say("proposed %s again: nudged", p.Signature())
	}
	switch p.Act {
	case "done":
		st := StatusOwed
		if it.Goal != "" {
			st = s.Agenda.Status(it.Goal)
		}
		if ended(st) {
			t.Text = "[beeKeeper] Code's check says " + it.Goal + " is " + st + "."
			t.Stub = t.Text
			return t, true, false
		}
		owed := s.owed(it)
		return refuse("done", &Refusal{Rule: "not-done", Why: fmt.Sprintf("code's check of %s has not passed: it is %s", it.Goal, st),
			Lifts: "change the world so the check holds", Owed: owed, Count: 1})
	case "note":
		text, _ := p.Args["text"].(string)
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
		pr := Proposal{Kind: str(p.Args["kind"], "objective"), Says: str(p.Args["says"], ""), Check: str(p.Args["check"], ""),
			Args: kv(str(p.Args["params"], "")), Order: orderOf(it)}
		g, ref, err := s.Agenda.Propose(pr)
		if err != nil {
			return refuse("propose", &Refusal{Rule: "store", Why: err.Error(), Lifts: "try again", Count: 1})
		}
		if ref != nil {
			return refuse("propose", ref)
		}
		s.accepted = g
		t.Text = "[beeKeeper] the store accepted the proposal as goal " + g + "."
		t.Stub = t.Text
		s.record = append(s.record, p.Signature()+" -> accepted as "+g)
		return t, true, false
	}
	act, _ := find(s.acts, p.Act)
	call := Call{ID: fmt.Sprintf("%s-%d", it.ID, t.Seq), Item: it.Goal, Act: p.Act, Realm: act.Realm, Args: p.Args, Why: it.Says}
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
	body := receiptText(r)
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

func orderOf(it Item) string {
	if strings.HasPrefix(it.Goal, "o") {
		return it.Goal
	}
	return ""
}

func str(v any, def string) string {
	if s, ok := v.(string); ok && s != "" {
		return s
	}
	return def
}

func kv(s string) map[string]string {
	out := map[string]string{}
	for _, part := range strings.Split(s, ",") {
		k, v, ok := strings.Cut(strings.TrimSpace(part), "=")
		if ok {
			out[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
	if len(out) == 0 {
		return nil
	}
	return out
}
