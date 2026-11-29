package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

const conversationKit = `You are talking with a person, over many turns. Answer them plainly and briefly.

` + marks + `

How the work goes:
- You may use the acts offered when the person's request needs one. Say what you did only after the act's result is in front of you; a sentence that claims an act is held back from the person until the act's receipt comes.
- A refusal names the rule, what lifts it, and what is valid. Read it and change what you propose.
- Your pad ("note") keeps a short note for later. It is not checked by anyone.`

// Out is where a conversation sends what the person should see, as it is
// made: kind "text" is the reply's words, released a sentence at a time;
// "fact" is the harness's own word to the person (the mind is away, a
// compaction ran); "act" is an act done and its outcome.
type Out func(kind, text string)

// Conversation talks with a person over many turns. Its thread is kept
// whole on disk and carries on across a restart.
type Conversation struct {
	Mind      *Mind
	Hands     Hands  // may be nil: then no hand acts are offered
	Memory    Memory // may be nil
	Acts      []Act  // the hands' acts offered; keeper adds its pad
	Settings  Settings
	Slot      int
	Situation []Field
	Name      string // the thread's name, for reports

	th      *Thread
	w       Window
	acts    []Act
	tools   []engine.Tool
	guard   *Guard
	shelf   *Shelf
	last    []engine.Message // the messages last sent, and the answer: the cached prefix
	misses  int              // compactions in a row that did not get under the low mark
	pending []string         // what the next bottom band must say
}

// Open opens the conversation's thread in dir, starting it or carrying it
// on, and lays its window from the record.
func (c *Conversation) Open(dir string) error {
	th, err := OpenThread(dir)
	if err != nil {
		return err
	}
	c.th = th
	c.shelf = &Shelf{Dir: filepath.Join(dir, "kept")}
	c.acts = append([]Act{}, c.Acts...)
	if c.Hands == nil {
		c.acts = nil
	}
	c.acts = append(c.acts, Act{Name: "note", Own: true, Says: "Write a short note on your pad for later. It is kept unchecked.",
		Params: []Param{{Name: "text", Kind: "text", Says: "the note", Required: true, MaxLen: 240}}})
	c.tools = nil
	for _, a := range c.acts {
		c.tools = append(c.tools, a.Tool())
	}
	c.guard = NewGuard(c.Settings)
	c.relay()
	return nil
}

// Close closes the thread's record.
func (c *Conversation) Close() error { return c.th.Close() }

// relay lays the window from the thread: the fixed kit, the middle band
// (the summary and the record of what was done before the window's start),
// and the turns since.
func (c *Conversation) relay() {
	c.w = Window{Top: conversationKit, Middle: c.middle(), Turns: c.th.Window()}
}

