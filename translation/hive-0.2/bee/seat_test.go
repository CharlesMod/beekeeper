package bee_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/hum"
)

// seatsMind, before her minds' door, keeps each seat and runs cold first.
type seatsMind struct {
	bee.Minds
	seats chan bee.Asking
	cold  func(flight string)
}

func (m seatsMind) Ask(ctx context.Context, a bee.Asking) (bee.Answer, error) {
	if a.Seat {
		m.seats <- a
	} else if m.cold != nil {
		m.cold(a.Flight)
	}
	return m.Minds.Ask(ctx, a)
}

// files is what each file under a home holds.
func files(t *testing.T, home string) map[string]string {
	t.Helper()
	out := map[string]string{}
	filepath.WalkDir(home, func(p string, e os.DirEntry, err error) error {
		if err == nil && !e.IsDir() {
			raw, _ := os.ReadFile(p)
			out[p] = string(raw)
		}
		return nil
	})
	return out
}

// A carrying fact naming her context has her flight seat it by her thread
// as it stands (what she last laid, her answer after it, nothing new), sent
// through her own minds' door to write nothing; her record, her thread and
// what she last laid are untouched. And a cold fact for her call, said by
// the door of the frame that serves her mind (another frame) and heard on
// her frame's hum, has the one who waits told once, by the hive.
func TestHerFlightSeatsItsOwnContextAndHearsItsColdCall(t *testing.T) {
	hb := hum.New("b") // the frame that serves her mind
	mux := http.NewServeMux()
	mux.HandleFunc("GET /v1/facts", hb.ServeFacts)
	mux.HandleFunc("GET /v1/events", hb.ServeEvents)
	b := httptest.NewServer(mux)
	t.Cleanup(b.Close)
	m := seatsMind{seats: make(chan bee.Asking, 4)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return &m }})
	live := k.follow(t, "")
	k.say(t, "hello there")
	first := strings.Join(live.wake(), "\n")
	laid, err := k.flights.Laid(k.fl.ID)
	if err != nil {
		t.Fatal(err)
	}
	before := files(t, k.home)

	ended, _ := k.hum.Wake("aside.seat")
	defer ended.Stop()
	carrying, _ := k.hum.Say(hum.Event{Name: "carrying"}, bee.Carrying{Aside: []bee.Aside{{Frame: "a", Flight: k.fl.ID, Mind: "card0/mind"}}})
	seat := <-m.seats
	turns := seat.Turns
	if !seat.Seat || len(turns) != len(laid.Turns)+1 || !reflect.DeepEqual(turns[:len(laid.Turns)], laid.Turns) ||
		turns[len(turns)-1].Role != "assistant" || !strings.Contains(first, turns[len(turns)-1].Content) {
		t.Fatalf("RED: her seat was not her thread as it stands, asked to write nothing: %+v\nlaid %+v", seat, laid.Turns)
	}
	if again, _ := k.flights.Laid(k.fl.ID); !reflect.DeepEqual(again, laid) {
		t.Errorf("RED: her seat changed what she last laid: %+v", again)
	}
	if after := files(t, k.home); !reflect.DeepEqual(after, before) {
		t.Errorf("RED: her seat wrote into her home")
	}
	// how her seat ended is said, whatever it returned: the carrying end
	// waits on that word (door/minds/crossing.go)
	for { // bounded by the test's own bound: a flight that never says it waits here
		if events, _, _ := k.hum.Since(0, "aside.seat"); len(events) > 0 {
			var s bee.AsideSeat
			if len(events) != 1 || events[0].Decode(&s) != nil || s.Frame != carrying.Frame || s.Seq != carrying.Seq ||
				s.Flight != k.fl.ID || s.Mind != "card0/mind" || s.Seated == (s.Why != "") {
				t.Errorf("RED: how her seat ended was said as %d events, %+v", len(events), s)
			}
			break
		}
		<-ended.C()
	}

	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	heard, _ := k.hum.Wake("cold", "frame.here")
	defer heard.Stop()
	hb.Say(hum.Event{Name: "frame.here"}, map[string]any{"system": "test"})
	go k.hum.Follow(ctx, "b", b.URL, http.DefaultClient)
	for st, ok := k.hum.Fact("b", "frame.here", ""); !ok || st.Unknown; st, ok = k.hum.Fact("b", "frame.here", "") {
		<-heard.C() // b heard, so what it says next is heard
	}
	m.cold = func(flight string) {
		hb.Say(hum.Event{Name: "cold", Key: "card0/mind"}, bee.Cold{Flight: flight, Context: "a/" + flight, Mind: "card0/mind", Tokens: 40, Why: "no save of it stands"})
		for { // bounded by the test's own bound: a hum that never hears b waits here
			if events, _, _ := k.hum.Since(0, "cold"); len(events) > 0 {
				return
			}
			<-heard.C()
		}
	}
	k.say(t, "and again")
	if got := strings.Join(live.wake(), "\n"); strings.Count(got, "waits: hive: "+bee.ReadsWhole) != 1 || !strings.Contains(got, "no save of it stands") {
		t.Errorf("RED: the one who waits on her cold call was not told once, by the hive:\n%s", got)
	}
}

// Frame b, which serves her mind, ends by its carrying path twice, its hum
// a new life each time, so each carrying fact has the same seq. Her flight
// seats her for both, and says how each seat ended for its own life: a
// later end is never taken for one already answered.
func TestHerFlightSeatsEachCarryingEndOfEachLife(t *testing.T) {
	m := seatsMind{seats: make(chan bee.Asking, 4)}
	k := newTalk(t, talkRig{mind: func(md bee.Minds) bee.Minds { m.Minds = md; return &m }})
	live := k.follow(t, "")
	k.say(t, "hello there")
	live.wake()
	ended, _ := k.hum.Wake("aside.seat")
	defer ended.Stop()
	var seqs []uint64
	for life := range 2 {
		hb := hum.New("b")
		hb.Say(hum.Event{Name: "frame.here"}, map[string]any{"system": "test"})
		carrying, _ := hb.Say(hum.Event{Name: "carrying"}, bee.Carrying{Life: hb.Life(),
			Aside: []bee.Aside{{Frame: k.hum.Self(), Flight: k.fl.ID, Mind: "card0/mind"}}})
		seqs = append(seqs, carrying.Seq)
		mux := http.NewServeMux()
		mux.HandleFunc("GET /v1/facts", hb.ServeFacts)
		mux.HandleFunc("GET /v1/events", hb.ServeEvents)
		b := httptest.NewServer(mux)
		ctx, stop := context.WithCancel(context.Background())
		go k.hum.Follow(ctx, "b", b.URL, http.DefaultClient)
		if seat := <-m.seats; !seat.Seat { // bounded by the test's own bound: a carrying end not seated waits here
			t.Fatalf("RED: life %d: her call for b's carrying end was not a seat: %+v", life, seat)
		}
		for said := false; !said; {
			events, _, _ := k.hum.Since(0, "aside.seat")
			for _, e := range events {
				var s bee.AsideSeat
				said = said || e.Decode(&s) == nil && s.Frame == "b" && s.Life == hb.Life() && s.Seq == carrying.Seq
			}
			if !said {
				<-ended.C()
			}
		}
		stop()
		b.Close()
	}
	if seqs[0] != seqs[1] {
		t.Fatalf("the two lives' carrying facts have seqs %v; the test wants them alike", seqs)
	}
}
