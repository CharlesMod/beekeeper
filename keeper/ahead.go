package keeper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"
	"unicode"

	"github.com/CharlesMod/beekeeper/engine"
)

// An answer begun ahead: she plans while the person talks. Her mind begins
// answering on the person's words so far (the ears' partial words), and her
// first clause is released as "ahead", for a voice to make ready as sound
// and hold. When the words grow, the answer is begun again on the longer
// words: the old call is cancelled at once (the engine cancels the model
// server's call when its stream closes), and the new one goes to the same
// slot on the same window, the same bottom band laid once for the turn, so
// only the new words are read (the persona, the history and the band stay
// in the model server's cache: cache_prompt on her own slot, which the
// engine keeps hers by her attachment). When the person ends:
//
//   - Final(words) with the words the answer was begun on (case,
//     punctuation and spacing aside): "confirmed". The answer stands; what
//     was released ahead is hers to say now, and the rest comes as "text".
//   - Final(words) with other words: "changed". The answer begun ahead is
//     dropped, and she answers afresh on the final words (still on the warm
//     cache: only the words are new).
//   - Confirm(words): the door judged the final words do not change what she
//     began (a word of thanks added, a misheard word put right): the answer
//     stands whatever the words.
//   - Drop(): no turn came after all (a cough, a false start): the answer is
//     dropped and nothing of it is kept; her window is as it was.
//
// An answer begun ahead is a voice turn: her mind's reasoning is off, so her
// first words come first. No act she proposes runs before her answer stands:
// an act waits for "confirmed" and then runs as in any turn.
//
// What the Out is told, beyond a turn's usual kinds:
//   - "ahead": a piece of the answer begun ahead (its first clause, then a
//     sentence at a time), to be made ready, not said;
//   - "ahead-act": the answer's first act, as soon as the stream has made it
//     whole: "act" or "act bee=NAME" for an act that sends a bee. Nothing
//     runs on it (acts wait for "confirmed"): it is the early word of which
//     hand her mind reaches for, made binding by "confirmed";
//   - "ahead-end": the answer begun ahead is whole; its numbers and its first act;
//   - "replaced": the answer begun ahead on these words is superseded by one
//     on longer words: what it gave as "ahead" is void;
//   - "confirmed": the answer stands; every "ahead" piece given so far is to
//     be said now, in order (the text is those pieces);
//   - "changed": the answer begun ahead is void; the fresh answer follows;
//   - "dropped": the answer begun ahead is void, and no turn follows.
type ahead struct {
	words, extra string
	pending      []string // what the turn's band took from the conversation, given back on Drop
	standing     string
	lastLate     string
	out          Out
	cancel       context.CancelFunc
	done         chan struct{}
	rep          engine.Reply
	err          error
	rel          *releaser
	tap          *spoken

	mu    sync.Mutex
	act   string           // the first act, once the stream made it whole ("" before)
	given []string         // released before it stood
	sent  *strings.Builder // the turn's words once it stands
	sink  func(string)
}

func (a *ahead) release(s string) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sent != nil {
		a.sent.WriteString(s)
	} else {
		a.given = append(a.given, s)
	}
	a.sink(s)
}

// stop cancels the call and waits for it to return (at once: the stream is
// closed by the cancel).
func (a *ahead) stop() {
	a.cancel()
	<-a.done
}

// wait waits for the answer begun ahead to end; a turn stopped meanwhile
// (the person cut in) stops it at once.
func (a *ahead) wait(ctx context.Context) (engine.Reply, error) {
	select {
	case <-a.done:
	case <-ctx.Done():
		a.stop()
		a.rep.Finish = "stopped"
	}
	return a.rep, a.err
}

// adopt makes the answer the turn's: what it gave ahead is the turn's words
// so far, said "confirmed", and what it releases from now on goes as text.
func (a *ahead) adopt(sent *strings.Builder, out Out) *releaser {
	a.mu.Lock()
	defer a.mu.Unlock()
	so := strings.Join(a.given, "")
	sent.WriteString(so)
	a.sent = sent
	a.sink = func(s string) { out("text", s) }
	out("confirmed", so)
	return a.rel
}