func (c *Conversation) middle() string {
	s, rec := c.th.Summary, c.th.Record
	if s == (Summary{}) && len(rec) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "[beeKeeper] Earlier in this thread, before the turns below. The whole record is kept at %s.\n", filepath.Join(c.th.Dir, "thread.jsonl"))
	sec := func(name, v string) {
		if v != "" {
			fmt.Fprintf(&b, "## %s\n%s\n", name, v)
		}
	}
	sec("What the person wants", s.Intent)
	sec("Decided, and why", s.Decisions)
	sec("Tried and abandoned", s.Tried)
	sec("Still open", s.Open)
	sec("What the person prefers", s.Person)
	if len(rec) > 0 {
		b.WriteString("## Acts done earlier (from the record, not the summary)\n")
		for _, r := range rec {
			b.WriteString(r + "\n")
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

// Window is the window as it would be laid now, for a person to look at.
func (c *Conversation) Outline() string { return c.w.Outline(&c.Mind.Meter, c.tools) }

// Say takes a person's turn and answers it, sending the reply as it is
// made. Cancelling ctx stops the reply on the person's word: what was said
// so far is kept, marked as stopped.
func (c *Conversation) Say(ctx context.Context, words string, out Out) (string, error) {
	if out == nil {
		out = func(string, string) {}
	}
	if c.Memory != nil {
		_ = c.Memory.Heard(words)
	}
	budget := BudgetFor(c.Mind.Engine.Share().Context, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
	probe := append(c.w.Messages(), engine.Message{Role: "user", Content: words})
	if c.Mind.Meter.Tokens(probe, c.tools) > budget.High {
		if err := c.compact(ctx, budget, out); err != nil {
			return "", err
		}
	}
	extra := c.bottom()
	u := Turn{Seq: c.th.Next(), Role: "user", Text: words, Extra: extra}
	if err := c.add(u); err != nil {
		return "", err
	}
	var sent strings.Builder
	rel := &releaser{out: func(s string) { sent.WriteString(s); out("text", s) }, acts: c.acts}
	worked, tried := map[string]bool{}, map[string]string{}
	for round := 1; ; round++ {
		msgs := c.w.Messages()
		rep, err := c.Mind.ask(ctx, "conversation", c.Name, round, engine.Request{Messages: msgs, Tools: c.tools,
			ToolChoice: "auto", Sampler: "rp", MaxTokens: c.Settings.ReplyTokens, Slot: c.Slot}, rel.feed)
		if err != nil {
			if a, ok := err.(*engine.Away); ok {
				out("fact", "[beeKeeper] "+a.Error())
				return sent.String(), nil
			}
			return sent.String(), err
		}
		ans := Read(rep, c.acts)
		if !ans.Stopped {
			rel.flush()
		}
		if ans.Stopped {
			// The person said stop: what was not yet sent is not sent.
			rel.drop()
			text := strings.TrimSpace(sent.String())
			out("fact", "[beeKeeper] stopped on the person's word")
			c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: text + " [beeKeeper: stopped by the person here]"})
			c.last = nil
			return text, nil
		}
		if len(ans.Proposals) == 0 || round >= c.Settings.MaxRounds {
			rel.settle(worked, tried, true)
			text := strings.TrimSpace(sent.String())
			c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: text})
			c.last = append(msgs, engine.Message{Role: "assistant", Content: rep.Content})
			return text, nil
		}
		c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: ans.Text, Calls: callsOf(ans)})
		for _, p := range ans.Proposals {
			t, r := c.one(ctx, p)
			if r != nil {
				tried[p.Act] = r.Outcome
				if r.Worked() {
					worked[p.Act] = true
				}
				out("act", fmt.Sprintf("[beeKeeper] %s -> %s", p.Signature(), r.Outcome))
			} else {
				out("act", "[beeKeeper] "+firstLine(t.Text))
			}
			c.add(t)
		}
		rel.settle(worked, tried, false)
	}
}

func (c *Conversation) add(t Turn) error {
	if err := c.th.Add(t); err != nil {
		return err
	}
	c.w.Turns = append(c.w.Turns, t)
	return nil
}

// bottom is the bottom band of a person's turn: recall, each row saying
// what it is; what loop control says; the time. The person's words follow
// it, last.
func (c *Conversation) bottom() string {
	var parts []string
	if c.Memory != nil {
		if r := recallLines(c.Memory.Recall(c.Situation, "")); r != "" {
			parts = append(parts, r)
		}
	}
	parts = append(parts, c.pending...)
	c.pending = nil
	parts = append(parts, c.guard.TakeNotes()...)
	parts = append(parts, "[beeKeeper] It is "+time.Now().Format("Monday 2 January 2006, 15:04")+". The person says:")
	return strings.Join(parts, "\n")
}

