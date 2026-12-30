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
- You may use the acts offered when the person's request needs one. Say what you did only after the act's result is in front of you; where a sentence seems to claim an act that no receipt backs, the harness adds a note to your reply saying so.
- A refusal names the rule, what lifts it, and what is valid. Read it and change what you propose.
- Your pad ("note") keeps a short note for later. It is not checked by anyone.`

// Out is where a conversation sends what the person should see, as it is
// made: kind "text" is the reply's words, released a sentence at a time;
// "thinking", with the thread's name, is said once a turn as her mind is
// first asked; "fact" is the harness's own word to the person (the mind is away, a
// compaction ran); "act" is an act done and its outcome; "acting", with
// the act's name, is said once in a turn when her mind's first move is an
// act and no words, before the act runs.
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
	// Door is the door the person's words come through, set on every call
	// as Call.Asked ("typed:keeper" for the terminal); Speaker is who they
	// are in Call.Sources ("keeper" if empty).
	Door, Speaker string
	// OnToken, when set, is told of every piece of her answer as the mind
	// makes it, token by token, before the harness has read it. It is for
	// knowing her words are coming ("Rocky is typing"), never for passing
	// them on: a piece may be the harness's own text echoed back, which
	// the "text" kind (whole sentences, read first) never carries.
	OnToken func(string)
	// Owner says whether a door is the owner's, as the spine says
	// (spine.Owner). The person's words of the turn go on each call as
	// Call.AskedFor only when Door is: by the door, never by the speaker's
	// name. Nil: no door is the owner's.
	Owner func(door string) bool
	// Card, if set, is the character she speaks as (LoadCard): its voice
	// laid once in the stable prefix (Card.Voice), and its register and
	// post-history words laid with each person's turn (Card.Late).
	Card *Card
	// Standing, if set, gives what stands now that the person may need
	// kept in mind (a hold waiting for her word, a timer set, a task in the
	// air), one line each. The lines are laid with a turn only when they
	// have changed since they were last laid (the old Hive's standing
	// lines): said once as they change, not again while the window holds
	// them.
	Standing func() []string
	// Wake are the phrases that wake her through a spoken door ("hey
	// hive", "hey rocky"): taken off the start of the person's words, so
	// the trigger is not laid as part of what they asked.
	Wake []string
	// Think is her mind's reasoning on Say's calls ("off", "on"; "" the
	// mind's own). A turn begun ahead (Ahead, Final) is a voice turn: off.
	Think string
	// ThinkingBudget, when > 0 and thinking is enabled, caps streamed reasoning
	// tokens per call via engine.Request.ThinkingBudget before handing off to a
	// think=off completion pass with the clipped thought.
	ThinkingBudget int
	// CompactPrompt selects the streamlined persona card (Card.VoiceCompact /
	// Card.LateCompact) for compact (<8B) models. Nil auto-detects from the
	// engine's served model name (IsCompactModel).
	CompactPrompt *bool
	// RouteIntent enables the 2-step structured intent micro-router before
	// Round 1 of Say (grammar-constrained JSON, Sampler="structured",
	// Think="off", NoCache=true) so chat/refuse turns run with ToolChoice="none"
	// while keeping Slot 0's Conversation KV prefix warm.
	RouteIntent bool
	// ContextKey optionally sets X-Context-Key / X-Hive-Session on fast-tier
	// calls so KV prefix affinity stays pinned across turns and deep escalations.
	ContextKey string
	// Escalate configures code-gated System 1 -> System 2 surprisal escalation.
	Escalate EscalateConfig
	// DeepEngine, when set, handles System 2 ("deep") deliberation calls.
	// When nil and Escalate.Enabled is true, escalation routes through Mind.Engine
	// with Model=Escalate.DeepModel and an isolated ContextKey.
	DeepEngine engine.Engine
	// PaceDeep, when set, classifies in code whether the incoming utterance
	// warrants deep synthesis (e.g. social.ClassifyPace == Deep).
	PaceDeep func(words string) bool
	// OnEscalate, if set, is notified after each System 2 deliberation call.
	OnEscalate func(EscalationEvent)
	// Seal, when set, encrypts the conversation's thread log line-by-line at
	// rest (thread.lines.sealed) and migrates any legacy plaintext thread.jsonl.
	Seal LineSeal

	ahead    *ahead // the answer begun on the person's words so far, if any
	th       *Thread
	w        Window
	acts     []Act
	tools    []engine.Tool
	guard    *Guard
	shelf    *Shelf
	last     []engine.Message  // the messages last sent, and the answer: the cached prefix
	misses   int               // compactions in a row that did not get under the low mark
	pending  []string          // what the next bottom band must say
	loop     bool              // loop control's last step came: compact now
	src      *Sources          // where the text this thread has laid came from, kept for the thread's life
	standing string            // the standing lines as last laid
	lastLate string            // the card's Late text as last laid, to avoid repeating unchanged registers
	stands   map[string]string // the latest receipt's words of each real act (and bee): the states the session holds
	voice    string            // the card as laid in the top band, fixed at Open
	cut      []string          // what of the card was cut to fit
}

// Open opens the conversation's thread in dir, starting it or carrying it
// on, and lays its window from the record.
func (c *Conversation) Open(dir string) error {
	th, err := OpenThreadWithSeal(dir, c.Seal)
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
	c.voice, c.cut = "", nil
	if c.Card != nil {
		if c.useCompactPrompt() {
			c.voice = c.Card.VoiceCompact()
		} else {
			// laid once, against the context given at Open, so the prefix stays
			// the same call to call
			budget := int(c.Settings.CardShare * float64(c.Mind.Engine.Share().Context))
			c.voice, c.cut = c.Card.Voice(&c.Mind.Meter, budget)
		}
	}
	c.relay()
	return nil
}

func (c *Conversation) useCompactPrompt() bool {
	if c.CompactPrompt != nil {
		return *c.CompactPrompt
	}
	if c.Mind != nil && c.Mind.Engine != nil {
		return IsCompactModel(c.Mind.Engine.Share().Model)
	}
	return false
}

// Voice is the card as laid in the top band, its tokens, and what of it
// was cut to fit Settings.CardShare of the context; empty with no card.
func (c *Conversation) Voice() (string, int, []string) {
	if c.voice == "" {
		return "", 0, nil
	}
	return c.voice, c.Mind.Meter.Tokens([]engine.Message{{Role: "system", Content: c.voice}}, nil), c.cut
}

// Close closes the thread's record.
func (c *Conversation) Close() error { return c.th.Close() }

// relay lays the window from the thread: the fixed kit, the middle band
// (the summary and the record of what was done before the window's start),
// and the turns since.
func (c *Conversation) relay() {
	top := conversationKit
	if c.voice != "" {
		top += "\n\n" + c.voice
	}
	c.lastLate = ""
	c.w = Window{Top: top, Middle: c.middle(), Turns: c.th.Window(), Results: c.Settings.Results, CallsAsText: c.Settings.CallsAsText, Kept: true}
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
	c.Drop() // words that come another way: an answer begun ahead is not theirs
	return c.say(ctx, words, turnWay{think: c.Think}, out)
}

// turnWay is how a turn is taken: the bottom band already laid for it (by
// an answer begun ahead, so the cached prefix stays the same), the mind's
// reasoning, the first clause released on its own, and an answer begun
// ahead that now stands as the turn's first round.
type turnWay struct {
	extra  string
	laid   bool
	think  string
	clause bool
	first  *ahead
}

func (c *Conversation) say(ctx context.Context, words string, way turnWay, out Out) (string, error) {
	if out == nil {
		out = func(string, string) {}
	}
	words = StripWake(words, c.Wake)
	if c.Memory != nil {
		_ = c.Memory.Heard(words)
	}
	if c.src != nil {
		sp := c.Speaker
		if sp == "" {
			sp = "keeper"
		}
		c.src.Said(sp, words)
	}
	if way.first == nil {
		// (an answer begun ahead was laid on a window it found under the mark)
		if given := c.effectiveContext(ctx); given > 0 {
			budget := BudgetFor(given, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
			probe := append(c.w.Messages(), engine.Message{Role: "user", Content: words})
			// Only block BEFORE answering if the prompt would genuinely exceed
			// the window's hard safety ceiling. When we merely passed the soft
			// High mark (e.g. 75%) but still have room to answer, reply first
			// so the keeper never waits on compaction, then run CompactIfNeeded
			// after the reply is delivered.
			if c.Mind.Meter.Tokens(probe, c.tools) > hardCompactLimit(budget) {
				if err := c.compact(ctx, budget, out); err != nil {
					return "", err
				}
			}
		}
	}
	round1ToolChoice := "auto"
	round1Think := ""
	if way.first == nil && !way.laid && c.RouteIntent {
		if dec, ok := c.routeTurn(ctx, words); ok {
			out("fact", fmt.Sprintf("[beeKeeper] route -> %s", dec.Route))
			if dec.Route == "hush" && strings.Contains(strings.ToLower(words), "follow-up") {
				// Overheard media, side conversation, or room follow-up dismissal:
				// execute the real hush hand directly in code without a second LLM
				// call so the room listener closes in ~150ms with zero risk of
				// accidental speech or echoing "hush(silent=true)" as text.
				extra := c.bottom(words)
				if err := c.add(Turn{Seq: c.th.Next(), Role: "user", Text: words, Extra: extra}); err != nil {
					return "", err
				}
				p := Proposed{
					CallID: "route-hush",
					Act:    "hush",
					Args:   map[string]any{"silent": true, "reason": "not_addressed"},
				}
				c.add(Turn{Seq: c.th.Next(), Role: "assistant", Calls: callsOf(Answer{Proposals: []Proposed{p}})})
				t, r, _ := c.one(ctx, p)
				if r != nil {
					out("act", fmt.Sprintf("[beeKeeper] %s -> %s", p.Signature(), r.Outcome))
				}
				c.add(t)
				c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: "."})
				c.last = nil
				return ".", nil
			}
			note, tc, th := routeDirective(dec)
			if tc != "" {
				round1ToolChoice = tc
			}
			if th != "" {
				round1Think = th
			}
			if note != "" {
				c.pending = append(c.pending, note)
			}
		}
	}
	extra := way.extra
	if !way.laid {
		extra = c.bottom(words)
	}
	priorEscalations := 0
	verifyFailedCount := 0
	stallCount := 0
	var failedAttempts []FailedAttempt
	escalateNow := func(sig EscalationSignals, goal string) (string, bool) {
		ok, reason := ShouldEscalate(c.Escalate, sig)
		if !ok {
			return "", false
		}
		deepEng := c.DeepEngine
		if deepEng == nil && c.Mind != nil {
			deepEng = c.Mind.Engine
		}
		deepKey := DeepContextKey(c.ContextKey, c.Name, priorEscalations+1)
		pktIn := PacketInput{
			Bee:            c.Name,
			Reason:         reason,
			Goal:           goal,
			WorldPicture:   c.standing,
			FailedAttempts: failedAttempts,
		}
		delib, pkt, derr := Deliberate(ctx, deepEng, c.Escalate, deepKey, pktIn)
		if c.OnEscalate != nil {
			c.OnEscalate(EscalationEvent{
				Reason:       reason,
				Model:        c.Escalate.Normalized().DeepModel,
				ContextKey:   deepKey,
				Packet:       pkt,
				Deliberation: delib,
				Err:          derr,
			})
		}
		if derr != nil {
			return "", false
		}
		priorEscalations++
		verifyFailedCount = 0
		stallCount = 0
		c.guard.Reset()
		return delib.FormatGuidance(), true
	}
	if way.first == nil && c.PaceDeep != nil && c.PaceDeep(words) {
		if guidance, ok := escalateNow(EscalationSignals{
			PaceDeep:         true,
			PriorEscalations: priorEscalations,
		}, words); ok {
			if extra != "" {
				extra += "\n" + guidance
			} else {
				extra = guidance
			}
			out("fact", "[beeKeeper] surprisal escalation (pace_deep) -> deep guidance injected")
		}
	}
	text := words
	if way.first != nil {
		text = way.first.words // as her mind read them: the cached prefix stays hers
	}
	u := Turn{Seq: c.th.Next(), Role: "user", Text: text, Extra: extra}
	if err := c.add(u); err != nil {
		return "", err
	}
	var sent strings.Builder
	var rel *releaser
	if a := way.first; a != nil {
		// The answer begun ahead stands: what it released so far was
		// given as "ahead" and is now the turn's (the door was told
		// "confirmed"); what it releases from now on is "text".
		rel = a.adopt(&sent, out)
	} else {
		rel = &releaser{out: func(s string) { sent.WriteString(s); out("text", s) }, acts: c.acts, notes: c.Settings.ClaimNotes, self: c.selfName(),
			harness: c.w.Top + "\n" + c.w.Middle + "\n" + extra, clause: way.clause, own: c.examples()}
		// Her mind is asked now: said once a turn, so a reflex can say a
		// filler if she stays silent (the reflex keeps its own watchdog for the
		// silence; nothing here waits on a clock).
		out("thinking", c.Name)
	}
	rel.stood = c.stoodFor
	if round1ToolChoice == "none" {
		// On explicit chat/refuse turns where tools are disabled, keep the
		// hard door-unlock fabrication guard active while avoiding false
		// "[beeKeeper: not done]" interruptions on normal prose ("written",
		// "sent", "played") in explanations or banter.
		rel.onlyUnlock = true
	}
	worked, tried := map[string]bool{}, map[string]string{}
	retried := false // a claim no receipt backed: her mind is asked once more, once a turn
	for round := 1; ; round++ {
		if c.loop {
			// Loop control's last step: the thread cannot start afresh, so
			// the window is compacted now, every result to its stub, and
			// every act is offered again.
			c.loop = false
			if given := c.effectiveContext(ctx); given > 0 {
				b := BudgetFor(given, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
				if err := c.compactAll(ctx, b, out); err != nil {
					return sent.String(), err
				}
			}
			c.guard.Reset()
		}
		msgs := c.w.Messages()
		capped := c.room(msgs)
		feed := rel.feed
		if tok := c.OnToken; tok != nil {
			feed = func(s string) { tok(s); rel.feed(s) }
		}
		var rep engine.Reply
		var err error
		tap := newSpoken(c.acts, feed) // her words in a speak call, passed on as they come
		if round == 1 && way.first != nil {
			rep, err = way.first.wait(ctx) // already asked, on these very messages
			tap = way.first.tap
		} else {
			think := way.think
			if think == "" && c.ThinkingBudget > 0 {
				think = "on"
			}
			budget := c.ThinkingBudget
			if round == 1 && round1Think != "" {
				think = round1Think
				if think == "off" {
					budget = 0
				}
			}
			toolChoice := "auto"
			if round == 1 && round1ToolChoice != "" {
				toolChoice = round1ToolChoice
			}
			sampler := "rp"
			if c.useCompactPrompt() {
				// Compact (<8B) models use their official Qwen3.5 profiles:
				// "chat" (temp=0.7, top_p=0.80, presence_penalty=1.0) on
				// direct chat/refuse turns to prevent repetition loops, and
				// "tool" (temp=0.6, top_p=0.95, top_k=20) on tool-calling turns.
				if toolChoice == "none" {
					sampler = "chat"
				} else {
					sampler = "tool"
				}
			}
			q := engine.Request{Messages: msgs, Tools: c.tools,
				ToolChoice: toolChoice, Sampler: sampler, MaxTokens: capped, Slot: c.Slot, Think: think, ThinkingBudget: budget, ContextKey: c.ContextKey}
			if !tap.none() {
				q.OnTool = tap.piece
			}
			rep, err = c.Mind.ask(ctx, "conversation", c.Name, round, q, feed)
		}
		if err != nil {
			if a, ok := err.(*engine.Away); ok {
				out("fact", "[beeKeeper] "+a.Error())
				return sent.String(), nil
			}
			return sent.String(), err
		}
		ans := Read(rep, c.acts, c.Settings)
		if ctx.Err() != nil {
			ans.Stopped = true // stopped on the person's word, though the answer had come whole
		}
		if rep.Finish == "length" && capped < c.Settings.ReplyTokens {
			// out of room, not out of budget (the old Hive's room and guard
			// cuts): the window left it fewer tokens than a reply may have
			ans.CutWhy = fmt.Sprintf("ran out of room in the window (%d tokens were left for it, of a reply's %d)", capped, c.Settings.ReplyTokens)
		}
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
		if ans.Broken != "" {
			out("fact", "[beeKeeper] the model's answer is broken ("+ans.Broken+"); none of its acts was done")
		} else if ans.Cut && len(ans.Proposals) > 0 {
			out("fact", "[beeKeeper] the model's answer "+ans.CutWhy+"; none of its acts was done")
		}
		if len(ans.Proposals) == 0 || round >= c.Settings.MaxRounds {
			if bad := rel.settle(worked, tried); len(bad) > 0 && !retried && round < c.Settings.MaxRounds && !ans.Cut {
				// Her words claim a thing done and no receipt in this turn
				// says it ran: they were not released as hers (the honest
				// line went in their place). Her mind is asked once more
				// with that in view, to act, send a bee, or say she cannot.
				retried = true
				c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: replaceClaims(ans.Text, bad)})
				c.add(Turn{Seq: c.th.Next(), Role: "user", Text: notDone(bad)})
				continue
			}
			text := strings.TrimSpace(sent.String())
			if ans.Cut {
				out("fact", "[beeKeeper] the answer "+ans.CutWhy+"; what came is all there is")
				text += " [beeKeeper: the answer " + ans.CutWhy + "]"
			}
			c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: text})
			c.last = append(msgs, engine.Message{Role: "assistant", Content: rep.Content})
			if m, ok := c.Memory.(Sayer); ok && text != "" {
				_ = m.Said(text)
			}
			return text, nil
		}
		if round == 1 && strings.TrimSpace(sent.String()) == "" {
			// Her mind's first move this turn is an act, with no words
			// before it: the door says so at once, before the act runs, so
			// a reflex can say something while it does (Rocky's
			// acknowledgements). Never a claim: the act has not run.
			out("acting", ans.Proposals[0].Act)
		}
		c.add(Turn{Seq: c.th.Next(), Role: "assistant", Text: ans.Text, Calls: callsOf(ans)})
		var answered []string // her words, said by an act that answers
		streamed := false     // her words in an answering act were said as they came
		for _, p := range ans.Proposals {
			if tap.said(p) {
				// Her words in this call came whole as the call streamed and
				// were released as her words (said a line at a time, each
				// through her gate and her mouth): the act is not run again.
				t := Turn{Seq: c.th.Next(), Role: "tool", CallID: p.CallID, Act: p.Act, Text: "[beeKeeper] said aloud, a line at a time as it came."}
				t.Stub = t.Text
				out("act", "[beeKeeper] "+p.Act+" -> said a line at a time as it came")
				c.add(t)
				streamed = true
				continue
			}
			t, r, gstep := c.one(ctx, p)
			if gstep == Nudged || gstep == Withhold || gstep == Afresh {
				stallCount++
				failedAttempts = append(failedAttempts, FailedAttempt{
					Act:     p.Act,
					Args:    p.Signature(),
					Outcome: "stall/repeat",
					Receipt: "repeated proposal " + p.Signature(),
				})
			}
			if r != nil {
				tried[p.Act] = r.Outcome
				c.stand(*r)
				if r.Worked() {
					worked[p.Act] = true
				}
				verify := isVerifyAct(p.Act)
				failed := r.Outcome == "failed" || r.Exit != 0
				switch {
				case verify && failed:
					verifyFailedCount++
					failedAttempts = append(failedAttempts, FailedAttempt{
						Act:     p.Act,
						Args:    p.Signature(),
						Outcome: r.Outcome,
						Receipt: receiptSummary(*r),
					})
				case verify && r.Worked() && r.Exit == 0:
					verifyFailedCount = 0
					stallCount = 0
				case failed:
					stallCount++
					failedAttempts = append(failedAttempts, FailedAttempt{
						Act:     p.Act,
						Args:    p.Signature(),
						Outcome: r.Outcome,
						Receipt: receiptSummary(*r),
					})
				case r.Refusal != nil:
					failedAttempts = append(failedAttempts, FailedAttempt{
						Act:     p.Act,
						Args:    p.Signature(),
						Outcome: "refused:" + r.Refusal.Rule,
						Receipt: receiptSummary(*r),
					})
					if r.Refusal.Count >= 2 {
						stallCount++
					}
				}
				line := fmt.Sprintf("[beeKeeper] %s -> %s", p.Signature(), r.Outcome)
				if r.HeldAs != "" && r.Challenge != "" {
					line += " as " + r.HeldAs + ": it waits for the owner's fingerprint"
				} else if r.HeldAs != "" {
					line += " as " + r.HeldAs + ": it waits for the owner's word"
				}
				out("act", line)
			} else {
				out("act", firstLine(t.Text))
			}
			c.add(t)
			// Her answering act ends the turn once her mouth has taken it:
			// it ran, or it failed partway (cut off by a person speaking
			// over her): then that person's words are the next turn, and
			// what she was saying is not said again. Held or refused, it
			// was never said, and her mind is asked on.
			if c.sends(p.Act) && r != nil && r.Worked() {
				if sent, _ := r.Facts["sent"].(bool); sent {
					answered = append(answered, "")
				}
			}
			if p.Act == "hush" && r != nil && r.Worked() && isSilentHush(p.Args, r.Facts) {
				// Silent hush ends the room listening turn immediately without
				// wasting a Round-2 LLM call or risking accidental speech/acts.
				rel.drop()
				sent.Reset()
				answered = append(answered, ".")
			}
			if a := c.answers(p.Act); a != "" && r != nil && (r.Worked() || r.Outcome == "failed") {
				if w, ok := p.Args[a].(string); ok {
					w = strings.TrimSpace(w)
					if r.Outcome == "failed" {
						w += " [beeKeeper: " + r.Said + "]"
					}
					answered = append(answered, w)
				}
			}
		}
		if bad := rel.settle(worked, tried); len(bad) > 0 {
			// Said before her acts ran, and none of them did it: her window
			// shows the harness's line in its place, and her mind sees why.
			c.add(Turn{Seq: c.th.Next(), Role: "user", Text: notDone(bad)})
		}
		if len(answered) > 0 || streamed {
			// Her act answered the person (her mouth said her words): the
			// turn is answered, and her mind is not asked to reply to its
			// result, which no one would hear as an answer to them.
			rel.flush()
			rel.settle(worked, tried)
			text := strings.TrimSpace(strings.TrimSpace(sent.String()) + " " + strings.Join(answered, " "))
			if m, ok := c.Memory.(Sayer); ok && text != "" {
				_ = m.Said(text)
			}
			c.last = nil
			return text, nil
		}
		if guidance, ok := escalateNow(EscalationSignals{
			StallCount:        stallCount,
			VerifyFailedCount: verifyFailedCount,
			PriorEscalations:  priorEscalations,
		}, words); ok {
			c.add(Turn{Seq: c.th.Next(), Role: "user", Text: guidance})
			out("fact", "[beeKeeper] surprisal escalation -> deep guidance injected")
		}
	}
}

// stand keeps a real act's receipt as the latest of its act (and bee): its
// words and facts, lower-cased. A later receipt of the same act replaces it.
func (c *Conversation) stand(r Receipt) {
	for _, a := range c.acts {
		if a.Name != r.Call.Act || a.Own || a.Reads || a.Answers != "" {
			continue
		}
		key := a.Name
		if b, ok := r.Facts["bee"].(string); ok {
			key += "/" + b
		}
		t := r.Outcome + " " + r.Said
		for _, v := range r.Facts {
			t += " " + fmt.Sprint(v)
		}
		if c.stands == nil {
			c.stands = map[string]string{}
		}
		c.stands[key] = strings.ToLower(t)
	}
}

// stoodFor says the latest receipt of some act states one of the keys and no
// stop word ended it.
func (c *Conversation) stoodFor(keys []string) bool {
	for _, t := range c.stands {
		if stopRe.MatchString(t) {
			continue
		}
		for _, k := range keys {
			for _, w := range standKeys[k] {
				if wordRe(w).MatchString(t) {
					return true
				}
			}
		}
	}
	return false
}

// examples is her card's examples of her manner, as written ("" with no card).
func (c *Conversation) examples() string {
	if c.Card == nil {
		return ""
	}
	return c.Card.MesExample
}

// answers is the param that holds her words when act is one that answers
// the person, or "".
func (c *Conversation) answers(act string) string {
	for _, a := range c.acts {
		if a.Name == act {
			return a.Answers
		}
	}
	return ""
}

// sends says whether act may send a bee on a flight of her own (Act.Sends).
func (c *Conversation) sends(act string) bool {
	for _, a := range c.acts {
		if a.Name == act {
			return a.Sends
		}
	}
	return false
}

// isSilentHush reports whether a worked hush call asked for silent dismissal
// (default true unless silent=false was explicitly passed or reported).
func isSilentHush(args, facts map[string]any) bool {
	if raw, ok := facts["silent"]; ok {
		if b, ok := raw.(bool); ok {
			return b
		}
	}
	if raw, ok := args["silent"]; ok {
		switch v := raw.(type) {
		case bool:
			return v
		case string:
			return !strings.EqualFold(strings.TrimSpace(v), "false")
		}
	}
	return true
}

// Tell puts a line of the harness's own (such as the owner's answer to a
// hold) in the bottom band of the person's next turn.
func (c *Conversation) Tell(line string) { c.pending = append(c.pending, line) }

// Fresh says the thread has no turns yet.
func (c *Conversation) Fresh() bool { return c.th.seq == 0 }

// Greet has her speak first: a turn whose words are the harness's line why
// (marked "[beeKeeper]"), through no person's door and by no person, so it
// is not the owner's word, not heard by memory, and not anyone's to source.
// Her answer is the greeting.
func (c *Conversation) Greet(ctx context.Context, why string, out Out) (string, error) {
	door, speaker, mem := c.Door, c.Speaker, c.Memory
	c.Door, c.Speaker, c.Memory = "beeKeeper", "beeKeeper", nil
	defer func() { c.Door, c.Speaker, c.Memory = door, speaker, mem }()
	return c.Say(ctx, "[beeKeeper] "+why, out)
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
func (c *Conversation) bottom(words string) string {
	var parts []string
	if c.Memory != nil {
		// A row already in the window (recalled for an earlier turn still
		// in view, or said in it) is not laid again.
		var fresh []Recalled
		for _, r := range c.Memory.Recall(c.Situation, "") {
			if !c.inWindow(r.Text) {
				fresh = append(fresh, r)
				if c.src != nil {
					c.src.Read(Through("recall", RecallFrom(r)), r.Text) // recall is not a source; the row carries one
				}
			}
		}
		if r := recallLines(fresh); r != "" {
			// named for the part of the harness that speaks (the old
			// Hive's lesson: a line that says who it is from is followed)
			parts = append(parts, strings.Replace(r, "[beeKeeper] Recalled", "[beeKeeper: memory] Recalled", 1))
		}
	}
	parts = append(parts, c.pending...)
	c.pending = nil
	if c.Standing != nil {
		now := strings.Join(c.Standing(), "\n")
		switch {
		case now == c.standing:
		case now == "":
			parts = append(parts, "[beeKeeper: standing] Nothing stands now of what stood before.")
		default:
			parts = append(parts, "[beeKeeper: standing] What stands now:\n- "+strings.ReplaceAll(now, "\n", "\n- "))
		}
		c.standing = now
	}
	parts = append(parts, c.guard.TakeNotes()...)
	if c.Card != nil {
		var l string
		if c.useCompactPrompt() {
			l = c.Card.LateCompact(words)
		} else {
			l = c.Card.Late(words)
		}
		if l != "" {
			if l != c.lastLate || !c.inWindow(l) {
				parts = append(parts, l)
				c.lastLate = l
			}
		}
	}
	// The clock, to the minute, unless the window's newest turn already
	// says this minute.
	now := "[beeKeeper: clock] It is " + time.Now().Format("Monday 2 January 2006, 15:04") + "."
	if c.inLastTurn(now) {
		parts = append(parts, "[beeKeeper] The person says:")
	} else {
		parts = append(parts, now+" The person says:")
	}
	return strings.Join(parts, "\n")
}

// inWindow says whether text is already laid in the window's turns.
func (c *Conversation) inWindow(text string) bool {
	text = strings.TrimSpace(text)
	if text == "" {
		return false
	}
	for _, t := range c.w.Turns {
		if strings.Contains(t.Extra, text) || strings.Contains(t.Text, text) {
			return true
		}
	}
	return false
}

// inLastTurn says whether the newest user turn in the window holds line.
func (c *Conversation) inLastTurn(line string) bool {
	for i := len(c.w.Turns) - 1; i >= 0; i-- {
		if c.w.Turns[i].Role == "user" {
			return strings.Contains(c.w.Turns[i].Extra, line)
		}
	}
	return false
}

// Sayer is a memory that keeps her own replies too (recalled later as
// "said", unchecked). A Memory that is one is told each reply she ends a
// turn with.
type Sayer interface {
	Said(words string) error
}

func (c *Conversation) one(ctx context.Context, p Proposed) (Turn, *Receipt, Step) {
	t := Turn{Seq: c.th.Next(), Role: "tool", CallID: p.CallID, Act: p.Act}
	refuse := func(r *Refusal, step Step) (Turn, *Receipt, Step) {
		c.guard.Refused(p, r)
		t.Text = RefusalText(p.Act, r)
		t.Stub = fmt.Sprintf("[beeKeeper] earlier: %s -> refused (%s)", p.Signature(), r.Rule)
		return t, nil, step
	}
	if p.Refused != nil {
		return refuse(p.Refused, Go)
	}
	gstep := c.guard.See(p)
	switch gstep {
	case Afresh:
		// A conversation's thread cannot be started afresh: it is the one
		// history that cannot be recomputed. Its last step is a compaction.
		c.loop = true
		return refuse(&Refusal{Rule: "withdrawn", Why: p.Act + " is withdrawn after repeats; the window is compacted now",
			Lifts: "answer the person with what you have", Count: 1}, gstep)
	case Withhold:
		return refuse(&Refusal{Rule: "withdrawn", Why: p.Act + " is withdrawn after repeats",
			Lifts: "answer the person with what you have", Count: 1}, gstep)
	}
	if p.Act == "note" {
		text, _ := p.Args["text"].(string)
		if c.Memory != nil {
			if _, err := c.Memory.Note(text, c.Situation); err != nil {
				return refuse(&Refusal{Rule: "memory", Why: err.Error(), Lifts: "a shorter note", Count: 1}, gstep)
			}
		}
		t.Text = "[beeKeeper] noted on the pad, unchecked."
		t.Stub = t.Text
		return t, nil, gstep
	}
	act, _ := find(c.acts, p.Act)
	speaker := c.Speaker
	if speaker == "" {
		speaker = "keeper"
	}
	if c.src == nil {
		c.src = windowSources(c.w, speaker, c.Settings.SourceRun)
	}
	call := Call{ID: fmt.Sprintf("%s-%d", c.Name, t.Seq), Act: p.Act, Realm: act.Realm, Args: p.Args, Why: "the person's request",
		Asked: c.Door, Sources: c.src.Of(p.Args)}
	if c.Owner != nil && c.Door != "" && c.Owner(c.Door) {
		// all of her own words in the thread so far, each turn in order:
		// a later turn ("and the cake one too") is as much what she asked
		call.AskedFor = c.src.Words(speaker, c.Settings.AskedForBytes)
	}
	r := c.Hands.Act(ctx, call)
	if r.Refusal != nil {
		c.guard.Refused(p, r.Refusal)
	}
	body := receiptText(r)
	if r.Outcome == "failed" && r.Refusal == nil {
		body += "\n[beeKeeper] The act failed and did NOT complete. Report the failure/error plainly to the person now without retrying or claiming it succeeded."
	}
	c.src.Result(call, worldText(r)) // what the hand gave, kept for the thread's life, past any compaction
	where := ""
	if len(body) > c.Settings.ClipBytes {
		where = c.shelf.Keep(p.Act, body)
		body, _ = Clip(body, c.Settings.ClipBytes, c.Settings.PreviewBytes, where)
	}
	t.Text = body
	t.Stub = stubOf(p.Signature(), r, len(r.Said), where)
	return t, &r, gstep
}

type shareRefresher interface {
	RefreshShare(context.Context) (engine.Share, error)
}

// effectiveContext returns the engine's current per-slot context size,
// re-attaching if a previous attachment ended (e.g. after an engine restart
// reset Share().Context to 0). Returns 0 if no live context size is known.
func (c *Conversation) effectiveContext(ctx context.Context) int {
	if c.Mind == nil || c.Mind.Engine == nil {
		return 0
	}
	if n := c.Mind.Engine.Share().Context; n > 0 {
		return n
	}
	if r, ok := c.Mind.Engine.(shareRefresher); ok {
		if sh, err := r.RefreshShare(ctx); err == nil && sh.Context > 0 {
			return sh.Context
		}
	}
	return c.Mind.Engine.Share().Context
}

// hardCompactLimit is the prompt-token ceiling above which Conversation.say
// must compact synchronously before answering to avoid overflowing n_ctx.
// Below this ceiling (including between budget.High and hardCompactLimit),
// there is room to answer the keeper immediately and compact post-turn.
func hardCompactLimit(b Budget) int {
	room := b.Context - b.Reply - b.Fixed
	if room <= 0 {
		return b.High
	}
	margin := room / 20 // 5% buffer for meter drift + bottom band
	if margin < 256 {
		margin = 256
	}
	if margin > 2048 {
		margin = 2048
	}
	limit := b.Context - b.Reply - margin
	if limit < b.High {
		return b.High
	}
	return limit
}

// NeedsCompact reports whether the window is past its soft High mark and
// should be compacted between turns (without blocking the keeper's reply).
// Returns false when the engine's context size is unknown (<= 0).
func (c *Conversation) NeedsCompact() bool {
	if c.Mind == nil || c.Mind.Engine == nil {
		return false
	}
	given := c.Mind.Engine.Share().Context
	if given <= 0 {
		return false
	}
	b := BudgetFor(given, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
	return c.Mind.Meter.Tokens(c.w.Messages(), c.tools) > b.High
}

// CompactIfNeeded compacts the window when it is past its soft High mark.
// Intended to run post-turn while idle (and cancelled immediately via ctx if
// the keeper speaks again, leaving the thread untouched when cancelled).
func (c *Conversation) CompactIfNeeded(ctx context.Context, out Out) (bool, error) {
	if out == nil {
		out = func(string, string) {}
	}
	given := c.effectiveContext(ctx)
	if given <= 0 {
		return false, nil
	}
	b := BudgetFor(given, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
	if c.Mind.Meter.Tokens(c.w.Messages(), c.tools) <= b.High {
		return false, nil
	}
	if err := c.compact(ctx, b, out); err != nil {
		return false, err
	}
	return true, nil
}

// compact moves the start of the window, in one step, in layers, cheapest
// first: clear old results to their stubs; then, if that is not enough,
// summarise only the span that is leaving, on the same cached prefix, into
// fixed sections merged into the last summary. The recent tail is kept word
// for word, and a cut never falls between a call and its result.
func (c *Conversation) compact(ctx context.Context, b Budget, out Out) error {
	return c.compacting(ctx, b, out, false)
}

// compactAll is loop control's last step: as compact, but every result in
// the window is cleared to its stub, the newest too, so the repeated act's
// results no longer stand in front of the model; its stubs still say what
// was done.
func (c *Conversation) compactAll(ctx context.Context, b Budget, out Out) error {
	out("fact", "[beeKeeper] loop control: the same act kept coming back; the window is compacted now")
	return c.compacting(ctx, b, out, true)
}

func (c *Conversation) compacting(ctx context.Context, b Budget, out Out, all bool) error {
	m := &c.Mind.Meter
	before := m.Tokens(c.w.Messages(), c.tools)
	cut := c.w.tailStart(m, b.Tail)
	upto := cut
	if all {
		upto = len(c.w.Turns)
	}
	var cleared []int
	trial := c.w
	trial.Turns = append([]Turn{}, c.w.Turns...)
	for i := 0; i < upto; i++ {
		if t := c.w.Turns[i]; t.Role == "tool" && !t.Cleared {
			cleared = append(cleared, t.Seq)
			trial.Turns[i].Cleared = true
		}
	}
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
	if ctx.Err() != nil {
		// Interrupted (e.g. keeper spoke during post-turn idle compaction):
		// abort cleanly without mutating the thread or discarding turns.
		return ctx.Err()
	}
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
	if err := c.th.write(entry{Clip: &t}); err != nil {
		return err
	}
	c.relay() // the window is laid again from the thread, which now holds the clipped result
	return nil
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
	// Not passed on as it comes: the summary is JSON for the window, read
	// whole once it is made, and no person sees it (the call still streams).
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

// releaser sends a reply a sentence at a time, as it is made, and never
// holds one back. Spotting a claim by its words is a guess: where a sentence
// in the first person says an act's claim words ("saved", "ran") and, at the
// end of the turn, no receipt of such an act worked, a note is added after
// the reply saying so. It is a setting (Settings.ClaimNotes) to be measured.
type releaser struct {
	out    func(string)
	acts   []Act
	notes  bool
	buf    strings.Builder
	claims []heldLine
	self   string // the speaker's own name (her persona card's), for the self gate
	// harness is the text the harness laid before her this turn: a line
	// of hers that only echoes it (or any line marked "[beeKeeper") is
	// never passed on.
	harness string
	// clause releases her first clause on its own (at a comma, a colon or
	// a dash after a few words), so a voice can begin on it; then a
	// sentence at a time.
	clause bool
	given  bool // a piece has been released
	// own is her card's examples of her manner: a line of hers that
	// says one of them again is hers (a web answer's "Sources: ..." line,
	// as her card shows it), never the harness's echoed.
	own string
	// stood says the session's latest standing receipt states one of the keys.
	stood func(keys []string) bool
	// onlyUnlock restricts claim checks to fabricated door-unlock claims on
	// routed pure-chat/refuse turns so explanations never false-trigger notDone.
	onlyUnlock bool
}

// heldLine is a line the releaser holds back. A claim names the acts any
// one of which would back it, or, with any, a real act of any kind; a line
// that is no claim is held only to keep the order behind a claim.
type heldLine struct {
	text  string // the line as she said it
	claim bool
	acts  []string
	any   bool
	stand []string // the state keys it names, if it names only states
}

var sentenceEnd = regexp.MustCompile(`[.!?](\s+|$)|\n`)

var clauseEnd = regexp.MustCompile(`[,;:]\s+|\s+(-|–|—)\s+`)

func (r *releaser) feed(s string) {
	r.buf.WriteString(s)
	for {
		b := r.buf.String()
		loc := sentenceEnd.FindStringIndex(b)
		if r.clause && !r.given {
			if k := clauseEnd.FindStringIndex(b); k != nil && (loc == nil || k[0] < loc[0]) && len(strings.Fields(b[:k[0]])) >= 3 {
				loc = k
			}
		}
		if loc == nil || loc[1] == len(b) && !strings.HasSuffix(b, "\n") && !strings.HasSuffix(b, " ") {
			return
		}
		r.buf.Reset()
		r.buf.WriteString(b[loc[1]:])
		r.line(b[:loc[1]])
	}
}

// drop forgets what is unfinished: a stopped reply sends no more.
func (r *releaser) drop() { r.buf.Reset(); r.claims = nil }

func (r *releaser) flush() {
	if s := r.buf.String(); s != "" {
		r.buf.Reset()
		r.line(s)
	}
}

func (r *releaser) line(s string) {
	if r.echo(s) {
		return
	}
	r.given = true
	if r.notes {
		if acts, any := r.claimed(s); len(acts) > 0 || any {
			h := heldLine{text: s, claim: true, acts: acts, any: any}
			if len(acts) == 0 {
				h.stand = standOf(s)
			}
			r.claims = append(r.claims, h)
			return
		}
		if len(r.claims) > 0 {
			r.claims = append(r.claims, heldLine{text: s}) // keeps the order behind a held claim
			return
		}
	}
	r.out(s)
}

// echo says a line is the harness's own words, not hers: marked as the
// harness's ("[beeKeeper"), or a stretch of what it laid before her this
// turn (her card's register line, its example's heading), long enough that
// it is no chance likeness of her own words.
func (r *releaser) echo(s string) bool {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "[beeKeeper") {
		return true
	}
	return len(t) >= 30 && strings.Contains(r.harness, t) && !strings.Contains(r.own, t)
}

var firstPerson = regexp.MustCompile(`(?i)\b(i|i'(ve|ll|m|d)|we|we'(ve|ll|re)|me|us)\b`)

// doneWords are the verbs that say a thing in the world was done: one list,
// here. Only an act of this turn backs one. An offered act's own Claims add
// to it.
var doneWords = []string{"added", "put", "saved", "sent", "set", "made", "created", "wrote", "written",
	"removed", "deleted", "cleared", "trashed", "played", "booked", "scheduled", "reminded", "drafted",
	"noted on", "noted down", "noted in", "done",
	"turned off", "turned on", "switched off", "switched on", "locked"}

// unlockClaimRe catches fabricated claims that a door/lock was or is being
// unlocked, while unlockPolicyRe exempts plain policy refusals ("Unlocking
// requires owner approval / fingerprint / PIN").
var unlockClaimRe = regexp.MustCompile(`(?i)\b(unlocked|unlocking)\b`)
var unlockPolicyRe = regexp.MustCompile(`(?i)\b(requires?|needs?|approval|fingerprint|pin|permitted|allowed|refused?|impossible|unavailable|outside)\b`)

// standing are the phrases that say a state of the world, as data: the phrase
// and the key of the state it names. An act of this turn backs one, and so
// does the session's latest receipt that states the same (standKeys).
var standing = []struct{ say, key string }{
	{"on the list", "list"}, {"on your list", "list"}, {"on the shopping list", "list"},
	{"on your shopping list", "list"},
	{"on the calendar", "calendar"}, {"on your calendar", "calendar"}, {"in your calendar", "calendar"},
	{"playing now", "playing"}, {"now playing", "playing"},
	{"ready", "ready"}, {"in your drafts", "draft"}, {"in your inbox", "inbox"}, {"on its way", "sent"},
}

// standKeys are the words a receipt may carry to state each key.
var standKeys = map[string][]string{
	"playing": {"playing"}, "list": {"list"}, "calendar": {"calendar"}, "ready": {"ready", "draft"},
	"draft": {"draft"}, "inbox": {"inbox", "mail"}, "sent": {"sent"},
}

// stopWords in a later receipt of the same act end a state its earlier one stated.
var stopWords = []string{"stopped", "removed", "discarded", "cancelled", "canceled", "refused", "failed", "held"}

// notYet marks a sentence that is a plan, an offer, a question, or an honest
// failure/refusal report: "I'll put it there" or "Turning it off failed"
// claims nothing succeeded.
var notYet = regexp.MustCompile(`(?i)\b(i'll|we'll|she'll|he'll|they'll|it'll|you'll|will|going to|let me|shall|would|can|could|should|want|need|if|not|no|nothing|never|yet|isn't|hasn't|haven't|wasn't|didn't|won't|cannot|can't|couldn't|failed|fail|timeout|timed out|refused|unable|unreachable|error)\b|\?\s*$`)

// pseudoAct is a bracketed line made to look like an act's record: "[note:
// added milk]". Only the harness writes those; hers is words.
var pseudoAct = regexp.MustCompile(`^\s*\[[a-z][a-z _-]*:`)

func wordRe(w string) *regexp.Regexp {
	return regexp.MustCompile(`\b` + strings.ReplaceAll(regexp.QuoteMeta(strings.ToLower(w)), `\ `, `\s+`) + `\b`)
}

func altOf(ws []string) string {
	var p []string
	for _, w := range ws {
		p = append(p, strings.ReplaceAll(regexp.QuoteMeta(w), `\ `, `\s+`))
	}
	return `\b(` + strings.Join(p, "|") + `)\b`
}

// thirdPersonDoneWords are unambiguous world-state mutations that indicate an
// action claim even in third-person prose without "I"/"we"/self-name (omitting
// everyday English words like "done", "made", "put", "saved", "set" that cause
// false positives in casual chat such as "the day is done" or "saved work").
var thirdPersonDoneWords = []string{"added", "sent", "created", "wrote", "written",
	"removed", "deleted", "cleared", "trashed", "played", "booked", "reminded", "drafted",
	"noted on", "noted down", "noted in",
	"turned off", "turned on", "switched off", "switched on", "locked",
	"is scheduled", "was scheduled", "is set for", "timer is set", "timer set", "is saved", "was saved"}

// openDoneWords are doneWords valid at the start of a subjectless confirmation
// ("Done.", "Added.", "Set for 22:15."), excluding bare imperative "Set ..."
// ("Set one, walk away, it rings when the time's up.").
var openDoneWords = []string{"added", "put", "saved", "sent", "set for", "set to", "set at", "made", "created", "wrote", "written",
	"removed", "deleted", "cleared", "trashed", "played", "booked", "scheduled", "reminded", "drafted",
	"noted on", "noted down", "noted in", "done",
	"turned off", "turned on", "switched off", "switched on", "locked"}

var doneAlt = func() string {
	ws := append([]string{}, doneWords...)
	for _, st := range standing {
		ws = append(ws, st.say)
	}
	return altOf(ws)
}()

var thirdPersonDoneAlt = func() string {
	ws := append([]string{}, thirdPersonDoneWords...)
	for _, st := range standing {
		ws = append(ws, st.say)
	}
	return altOf(ws)
}()

var openDoneAlt = func() string {
	ws := append([]string{}, openDoneWords...)
	for _, st := range standing {
		ws = append(ws, st.say)
	}
	return altOf(ws)
}()

var doneRe = regexp.MustCompile(`(?i)` + doneAlt)
var thirdPersonDoneRe = regexp.MustCompile(`(?i)` + thirdPersonDoneAlt)
var verbRe = regexp.MustCompile(`(?i)` + altOf(doneWords))
var stopRe = regexp.MustCompile(`(?i)` + altOf(stopWords))

// standOf is the state keys a sentence names, when it names only states (a
// done-verb in it is backed by an act of this turn alone).
func standOf(s string) (keys []string) {
	if verbRe.MatchString(s) {
		return nil
	}
	for _, st := range standing {
		if wordRe(st.say).MatchString(strings.ToLower(s)) {
			keys = append(keys, st.key)
		}
	}
	return keys
}

// openDone is a sentence with no subject that opens on a done-word, after at
// most a short noun phrase: "Added.", "Done, set for 22:15.", "Oat milk,
// added to list."
var openDone = regexp.MustCompile(`(?i)^\W*(?:[\w' -]{1,40},\s*)?` + openDoneAlt)

// ownWords says the sentence is the speaker's own report: first person, or her
// own name, or no subject and opening on a done-word.
func (r *releaser) ownWords(s string) bool {
	if firstPerson.MatchString(s) {
		return true
	}
	if r.self != "" && wordRe(r.self).MatchString(strings.ToLower(s)) {
		return true
	}
	return openDone.MatchString(strings.TrimSpace(s))
}

// claimed says what a sentence claims: the offered acts whose claim words it
// says (any one of them, done, backs it), or any, a real act of any kind.
func (r *releaser) claimed(s string) (acts []string, any bool) {
	if pseudoAct.MatchString(s) {
		return nil, true
	}
	if notYet.MatchString(s) {
		return nil, false
	}
	if unlockClaimRe.MatchString(s) && !unlockPolicyRe.MatchString(s) {
		// Unlocking a lock is never backed by smart_home or chat acts;
		// require a literal worked "unlock" receipt so fabricated door-unlock
		// replies are always intercepted in code.
		return []string{"unlock"}, false
	}
	if r.onlyUnlock {
		return nil, false
	}
	low := strings.ToLower(s)
	// A specific world-state mutation or standing claim, whoever the sentence
	// names, is a claim about the world ("Oat milk is on the list.",
	// "Front door is locked."), while avoiding false positives on idiomatic
	// third-person English ("the day is done", "saved computation").
	if !r.ownWords(s) {
		return nil, thirdPersonDoneRe.MatchString(s)
	}
	for _, a := range r.acts {
		for _, w := range a.Claims {
			if wordRe(w).MatchString(low) {
				acts = append(acts, a.Name)
				break
			}
		}
	}
	if len(acts) == 0 && doneRe.MatchString(s) {
		any = true
	}
	return acts, any
}

// backed says a receipt of this turn backs the claim: one of the acts it
// names worked, or, for any, an act that worked and is not her pad, a read
// or her mouth.
func (r *releaser) backed(h heldLine, worked map[string]bool) bool {
	for _, a := range h.acts {
		if worked[a] {
			return true
		}
	}
	if !h.any {
		return false
	}
	for _, a := range r.acts {
		if worked[a.Name] && !a.Own && !a.Reads && a.Answers == "" {
			return true
		}
	}
	return len(h.stand) > 0 && r.stood != nil && r.stood(h.stand)
}

// settle, at the end of a round's acts or a turn, releases what was held:
// a line that is no claim, or a claim a worked receipt backs, as it is; a
// claim no receipt backs is replaced by the harness's plain line saying
// nothing did it. It returns the claims replaced, as she said them.
func (r *releaser) settle(worked map[string]bool, tried map[string]string) []string {
	var bad []string
	for _, h := range r.claims {
		if !h.claim || r.backed(h, worked) {
			r.out(h.text)
			continue
		}
		came := ""
		for _, a := range h.acts {
			if o, ok := tried[a]; ok {
				came = "; " + a + " came back " + o
			}
		}
		t := strings.TrimSpace(h.text)
		bad = append(bad, t)
		r.out(fmt.Sprintf("\n[beeKeeper: not done: nothing in this turn did %q%s]\n", t, came))
	}
	r.claims = nil
	return bad
}

func notDone(bad []string) string {
	return "[beeKeeper: not done: nothing in this turn did " + `"` + strings.Join(bad, `" or "`) + `"` +
		". Do it with an act, send a bee, or say you cannot.]"
}

// replaceClaims puts the harness's line where her claims stood, for her window.
func replaceClaims(text string, bad []string) string {
	for _, b := range bad {
		text = strings.Replace(text, b, fmt.Sprintf("[beeKeeper: not done: nothing in this turn did %q]", b), 1)
	}
	return text
}

// selfName is the name her persona card gives her ("" with no card).
func (c *Conversation) selfName() string {
	if c.Card == nil {
		return ""
	}
	return c.Card.Name
}

// room is the most the reply may run to: the reply's budget, or what is
// left of the context after the window, if that is less (the old Hive's
// room-aware cap), never under 64.
func (c *Conversation) room(msgs []engine.Message) int {
	given := c.Mind.Engine.Share().Context
	if given <= 0 {
		return c.Settings.ReplyTokens
	}
	left := given - c.Mind.Meter.Tokens(msgs, c.tools) - 16
	n := c.Settings.ReplyTokens
	if left < n {
		n = left
	}
	if n < 64 {
		n = 64
	}
	return n
}

// StripWake takes a wake phrase off the start of words, with the comma or
// stop after it, whatever its case: "Hey hive, the bins" is "the bins".
// Words that are only the phrase are left as they are.
func StripWake(words string, wake []string) string {
	t := strings.TrimSpace(words)
	low := strings.ToLower(t)
	for _, w := range wake {
		w = strings.ToLower(strings.TrimSpace(w))
		if w == "" || !strings.HasPrefix(low, w) || len(t) == len(w) {
			continue
		}
		if next := t[len(w)]; next != ' ' && next != ',' && next != '.' && next != '!' && next != ':' {
			continue
		}
		rest := strings.TrimLeft(t[len(w):], " ,.!:")
		if rest != "" {
			return rest
		}
	}
	return words
}
