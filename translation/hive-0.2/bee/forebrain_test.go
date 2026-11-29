package bee_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/cards"
	"github.com/CharlesMod/hive/door/hands"
	"github.com/CharlesMod/hive/door/minds"
	"github.com/CharlesMod/hive/host"
	"github.com/CharlesMod/hive/hum"
	"github.com/CharlesMod/hive/leash"
	"github.com/CharlesMod/hive/leash/leashtest"
	"github.com/CharlesMod/hive/nursery/standin"
	"github.com/CharlesMod/hive/rubric"
)

// frame is one frame for a bee with a forebrain: a hum, the standard parts
// and a hand of the worker's own, both doors, the stand-in as its mind.
type frame struct {
	hum     *hum.Hum
	home    string
	flights *bee.Flights
	minds   *minds.Door
	card    bee.Card
	engine  *httptest.Server
	arrived chan struct{} // the mind answered a call
	started chan struct{} // a call reached the mind
	asked   chan struct{} // a flight asked the minds' door, answered or not
	ctx     context.Context
	hands   *hands.Door
	foreman bee.Card
	house   *leash.House // made and open: each bee's items are sealed under it
}

// spy is the minds' door, heard each time a flight asks it.
type spy struct {
	bee.Minds
	asked chan struct{}
}

func (s spy) Ask(ctx context.Context, a bee.Asking) (bee.Answer, error) {
	ans, err := s.Minds.Ask(ctx, a)
	s.asked <- struct{}{}
	return ans, err
}

// rig says what one test's frame is.
type rig struct {
	replies, foremanReplies []standin.Reply // the worker's mind's answers, and the foreman's
	noMind                  bool            // no mind is served at the start
	sameNotes               bool            // every note leaves the same receipt
	pause                   int             // the mind holds a reply after this many words, until the caller goes
	edit                    func(*bee.Card)
}

// fly hatches a flight that lands before the test's home is removed.
func (f *frame) fly(t *testing.T, item, asked string) *bee.Flight {
	t.Helper()
	ctx, stop := context.WithCancel(f.ctx)
	var fl *bee.Flight
	var err error
	if asked == "" {
		fl, err = f.flights.Hatch(ctx, f.card, "task", item)
	} else {
		fl, err = f.flights.Ask(ctx, f.card, "task", item, asked)
	}
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { stop(); <-fl.Done() })
	return fl
}

var (
	noteIt  = standin.Calls("note", map[string]any{"what": "a line"})
	nothing = standin.Calls("nothing", nil)
)