func (c *Conversation) one(ctx context.Context, p Proposed) (Turn, *Receipt) {
	t := Turn{Seq: c.th.Next(), Role: "tool", CallID: p.CallID, Act: p.Act}
	refuse := func(r *Refusal) (Turn, *Receipt) {
		c.guard.Refused(p, r)
		t.Text = RefusalText(p.Act, r)
		t.Stub = fmt.Sprintf("[beeKeeper] earlier: %s -> refused (%s)", p.Signature(), r.Rule)
		return t, nil
	}
	if p.Refused != nil {
		return refuse(p.Refused)
	}
	switch c.guard.See(p) {
	case Afresh, Withhold:
		// A conversation's thread cannot be started afresh: it is the one
		// history that cannot be recomputed. The act stays withdrawn.
		return refuse(&Refusal{Rule: "withdrawn", Why: p.Act + " is withdrawn after repeats",
			Lifts: "answer the person with what you have", Count: 1})
	}
	if p.Act == "note" {
		text, _ := p.Args["text"].(string)
		if c.Memory != nil {
			if _, err := c.Memory.Note(text, c.Situation); err != nil {
				return refuse(&Refusal{Rule: "memory", Why: err.Error(), Lifts: "a shorter note", Count: 1})
			}
		}
		t.Text = "[beeKeeper] noted on the pad, unchecked."
		t.Stub = t.Text
		return t, nil
	}
	act, _ := find(c.acts, p.Act)
	r := c.Hands.Act(ctx, Call{ID: fmt.Sprintf("%s-%d", c.Name, t.Seq), Act: p.Act, Realm: act.Realm, Args: p.Args, Why: "the person's request"})
	if r.Refusal != nil {
		c.guard.Refused(p, r.Refusal)
	}
	body := receiptText(r)
	where := ""
	if len(body) > c.Settings.ClipBytes {
		where = c.shelf.Keep(p.Act, body)
		body, _ = Clip(body, c.Settings.ClipBytes, c.Settings.PreviewBytes, where)
	}
	t.Text = body
	t.Stub = stubOf(p.Signature(), r, len(r.Said), where)
	return t, &r
}

// compact moves the start of the window, in one step, in layers, cheapest
// first: clear old results to their stubs; then, if that is not enough,
// summarise only the span that is leaving, on the same cached prefix, into
// fixed sections merged into the last summary. The recent tail is kept word
// for word, and a cut never falls between a call and its result.
func (c *Conversation) compact(ctx context.Context, b Budget, out Out) error {
	m := &c.Mind.Meter
	before := m.Tokens(c.w.Messages(), c.tools)
	cut := c.w.tailStart(m, b.Tail)
	var cleared []int
	for i := 0; i < cut; i++ {
		if t := c.w.Turns[i]; t.Role == "tool" && !t.Cleared {
			cleared = append(cleared, t.Seq)
		}
	}
	trial := c.w
	trial.Turns = append([]Turn{}, c.w.Turns...)
	trial.clearOld(m, b.Tail)
	if m.Tokens(trial.Messages(), c.tools) <= b.Low || cut == 0 {
		if len(cleared) > 0 {
			if err := c.th.write(entry{Clear: cleared}); err != nil {
				return err
			}
			c.relay()
		}
		after := m.Tokens(c.w.Messages(), c.tools)
		out("fact", fmt.Sprintf("[beeKeeper] compaction: %d old results cleared to stubs; %d -> %d tokens (marks: high %d, low %d)", len(cleared), before, after, b.High, b.Low))
		return c.harder(b, after, out)
	}
	// Summarise late, and only the span leaving: the turns before the tail.
	leaving := c.w.Turns[:cut]
	first := firstLine(c.w.Turns[cut].Text)
	sum, asked := c.summarise(ctx, leaving, first)
	rec := append([]string{}, c.th.Record...)
	for _, t := range leaving {
		if t.Role == "tool" {
			rec = append(rec, strings.TrimPrefix(t.Stub, "[beeKeeper] earlier: "))
		}
	}
	if len(rec) > 30 {
		rec = append([]string{fmt.Sprintf("(%d older acts are in the record)", len(rec)-29)}, rec[len(rec)-29:]...)
	}
	cp := &Compaction{Start: c.w.Turns[cut].Seq, Summary: sum, Record: rec, Before: before, Asked: asked}
	if len(cleared) > 0 {
		if err := c.th.write(entry{Clear: cleared}); err != nil {
			return err
		}
	}
	c.th.apply(entry{Compact: cp})
	c.relay()
	cp.After = m.Tokens(c.w.Messages(), c.tools)
	if err := c.th.write(entry{Compact: cp}); err != nil {
		return err
	}
	out("fact", fmt.Sprintf("[beeKeeper] compaction: %d turns left the window (summarised: %v), %d results cleared; %d -> %d tokens (marks: high %d, low %d)",
		len(leaving), asked, len(cleared), before, cp.After, b.High, b.Low))
	c.last = nil
	return c.harder(b, cp.After, out)
}