// Ahead begins her answer on the person's words so far, or begins it again
// when the words have grown, and returns at once: the answer streams to out
// as "ahead" pieces. Words that are the same as the answer's (case,
// punctuation and spacing aside) change nothing. A window over its high
// mark begins nothing ahead: the final words take the usual way, which
// compacts first.
func (c *Conversation) Ahead(ctx context.Context, words string, out Out) {
	if out == nil {
		out = func(string, string) {}
	}
	words = StripWake(words, c.Wake)
	if strings.TrimSpace(words) == "" {
		return
	}
	a0 := c.ahead
	if a0 != nil && SameWords(a0.words, words) {
		return
	}
	a := &ahead{words: words, out: out, done: make(chan struct{})}
	if a0 != nil {
		a0.stop()
		a0.out("replaced", a0.words)
		a.extra, a.pending, a.standing, a.lastLate = a0.extra, a0.pending, a0.standing, a0.lastLate
	} else {
		if given := c.effectiveContext(ctx); given > 0 {
			budget := BudgetFor(given, c.w.Fixed(&c.Mind.Meter, c.tools), c.Settings)
			probe := append(c.w.Messages(), engine.Message{Role: "user", Content: words})
			if c.Mind.Meter.Tokens(probe, c.tools) > hardCompactLimit(budget) {
				c.ahead = nil
				return
			}
		}
		a.pending, a.standing, a.lastLate = c.pending, c.standing, c.lastLate
		// The band is laid once for the turn, on the first words heard:
		// every answer begun again, and the final one, lay the same band,
		// so the cache holds it. (Its recall is by what memory last heard:
		// the person's words go to memory only once they are final.)
		a.extra = c.bottom(words)
	}
	u := Turn{Seq: c.th.Next(), Role: "user", Text: words, Extra: a.extra}
	w := c.w
	w.Turns = append(append([]Turn(nil), c.w.Turns...), u)
	msgs := w.Messages()
	a.sink = func(s string) { out("ahead", s) }
	a.rel = &releaser{out: a.release, acts: c.acts, notes: c.Settings.ClaimNotes, self: c.selfName(),
		harness: c.w.Top + "\n" + c.w.Middle + "\n" + a.extra, clause: true, own: c.examples()}
	cctx, cancel := context.WithCancel(ctx)
	a.cancel = cancel
	c.ahead = a
	sampler := "rp"
	if c.useCompactPrompt() {
		sampler = "official"
	}
	q := engine.Request{Messages: msgs, Tools: c.tools, ToolChoice: "auto", Sampler: sampler, MaxTokens: c.room(msgs), Slot: c.Slot, Think: "off", ContextKey: c.ContextKey}
	feed := a.rel.feed
	if tok := c.OnToken; tok != nil {
		feed = func(s string) { tok(s); a.rel.feed(s) }
	}
	a.tap = newSpoken(c.acts, feed) // her words in a speak call, made ready as they come
	a.tap.onAct = func(act, bee string) {
		if bee != "" {
			act += " bee=" + bee
		}
		a.mu.Lock()
		a.act = act
		a.mu.Unlock()
		out("ahead-act", act)
	}
	q.OnTool = a.tap.piece // on every draft: its first act is said as soon as it is whole
	go func() {
		defer close(a.done)
		a.rep, a.err = c.Mind.ask(cctx, "conversation", c.Name, 1, q, feed)
		if cctx.Err() == nil && a.err == nil {
			a.mu.Lock()
			think := "no reasoning"
			if n := len(a.rep.Reasoning); n > 0 {
				think = fmt.Sprintf("reasoning %d chars", n)
			}
			act := a.act
			if act == "" {
				act = "none"
			}
			a.out("ahead-end", a.rep.Numbers.String()+", first word after "+a.rep.Numbers.First.Round(time.Millisecond).String()+", "+think+", first act "+act)
			a.mu.Unlock()
		}
	}()
}

// Aheading says whether an answer is begun ahead, and on which words.
func (c *Conversation) Aheading() (string, bool) {
	if c.ahead == nil {
		return "", false
	}
	return c.ahead.words, true
}

// Final takes the person's final words of the turn. The same words as her
// answer begun ahead was begun on (SameWords): the answer stands
// ("confirmed"). Other words: it is dropped ("changed") and she answers
// afresh. With no answer begun ahead, the turn is taken as a voice turn.
// The bool says whether the answer begun ahead stood.
func (c *Conversation) Final(ctx context.Context, words string, out Out) (string, bool, error) {
	if out == nil {
		out = func(string, string) {}
	}
	a := c.ahead
	if a != nil && SameWords(StripWake(words, c.Wake), a.words) {
		r, err := c.Confirm(ctx, words, out)
		return r, true, err
	}
	way := turnWay{think: "off", clause: true}
	if a != nil {
		c.ahead = nil
		a.stop()
		a.out("changed", a.words)
		way.extra, way.laid = a.extra, true
	}
	r, err := c.say(ctx, words, way, out)
	return r, false, err
}

// Confirm keeps the answer begun ahead as the turn's answer, whatever the
// final words (the door judged they do not change it): "confirmed", then
// the rest of it as text, its acts run as in any turn. The person's final
// words go to memory; the turn is laid as her mind read it.
func (c *Conversation) Confirm(ctx context.Context, words string, out Out) (string, error) {
	a := c.ahead
	if a == nil {
		r, _, err := c.Final(ctx, words, out)
		return r, err
	}
	c.ahead = nil
	return c.say(ctx, words, turnWay{extra: a.extra, laid: true, think: "off", first: a}, out)
}

// Drop drops the answer begun ahead: no turn came. Nothing of it is kept,
// and what its band took from the conversation (lines owed to the next
// turn) is given back.
func (c *Conversation) Drop() {
	a := c.ahead
	if a == nil {
		return
	}
	c.ahead = nil
	a.stop()
	a.out("dropped", a.words)
	c.pending = append(append([]string(nil), a.pending...), c.pending...)
	c.standing = a.standing
	c.lastLate = a.lastLate
}

// Within says whether the words so far, a, are b's words or the start of
// them (case, punctuation and spacing aside): the person has not gone on
// past b.
func Within(a, b string) bool {
	pa, pb := plain(a), plain(b)
	return pa == pb || strings.HasPrefix(pb, pa+" ")
}

// SameWords says whether two hearings of a person's words are the same
// words: case, punctuation and spacing aside.
func SameWords(a, b string) bool { return plain(a) == plain(b) }

func plain(s string) string {
	f := strings.FieldsFunc(strings.ToLower(s), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '\'' })
	return strings.Join(f, " ")
}