func newFrame(t *testing.T, o rig) *frame {
	t.Helper()
	replies, withMind, edit := o.replies, !o.noMind, o.edit
	f := &frame{hum: hum.New("a"), home: t.TempDir(), arrived: make(chan struct{}, 32), started: make(chan struct{}, 32), asked: make(chan struct{}, 32), ctx: context.Background()}
	reg := bee.NewRegistry()
	f.flights = bee.NewFlights(f.hum, f.home)
	if err := bee.Standard(reg, f.hum, f.flights); err != nil {
		t.Fatal(err)
	}
	lines := 0
	note := bee.Hand{Name: "note", Bound: "one line", Undo: "the line is struck out",
		Run: func(_ context.Context, c bee.Call) bee.Receipt {
			r := c.For()
			if !o.sameNotes {
				lines++ // each line is a new one, so each receipt is news
			}
			r.Facts = map[string]any{"noted": c.Args["what"], "line": lines}
			return r
		}}
	if err := reg.AddHand(note); err != nil {
		t.Fatal(err)
	}
	if err := bee.Hatching(reg, f.flights); err != nil {
		t.Fatal(err)
	}
	if err := bee.Stopping(reg, f.flights); err != nil {
		t.Fatal(err)
	}
	f.hands = hands.New(reg, f.flights, f.hum)
	f.flights.Use(f.hands)
	saves := t.TempDir()
	engine := standin.Engine(standin.Script{Replies: replies, Pause: o.pause}, 2, 100000, saves)
	f.engine = standin.Serve(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/chat/completions" {
			select {
			case f.started <- struct{}{}:
			default: // a test that does not read it is not held by it
			}
		}
		engine.ServeHTTP(w, r)
		if r.URL.Path == "/v1/chat/completions" {
			f.arrived <- struct{}{}
		}
	}))
	t.Cleanup(f.engine.Close)
	f.minds = minds.New(f.flights, f.hum)
	placesNothing(t, f.hum)
	if withMind {
		f.addMind()
	}
	proto, err := bee.Prototype(cards.FS)
	if err != nil {
		t.Fatal(err)
	}
	lay := func(name string, edit func(*bee.Card)) bee.Card {
		card, err := bee.Load(os.DirFS("testdata"), name)
		if err != nil {
			t.Fatal(err)
		}
		if edit != nil {
			edit(&card)
		}
		laid, err := bee.Lay(proto, card)
		if err != nil {
			t.Fatal(err)
		}
		rows, _ := rubric.Rows()
		if err := laid.Check(reg, rows); err != nil {
			t.Fatal(err)
		}
		return laid
	}
	f.card, f.foreman = lay("worker", edit), lay("foreman", nil)
	if o.foremanReplies != nil { // the foreman asks a mind of its own, so the two scripts never mix
		foreman := standin.Serve(t, standin.Engine(standin.Script{Replies: o.foremanReplies}, 2, 100000, t.TempDir()))
		t.Cleanup(foreman.Close)
		f.minds.Add(minds.Mind{Key: "card1/mind", Model: "m2", Context: "k2", Addr: strings.TrimPrefix(foreman.URL, "http://"),
			Saves: t.TempDir(), Ctx: 100000, Combs: 2})
	}
	root, end := context.WithCancel(context.Background())
	f.ctx = root
	t.Cleanup(end)
	if f.house, err = leash.OpenHouse(f.home, f.hum); err != nil {
		t.Fatal(err)
	}
	leashtest.MakeHouse(t, f.house, "phone", keeperSecret())
	f.flights.Give(bee.Given{Minds: spy{f.minds, f.asked}, Proto: proto, Clock: &host.Moments{},
		Cards: map[string]bee.Card{"worker": f.card, "foreman": f.foreman}, Root: root,
		Sealers: map[string]bee.Sealer{"worker": f.house.Sealer("worker"), "foreman": f.house.Sealer("foreman")}})
	return f
}

func (f *frame) addMind() {
	f.minds.Add(minds.Mind{Key: "card0/mind", Model: "m", Context: "k", Addr: strings.TrimPrefix(f.engine.URL, "http://"),
		Saves: filepath.Join(f.home, "saves"), Ctx: 100000, Combs: 2})
	os.MkdirAll(filepath.Join(f.home, "saves"), 0o700)
}

// sent is every call the mind was sent, in order.
func (f *frame) sent(t *testing.T) []standin.Sent {
	t.Helper()
	resp, err := standin.Get(f.engine.URL, "/standin")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s struct{ Sent []standin.Sent }
	json.NewDecoder(resp.Body).Decode(&s)
	return s.Sent
}

func content(m map[string]any) string { s, _ := m["content"].(string); return s }

// laidNow is what a call laid after the last answer it holds, a turn a
// line: the results of its calls, the hive's turn and the person's words
// for a flight a person reads, the now for one nobody does.
func laidNow(s standin.Sent) string {
	var out []string
	for i := len(s.Messages) - 1; i > 0; i-- {
		if r, _ := s.Messages[i]["role"].(string); r == "assistant" {
			break
		}
		out = append([]string{content(s.Messages[i])}, out...)
	}
	return strings.Join(out, "\n")
}

func (f *frame) told() (out []bee.Told) {
	events, _, _ := f.hum.Since(0, "bee.told")
	for _, e := range events {
		var tl bee.Told
		e.Decode(&tl)
		out = append(out, tl)
	}
	return out
}

func (f *frame) record(t *testing.T, item string) bee.Record {
	t.Helper()
	return f.recordOf(t, "worker", item)
}

// recordOf is a bee's item's record as its sealed file keeps it.
func (f *frame) recordOf(t *testing.T, bee_, item string) bee.Record {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(f.home, "bees", bee_, item+leash.SealedExt))
	if err == nil {
		raw, err = f.house.Sealer(bee_).Open("record", raw)
	}
	if err != nil {
		t.Fatal(err)
	}
	var r bee.Record
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// words is how the stand-in counts a call's prompt.
func words(s standin.Sent) (n int) {
	for _, m := range s.Messages {
		n += 1 + len(strings.Fields(content(m)))
	}
	return n
}

