package bee_test

// heldcut_test.go — her turn after her memory's window let passes go is
// seated on a mind whose combs each hold just her call's context. Seen live:
// the door counted her comb at what it held before the passes went, so every
// turn after needed more than a comb holds and was refused, until the Nurse
// was started again.

import (
	"encoding/json"
	"strconv"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/nursery/standin"
)

// Her turns are answered until her window has let a pass go; the turn after
// is seated and its mind asked, never refused as a call that could not fit.
func TestHerTurnAfterHerWindowLetsPassesGoIsSeated(t *testing.T) {
	var replies []standin.Reply
	for i := 1; i <= 16; i++ {
		replies = append(replies, sayIt("reply "+strconv.Itoa(i)+strings.Repeat(" and so on", 20)))
	}
	k := newTalk(t, talkRig{ctx: 1900, replies: replies})
	live := k.follow(t, "")
	sent := func() int {
		resp, err := standin.Get(k.engine.URL, "/standin")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var s struct{ Sent []standin.Sent }
		json.NewDecoder(resp.Body).Decode(&s)
		return len(s.Sent)
	}
	// turn says one turn and reads her thread to its pass's end, or to her
	// saying she waits, which on this mind only a refusal brings
	turn := func(words string) {
		t.Helper()
		k.say(t, words)
		for {
			l := live.next()
			if l.Waits != "" {
				t.Fatalf("RED: her turn %q was not seated: %s", words, l.Waits)
			}
			if l.End != "" {
				return
			}
		}
	}
	let := false
	for n := 1; !let; n++ {
		if n > 12 {
			t.Fatal("her window never let a pass go")
		}
		turn("turn " + strconv.Itoa(n))
		past, _, stop, err := k.flights.Follow(k.fl.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		stop()
		let = len(past) > 0 && past[0].N > 1
	}
	before := sent()
	turn("and the next")
	if sent() != before+1 {
		t.Errorf("her turn after her window let passes go was not asked of her mind: %d calls before, %d after", before, sent())
	}
}
