package bee_test

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
)

// seatingMind never seats her first call: it waits, as the door waits in
// admission for a comb, until her stop, and comes back as the door does,
// with the bare context error. Her next call it answers, saying what it
// was asked.
type seatingMind struct {
	bee.Minds
	in    chan struct{}
	asked chan []bee.Turn
	first *bool
}

func (m seatingMind) Ask(ctx context.Context, a bee.Asking) (bee.Answer, error) {
	if !*m.first {
		*m.first = true
		m.in <- struct{}{}
		<-ctx.Done()
		return bee.Answer{}, ctx.Err()
	}
	m.asked <- a.Turns
	return bee.Answer{Text: "Yes."}, nil
}

// A person's stop that comes while her call is still being seated is a call
// never made: the pass ends stopped, the stopped words are not asked again
// with the next, and no call is shown as laid, for none was sent.
func TestAStopWhileHerCallIsSeatedEndsThePassStopped(t *testing.T) {
	m := seatingMind{in: make(chan struct{}, 1), asked: make(chan []bee.Turn, 1), first: new(bool)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
	live := k.follow(t, "")
	k.say(t, "tell me a story")
	<-m.in
	k.post(t, "/v1/thread/stop", "{}")
	if got := strings.Join(live.wake(), "\n"); !strings.Contains(got, "1 end: stopped") {
		t.Errorf("RED: stopped while her call was seated, the pass did not end stopped:\n%s", got)
	}
	if _, err := k.flights.Laid(k.fl.ID); !errors.As(err, new(bee.NotLaid)) {
		t.Errorf("RED: a call never sent is shown as laid: %v", err)
	}
	k.say(t, "never mind")
	turns := <-m.asked
	if last := turns[len(turns)-1]; strings.Contains(last.Content, "tell me a story") {
		t.Errorf("RED: the stopped words were kept and asked again with the next: %q", last.Content)
	}
	live.wake()
}