// Asked, it acts, sees what its own act left, then tells and ends.
func TestAFlightAsksActsAndEnds(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{noteIt, {Calls: []standin.Call{
		{Name: "tell", Args: map[string]any{"words": "it is written"}}, {Name: "end", Args: map[string]any{"why": "it is done"}}}}}})
	fl := f.fly(t, "t1", "write a line down")
	<-fl.Done()
	sent := f.sent(t)
	if len(sent) != 2 {
		t.Fatalf("%d calls, want 2", len(sent))
	}
	system := content(sent[0].Messages[0])
	if !strings.HasPrefix(system, "You are one bee of a hive") || !strings.HasSuffix(system, "You were asked: write a line down\n") {
		t.Errorf("the system text does not open with the hive's layer and close with what was asked:\n%s", system)
	}
	var verbs []string
	for _, tool := range sent[0].Tools {
		fn, _ := tool["function"].(map[string]any)
		name, _ := fn["name"].(string)
		verbs = append(verbs, name)
	}
	slices.Sort(verbs)
	if strings.Join(verbs, ",") != "again,end,note,nothing,recall,remember,tell" || sent[0].Choice != "required" {
		t.Errorf("the call offers %v as tools, choice %v", verbs, sent[0].Choice)
	}
	if now := laidNow(sent[0]); !strings.Contains(now, "[word: you are asked: write a line down]\n[clock: ") ||
		!strings.HasSuffix(now, "]\nWhat should be done now?") {
		t.Errorf("the first turn does not carry the ask just before the clock and the question:\n%s", now)
	}
	first, second := sent[0].Messages, sent[1].Messages
	if len(second) != len(first)+2 || second[len(first)]["role"] != "assistant" || second[len(first)+1]["role"] != "tool" {
		t.Fatalf("the second call is not the first, its answer with its call and the call's result: %d then %d messages", len(first), len(second))
	}
	for i := range first {
		if content(first[i]) != content(second[i]) {
			t.Errorf("turn %d moved between the calls", i)
		}
	}
	if result := laidNow(sent[1]); !strings.Contains(result, `"outcome":"ran"`) {
		t.Errorf("the second call does not end with note's result:\n%s", result)
	}
	if sent[1].Cached < words(sent[0]) {
		t.Errorf("the second call found %d words cached, under the first prompt's %d", sent[1].Cached, words(sent[0]))
	}
	if told := f.told(); len(told) != 1 || told[0].Words != "it is written" {
		t.Errorf("told %+v", told)
	}
	rec := f.record(t, "t1")
	if rec.Closed == nil || rec.Why != "it is done" || len(rec.Passes) != 2 ||
		rec.Passes[0].Now != laidNow(sent[0]) || len(rec.Passes[1].Calls) != 2 || rec.Passes[1].Calls[1].Act != "end" {
		t.Errorf("the notebook: closed %v why %q, %d passes", rec.Closed, rec.Why, len(rec.Passes))
	}
}

// waitAct waits for a receipt of a hand said on the hum.
func (f *frame) waitAct(t *testing.T, hand string, n int) {
	t.Helper()
	wk, _ := f.hum.Wake("bee.act")
	defer wk.Stop()
	for {
		events, _, _ := f.hum.Since(0, "bee.act")
		count := 0
		for _, e := range events {
			var r bee.Receipt
			if e.Decode(&r) == nil && r.Act == hand {
				count++
			}
		}
		if count >= n {
			return
		}
		<-wk.C()
	}
}

