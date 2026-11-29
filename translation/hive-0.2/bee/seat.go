package bee

// seat.go — a flight's own part in her kept context across a restart of
// the hive's own making (door/minds/crossing.go). On a frame's carrying
// fact naming its context aside, the flight seats it by its own thread,
// sent through its minds' door to write nothing: its text is the truth. And
// the door's cold fact for its call, heard from whichever frame said it,
// tells the one who waits, once, by the hive.

import (
	"context"
	"math"
	"strconv"

	"github.com/CharlesMod/hive/hum"
)

// Carrying is the body of carrying: the kept contexts aside a frame ending
// to carry the master would seat and save, each by its flight.
type Carrying struct {
	// Life is the hum's life of the frame that said it: with the fact's
	// seq it names this carrying end, never one of another life
	Life  string  `json:"life"`
	Aside []Aside `json:"aside"`
}

// Aside is one, by its flight's frame and name and the mind it is in.
type Aside struct {
	Frame  string `json:"frame"`
	Flight string `json:"flight"`
	Mind   string `json:"mind"`
}

// AsideSeat is the body of aside.seat: how a flight's seat of its context
// aside ended, for the carrying fact of Frame numbered Seq. It is said
// once the seat's call returned, whatever it returned, so the carrying end
// waits on a word that comes even where the call never reached its door.
type AsideSeat struct {
	Frame  string `json:"frame"` // the frame whose carrying fact named it
	Life   string `json:"life"`  // that fact's hum's life
	Seq    uint64 `json:"seq"`   // that fact's, in that life
	Flight string `json:"flight"`
	Mind   string `json:"mind"`
	Seated bool   `json:"seated"`
	Why    string `json:"why,omitempty"` // where it was not seated: why
}

// Cold is the body of cold, said by the minds' door (door/minds/cold.go).
type Cold struct {
	Flight  string `json:"flight"`
	Context string `json:"context"`
	Mind    string `json:"mind"`   // the mind it is read on, by its served key
	Tokens  int    `json:"tokens"` // what it will read: its flight's count of its context, and what it adds
	// Seconds is how long the read is predicted to take, from the nearest
	// fill measured at or above Tokens; absent where none is measured
	Seconds   *float64 `json:"seconds,omitempty"`
	Predicted bool     `json:"predicted,omitempty"` // Seconds is a prediction, never a measure
	Why       string   `json:"why"`
}

// ReadsWhole is how the hive's word to the one who waits on a cold call
// begins: it is a word that the answer comes slowly, never that none comes.
const ReadsWhole = "the mind reads this thread whole before it answers"

// Told is the cold fact as the hive tells the one who waits: what is read,
// how long it is predicted to take or that nobody knows, and why.
func (c Cold) Told() string {
	long := "how long that takes is not known yet"
	if c.Seconds != nil {
		long = "about " + strconv.FormatFloat(*c.Seconds, 'f', 0, 64) + " s, predicted from a read of that length"
	}
	return ReadsWhole + " (" + strconv.Itoa(c.Tokens) + " tokens; " + long + "): " + c.Why
}

// seat answers, once, each carrying fact naming this flight's context: its
// thread as it stands (its system text, tools and passes, nothing new) sent
// to write nothing, and then how that ended (aside.seat), seated or not.
// Nothing of it is kept: its record and what it last laid are as they were.
func (f *Flight) seat(ctx context.Context) {
	if f.call == nil || f.minds == nil || f.dry != nil {
		return
	}
	self := f.fs.hum.Self()
	for _, st := range f.fs.hum.Facts("carrying") {
		var c Carrying
		if st.Unknown || st.Decode(&c) != nil {
			continue
		}
		// a carrying end is its frame's hum's life and its seq: a seq
		// starts again in each life, so a later end is never taken for
		// one answered
		end := st.Frame + "@" + c.Life
		if f.seated[end] == st.Seq {
			continue
		}
		for _, a := range c.Aside {
			if a.Frame != self || a.Flight != f.ID {
				continue
			}
			if f.seated == nil {
				f.seated = map[string]uint64{}
			}
			f.seated[end] = st.Seq
			thread, _ := f.inThread()
			system := System(f.fs.proto, f.Card, f.fs.personas[f.Card.Name], f.rec.Kind, f.rec.Asked)
			_, err := f.minds.Ask(ctx, Asking{Flight: f.ID, Call: f.call.Name, Context: f.ID, Turns: laid(system, thread),
				Tools: f.Card.Tools(f.rec.Kind), Held: f.rec.Prompt, Sealed: f.kind.Sealed, Seat: true})
			// however it ended, said: the carrying end waits on this word,
			// never on a call that may never have reached its door
			ended := AsideSeat{Frame: st.Frame, Life: c.Life, Seq: st.Seq, Flight: f.ID, Mind: a.Mind, Seated: err == nil}
			if err != nil {
				ended.Why = err.Error()
			}
			if _, err := f.fs.hum.Say(hum.Event{Name: "aside.seat"}, ended); err != nil {
				f.fs.hum.Fault("saying how the seat of "+f.ID+" ended", err)
			}
			break
		}
	}
}

// hearCold tells the one who waits on pass n of each cold fact for this
// flight's call heard while it is made; the stop it gives reads what came
// before the call's end, then ends the hearing.
func (f *Flight) hearCold(n int) (stop func()) {
	wk, err := f.fs.hum.Wake("cold")
	if err != nil {
		f.fs.hum.Fault("hearing a cold call of "+f.ID, err)
		return func() {}
	}
	_, at, _ := f.fs.hum.Since(math.MaxUint64, "cold") // from now on
	self := f.fs.hum.Self()
	read := func() {
		var events []hum.Event
		events, at, _ = f.fs.hum.Since(at, "cold")
		for _, e := range events {
			var c Cold
			if e.Decode(&c) == nil && c.Flight == f.ID && (c.Context == f.ID || c.Context == self+"/"+f.ID) {
				f.waiting(n, byHive+": "+c.Told())
			}
		}
	}
	done, ended := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(ended)
		for {
			select {
			case <-wk.C():
				read()
			case <-done:
				read()
				return
			}
		}
	}()
	return func() {
		close(done)
		<-ended
		wk.Stop()
	}
}
