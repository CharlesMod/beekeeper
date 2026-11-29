package bee_test

// bound_test.go — a reply a person reads is bounded in tokens by her card's
// call, sent the engine as its own bound (n_predict). Seen on a real card:
// a reply sent no bound ran 30,442 tokens to its comb's end and held a card
// for eighteen minutes. Reaching the bound is told to the person and kept
// as a fact, never silent.

import (
	"context"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
)

// boundMind writes one piece and ends at the bound it was sent, as the
// engine does when its n_predict is spent.
type boundMind struct {
	bee.Minds
	sent chan int
}

func (m boundMind) Ask(_ context.Context, a bee.Asking) (bee.Answer, error) {
	m.sent <- a.Reply
	text := "Bees dance to tell the hive where the flowers are"
	if a.Each != nil {
		a.Each(text)
	}
	return bee.Answer{Text: text, Cut: true, Written: a.Reply}, nil
}

// Her card's call says the bound, far above an essay a person asks for (800
// words are about 1,100 tokens by the engine's count); her call is sent it.
// A reply that reaches it is ended: the person is told under her words that
// it was cut short, and her thread carries the fact (written, bound).
func TestAReplyAPersonReadsEndsAtItsBoundAndSaysSo(t *testing.T) {
	m := boundMind{sent: make(chan int, 4)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
	bound := k.card.Calls[0].Reply
	if bound < 2*1100 {
		t.Fatalf("her card's call bounds a reply at %d tokens: an essay a person asks for would meet it", bound)
	}
	live := k.follow(t, "")
	k.say(t, "write about 800 words on why bees dance")
	if got := <-m.sent; got != bound {
		t.Fatalf("her call was sent a bound of %d tokens, her card's is %d", got, bound)
	}
	check := func(who string, e *ear) {
		var words string
		var cut *bee.Cut
		for {
			l := e.next()
			if l.Words != "" {
				words += l.Words
			}
			if l.Cut != nil {
				cut = l.Cut
			}
			if l.End != "" {
				if l.End != bee.Missed {
					t.Errorf("%s: her pass ended %s, want %s", who, l.End, bee.Missed)
				}
				break
			}
		}
		switch {
		case cut == nil:
			t.Errorf("RED: %s read no fact of the cut", who)
		case cut.Written != bound || cut.Bound != bound:
			t.Errorf("%s: the cut's fact says written %d, bound %d; want %d, %d", who, cut.Written, cut.Bound, bound, bound)
		}
		if !strings.HasPrefix(words, "Bees dance to tell the hive where the flowers are") || !strings.Contains(words, "Cut short") {
			t.Errorf("RED: %s was told %q: her words, then that they were cut short", who, words)
		}
	}
	check("one who followed", live)
}

// seatMind is a mind of exactly her call's context, admitting as the minds'
// door does (door/minds/admit.go): a call needs what its comb holds of its
// context, what it will read, and the most it may write, within the context.
type seatMind struct {
	bee.Minds
	ctx   int
	held  int // what its comb holds of her context
	fits  chan bool
	room  int // the card's answer room, which her memory window leaves free
	calls int
}

func (m *seatMind) Ask(_ context.Context, a bee.Asking) (bee.Answer, error) {
	m.fits <- m.held+a.Prefill+a.Reply <= m.ctx
	text := "Noted."
	if a.Each != nil {
		a.Each(text)
	}
	prompt, wrote := m.held+a.Prefill, 8
	if m.calls == 0 {
		// one long pass fills her window to just under where it is cut: the
		// window keeps three quarters of what her context leaves past the
		// system text and the card's answer room
		wrote = (m.ctx-prompt-m.room)*3/4 - 8
	}
	m.calls++
	m.held = prompt + wrote
	return bee.Answer{Text: text, Prompt: prompt, Written: wrote}, nil
}

// Her bound is a guard never felt: a turn of hers when her memory window is
// full is admitted on a mind that holds exactly her call's context, as it
// was before her reply was bounded. What she is sent as her bound is never
// more than the room her thread leaves in that context.
func TestHerTurnWithAFullMemoryIsAdmittedOnAMindOfHerCallsContext(t *testing.T) {
	m := &seatMind{fits: make(chan bool, 4)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
	ctx := k.card.Calls[0].Ctx
	m.ctx, m.room = ctx, k.card.Budget.AnswerTokens
	live := k.follow(t, "")
	k.say(t, "hello")
	if !<-m.fits {
		t.Fatalf("her first turn was not admitted on a mind of %d tokens", ctx)
	}
	for l := live.next(); l.End == ""; l = live.next() {
	}
	k.say(t, "and again")
	if !<-m.fits {
		t.Errorf("RED: her turn with a full memory window needs more than her call's context of %d: a mind that seats her call refuses it", ctx)
	}
}

// runMind writes to the bound it is sent on the passes listed (cut), else a
// short answer, its comb holding what it read and wrote, as an engine's does.
type runMind struct {
	bee.Minds
	sent  chan int
	held  int
	runs  map[int]bool
	calls int
}

func (m *runMind) Ask(_ context.Context, a bee.Asking) (bee.Answer, error) {
	m.sent <- a.Reply
	text := "Bees dance."
	if a.Each != nil {
		a.Each(text)
	}
	prompt, wrote, cut := m.held+a.Prefill, 20, false
	if m.runs[m.calls] {
		wrote, cut = a.Reply, true
	}
	m.calls++
	m.held = prompt + wrote
	return bee.Answer{Text: text, Prompt: prompt, Written: wrote, Cut: cut}, nil
}

// Two replies run to their bound in a row: the first meets her card's guard,
// the second the room her thread left, and the person is told which in
// other words, the fact saying it too. The ordinary turn after them is given
// at least her card's answer room: her memory's window is cut first, by the
// fact of the room.
func TestAReplyAfterTwoRunToTheirBoundHasHerAnswersRoom(t *testing.T) {
	m := &runMind{sent: make(chan int, 8), runs: map[int]bool{0: true, 1: true}}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
	guard, answer := k.card.Calls[0].Reply, k.card.Budget.AnswerTokens
	live := k.follow(t, "")
	var cuts []*bee.Cut
	var said []string
	for _, ask := range []string{"write me a very long story", "go on, longer", "what is two plus two"} {
		k.say(t, ask)
		b := <-m.sent
		var words string
		var cut *bee.Cut
		for l := live.next(); l.End == ""; l = live.next() {
			words += l.Words
			if l.Cut != nil {
				cut = l.Cut
			}
		}
		cuts, said = append(cuts, cut), append(said, words)
		if len(cuts) == 3 && b < answer {
			t.Errorf("RED: the ordinary turn after two replies run to their bound was given %d tokens, under her card's answer of %d; told %q", b, answer, words)
		}
	}
	if cuts[0] == nil || cuts[1] == nil || cuts[2] != nil {
		t.Fatalf("the cuts were %+v, %+v, %+v: the first two replies met their bound, the third did not", cuts[0], cuts[1], cuts[2])
	}
	if cuts[0].Bound != guard || cuts[0].Lesser != "guard" || cuts[1].Bound >= guard || cuts[1].Lesser != "room" {
		t.Errorf("RED: the cuts' facts %+v and %+v do not say the first met her card's guard and the second the room her thread left", *cuts[0], *cuts[1])
	}
	if cuts[0].Said == cuts[1].Said || !strings.Contains(said[1], "room") {
		t.Errorf("RED: the person read %q and %q: the guard and the room told apart", cuts[0].Said, cuts[1].Said)
	}
}
