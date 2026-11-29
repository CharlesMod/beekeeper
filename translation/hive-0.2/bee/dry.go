package bee

// dry.go — a dry flight: a flight of a bee card for one throwaway item,
// asked its turns one after another and read back. Its persona, its kit and
// its kind of call are its bee card's as they are, and it is the same pass,
// prompt and forebrain as any flight's. What differs:
//
//   - every act it calls is answered by the hands' door with a receipt that
//     says it was not run, because the flight is dry; nothing runs;
//   - one asked to be read at its first act ends at the first pass in which
//     its mind calls any hand: it is asked nothing more, so no receipt of a
//     hand not run is laid back to it, and no later turn is asked;
//   - it has none of its bee's memory: nothing is recalled into it, nothing
//     it says is kept, and it reads none of its bee's records, sealed or not;
//   - its record is never written, plain or sealed, and takes no count;
//   - it says nothing on the hum: no hatching, no landing, no want, no
//     stage, no receipt; and the minds' door never saves its context.
//
// It lives in memory for the one held call that asks it, and ends with it,
// leaving nothing written. Its context is a guest at the minds' door: it
// never pushes a kept context out of its comb, gives way to a kept call,
// and what the engine still holds of it is cleared, never saved, when its
// comb is wanted. A dry flight that hangs is ended by the call's own
// watchdog for silence, or by the caller going.

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"time"
)

// Dried is what a dry flight did, turn by turn.
type Dried struct {
	Bee   string    `json:"bee"`
	Kit   []DryAct  `json:"kit"` // the acts it was offered, in their order
	Turns []DryTurn `json:"turns"`
	Error string    `json:"error,omitempty"` // why its mind could not be asked, where it could not
	Laid  *Laid     `json:"laid,omitempty"`  // what its mind was last sent, as it was sent
}

// DryAct is one act a dry flight was offered: its verb, its hand, and the
// hand's own word on whether it only reads.
type DryAct struct {
	Act   string `json:"act"`
	Hand  string `json:"hand"`
	Reads bool   `json:"reads,omitempty"`
}

// DryTurn is one turn put to a dry flight, and what came of it.
type DryTurn struct {
	Heard   string    `json:"heard"`
	Words   string    `json:"words"`   // all it said to the person this turn, the hindbrain's included
	Passes  []DryPass `json:"passes"`  // every pass the turn took, the hindbrain's included
	Seconds float64   `json:"seconds"` // from the turn given to the end of its wake
}

// DryPass is one pass of a dry flight's turn.
type DryPass struct {
	Words     string     `json:"words,omitempty"`
	SaidBack  []string   `json:"said_back,omitempty"` // lines of the hive's own laid in a now she reads that her mind wrote at its head, cut before shown, spoken or kept (voice.go)
	MadeUp    []string   `json:"made_up,omitempty"`   // lines in the hive's forms that no now laid, at its head, cut the same
	Calls     []Decision `json:"calls,omitempty"`     // the calls its mind made, with their arguments
	Receipts  []Receipt  `json:"receipts,omitempty"`  // the door's receipts: not run, or refused by its checks
	Results   []Result   `json:"results,omitempty"`   // what each call came to as its mind is shown it, in the mind's order: a receipt's, or turned away unrun
	End       string     `json:"end"`
	Hindbrain bool       `json:"hindbrain,omitempty"` // the words are the hindbrain's: no mind was asked
	Engine    *Engine    `json:"engine,omitempty"`    // the engine's timings of the call; nil for the hindbrain's
}

// Engine is one call's timings as the engine gave them.
type Engine struct {
	Mind    string  `json:"mind,omitempty"`
	MindKey string  `json:"mind_key,omitempty"` // the mind's context key: its model's hash and the engine's build
	Prompt  int     `json:"prompt"`             // the prompt's tokens; 0 where the engine did not say
	Read    int     `json:"read"`               // of them, those it read that it had not read before
	Cached  float64 `json:"cached"`             // the share of the prompt from its cache, 0 to 1
	Written int     `json:"written"`            // the tokens it wrote
	FirstMS float64 `json:"first_ms"`
	ReadMS  float64 `json:"read_ms"`
	WroteMS float64 `json:"wrote_ms"`
	WallMS  float64 `json:"wall_ms"`          // from the call made to its answer whole
	Shared  bool    `json:"shared,omitempty"` // another call ran in the same mind for some of its time
}

// dried is a dry flight's record as it is written.
type dried struct {
	turn  *DryTurn
	wall  time.Duration // the last call's, from made to whole
	err   error         // the last call's, where the mind could not be asked
	first bool          // read at its first act: the first pass that calls a hand is its last
	acted bool          // a pass of its mind called a hand
	stop  func()        // its mind is asked nothing more this wake, as after a person's stop
}

// add is one pass of the turn in hand.
func (d *dried) add(p Pass, ans Answer, hindbrain bool, results []Result) {
	dp := DryPass{Words: p.Answer, SaidBack: p.SaidBack, MadeUp: p.MadeUp, Calls: p.Calls, Receipts: p.shown(), End: p.End, Hindbrain: hindbrain}
	if len(p.Calls) > 0 {
		dp.Results = results
	}
	if !hindbrain {
		e := &Engine{Mind: ans.Mind, MindKey: ans.MindKey, Prompt: ans.Prompt, Read: ans.ReadN, Written: ans.Written,
			FirstMS: ans.FirstMS, ReadMS: ans.ReadMS, WroteMS: ans.WroteMS, WallMS: float64(d.wall.Microseconds()) / 1000, Shared: ans.Shared}
		if ans.Prompt > 0 {
			e.Cached = float64(max(ans.Prompt-ans.ReadN, 0)) / float64(ans.Prompt)
		}
		dp.Engine = e
	}
	d.turn.Passes = append(d.turn.Passes, dp)
	d.turn.Words += p.Said
	if d.first && !hindbrain && len(p.Calls) > 0 {
		// her first act: what she chose is this pass, and nothing it called
		// comes back to her as a hand not run
		d.acted = true
		d.stop()
	}
}