// A wake with nothing new asks no mind: a mind served, or news a reflex
// settled. The flight's next word is the next call.
func TestNothingNewIsNoCall(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{nothing}})
	fl := f.fly(t, "t1", "keep watch")
	<-f.arrived // its first pass
	f.hum.Say(hum.Event{Name: "served", Key: "card1/mind"}, map[string]any{"pool": "card1"})
	f.hum.Say(hum.Event{Name: "reading.frame.heard", Key: "q"}, map[string]any{"heard": false})
	f.waitAct(t, "note", 1) // the reflex ran: the pass that saw both is under way
	f.flights.Word(fl.ID, "ping")
	<-f.arrived // the flight is sequential: any call of that pass came before this one
	sent := f.sent(t)
	if len(sent) != 2 || !strings.Contains(laidNow(sent[1]), "[word: ping]") || strings.Contains(laidNow(sent[1]), "reading") {
		t.Errorf("a wake with nothing new asked the mind: %d calls, the last turn:\n%s", len(sent), laidNow(sent[len(sent)-1]))
	}
}

// Every call is answered, in the mind's order: one that ran, one that does
// not fit its act, nothing, one more that runs, and a fifth call of one
// answer, which does not.
func TestEveryCallIsAnswered(t *testing.T) {
	note := func(args map[string]any) standin.Call { return standin.Call{Name: "note", Args: args} }
	f := newFrame(t, rig{replies: []standin.Reply{{Calls: []standin.Call{note(map[string]any{"what": "one"}),
		note(map[string]any{"colour": "red"}), {Name: "nothing"}, note(map[string]any{"what": "four"}), note(map[string]any{"what": "five"})}}, nothing}})
	f.fly(t, "t1", "do it")
	<-f.arrived
	<-f.arrived
	msgs := f.sent(t)[1].Messages
	tools := msgs[len(msgs)-5:]
	calls, _ := msgs[len(msgs)-6]["tool_calls"].([]any)
	for i, want := range []string{`"outcome":"ran"`, "takes no argument", "nothing done", `"outcome":"ran"`, "at most"} {
		call, _ := calls[i].(map[string]any)
		if tools[i]["role"] != "tool" || tools[i]["tool_call_id"] != call["id"] || !strings.Contains(content(tools[i]), want) {
			t.Errorf("the result of call %d is %v %q, want one of %v saying %s", i, tools[i]["tool_call_id"], content(tools[i]), call["id"], want)
		}
	}
	events, _, _ := f.hum.Since(0, "bee.act")
	if len(events) != 2 {
		t.Errorf("%d acts ran, want the two that fit", len(events))
	}
}

// Past its passes, a flight tells what stopped and why, and closes. Each of
// its notes leaves a new receipt here, so it is the budget that stops it
// and not the going-round stop below.
func TestAFlightStopsAtItsBudget(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{noteIt, noteIt, noteIt, noteIt}, edit: func(c *bee.Card) { c.Budget.Passes = 2 }})
	fl := f.fly(t, "t1", "keep noting")
	<-fl.Done()
	if n := len(f.sent(t)); n != 2 {
		t.Errorf("%d calls under a budget of 2 passes", n)
	}
	if told := f.told(); len(told) != 1 || !strings.Contains(told[0].Words, "stopped") {
		t.Errorf("the stop was not told once: %+v", told)
	}
	if rec := f.record(t, "t1"); rec.Closed == nil {
		t.Error("the item was not closed at its budget")
	}
}

// With no mind, no call is made and the news is kept; it is asked once a
// mind is served.
func TestNewsWaitsForAMind(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{nothing}, noMind: true})
	f.fly(t, "t1", "")
	f.hum.Say(hum.Event{Name: "reading.frame.heard", Key: "q"}, map[string]any{"heard": true})
	f.addMind()
	f.hum.Say(hum.Event{Name: "served", Key: "card0/mind"}, map[string]any{"pool": "card0"})
	<-f.arrived
	sent := f.sent(t)
	if now := laidNow(sent[0]); len(sent) != 1 || !strings.Contains(now, "[reading reading.frame.heard q") {
		t.Errorf("the first call once a mind was served does not carry what was kept:\n%s", now)
	}
}

