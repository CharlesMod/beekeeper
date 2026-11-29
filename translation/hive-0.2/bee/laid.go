package bee

// laid.go — the laid turns of a flight: the last call its mind was sent and
// answered (whole, or until a person's stop), as it was sent. The system
// text, each turn with its role, the tools by name in their order, how many
// characters each layer took, and the engine's own count of the prompt's
// tokens. A call stopped before it was made, or that found no mind or no
// answer, is not shown: what is shown was sent.
//
// It shows more than a thread: the persona, the hive's layer, and each
// pass's now with what was recalled into it, the news and the results of
// its calls. So it is shown on the frame's own socket alone; and for a
// flight whose item is sealed, never while the house is locked, since what
// was opened while it was open must not stay readable after it locks. A dry
// flight's are always shown: it opens nothing sealed.
//
// It is held in memory from the last call, never written and never put on
// the hum, and it goes with the flight. Holding it costs the flight one
// pointer to the asking it already made; it is laid out only when somebody
// asks.

import (
	"encoding/json"
	"errors"
	"net/http"
	"strconv"
	"time"
)

// Laid is a flight's last call of its mind, as it was sent.
type Laid struct {
	Flight string    `json:"flight"`
	At     time.Time `json:"at"`    // when it was sent
	Turns  []Turn    `json:"turns"` // the system text first
	Tools  []string  `json:"tools"` // by name, in the order sent
	// Layers is how many characters each layer took: the hive's, the kit
	// (the tools as sent, which the model's template lays), the persona with
	// the rest of the system text, memory, and now (the turns after the last
	// answer kept in memory: the results of its calls, and the new user turn)
	Layers struct {
		Hive    int `json:"hive"`
		Kit     int `json:"kit"`
		Persona int `json:"persona"`
		Memory  int `json:"memory"`
		Now     int `json:"now"`
	} `json:"layers"`
	Prompt int `json:"prompt_tokens,omitempty"` // the engine's count of the whole prompt; absent where it gave none
	// Answered is how that call's answer was written, as the flight timed
	// it: a measure `hive rubric` reads her writing speed from, never a
	// trigger
	Answered *Answered `json:"answered,omitempty"`
	// Quick is the quick word her hindbrain said in the wake in hand, the
	// pass it heads and its milliseconds from the put, apart from her own
	// first word's time; none where this wake said none
	Quick *QuickWord `json:"quick,omitempty"`
}

// Answered is how one answer was written: when it came, on which mind
// (its frame and pool, and its model and build), and how many tokens in
// how long.
type Answered struct {
	At      time.Time `json:"at"`
	Mind    string    `json:"mind"`
	MindKey string    `json:"mind_key,omitempty"`
	Written int       `json:"written"`
	WroteMS float64   `json:"wrote_ms"`
}

// NotLaid is a live flight that has not yet asked its mind anything.
type NotLaid struct{ Flight string }

func (n NotLaid) Error() string {
	return "the flight " + n.Flight + " has sent its mind nothing yet (what lifts it: its first pass that asks)"
}

// LaidShut is the laid turns of a flight whose item is sealed, asked for
// while the house is locked.
type LaidShut struct{ Flight string }

func (l LaidShut) Error() string {
	return "the laid turns of " + l.Flight + " hold what was opened under the house, which is locked (what lifts it: the house opening)"
}

// Laid is what a live flight last sent its mind.
func (fs *Flights) Laid(flight string) (Laid, error) {
	fs.mu.Lock()
	f, ok := fs.live[flight]
	proto := fs.proto
	fs.mu.Unlock()
	if !ok {
		return Laid{}, errors.New("no flight " + strconv.Quote(flight) + " is alive on this frame")
	}
	if f.shut() {
		return Laid{}, LaidShut{flight}
	}
	f.inMu.Lock()
	a, at, prompt, kind, answered, quick := f.laid, f.laidAt, f.laidPrompt, f.rec.Kind, f.answered, f.lastQuick
	f.inMu.Unlock()
	if a == nil {
		return Laid{}, NotLaid{flight}
	}
	out := Laid{Flight: flight, At: at, Turns: a.Turns, Prompt: prompt, Answered: answered, Quick: quick}
	for _, t := range a.Tools {
		out.Tools = append(out.Tools, t.Function.Name)
	}
	if raw, err := json.Marshal(a.Tools); err == nil && len(a.Tools) > 0 {
		out.Layers.Kit = len(raw)
	}
	// now is what follows the last answer memory holds
	last := 0
	for i, t := range a.Turns {
		if t.Role == "assistant" {
			last = i
		}
	}
	for i, t := range a.Turns {
		size := len(t.Content)
		for _, c := range t.Calls {
			size += len(c.Function.Name) + len(c.Function.Arguments)
		}
		switch {
		case i == 0:
			out.Layers.Hive = min(len(hiveLayer(proto, f.Card, kind)), size)
			out.Layers.Persona = size - out.Layers.Hive
		case i <= last:
			out.Layers.Memory += size
		default:
			out.Layers.Now += size
		}
	}
	return out, nil
}

// houseOpen says whether this frame's house is open, or was never made (so
// nothing was ever opened under it), by its fact on the hum. A house whose
// fact is not known is taken as locked.
func (fs *Flights) houseOpen() bool {
	st, ok := fs.hum.Fact(fs.hum.Self(), "house", "")
	var h struct{ Made, Open bool }
	if !ok || st.Decode(&h) != nil {
		return false
	}
	return h.Open || !h.Made
}

// houseNeverMade says whether this frame's house is known never to have
// been made: then a sealed record, hers or a task's, is held in memory
// alone, as with no house at all, and nothing is owed to disk.
func (fs *Flights) houseNeverMade() bool {
	st, ok := fs.hum.Fact(fs.hum.Self(), "house", "")
	var h struct{ Made bool }
	return ok && !st.Unknown && st.Decode(&h) == nil && !h.Made
}

// ServeLaid answers GET /v1/laid?flight=F: what a live flight last sent its
// mind. For the frame's own socket only.
func (fs *Flights) ServeLaid(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	laid, err := fs.Laid(r.URL.Query().Get("flight"))
	var not NotLaid
	var shut LaidShut
	switch {
	case errors.As(err, &shut):
		w.WriteHeader(http.StatusLocked)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	case errors.As(err, &not):
		w.WriteHeader(http.StatusConflict)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	case err != nil:
		w.WriteHeader(http.StatusNotFound)
		json.NewEncoder(w).Encode(map[string]string{"error": err.Error()})
		return
	}
	json.NewEncoder(w).Encode(laid)
}