// harder: two compactions in a row that do not get under the low mark mean
// one result is too large. It is clipped harder, and the reason is said.
func (c *Conversation) harder(b Budget, after int, out Out) error {
	if after <= b.Low {
		c.misses = 0
		return nil
	}
	c.misses++
	if c.misses < 2 {
		return nil
	}
	big, at := 0, -1
	for i, t := range c.w.Turns {
		if t.Role == "tool" && !t.Cleared && len(t.Text) > big {
			big, at = len(t.Text), i
		}
	}
	if at < 0 {
		return nil
	}
	t := c.w.Turns[at]
	where := c.shelf.Keep(t.Act, t.Text)
	t.Text, _ = Clip(t.Text, 0, c.Settings.PreviewBytes/2, where)
	c.misses = 0
	c.pending = append(c.pending, fmt.Sprintf("[beeKeeper] A result of %s was clipped harder: two compactions in a row could not get the window under its low mark.", t.Act))
	out("fact", "[beeKeeper] two compactions did not get under the low mark; the largest result was clipped harder")
	return c.th.write(entry{Clip: &t})
}

var summarySchema = func(n int) json.RawMessage {
	p := map[string]any{}
	for _, k := range []string{"intent", "decisions", "tried", "open", "person"} {
		p[k] = map[string]any{"type": "string", "maxLength": n}
	}
	b, _ := json.Marshal(map[string]any{"type": "object", "properties": p,
		"required": []string{"intent", "decisions", "tried", "open", "person"}, "additionalProperties": false})
	return b
}

// summarise asks for the summary of the span leaving, as a last message
// after the cached conversation, so the call is itself a cache hit. It
// asks only for what code cannot know, merged into the last summary. If the
// mind is away or the answer does not fit the shape, the last summary
// stands and the record still carries what was done.
func (c *Conversation) summarise(ctx context.Context, leaving []Turn, firstKept string) (Summary, bool) {
	prev := c.th.Summary
	msgs := c.last
	if len(msgs) == 0 {
		msgs = c.w.Messages()
	}
	pj, _ := json.Marshal(prev)
	ask := fmt.Sprintf(`[beeKeeper: compaction] Do not answer the person now. The start of this conversation is leaving your window: every turn before the person's message that begins %q. Summarise only that leaving part, merged into the previous summary below, as JSON with the sections intent (what the person wants), decisions (what was decided, and why), tried (what was tried and abandoned), open (what is still open) and person (what the person said they prefer). At most %d characters a section. Do not list acts done or their results: code keeps that record.
Previous summary: %s`, firstKept, c.Settings.SectionBytes, pj)
	q := engine.Request{Messages: append(append([]engine.Message{}, msgs...), engine.Message{Role: "user", Content: ask}),
		Tools: c.tools, ToolChoice: "none", JSONSchema: summarySchema(c.Settings.SectionBytes), Sampler: "structured",
		MaxTokens: c.Settings.SectionBytes * 5 / 3, Slot: c.Slot}
	rep, err := c.Mind.ask(ctx, "summary", c.Name, 0, q, nil)
	if err != nil {
		return prev, false
	}
	var s Summary
	raw := strings.TrimSpace(rep.Content)
	if i := strings.Index(raw, "{"); i >= 0 {
		if js, n := balanced(raw[i:]); n > 0 {
			raw = js
		}
	}
	if json.Unmarshal([]byte(raw), &s) != nil {
		return prev, false
	}
	bound := func(v, old string) string {
		v = strings.TrimSpace(v)
		if v == "" {
			v = old
		}
		if len(v) > c.Settings.SectionBytes {
			v = v[:c.Settings.SectionBytes]
		}
		return v
	}
	return Summary{Intent: bound(s.Intent, prev.Intent), Decisions: bound(s.Decisions, prev.Decisions),
		Tried: bound(s.Tried, prev.Tried), Open: bound(s.Open, prev.Open), Person: bound(s.Person, prev.Person)}, true
}