// A moment past the bee card's bound is refused with what lifts it; one
// within it comes, and the flight asks.
func TestAgainSetsAMomentWithinItsBound(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{standin.Calls("again", map[string]any{"in_s": 3600}), nothing, nothing}})
	fl := f.fly(t, "t1", "wait a while")
	<-f.arrived
	<-f.arrived
	if now := laidNow(f.sent(t)[1]); !strings.Contains(now, `"outcome":"refused"`) || !strings.Contains(now, "no more than 1m0s ahead") {
		t.Errorf("a moment past the bound was not refused with what lifts it:\n%s", now)
	}
	if _, err := f.flights.Again(fl.ID, 5*time.Millisecond); err != nil {
		t.Fatal(err)
	}
	<-f.arrived
	if now := laidNow(f.sent(t)[2]); !strings.Contains(now, "the moment you asked for has come") {
		t.Errorf("the moment came and the flight was not told:\n%s", now)
	}
}

// A task whose own acts leave what they left the turn before would do the
// same again: it is stopped and said so, not left open and silent.
func TestATaskGoingRoundIsStopped(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{noteIt, noteIt, noteIt}, sameNotes: true})
	fl := f.fly(t, "t1", "keep noting")
	<-fl.Done()
	if n := len(f.sent(t)); n != 2 {
		t.Errorf("%d calls, want 2: the third would have read as the second", n)
	}
	if told := f.told(); len(told) != 1 || !strings.Contains(told[0].Words, "would have done the same again") {
		t.Errorf("the stop was not told once: %+v", told)
	}
	if rec := f.record(t, "t1"); rec.Closed == nil {
		t.Error("a task going round was left open")
	}
}

// Flights of one bee that no mind takes stand as one want, counting each
// ask a person waits on (each looks at a refusing pool once more), and
// said gone when the last of them lands, not the first.
func TestOneWantForAllWaitingFlights(t *testing.T) {
	f := newFrame(t, rig{noMind: true})
	ctx1, land1 := context.WithCancel(f.ctx)
	ctx2, land2 := context.WithCancel(f.ctx)
	one, err := f.flights.Ask(ctx1, f.card, "task", "t1", "first")
	if err != nil {
		t.Fatal(err)
	}
	two, err := f.flights.Ask(ctx2, f.card, "task", "t2", "second")
	if err != nil {
		t.Fatal(err)
	}
	wk, _ := f.hum.Wake("want")
	defer wk.Stop()
	for { // each asked flight is an ask a person waits on; the want stands once
		st, ok := f.hum.Fact("a", "want", "worker/think")
		var w bee.Wanted
		if ok && st.Decode(&w) == nil && w.Asks == 2 {
			break
		}
		<-wk.C()
	}
	if standing := len(f.hum.Facts("want")); standing != 1 {
		t.Fatalf("two asked flights stand as %d wants, want one", standing)
	}
	land1()
	<-one.Done()
	if len(f.hum.Facts("want")) != 1 {
		t.Error("the want was said gone when the first flight landed, with the second still waiting")
	}
	land2()
	<-two.Done()
	if len(f.hum.Facts("want")) != 0 {
		t.Error("the want still stands with no flight waiting on it")
	}
}

// A task asleep on something far lets its want go: once its call is
// answered and it sleeps until a moment it chose, it holds no pool. Its
// next wake finds the mind if it is still there; if not, its want is said
// again then.
func TestATasksWantEndsWhenItsCallIsAnswered(t *testing.T) {
	again := standin.Calls("again", map[string]any{"in_s": 30})
	f := newFrame(t, rig{replies: []standin.Reply{again, again}, noMind: true})
	wk, _ := f.hum.Wake("want")
	defer wk.Stop()
	fl := f.fly(t, "t1", "wait a while")
	<-f.asked
	for { // no mind took its call: its want is said, an ask a person waits on
		st, ok := f.hum.Fact("a", "want", "worker/think")
		var w bee.Wanted
		if ok && st.Decode(&w) == nil {
			if w.Asks != 1 {
				t.Errorf("an asked task's want counts %d asks a person waits on, want 1", w.Asks)
			}
			break
		}
		<-wk.C()
	}
	f.addMind()
	f.hum.Say(hum.Event{Name: "served", Key: "card0/mind"}, map[string]any{"pool": "card0"})
	<-f.asked // answered: it asks to be woken in 30 s, and sleeps
	// its pass ends after its mind answers: a word sent before then is taken
	// by that same pass, which is still holding its want. The want going is
	// that pass's end
	for _, ok := f.hum.Fact("a", "want", "worker/think"); ok; _, ok = f.hum.Fact("a", "want", "worker/think") {
		<-wk.C()
	}
	f.flights.Word(fl.ID, "and now")
	<-f.asked // its next wake: the pass before it has ended
	if _, ok := f.hum.Fact("a", "want", "worker/think"); ok {
		t.Error("the want of a task asleep on a moment it chose still stands")
	}
}

