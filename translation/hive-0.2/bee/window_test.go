package bee_test

// window_test.go — her window is cut to the context of the mind that seats
// her call, as that mind said it, and to her card's number only where no
// mind has said (docs/spec/steps/B1.md). A mind given less than her card's
// least is refused before it serves (frame's
// TestOnlyAWholeReadingSaysAModelNeverServesThere), so no mind of less ever
// answers her.

import (
	"context"
	"strconv"
	"testing"

	"github.com/CharlesMod/hive/bee"
)

// gaveMind is a mind of a context the engine gave: its comb holds what it
// read and wrote, its first answer is long, and every answer says what the
// mind holds, as the minds' door does.
type gaveMind struct {
	bee.Minds
	ctx   int
	long  int // the tokens its first answer writes
	held  int
	turns chan int // the turns each call was sent
}

func (m *gaveMind) Ask(_ context.Context, a bee.Asking) (bee.Answer, error) {
	m.turns <- len(a.Turns)
	text := "Noted."
	if a.Each != nil {
		a.Each(text)
	}
	prompt, wrote := m.held+a.Prefill, 8
	if m.long > 0 {
		wrote, m.long = m.long, 0
	}
	m.held = prompt + wrote
	return bee.Answer{Text: text, Prompt: prompt, Written: wrote, Ctx: m.ctx}, nil
}

// A thread of 100,000 tokens on a mind that gave 131,072 is laid whole on
// her next turn; on a mind that gave 8,192, her card's least, the same
// thread is cut as it always was. Here the thread is one pass, her newest,
// which her window never lets go (bee.Window); a thread of many passes past
// three quarters of what her context leaves is moved to half, as her window
// always moved, now of the context her mind gave (TestTheWindowMovesSeldom).
func TestHerWindowIsCutToTheContextHerMindGave(t *testing.T) {
	for _, c := range []struct {
		gave int
		cut  bool
	}{
		{gave: 131072, cut: false},
		{gave: 8192, cut: true},
	} {
		t.Run(strconv.Itoa(c.gave), func(t *testing.T) {
			m := &gaveMind{ctx: c.gave, long: 100000, turns: make(chan int, 4)}
			k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
			if least := k.card.Calls[0].Ctx; least >= 100000 {
				t.Fatalf("her card's least is %d: the thread would fit it", least)
			}
			live := k.follow(t, "")
			k.say(t, "tell me everything")
			first := <-m.turns
			for l := live.next(); l.End == ""; l = live.next() {
			}
			k.say(t, "and then")
			second := <-m.turns
			if laid := second > first; laid == c.cut {
				t.Errorf("RED: on a mind that gave %d, her 100,000-token thread laid whole: %v (turns %d, then %d); want %v", c.gave, laid, first, second, !c.cut)
			}
		})
	}
}
