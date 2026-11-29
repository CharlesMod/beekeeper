package bee_test

import (
	"testing"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/hum"
	"github.com/CharlesMod/hive/nursery/standin"
)

// Her pulse, told (M10 item 5, row 35): a pass no person woke that says
// something is a tell, under its words: what it answers by the event's own
// name and teller, never her words, and the event's time beside the tell's,
// so the time from event to tell is read, on the hum alone as on her thread.
// Silence is no tell. Past the
// keeper's tells a day, a tell stays on her thread, quiet: no notification.
func TestHerPulseIsToldWithTheEventItAnswers(t *testing.T) {
	k := newTalk(t, talkRig{replies: []standin.Reply{sayIt("The clerk is done."), {}, sayIt("And the second.")}})
	k.flights.SetTellsADay(1)
	live := k.follow(t, "")
	tell := func(words string) hum.Event {
		e, err := k.hum.Say(hum.Event{Name: "bee.told"}, bee.Told{Flight: "clerk.a1", Bee: "clerk", Words: words})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	// the tell line of the next wake, or nil at its rest; a rest before
	// any line of a pass is the one she was at
	next := func() *bee.Tell {
		begun := false
		var got *bee.Tell
		for {
			l := live.next()
			if l.Tell != nil {
				got = l.Tell
			}
			if l.Rest && begun {
				return got
			}
			begun = begun || l.N > 0
		}
	}

	said := tell("the report is done")
	got := next()
	if got == nil {
		t.Fatal("RED: a pass no person woke said something and was not told")
	}
	if s := got.At.Sub(said.At).Seconds(); got.S == nil || len(got.About) != 1 || got.About[0] != "word from clerk" || !got.Since.Equal(said.At) ||
		s < 0 || *got.S < s-0.001 || *got.S > s+0.001 || got.Quiet {
		t.Errorf("the tell does not carry the event it answers and its time: %+v, the event at %v", got, said.At)
	}
	// on the hum: the tell, beside the event it answers, its flight and pass
	pulses, _, _ := k.hum.Since(0, "pulse.told")
	var p bee.Pulse
	if len(pulses) != 1 || pulses[0].Decode(&p) != nil || p.Flight == "" || p.N == 0 || !p.Since.Equal(said.At) || !p.At.Equal(got.At) || len(p.About) != 1 || p.About[0] != "word from clerk" {
		t.Errorf("RED: the tell is not on the hum with the event it answers: %d said, %+v", len(pulses), p)
	}
	tell("nothing worth saying")
	if got := next(); got != nil {
		t.Errorf("a silence was told: %+v", got)
	}
	tell("the second report is done")
	if got := next(); got == nil || !got.Quiet {
		t.Errorf("a tell past the keeper's one a day was not quiet: %+v", got)
	}
}
