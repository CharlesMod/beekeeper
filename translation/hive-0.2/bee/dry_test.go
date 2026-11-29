package bee_test

// dry_test.go — a dry flight: her card, her kit, her mind, and nothing
// runs, nothing is kept, nothing of hers is read.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/hum"
	"github.com/CharlesMod/hive/nursery/standin"
)

// A person has told her something. Then a dry flight of her card is asked
// two turns: in the first its mind calls timer_set, then timers, then speaks;
// in the second it speaks. Each call is answered "not run" and nothing runs:
// no timer stands, no receipt is on the hum, nothing is written, and two
// calls that did not run are not two misses, so the hindbrain does not
// speak for it. Its first prompt carries nothing of her thread.
func TestADryFlightRunsNothingKeepsNothingAndReadsNothingOfHers(t *testing.T) {
	k := newTalk(t, talkRig{replies: []standin.Reply{sayIt("Noted."),
		setTea, standin.Calls("timers", nil), sayIt("It would ring in ten minutes."), sayIt("Hello.")}})
	live := k.follow(t, "")
	k.say(t, "the spare key is under the blue pot")
	live.wake()
	before, _, _ := k.hum.Since(0, "")
	home, _ := os.ReadDir(k.home)

	door := httptest.NewServer(http.HandlerFunc(k.flights.ServeDry))
	defer door.Close()
	body, _ := json.Marshal(map[string]any{"bee": bee.Messenger, "turns": []string{"set a tea timer", "hello"}})
	resp, err := http.Post(door.URL, "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	var d bee.Dried
	json.NewDecoder(resp.Body).Decode(&d)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK || len(d.Turns) != 2 || d.Error != "" {
		t.Fatalf("the dry flight answered %s: %+v", resp.Status, d)
	}
	one := d.Turns[0]
	if len(one.Passes) != 3 || one.Words != "It would ring in ten minutes." || one.Passes[2].Hindbrain {
		t.Fatalf("its first turn: %+v", one)
	}
	for i, p := range one.Passes[:2] {
		if len(p.Calls) != 1 || p.Calls[0].Act != []string{"timer_set", "timers"}[i] ||
			len(p.Receipts) != 1 || p.Receipts[0].Outcome() != bee.NotRunDry || p.Engine == nil || p.Engine.Prompt == 0 {
			t.Errorf("a pass that called: %+v", p)
		}
	}
	if d.Turns[1].Words != "Hello." {
		t.Errorf("its second turn: %+v", d.Turns[1])
	}

	if raw, err := os.ReadFile(filepath.Join(k.home, "timers.json")); err == nil && strings.Contains(string(raw), "tea") {
		t.Errorf("a timer was set: %s", raw)
	}
	after, _, _ := k.hum.Since(0, "")
	for _, e := range after[len(before):] {
		t.Errorf("the dry flight said %s on the hum", e.Name)
	}
	if now, _ := os.ReadDir(k.home); len(now) != len(home) {
		t.Errorf("the home held %d entries before the dry flight and %d after", len(home), len(now))
	}
	if k.flights.Dry(bee.Messenger + "." + bee.Thread) {
		t.Error("her own flight is dry")
	}

	resp, err = standin.Get(k.engine.URL, "/standin")
	if err != nil {
		t.Fatal(err)
	}
	var s struct{ Sent []standin.Sent }
	json.NewDecoder(resp.Body).Decode(&s)
	resp.Body.Close()
	first := s.Sent[1].Messages
	if len(first) != 3 || strings.Contains(content(first[1])+content(first[2]), "blue pot") {
		t.Errorf("the dry flight's first prompt carries her thread: %d turns, %q", len(first), content(first[len(first)-1]))
	}
}

// tree is every file under a home, by its path, with its bytes.
func tree(t *testing.T, home string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(home, func(path string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || d.Type()&os.ModeSocket != 0 {
			return err
		}
		raw, err := os.ReadFile(path)
		out[path] = string(raw)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// The hands that could do harm, called by a dry flight, run nothing: the
// home's whole tree, every file's bytes, is the same after as before, no
// flight was hatched, and nothing was said on the hum.
func TestADryFlightsHandsThatCouldHarmRunNothing(t *testing.T) {
	edit := func(c *bee.Card) {
		c.Hands = append(c.Hands, "forget")
		c.Acts = append(c.Acts,
			bee.Act{Verb: "forget", Says: "take a kept row back", Hand: "forget", Bound: "one row", Undo: "kept again",
				Args: map[string]any{"id": map[string]any{"type": "integer"}}, Required: []string{"id"}})
	}
	harm := standin.Reply{Calls: []standin.Call{
		{Name: "remember", Args: map[string]any{"fact": "the spare key is under the blue pot"}},
		{Name: "forget", Args: map[string]any{"id": 1}},
		{Name: "hatch", Args: map[string]any{"aloud": "", "bee": "clerk", "asked": "do it"}},
		{Name: "undo"},
	}}
	k := newTalk(t, talkRig{edit: edit, house: true, replies: []standin.Reply{sayIt("Noted."), harm,
		standin.Calls("again", map[string]any{"in_s": 60}), sayIt("None of it ran.")}})
	if err := k.house.Unlock("phone", keeperSecret()); err != nil { // open: a row kept would be written
		t.Fatal(err)
	}
	live := k.follow(t, "")
	k.say(t, "remember that the spare key is under the blue pot") // a row she keeps, for forget and undo to reach
	live.wake()
	before, events := tree(t, k.home), len(func() []hum.Event { e, _, _ := k.hum.Since(0, ""); return e }())

	d, err := k.flights.Fly(context.Background(), nil, bee.Messenger, "", []string{"do all of it"})
	if err != nil || d.Error != "" || len(d.Turns) != 1 || d.Turns[0].Words != "None of it ran." {
		t.Fatalf("the dry flight: %v %+v", err, d)
	}
	ran := 0
	for _, p := range d.Turns[0].Passes {
		for _, r := range p.Receipts {
			if r.Outcome() != bee.NotRunDry {
				t.Errorf("%s came to %s", r.Act, r.Outcome())
			}
			ran++
		}
	}
	if ran != 5 {
		t.Errorf("%d receipts, want 5", ran)
	}
	after := tree(t, k.home)
	for path, raw := range before {
		if after[path] != raw {
			t.Errorf("%s changed", path)
		}
	}
	for path := range after {
		if _, was := before[path]; !was {
			t.Errorf("%s was written", path)
		}
	}
	if e, _, _ := k.hum.Since(0, ""); len(e) != events {
		t.Errorf("the dry flight said %d events on the hum", len(e)-events)
	}
	if b := httptest.NewRecorder(); true {
		k.flights.ServeBees(b, httptest.NewRequest(http.MethodGet, "/v1/bees", nil))
		if strings.Count(b.Body.String(), `"flight":`) != 1 {
			t.Errorf("a flight was hatched: %s", b.Body.String())
		}
	}
}