// Dry says whether a live flight is dry. The hands' door asks it before it
// runs anything.
func (fs *Flights) Dry(flight string) bool {
	fs.mu.Lock()
	defer fs.mu.Unlock()
	f, ok := fs.live[flight]
	return ok && f.dry != nil
}

// Fly hatches a dry flight of a bee card here for one throwaway item of its
// kind (the card's first that asks a mind, where kind is ""), asks it each
// turn in order, earlier turns first, and answers what it did. The flight
// ends when the last turn is answered, or when ctx is done. Its calls are
// asked of door, a minds' door; nil is the frame's own. A bench gives one
// of its own, told of the bench's mind alone, so no live call lands there.
func (fs *Flights) Fly(ctx context.Context, door Minds, bee, kind string, turns []string) (Dried, error) {
	return fs.fly(ctx, door, bee, kind, turns, false)
}

// fly is Fly, read at the first act where first is set: the flight ends at
// the first pass in which its mind calls any hand.
func (fs *Flights) fly(ctx context.Context, door Minds, bee, kind string, turns []string, first bool) (out Dried, err error) {
	fs.mu.Lock()
	card, known := fs.cards[bee]
	fs.mu.Unlock()
	no := func(why, lifts string) (Dried, error) {
		return Dried{}, NoFlight{Bee: bee, Item: "a dry item", Why: why, Lifts: lifts}
	}
	if !known {
		return no("this frame has no bee card "+strconv.Quote(bee), "that bee card being here")
	}
	at := slices.IndexFunc(card.Items, func(k ItemKind) bool { return k.Name == kind || kind == "" && card.callOf(k.Name) != nil })
	if at < 0 || card.callOf(card.Items[at].Name) == nil {
		return no("the bee card has no kind of item "+strconv.Quote(kind)+" that asks a mind", "a kind of item with a question and a kind of call")
	}
	k := card.Items[at]
	f, err := fs.hatch(ctx, card, k.Name, "dry-"+strconv.FormatInt(time.Now().UnixNano(), 36), "", "", "", true)
	if err != nil {
		return Dried{}, err
	}
	if door != nil {
		f.minds = door // before its first pass: nothing has asked a mind yet
	}
	defer close(f.done)
	defer fs.forget(f)
	f.dry.first, f.dry.stop = first, func() {
		f.inMu.Lock()
		f.halt = true // rest lifts it when the wake ends
		f.inMu.Unlock()
	}

	out = Dried{Bee: card.Name, Turns: []DryTurn{}}
	defer func() {
		// what its mind was last sent: read while it is alive, the one way
		// `hive laid` reads it
		if laid, err := fs.Laid(f.ID); err == nil {
			out.Laid = &laid
		}
	}()
	for _, a := range card.offered(k.Name) {
		reads, _ := f.hands.Reads(a.Hand)
		out.Kit = append(out.Kit, DryAct{Act: a.Verb, Hand: a.Hand, Reads: reads})
	}
	for i, words := range turns {
		if f.dry.acted {
			out.Error = "its first act came on turn " + strconv.Itoa(i) + " of " + strconv.Itoa(len(turns)) + ", and a flight read at its first act ends there"
			return out, nil
		}
		out.Turns = append(out.Turns, DryTurn{Heard: words, Passes: []DryPass{}})
		f.dry.turn = &out.Turns[len(out.Turns)-1]
		began := time.Now()
		if err := fs.Say(f.ID, words); err != nil {
			return out, err
		}
		f.pass(ctx) // the same pass every flight makes
		f.dry.turn.Seconds = time.Since(began).Seconds()
		switch {
		case f.dry.err != nil:
			out.Error = f.dry.err.Error()
			return out, nil
		case ctx.Err() != nil:
			return out, ctx.Err()
		}
	}
	return out, nil
}

// ServeDry answers POST /v1/dry with {bee, kind, turns, first_act}: a dry
// flight of the bee asked each turn in order, held until the last is
// answered, or read at its first act where first_act is set, and answered
// with what it did. For the frame's own socket only.
func (fs *Flights) ServeDry(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Bee   string   `json:"bee"`
		Kind  string   `json:"kind"`
		Turns []string `json:"turns"`
		First bool     `json:"first_act"`
	}
	w.Header().Set("Content-Type", "application/json")
	err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&in)
	if err != nil || in.Bee == "" || len(in.Turns) == 0 || slices.Contains(in.Turns, "") {
		w.WriteHeader(http.StatusBadRequest)
		json.NewEncoder(w).Encode(map[string]string{"error": "a dry flight is {bee, kind, turns}: a bee, and the words of each turn, none empty"})
		return
	}
	out, err := fs.fly(r.Context(), nil, in.Bee, in.Kind, in.Turns, in.First)
	var no NoFlight
	switch {
	case errors.As(err, &no):
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(no)
		return
	case err != nil:
		return // the caller has gone: nobody to answer
	}
	json.NewEncoder(w).Encode(out)
}
