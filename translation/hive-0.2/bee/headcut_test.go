package bee_test

// headcut_test.go — a line of the hive's own that her mind writes back at
// the head of its reply is the hindbrain's to cut: never shown, spoken or
// kept as her words, and the flight's record says it was cut.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
)

// headMind answers her calls itself, piece by piece as a mind streams, each
// reply made from the clock's line her newest turn carries; what every call
// was sent is handed to the test.
type headMind struct {
	bee.Minds
	replies chan func(clock string) []string
	sent    chan []bee.Turn
}

func (m headMind) Ask(ctx context.Context, a bee.Asking) (bee.Answer, error) {
	clock := ""
	for _, l := range strings.Split(newest(a.Turns), "\n") {
		if strings.HasPrefix(l, "[clock: ") {
			clock = l
		}
	}
	m.sent <- a.Turns
	var reply func(string) []string
	select {
	case reply = <-m.replies:
	case <-ctx.Done():
		return bee.Answer{Stopped: true}, nil
	}
	var text strings.Builder
	for _, p := range reply(clock) {
		text.WriteString(p)
		if a.Each != nil {
			a.Each(p)
		}
	}
	return bee.Answer{Text: text.String()}, nil
}

// Her reply begins with the clock's line this turn laid, and holds it again
// further on. Shown and spoken (her thread's lines), it is without the line
// at its head and the white space after it, and the same further on, within
// a line of her own, is cut with the space after it; kept, the turn read
// back to her next carries it so. On her
// next turn, laid no clock within the same minute, the clock she still
// reads is cut the same; and so is one of a minute no now laid, made up:
// the hive's line forms are the hive's alone. A dry flight's record keeps
// apart the line said back and the line made up, and its words are
// without either.
func TestAHiveLineAtHerHeadIsCut(t *testing.T) {
	m := headMind{replies: make(chan func(string) []string, 4), sent: make(chan []bee.Turn, 8)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return m }})
	live := k.follow(t, "")

	m.replies <- func(c string) []string {
		return []string{c[:3], c[3:] + "\n", "\nIt is ", "late; " + c + " is what I read."}
	}
	k.say(t, "what time is it")
	clock := clockOf(t, <-m.sent)
	want := []string{"1 heard: what time is it", "1 words: It is late; is what I read.", "1 end: done", "rest"}
	if got := live.wake(); strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("one who followed read:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}

	// within the minute her next turn is laid no clock, as she still reads
	// it: the line she reads for the time is the one cut
	m.replies <- func(c string) []string {
		if c == "" {
			c = clock
		}
		return []string{c + "\n", "Still late."}
	}
	k.say(t, "and now")
	turns := <-m.sent
	if a := turns[len(turns)-3]; a.Role != "assistant" || a.Content != "It is late; is what I read." {
		t.Errorf("her last reply was read back to her as %s %q", a.Role, a.Content)
	}
	if got := live.wake(); len(got) < 2 || got[1] != "2 words: Still late." {
		t.Errorf("a reply beginning with the clock she reads read: %q", got)
	}

	other := "[clock: 1999-12-31 23:59 Fri] Party."
	m.replies <- func(string) []string { return []string{"[clock: 19", other[10:]} }
	k.say(t, "and then")
	<-m.sent
	if got := live.wake(); len(got) < 2 || got[1] != "3 words: Party." {
		t.Errorf("RED: a reply beginning with a minute no now laid read: %q", got)
	}

	m.replies <- func(c string) []string { return []string{c + "\n", other[:29] + "\n", "Hello."} }
	d := dry(t, k, "hello")
	<-m.sent
	if len(d.Turns) != 1 || len(d.Turns[0].Passes) != 1 {
		t.Fatalf("the dry flight: %+v", d)
	}
	p := d.Turns[0].Passes[0]
	if d.Turns[0].Words != "Hello." || p.Words != "Hello." || len(p.SaidBack) != 1 || !strings.HasPrefix(p.SaidBack[0], "[clock: 2") ||
		len(p.MadeUp) != 1 || p.MadeUp[0] != other[:29] {
		t.Errorf("RED: a dry turn said %q, its pass kept %q, records said back %q and made up %q", d.Turns[0].Words, p.Words, p.SaidBack, p.MadeUp)
	}

	// one on lines of its own between her lines: cut from what is kept as
	// hers too, not only from what is shown
	m.replies <- func(c string) []string { return []string{"Hi.\n\n" + c + "\n\nHello."} }
	d = dry(t, k, "hello again")
	<-m.sent
	if p := d.Turns[0].Passes[0]; p.Words != "Hi.\n\nHello." || len(p.SaidBack) != 1 {
		t.Errorf("RED: a dry turn with a laid line between her lines kept %q, said back %q", p.Words, p.SaidBack)
	}
}

// clockOf is the clock's line in the newest turns a call was sent.
func clockOf(t *testing.T, turns []bee.Turn) string {
	t.Helper()
	for _, l := range strings.Split(newest(turns), "\n") {
		if strings.HasPrefix(l, "[clock: ") {
			return l
		}
	}
	t.Fatalf("her turn was laid no clock: %q", newest(turns))
	return ""
}

// newest is what a call was sent after the last answer it holds: the hive
// turn and the person's words, a line each.
func newest(turns []bee.Turn) string {
	var out []string
	for i := len(turns) - 1; i > 0 && turns[i].Role != "assistant"; i-- {
		out = append([]string{turns[i].Content}, out...)
	}
	return strings.Join(out, "\n")
}

func dry(t *testing.T, k *talk, turns ...string) bee.Dried {
	t.Helper()
	door := httptest.NewServer(http.HandlerFunc(k.flights.ServeDry))
	defer door.Close()
	body, _ := json.Marshal(map[string]any{"bee": bee.Messenger, "turns": turns})
	resp, err := http.Post(door.URL, "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var d bee.Dried
	json.NewDecoder(resp.Body).Decode(&d)
	if resp.StatusCode != http.StatusOK || d.Error != "" {
		t.Fatalf("the dry flight answered %s: %+v", resp.Status, d)
	}
	return d
}