// releaser sends a reply a sentence at a time, as it is made. A sentence
// that claims an act is held, with everything after it, until that act's
// receipt: released as said if the act worked, marked if it did not or
// never came.
type releaser struct {
	out  func(string)
	acts []Act
	buf  strings.Builder
	held []heldLine
}

type heldLine struct {
	text string
	acts []string // the acts any of which would back its claim; none for a line held only to keep order
}

var sentenceEnd = regexp.MustCompile(`[.!?](\s+|$)|\n`)

func (r *releaser) feed(s string) {
	r.buf.WriteString(s)
	for {
		b := r.buf.String()
		loc := sentenceEnd.FindStringIndex(b)
		if loc == nil || loc[1] == len(b) && !strings.HasSuffix(b, "\n") && !strings.HasSuffix(b, " ") {
			return
		}
		r.buf.Reset()
		r.buf.WriteString(b[loc[1]:])
		r.line(b[:loc[1]])
	}
}

// drop forgets what is held and unfinished: a stopped reply sends no more.
func (r *releaser) drop() { r.buf.Reset(); r.held = nil }

func (r *releaser) flush() {
	if s := r.buf.String(); s != "" {
		r.buf.Reset()
		r.line(s)
	}
}

func (r *releaser) line(s string) {
	if acts := r.claims(s); len(acts) > 0 || len(r.held) > 0 {
		r.held = append(r.held, heldLine{text: s, acts: acts})
		return
	}
	r.out(s)
}

var firstPerson = regexp.MustCompile(`(?i)\b(i|i'(ve|ll|m|d)|we|we'(ve|ll|re)|me|us)\b`)

// claims lists the acts whose claim words the sentence says, in the first
// person: any one of them, done, backs it.
func (r *releaser) claims(s string) []string {
	low := strings.ToLower(s)
	var out []string
	if !firstPerson.MatchString(s) {
		return nil
	}
	for _, a := range r.acts {
		for _, w := range a.Claims {
			if regexp.MustCompile(`\b` + regexp.QuoteMeta(strings.ToLower(w)) + `\b`).MatchString(low) {
				out = append(out, a.Name)
				break
			}
		}
	}
	return out
}

// mark puts the harness's mark at the end of a sentence, before its
// trailing space.
func mark(s, m string) string {
	t := strings.TrimRight(s, " \t\n")
	return t + " [beeKeeper: " + m + "]" + s[len(t):]
}

// settle releases held lines whose act has its receipt. At the end of a
// turn, a claim with no receipt is released marked as not done.
func (r *releaser) settle(worked map[string]bool, tried map[string]string, end bool) {
	for len(r.held) > 0 {
		h := r.held[0]
		backed, came := len(h.acts) == 0, ""
		for _, a := range h.acts {
			if worked[a] {
				backed = true
			}
			if o, ok := tried[a]; ok {
				came = a + " came back " + o
			}
		}
		switch {
		case backed:
			r.out(h.text)
		case came != "":
			r.out(mark(h.text, "not so: "+came))
		case end:
			r.out(mark(h.text, "not so: no "+strings.Join(h.acts, " or ")+" was done"))
		default:
			return
		}
		r.held = r.held[1:]
	}
}