// A task that sleeps between its own passes, on its own results or on news
// from the hum, keeps its want: two tasks of two models on one card would
// otherwise swap the card at every wake, each swap a drain, a stop and a
// start. Only a sleep on something far lets it go (above).
func TestATaskKeepsItsWantBetweenItsOwnPasses(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{nothing, nothing}, noMind: true})
	wk, _ := f.hum.Wake("want")
	defer wk.Stop()
	fl := f.fly(t, "t1", "watch for it")
	<-f.asked
	for { // no mind took its call: its want is said
		if _, ok := f.hum.Fact("a", "want", "worker/think"); ok {
			break
		}
		<-wk.C()
	}
	f.addMind()
	f.hum.Say(hum.Event{Name: "served", Key: "card0/mind"}, map[string]any{"pool": "card0"})
	<-f.asked // answered: it sleeps until the hum has news for it
	f.flights.Word(fl.ID, "and now")
	<-f.asked // its next wake: the pass before it has ended
	if _, ok := f.hum.Fact("a", "want", "worker/think"); !ok {
		t.Error("a task asleep only between its own passes let its want go")
	}
}

// A scavenger's call ended because its mind gave way loses nothing: its
// flight asks again when a mind of its floor is served, with what was new
// to it, and no hand runs twice (the ended answer's call never ran).
func TestAScavengersCutCallIsAskedAgain(t *testing.T) {
	held := standin.Reply{Words: "one two three", Calls: []standin.Call{{Name: "note", Args: map[string]any{"what": "a line"}}}}
	f := newFrame(t, rig{replies: []standin.Reply{held, noteIt}, pause: 1, edit: func(c *bee.Card) {
		c.Items = append(c.Items, bee.ItemKind{Name: "watch", Standing: true})
	}})
	wk, _ := f.hum.Wake("bee.act")
	defer wk.Stop()
	notes := func() (n int) {
		events, _, _ := f.hum.Since(0, "bee.act")
		for _, e := range events {
			var r bee.Receipt
			if e.Decode(&r) == nil && r.Act == "note" {
				n++
			}
		}
		return n
	}
	ctx, land := context.WithCancel(f.ctx)
	duty, err := f.flights.Hatch(ctx, f.card, "watch", "watch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { land(); <-duty.Done() })
	f.hum.Say(hum.Event{Name: "reading.frame.heard", Key: "q"}, map[string]any{"heard": true})
	<-f.started // its call is in the mind, held after its first word
	f.minds.Cut(context.Background(), "card0/mind")
	<-f.asked // its call came back: the mind gave way
	f.minds.Remove("card0/mind")
	f.addMind()
	f.hum.Say(hum.Event{Name: "served", Key: "card0/mind"}, map[string]any{"pool": "card0"})
	for notes() == 0 {
		<-wk.C()
	}
	sent := f.sent(t)
	if len(sent) < 2 || !strings.Contains(laidNow(sent[1]), "[reading reading.frame.heard q") {
		t.Errorf("the call asked again does not carry what was new:\n%v", sent)
	}
	if n := notes(); n != 1 {
		t.Errorf("the note ran %d times, want once", n)
	}
}

// A duty whose kind of call serves no row is a scavenger's want: nobody
// asked for it. While a task asked of the same bee holds the want, it is
// an asked one; when the task lets it go, it is a scavenger's again.
func TestADutyNobodyAskedIsAScavenger(t *testing.T) {
	f := newFrame(t, rig{noMind: true, edit: func(c *bee.Card) {
		c.Items = append(c.Items, bee.ItemKind{Name: "watch", Standing: true})
	}})
	wk, _ := f.hum.Wake("want")
	defer wk.Stop()
	spare := func(want bool) {
		t.Helper()
		for {
			st, ok := f.hum.Fact("a", "want", "worker/think")
			var w bee.Wanted
			if ok && st.Decode(&w) == nil && w.Spare == want {
				return
			}
			<-wk.C()
		}
	}
	ctx, land := context.WithCancel(f.ctx)
	duty, err := f.flights.Hatch(ctx, f.card, "watch", "watch")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { land(); <-duty.Done() })
	spare(true)
	tctx, stop := context.WithCancel(f.ctx)
	task, err := f.flights.Ask(tctx, f.card, "task", "t1", "do it")
	if err != nil {
		t.Fatal(err)
	}
	spare(false)
	stop()
	<-task.Done()
	spare(true)
}

