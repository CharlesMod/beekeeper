package bee_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CharlesMod/hive/bee"
	"github.com/CharlesMod/hive/host"
	"github.com/CharlesMod/hive/nursery/standin"
)

// A turn taken back whole leaves her thread and her memory, and its way
// back brings it back: not laid at her next ask; given no row when her
// window lets it go, nor when her archive is read as she starts again; laid
// again, and recalled again, when it is brought back. Nothing is deleted:
// her archive keeps the pass.
func TestATurnTakenBackWholeLeavesHerThreadAndHerMemory(t *testing.T) {
	const told = "the zebra dances at noon by the quokka pond"
	var replies []standin.Reply
	for i := 1; i <= 40; i++ {
		replies = append(replies, sayIt("reply "+strconv.Itoa(i)+strings.Repeat(" and so on", 8)))
	}
	home := t.TempDir()
	k := newTalk(t, talkRig{home: home, house: true, ctx: 2400, replies: replies})
	live := k.follow(t, "")
	put := func(words string) string {
		raw, _ := json.Marshal(map[string]string{"words": words})
		resp, err := http.Post(k.door.URL+"/v1/thread", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var out struct{ Turn string }
		json.NewDecoder(resp.Body).Decode(&out)
		live.wake()
		return out.Turn
	}
	back := func(body string) {
		t.Helper()
		resp, err := http.Post(k.door.URL+"/v1/thread/back", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK {
			t.Fatalf("%s answered %s", body, resp.Status)
		}
	}
	// sent is all her mind was sent at her last ask, and now its last turn,
	// where what she recalled for it is laid
	last := func(k *talk) standin.Sent {
		resp, err := standin.Get(k.engine.URL, "/standin")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var s struct{ Sent []standin.Sent }
		json.NewDecoder(resp.Body).Decode(&s)
		return s.Sent[len(s.Sent)-1]
	}
	sent := func(k *talk) string { raw, _ := json.Marshal(last(k).Messages); return string(raw) }
	now := func(k *talk) string { return laidNow(last(k)) }
	recalled := "[memory: recalled, the person said to you on " + time.Now().Format("2 Jan 2006") + ", typed: " + told + "]"

	turn := put(told)
	whole, again := `{"turn": "`+turn+`", "whole": true}`, `{"turn": "`+turn+`", "restore": true}`
	back(whole)
	put("is anything at noon?")
	if strings.Contains(sent(k), told) {
		t.Errorf("RED: a turn taken back whole was laid at her next ask:\n%s", sent(k))
	}
	back(again)
	put("anything at the pond?")
	if !strings.Contains(sent(k), told) {
		t.Errorf("a turn brought back is not laid at her next ask:\n%s", sent(k))
	}

	back(whole)
	k.leaves(t, put, "the zebra dances at noon by the quokka pond")
	put("zebra?")
	if strings.Contains(now(k), told) {
		t.Errorf("RED: a turn taken back whole was given to her memory as her window let it go:\n%s", now(k))
	}
	back(again)
	put("quokka?")
	if !strings.Contains(now(k), recalled) {
		t.Errorf("a turn brought back after her window let it go is not recalled:\n%s", now(k))
	}
	back(whole)
	put("dances?")
	if strings.Contains(now(k), told) {
		t.Errorf("a turn taken back whole again is still recalled:\n%s", now(k))
	}

	k.leaves(t, put, "quokka?") // its now laid what she recalled, which her window would show again
	k.stop()                    // her Nurse ends; she starts again on the same home, and reads her archive
	k = newTalk(t, talkRig{home: home, house: true, ctx: 2400, replies: replies})
	if err := k.house.Unlock("phone", keeperSecret()); err != nil { // the house starts locked
		t.Fatal(err)
	}
	live = k.follow(t, "")
	put("noon pond quokka zebra?")
	if strings.Contains(now(k), told) {
		t.Errorf("RED: a turn taken back whole was given to her memory when her archive was read at her start:\n%s", now(k))
	}
	// its way back outlives her Nurse: the mark and its name stand on her record
	back(again)
	put("zebra at noon?")
	if !strings.Contains(now(k), recalled) {
		t.Errorf("a turn brought back after her start is not recalled:\n%s", now(k))
	}
}

// leaves says filler turns to her until the pass she heard heard in has
// left her window.
func (k *talk) leaves(t *testing.T, put func(string) string, heard string) {
	t.Helper()
	for turn := 1; ; turn++ {
		past, _, stop, err := k.flights.Follow(k.fl.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		stop()
		if !slices.ContainsFunc(past, func(l bee.Line) bool { return l.Heard == heard }) {
			return
		}
		if turn > 20 {
			t.Fatalf("the pass that heard %q never left her window", heard)
		}
		put("turn " + strconv.Itoa(turn))
	}
}

// Passes taken back whole by the words said to them, or by their time, with
// no name of a turn and no word of hers shown: one ask takes back every pass,
// in her window or let go to her archive, whose heard words equal one given
// (case and spaces folded), as one whole by a name the route makes. They are
// not laid, nothing of them is recalled, also after her Nurse starts again,
// and the name brings them all back. A pass with other words is untouched; a
// time window takes the passes of its time; both given, both must hold; one
// taken back is not taken twice; and with the house locked the ask is
// refused, naming what lifts it, and marks nothing.
func TestPassesTakenBackWholeByTheirWordsOrTheirTime(t *testing.T) {
	const asked, other = "what does the rubric ask of the quokka pond", "the zebra dances at noon"
	var replies []standin.Reply
	for i := 1; i <= 60; i++ {
		replies = append(replies, sayIt("said"+strconv.Itoa(i)+"q"+strings.Repeat(" and so on", 8)))
	}
	home := t.TempDir()
	k := newTalk(t, talkRig{home: home, house: true, ctx: 2400, replies: replies})
	live := k.follow(t, "")
	var said []string // her words on each pass that heard the ask
	put := func(words string) string {
		raw, _ := json.Marshal(map[string]string{"words": words})
		resp, err := http.Post(k.door.URL+"/v1/thread", "application/json", strings.NewReader(string(raw)))
		if err != nil {
			t.Fatal(err)
		}
		resp.Body.Close()
		for _, l := range live.wake() {
			if _, w, ok := strings.Cut(l, " words: "); ok && words == asked {
				said = append(said, strings.Fields(w)[0])
			}
		}
		return ""
	}
	type taken struct {
		Turn        string
		Count       int
		First, Last time.Time
	}
	back := func(body string, status int) (taken, string) {
		t.Helper()
		resp, err := http.Post(k.door.URL+"/v1/thread/back", "application/json", strings.NewReader(body))
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		raw, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != status {
			t.Fatalf("%s answered %s, want %d: %s", body, resp.Status, status, raw)
		}
		var out taken
		json.Unmarshal(raw, &out)
		return out, string(raw)
	}
	sent := func(k *talk) string {
		resp, err := standin.Get(k.engine.URL, "/standin")
		if err != nil {
			t.Fatal(err)
		}
		defer resp.Body.Close()
		var s struct{ Sent []standin.Sent }
		json.NewDecoder(resp.Body).Decode(&s)
		raw, _ := json.Marshal(s.Sent[len(s.Sent)-1].Messages)
		return string(raw)
	}
	holds := func(k *talk, why string) {
		t.Helper()
		s := sent(k)
		for _, w := range append([]string{asked}, said...) {
			if strings.Contains(s, w) {
				t.Errorf("RED: %s: %q was laid or recalled at her next ask:\n%s", why, w, s)
			}
		}
	}

	put(asked)
	k.leaves(t, put, asked) // the first pass on the ask is let go to her archive
	put(asked)
	from := time.Now()
	put(other)
	to := time.Now()
	if len(said) != 2 {
		t.Fatalf("her words on the ask's passes: %v", said)
	}

	got, raw := back(`{"heard": ["  What does the RUBRIC ask of the quokka   pond "]}`, http.StatusOK)
	if got.Count != 2 || got.Turn == "" || got.First.IsZero() || got.Last.Before(got.First) {
		t.Fatalf("RED: the ask by words answered %s, want a count of 2, a name and the first and last times", raw)
	}
	for _, w := range append([]string{asked, other}, said...) {
		if strings.Contains(raw, w) {
			t.Errorf("the answer carries words: %s", raw)
		}
	}
	put("anything at the pond?")
	holds(k, "taken back by their words")
	if !strings.Contains(sent(k), other) {
		t.Errorf("a pass with other words was taken back too:\n%s", sent(k))
	}
	if again, _ := back(`{"heard": ["`+asked+`"]}`, http.StatusOK); again.Count != 0 || again.Turn != "" {
		t.Errorf("passes taken back already were taken again: %+v", again)
	}

	k.leaves(t, put, "anything at the pond?") // its now, which laid nothing of them, leaves her window too
	k.stop()
	k = newTalk(t, talkRig{home: home, house: true, ctx: 2400, replies: replies})
	if err := k.house.Unlock("phone", keeperSecret()); err != nil {
		t.Fatal(err)
	}
	live = k.follow(t, "")
	put("rubric quokka pond ask?")
	holds(k, "after her start")
	back(`{"turn": "`+got.Turn+`", "restore": true}`, http.StatusOK)
	put("what does the rubric ask of the pond?")
	if s := sent(k); !strings.Contains(s, asked) {
		t.Errorf("the passes brought back by the answered name are not laid or recalled:\n%s", s)
	}

	window := `"from": "` + from.Format(time.RFC3339Nano) + `", "to": "` + to.Format(time.RFC3339Nano) + `"`
	if both, raw := back(`{"heard": ["`+asked+`"], `+window+`}`, http.StatusOK); both.Count != 0 {
		t.Errorf("words and a time given, a pass holding only one was taken: %s", raw)
	}
	if by, raw := back(`{`+window+`}`, http.StatusOK); by.Count != 1 || by.Turn == "" {
		t.Errorf("RED: the ask by time answered %s, want the one pass of that time", raw)
	}
	put("anything at noon?")
	if s := sent(k); strings.Contains(s, other) {
		t.Errorf("RED: a pass taken back by its time was laid at her next ask:\n%s", s)
	}

	k.house.Lock()
	if _, raw := back(`{"heard": ["`+asked+`"]}`, http.StatusConflict); !strings.Contains(raw, `"lifts":"the house opening"`) {
		t.Errorf("RED: the ask with the house locked was not refused naming what lifts it: %s", raw)
	}
	if err := k.house.Unlock("phone", keeperSecret()); err != nil {
		t.Fatal(err)
	}
	live = k.follow(t, "")
	put("the pond again?")
	if s := sent(k); !strings.Contains(s, asked) {
		t.Errorf("the ask refused with the house locked marked its passes:\n%s", s)
	}
}

// A task a turn hatched is that turn's: the pass her tell of its landing
// is written in, taking the landing alone, goes with the turn taken back
// whole, from her thread and from her memory, as the turn's own passes do,
// and its way back brings it back.
func TestATurnTakenBackWholeTakesItsTasksLanding(t *testing.T) {
	const tell = "the walrus essay landed short by the marmot dock"
	replies := []standin.Reply{
		standin.Calls("hatch", map[string]any{"aloud": "On it.", "bee": "clerk", "asked": "write about why bees dance"}),
		sayIt(tell),
	}
	clerkGo := make(chan struct{})
	close(clerkGo)
	k := newTalk(t, talkRig{house: true, ctx: 2400, replies: fillers(replies), clerkGo: clerkGo,
		clerk: []standin.Reply{standin.Calls("end", map[string]any{"why": "stopped short"})}})
	live := k.follow(t, "")
	turn := k.putTurn(t, live, "Write about 800 words on why bees dance.")
	for woke := ""; !strings.Contains(woke, tell); {
		woke += strings.Join(live.wake(), "\n")
	}
	k.back(t, `{"turn": "`+turn+`", "whole": true}`)
	k.putTurn(t, live, "anything at the dock?")
	if strings.Contains(k.sentLast(t), tell) {
		t.Errorf("RED: the landing's pass of a turn taken back whole was laid at her next ask:\n%s", k.sentLast(t))
	}
	k.back(t, `{"turn": "`+turn+`", "restore": true}`)
	k.putTurn(t, live, "and at the dock now?")
	if !strings.Contains(k.sentLast(t), tell) {
		t.Errorf("the landing's pass of a turn brought back is not laid at her next ask:\n%s", k.sentLast(t))
	}
	k.back(t, `{"turn": "`+turn+`", "whole": true}`)
	for i := 1; ; i++ { // until the landing's pass has left her window
		past, _, stop, err := k.flights.Follow(k.fl.ID, 0)
		if err != nil {
			t.Fatal(err)
		}
		stop()
		if !slices.ContainsFunc(past, func(l bee.Line) bool { return strings.Contains(l.Words, tell) }) {
			break
		}
		if i > 20 {
			t.Fatal("the landing's pass never left her window")
		}
		k.putTurn(t, live, "turn "+strconv.Itoa(i))
	}
	k.putTurn(t, live, "walrus essay at the marmot dock?")
	if now := laidNow(k.lastSent(t)); strings.Contains(now, tell) {
		t.Errorf("RED: the landing's pass of a turn taken back whole was given to her memory:\n%s", now)
	}
}

// A landing taken in a pass that also carries another turn's call holds
// that turn's answer: it is no one caller's. Turn 1 hatches a clerk; turn
// 2's timer is a hand still running as the clerk lands, so the pass that
// takes the landing carries the timer's result and answers turn 2 in it.
// Taking turn 1 back whole leaves that pass, and turn 2's answer, laid;
// taking turn 2 back whole takes its own pass alone and leaves the tell.
func TestALandingInAnotherTurnsPassIsNoOnesToTakeBack(t *testing.T) {
	const answer = "the walrus timer is set and the essay landed short"
	clerkGo, slow, entered := make(chan struct{}), make(chan struct{}), make(chan struct{}, 1)
	k := newTalk(t, talkRig{house: true, slow: slow, entered: entered, clerkGo: clerkGo, replies: fillers([]standin.Reply{
		standin.Calls("hatch", map[string]any{"aloud": "On it.", "bee": "clerk", "asked": "write about why bees dance"}),
		standin.Calls("timer_set", map[string]any{"seconds": 120}),
		sayIt(answer),
	}), clerk: []standin.Reply{standin.Calls("end", map[string]any{"why": "stopped short"})}})
	live := k.follow(t, "")
	first := k.putTurn(t, live, "Write about 800 words on why bees dance.")
	clerk := ""
	for _, l := range k.past(t) {
		if l.Receipt != nil && l.Receipt.Act == "hatch" {
			clerk, _ = l.Receipt.Facts["flight"].(string)
		}
	}
	_, landing, stop, err := k.flights.Follow(clerk, 0)
	if err != nil {
		t.Fatalf("the clerk %q is not followed: %v", clerk, err)
	}
	defer stop()
	second := k.put(t, "set a timer for two minutes")
	<-entered
	close(clerkGo)
	for range landing { // its follower is let go once its landing is told to her
	}
	close(slow)
	for woke := ""; !strings.Contains(woke, answer); {
		woke += strings.Join(live.wake(), "\n")
	}
	k.back(t, `{"turn": "`+first+`", "whole": true}`)
	k.putTurn(t, live, "is the timer set?")
	if !strings.Contains(k.sentLast(t), answer) {
		t.Errorf("RED: taking back the turn that hatched took the pass that answers another turn:\n%s", k.sentLast(t))
	}
	k.back(t, `{"turn": "`+second+`", "whole": true}`)
	k.putTurn(t, live, "and the essay?")
	if !strings.Contains(k.sentLast(t), answer) {
		t.Errorf("taking back the timer's turn took the pass that is no one's:\n%s", k.sentLast(t))
	}
}

// fillers is replies, then forty plain ones.
func fillers(replies []standin.Reply) []standin.Reply {
	for i := 1; i <= 40; i++ {
		replies = append(replies, sayIt("reply "+strconv.Itoa(i)+strings.Repeat(" and so on", 8)))
	}
	return replies
}

// put puts words on her thread as the door's caller does, and says the
// name its turn was answered with.
func (k *talk) put(t *testing.T, words string) string {
	t.Helper()
	raw, _ := json.Marshal(map[string]string{"words": words})
	resp, err := http.Post(k.door.URL+"/v1/thread", "application/json", strings.NewReader(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var out struct{ Turn string }
	json.NewDecoder(resp.Body).Decode(&out)
	return out.Turn
}

// putTurn puts words and follows her thread to that pass's rest.
func (k *talk) putTurn(t *testing.T, live *ear, words string) string {
	t.Helper()
	turn := k.put(t, words)
	live.wake()
	return turn
}

// back asks the door to take a turn back, or bring it back.
func (k *talk) back(t *testing.T, body string) {
	t.Helper()
	resp, err := http.Post(k.door.URL+"/v1/thread/back", "application/json", strings.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("%s answered %s", body, resp.Status)
	}
}

// past is every line of her thread as a new follower reads it.
func (k *talk) past(t *testing.T) []bee.Line {
	t.Helper()
	past, _, stop, err := k.flights.Follow(k.fl.ID, 0)
	if err != nil {
		t.Fatal(err)
	}
	stop()
	return past
}

// lastSent is what her mind was sent at its last ask; sentLast, as text.
func (k *talk) lastSent(t *testing.T) standin.Sent {
	t.Helper()
	resp, err := standin.Get(k.engine.URL, "/standin")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var s struct{ Sent []standin.Sent }
	json.NewDecoder(resp.Body).Decode(&s)
	return s.Sent[len(s.Sent)-1]
}

func (k *talk) sentLast(t *testing.T) string {
	raw, _ := json.Marshal(k.lastSent(t).Messages)
	return string(raw)
}

// A timer a turn set is that turn's: the pass her tell of its ring is
// written in, taking the ring alone, goes with the turn taken back whole,
// from her thread and from her memory, whether the ring came before the
// take-back or after it (a take-back of its words alone leaves its timer
// standing to ring), and its way back brings it back.
func TestATurnTakenBackWholeTakesItsTimersRing(t *testing.T) {
	const egg, tea = "Rung. The walrus egg is done.", "Rung. The marmot tea is steeped."
	k := newTalk(t, talkRig{house: true, ctx: 2400, replies: fillers([]standin.Reply{
		standin.Calls("timer_set", map[string]any{"seconds": 600, "name": "egg"}), sayIt("Set."), sayIt(egg),
		standin.Calls("timer_set", map[string]any{"seconds": 600, "name": "tea"}), sayIt("Set."), sayIt(tea),
	})})
	live := k.follow(t, "")
	rang := func(name, tell string) {
		k.ringNow(t, name)
		for woke := ""; !strings.Contains(woke, tell); {
			woke += strings.Join(live.wake(), "\n")
		}
	}
	first := k.putTurn(t, live, "set an egg timer")
	rang("egg", egg)
	k.back(t, `{"turn": "`+first+`", "whole": true}`) // after its ring
	second := k.putTurn(t, live, "set a tea timer")
	k.back(t, `{"turn": "`+second+`", "words": true}`) // before its ring
	rang("tea", tea)
	k.putTurn(t, live, "anything rung?")
	if s := k.sentLast(t); slices.ContainsFunc([]string{egg, tea, `\"egg\" rang just now`, `\"tea\" rang just now`}, func(w string) bool { return strings.Contains(s, w) }) {
		t.Errorf("RED: the ring's pass of a turn taken back whole was laid at her next ask:\n%s", s)
	}
	k.back(t, `{"turn": "`+first+`", "restore": true}`)
	k.putTurn(t, live, "and now?")
	if !strings.Contains(k.sentLast(t), egg) {
		t.Errorf("the ring's pass of a turn brought back is not laid at her next ask:\n%s", k.sentLast(t))
	}
	k.back(t, `{"turn": "`+first+`", "whole": true}`)
	for i := 1; ; i++ { // until the rings' passes have left her window
		if !slices.ContainsFunc(k.past(t), func(l bee.Line) bool { return strings.Contains(l.Words, egg) || strings.Contains(l.Words, tea) }) {
			break
		}
		if i > 20 {
			t.Fatal("the rings' passes never left her window")
		}
		k.putTurn(t, live, "turn "+strconv.Itoa(i))
	}
	k.putTurn(t, live, "is the walrus egg done, the marmot tea steeped?")
	if now := laidNow(k.lastSent(t)); strings.Contains(now, egg) || strings.Contains(now, tea) {
		t.Errorf("RED: the ring's pass of a turn taken back whole was given to her memory:\n%s", now)
	}
}

// A ring taken in the pass that takes a person's words too holds that
// person's answer: it is no one caller's, and taking back whole the turn
// that set its timer leaves it laid.
func TestARingTakenWithAPersonsWordsIsNoOnesToTakeBack(t *testing.T) {
	const answer = "The pip timer rang and the walrus is fed."
	came, hold := make(chan struct{}), make(chan struct{})
	k := newTalk(t, talkRig{house: true, came: came, hold: hold, replies: fillers([]standin.Reply{
		standin.Calls("timer_set", map[string]any{"seconds": 600, "name": "pip"}), sayIt("Set."),
		sayIt("Once upon a time."), sayIt(answer),
	})})
	rung := make(chan struct{}, 1)
	k.flights.Use(goneSeen{k.hands, rung})
	asked := func() { <-came; hold <- struct{}{} } // one ask of her mind, let through
	live := k.follow(t, "")
	set := k.put(t, "set a pip timer")
	asked()
	asked()
	live.wake()
	k.put(t, "first, a story")
	<-came // her pass is asking her mind, held: what comes now waits for her next
	k.ringNow(t, "pip")
	<-rung
	k.put(t, "is the walrus fed?")
	hold <- struct{}{}
	asked()
	for woke := ""; !strings.Contains(woke, answer); {
		woke += strings.Join(live.wake(), "\n")
	}
	if now := laidNow(k.lastSent(t)); !strings.Contains(now, `the timer "pip" rang just now`) || !strings.Contains(now, "is the walrus fed?") {
		t.Fatalf("the ring and the person's words were not taken in one pass:\n%s", now)
	}
	k.back(t, `{"turn": "`+set+`", "whole": true}`)
	k.put(t, "and now?")
	asked()
	live.wake()
	if s := k.sentLast(t); !strings.Contains(s, answer) || !strings.Contains(s, `\"pip\" rang just now`) {
		t.Errorf("taking back the turn that set the timer took the pass that answers another's words:\n%s", s)
	}
}

// goneSeen is the hands' door, saying on rung each time it is told an act
// can no longer be taken back: a timer's ring tells it just before its word.
type goneSeen struct {
	bee.Hands
	rung chan struct{}
}

func (g goneSeen) Gone(name string, back bee.Back, why string) {
	g.Hands.Gone(name, back, why)
	select {
	case g.rung <- struct{}{}:
	default:
	}
}

// ringNow has the timer of that name ring now, as a Nurse starting again
// past its moment rings it: its time in the hive's timers file set past,
// alone, and the timer hands armed again from that file. The file holds no
// name: the timer is found by its id, as the timers hand lists it.
func (k *talk) ringNow(t *testing.T, name string) {
	t.Helper()
	list, _ := k.reg.Hand("timers")
	r := list.Run(context.Background(), bee.Call{Flight: k.fl.ID, Bee: bee.Messenger, Hand: "timers"})
	ids := map[string]bool{}
	for _, one := range r.Facts["timers"].([]any) {
		if m := one.(map[string]any); m["name"] == name {
			ids[m["id"].(string)] = true
		}
	}
	file := filepath.Join(k.home, "timers.json")
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var kept, due []bee.Timer
	if err := json.Unmarshal(raw, &kept); err != nil {
		t.Fatal(err)
	}
	for _, tm := range kept {
		if ids[tm.ID] {
			tm.At = time.Now().Add(-time.Second)
			due = append(due, tm)
		}
	}
	if len(due) != 1 {
		t.Fatalf("no one timer %q stands in %s", name, raw)
	}
	if raw, err = json.Marshal(due); err == nil {
		err = os.WriteFile(file, raw, 0o600)
	}
	if err != nil {
		t.Fatal(err)
	}
	if err := bee.Timers(bee.NewRegistry(), k.hum, k.flights, &host.Moments{}, k.home); err != nil {
		t.Fatal(err)
	}
}