// A bee hatches one its bee card names, with words; the hatched flight's
// landing reaches its hatcher as a word, and the hatcher's mind is asked
// again. A bee its card does not name is refused, with what lifts it. The
// worker closes with an act of its own card that closes, in one pass.
func TestABeeHatchesOnlyTheBeesItNames(t *testing.T) {
	f := newFrame(t, rig{
		replies: []standin.Reply{standin.Calls("done", map[string]any{"what": "written"})},
		edit: func(c *bee.Card) {
			c.Acts = append(c.Acts, bee.Act{Verb: "done", Hand: "note", Bound: "one line", Undo: "the line is struck out",
				Args: map[string]any{"what": map[string]any{"type": "string"}}, Closes: true})
		},
		foremanReplies: []standin.Reply{standin.Calls("hatch", map[string]any{"bee": "worker", "asked": "write it", "kind": "task"}),
			nothing, standin.Calls("end", map[string]any{"why": "the worker wrote it"})},
	})
	ctx, land := context.WithCancel(f.ctx)
	foreman, err := f.flights.Ask(ctx, f.foreman, "job", "j1", "get it written")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { land(); <-foreman.Done() })
	r := f.hands.Run(context.Background(), bee.Call{Flight: foreman.ID, Hand: "hatch", Args: map[string]any{"bee": "foreman", "asked": "x"}})
	if r.Outcome() != bee.WasRefused || !strings.Contains(r.Refused.Lifts, "wakes") {
		t.Errorf("a bee hatched one its card does not name: %+v", r)
	}
	<-foreman.Done()
	rec := f.recordOf(t, "foreman", "j1")
	if now := rec.Passes[min(2, len(rec.Passes)-1)].Now; rec.Why != "the worker wrote it" || len(rec.Passes) != 3 ||
		!strings.Contains(now, `: landed just now: {"verdict":"unchecked"`) || !strings.Contains(now, `; the worker bee's own words: "its bee closed it with done"`) {
		t.Errorf("the hatcher was not told of the landing and asked again: why %q, %d passes", rec.Why, len(rec.Passes))
	}
	if n := len(f.sent(t)); n != 1 {
		t.Errorf("the worker's own closing act took %d passes, want 1", n)
	}
}

// A task that tells and neither ends nor waits for anything is told so and
// asked again at once; it never sleeps with its item open.
func TestATaskThatDoesNotEndIsAskedAgain(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{standin.Calls("tell", map[string]any{"words": "four"}),
		standin.Calls("end", map[string]any{"why": "answered"})}, edit: func(c *bee.Card) { c.Drive.Hum = nil }})
	fl := f.fly(t, "t1", "two plus two")
	<-fl.Done()
	sent := f.sent(t)
	if len(sent) != 2 || !strings.Contains(laidNow(sent[1]), "the item is still open") {
		t.Fatalf("%d calls; the second turn:\n%s", len(sent), laidNow(sent[len(sent)-1]))
	}
	if rec := f.record(t, "t1"); rec.Closed == nil || rec.Why != "answered" {
		t.Errorf("the task did not land on its end: %+v", rec.Why)
	}
}

// Wait returns once every flight has landed.
func TestWaitReturnsWhenEveryFlightHasLanded(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{nothing, nothing}})
	ctx, land := context.WithCancel(f.ctx)
	for _, item := range []string{"t1", "t2"} {
		if _, err := f.flights.Ask(ctx, f.card, "task", item, "wait"); err != nil {
			t.Fatal(err)
		}
	}
	waited := make(chan struct{})
	go func() { f.flights.Wait(); close(waited) }()
	land()
	<-waited
	w := httptest.NewRecorder()
	f.flights.ServeBees(w, httptest.NewRequest(http.MethodGet, "/v1/bees", nil))
	var out struct{ Flights []bee.Aloft }
	json.Unmarshal(w.Body.Bytes(), &out)
	if len(out.Flights) != 0 {
		t.Errorf("Wait returned with flights in the air: %+v", out.Flights)
	}
}

// A flight times its writing on each call against its row's target and
// says a stage only when the band changes: 50 tok/s for row 1 is a 2, the
// same again says nothing, and 30 tok/s is a 3.
func TestAFlightSaysItsStageWhenItsBandChanges(t *testing.T) {
	f := newFrame(t, rig{noMind: true, edit: func(c *bee.Card) { c.Calls[0].Rows = []int{1} }})
	mind := func(key string, wrote int, ms float64) {
		srv := standin.Serve(t, standin.Engine(standin.Script{Replies: []standin.Reply{nothing, nothing}, Wrote: wrote, WroteMS: ms}, 2, 100000, t.TempDir()))
		t.Cleanup(srv.Close)
		f.minds.Add(minds.Mind{Key: key, Model: "m", Context: "k-" + key, Addr: strings.TrimPrefix(srv.URL, "http://"), Saves: t.TempDir(), Ctx: 100000, Combs: 2})
	}
	stage := func(where string) (bee.Stage, uint64, bool) {
		for _, r := range f.hum.Readings("stage") {
			var s bee.Stage
			if r.Decode(&s) == nil && s.Where == where {
				return s, r.Seq, true
			}
		}
		return bee.Stage{}, 0, false
	}
	wk, _ := f.hum.Wake("stage")
	defer wk.Stop()
	until := func(where string, band int) uint64 {
		for {
			if s, seq, ok := stage(where); ok && s.Band == band {
				return seq
			}
			<-wk.C()
		}
	}

	mind("card0/mind", 100, 2000) // 50 tok/s
	fl := f.fly(t, "t1", "write")
	first := until("a/card0/mind", 2)
	f.flights.Word(fl.ID, "again") // the same speed: nothing more is said
	<-f.asked
	<-f.asked
	f.minds.Remove("card0/mind")
	mind("card1/mind", 60, 2000) // 30 tok/s
	f.flights.Word(fl.ID, "and again")
	until("a/card1/mind", 3) // its call came after the one before it ended
	if _, seq, _ := stage("a/card0/mind"); seq != first {
		t.Error("a second call at the same speed said its stage again")
	}
}

// A builder's plain task that ends while the house is locked is held as a
// sealed one is: its record cannot be written locked, so its end waits for
// the house opening, and is written then, closed. It never lands with its
// record and its closing lost.
func TestAPlainTaskEndingWhileLockedLandsWhenTheHouseOpens(t *testing.T) {
	f := newFrame(t, rig{replies: []standin.Reply{standin.Calls("end", map[string]any{"why": "answered"})}})
	wk, err := f.hum.Wake("flight.waits", "flight.ended")
	if err != nil {
		t.Fatal(err)
	}
	defer wk.Stop()
	said := func(name string) bool {
		events, _, _ := f.hum.Since(0, name)
		return slices.ContainsFunc(events, func(e hum.Event) bool { return strings.Contains(string(e.Body), `"worker.t1"`) })
	}
	f.house.Lock()
	fl := f.fly(t, "t1", "two plus two")
	for !said("flight.waits") && !said("flight.ended") {
		<-wk.C()
	}
	if said("flight.ended") {
		t.Fatal("RED: a plain task landed while the house was locked, its record and its closing not written")
	}
	if err := f.house.Unlock("phone", keeperSecret()); err != nil {
		t.Fatal(err)
	}
	<-fl.Done()
	if rec := f.record(t, "t1"); rec.Closed == nil || rec.Why != "answered" {
		t.Errorf("its record, written once the house opened, is not closed: %+v", rec)
	}
	faults, _, _ := f.hum.Since(0, "fault")
	for _, e := range faults {
		if strings.Contains(string(e.Body), "the notebook of worker.t1") {
			t.Errorf("its landing was said as a fault: %s", e.Body)
		}
	}
}
