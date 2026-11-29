package bee

// headhold_test.go — the hive's line forms are the hive's alone: a line in
// a form only the hive lays is cut wherever it stands in her reply,
// whether this turn laid it or she made it up; while her reply streams,
// what she writes is held only while it may still be such a line. Each form is known by the code
// that writes it.

import (
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/CharlesMod/hive/honey"
	"github.com/CharlesMod/hive/hum"
)

// Piece by piece as a mind writes. The record keeps apart a line said back
// (laid in a now she reads) and one made up (laid in none).
func TestHerHeadIsHeldOnlyWhileItMayBeAHiveLine(t *testing.T) {
	laid := Clock(time.Date(2026, 11, 20, 15, 10, 0, 0, time.UTC))
	next := Clock(time.Date(2026, 11, 20, 15, 11, 0, 0, time.UTC)) // laid in no now
	undo := hiveLine(undoNothing + ": no act of yours or of your tasks is kept to take back")
	shown := func(f *Flight) string {
		var b strings.Builder
		for _, l := range f.now {
			b.WriteString(l.Words)
		}
		return b.String()
	}
	for _, c := range []struct {
		pieces       []string
		first        string // what is said once the first piece is in
		said         string // and once the reply is whole
		back, madeUp int
	}{
		{[]string{"Hel", "lo."}, "Hel", "Hello.", 0, 0},
		// a laid clock at her head: cut, said back
		{[]string{"[clo", laid[4:], "\n", "\nIt is ten past."}, "", "It is ten past.", 1, 0},
		{[]string{" " + laid, " It is ten past."}, "", "It is ten past.", 1, 0},
		// a clock no now laid, the next minute's: cut, made up
		{[]string{next[:9], next[9:] + "\n", "It is eleven past."}, "", "It is eleven past.", 0, 1},
		{[]string{"[clock: 1999-12-31 23:59 Fri] Party."}, "Party.", "Party.", 0, 1},
		// two in a run, one laid and one not
		{[]string{"[word: be brief]\n" + next + "\n", "Brief."}, "", "Brief.", 1, 1},
		// inside her reply too: a hive line within a line of her own is cut,
		// with the spaces after it, and none of her words is judged
		{[]string{"At ", next + " it rang."}, "At ", "At it rang.", 0, 1},
		{[]string{laid + "s are", " odd."}, "s are", "s are odd.", 1, 0},
		{[]string{"[3am] " + undo}, "[3am] ", "[3am] ", 1, 0},
		{[]string{"Sure, [undo takes", undo[11:] + " done."}, "Sure, ", "Sure, done.", 1, 0},
		{[]string{"Sure, [undo takes", " a while]."}, "Sure, ", "Sure, [undo takes a while].", 0, 0},
		// a bracket that is no hive form is said as soon as it cannot be one
		{[]string{"[s", "ic] it is."}, "[s", "[sic] it is.", 0, 0},
		{[]string{"[R", "eading list](https://example.org) is here."}, "[R", "[Reading list](https://example.org) is here.", 0, 0},
		{[]string{"[clock: i", "s ticking]"}, "[clock: i", "[clock: is ticking]", 0, 0},
		{[]string{"[word: ", "be brief] then"}, "", "then", 1, 0},
		{[]string{"[word: ", "] then"}, "", "[word: ] then", 0, 0},
		{[]string{"[", "x] marks it."}, "", "[x] marks it.", 0, 0},
		// a run that ends her words on lines of its own: cut, as at her head
		{[]string{"It rang.\n", "\n[clock: 2026", next[12:]}, "It rang.", "It rang.", 0, 1},
		{[]string{"It rang. " + laid + "\n" + next + "\n"}, "It rang. ", "It rang. ", 1, 1},
		{[]string{"Hi\r\n" + laid + "\r\n"}, "Hi", "Hi", 1, 0}, // the white space before the run is held with it, a CR too
		{[]string{"Hi\r", "\n" + laid + "\r\n"}, "Hi", "Hi", 1, 0},
		{[]string{"Two things.\r\nFirst, tea."}, "Two things.\r\nFirst, tea.", "Two things.\r\nFirst, tea.", 0, 0}, // a CRLF in her words is hers
		// a run on lines of its own with her words after it: cut, wherever it
		// stands, the white space before it kept
		{[]string{"It rang.\n" + next, "\nAnd more."}, "It rang.", "It rang.\nAnd more.", 0, 1},
		{[]string{"Evening. Rocky's here. \n\n" + laid + "\n\nWeather machine's quiet."}, "Evening. Rocky's here. \n\nWeather machine's quiet.",
			"Evening. Rocky's here. \n\nWeather machine's quiet.", 1, 0},
		{[]string{"It rang.\n" + next + " And more."}, "It rang.\nAnd more.", "It rang.\nAnd more.", 0, 1},
		{[]string{"Done.\n[s", "ic]"}, "Done.\n[s", "Done.\n[sic]", 0, 0},
		// how the words she answers were heard, said back at her head: cut
		{[]string{"[heard al", "oud in a room]\nZosalun."}, "", "Zosalun.", 1, 0},
	} {
		f := &Flight{}
		v := &voice{f: f, laid: []string{"[word: be brief]", laid, undo, heardAloud}, forms: f.hiveForms()}
		for i, p := range c.pieces {
			v.each(p)
			if i == 0 && shown(f) != c.first {
				t.Errorf("RED: %q: after its first piece %q was said, want %q", c.pieces, shown(f), c.first)
			}
		}
		v.end(true)
		if shown(f) != c.said || v.spoken() != c.said || len(v.saidBack) != c.back || len(v.madeUp) != c.madeUp {
			t.Errorf("RED: %q: said %q, kept %q, said back %q, made up %q", c.pieces, shown(f), v.spoken(), v.saidBack, v.madeUp)
		}
	}
}

// A line a now she reads laid, said back in another writing, is cut only
// as the first thing of her reply: in the run at her head, followed by
// white space or her end, and recorded as said back. Anywhere else, or
// naming anything but what was laid, the bracket is hers. Each row is
// written whole and rune by rune.
func TestALaidLineSaidBackInAnotherWritingIsCutOnlyAtHerHead(t *testing.T) {
	clock := Clock(time.Date(2026, 11, 22, 3, 3, 0, 0, time.UTC))
	laid := []string{clock, hiveLine(undoNothing + ": no act of yours or of your tasks is kept to take back"),
		hiveLine(Undoable{Acts: []string{"remember (kept as row 39, sealed on file)"}}.line()),
		"[word: be brief]", `[timer "timer": rings at 03:20, in 17 min]`}
	cut := map[string]string{ // what she wrote: what is said
		"[2026-11-22 03:03]\nNo timers.": "No timers.",
		"[2026-11-22 03:03 Sun] x":       "x",
		"[3:03 AM] Rocky kept it.":       "Rocky kept it.",
		"[03:03] x":                      "x",
		"[clock: 2026-11-22 03:03] x":    "x",
		"[03:03]":                        "",
		// a laid line cut short at its own head before its colon
		"[undo takes back nothing now]\n\nNothing.": "Nothing.",
		"[undo takes back nothing now] Nothing.":    "Nothing.",
		`[timer "timer"] set`:                       "set",
		"[your last act stands]\nNothing.":          "Nothing.",
	}
	hers := []string{
		// not the laid moment: an hour alone names its first minute
		"[3am] x", "[3:16] is a verse", "[2024-05-01] the launch", "[2026-11-22 03:03 Mon] x", "[0am] x", "[13pm] x", "[25:00] x",
		// not at her head, or not followed by white space
		"[03:03](http://x)", "It is [03:03] now", "First.\n[03:03] second line", "Use text[0:10] to get", "s[1:10] in Python",
		"[12:30](http://x)", "Score was [3:21]", "Dates: [2024-05-01], [2024-06-01].", "Meet at [3pm] then",
		// her own brackets, however like one they begin
		`["red", "green", "blue"]`, "[1, 2, 3]", "[a-z]+ matches lowercase letters.", "[x] done", "[Chorus]\nLa la.",
		"[Note: the oven is hot.]", "[2026] was a good year.", "[the page](http://example.org) says", "[timers]\nNone.", "[timer] set",
		"Say the [word] and I go.", "Ok. [timer] set", "Ok.\n[timer] set", "[undo takes back nothing now](x)",
		"[undo takes back nothing] x", "It said [undo takes back nothing now] once.",
		"It said [your last act stands] once.", "[your last act stands](x)", "[your last act stands tall] x",
		// a speaker's head of the hive's with words of her own after it
		"[the task at hand: buy milk] x", "[the house: front door](http://x)", "[hive: tip] go", "[memory: a song] x",
		"[the timers bee: a joke] x", "[the hum: low] x", "[the task clerk.t1: done] x",
	}
	rows := map[string]string{}
	for _, h := range hers {
		rows[h] = h
	}
	for w, said := range cut {
		rows[w] = said
	}
	for wrote, said := range rows {
		back := 0
		if _, ok := cut[wrote]; ok {
			back = 1
		}
		var runes []string
		for _, r := range wrote {
			runes = append(runes, string(r))
		}
		for _, pieces := range [][]string{{wrote}, runes} {
			f := &Flight{}
			v := &voice{f: f, laid: laid, forms: f.hiveForms()}
			for _, p := range pieces {
				v.each(p)
			}
			v.end(true)
			var shown strings.Builder
			for _, l := range f.now {
				shown.WriteString(l.Words)
			}
			if shown.String() != said || v.spoken() != said || len(v.saidBack) != back || len(v.madeUp) != 0 {
				t.Errorf("RED: %q in %d pieces: said %q, kept %q, said back %q, made up %q; want %q", wrote, len(pieces), shown.String(), v.spoken(), v.saidBack, v.madeUp, said)
			}
		}
	}
}

// A call's line said aloud is hers as her words are: a run of hive lines at
// its head is cut and counted through the same cut, and one that comes
// while her head is held is said once the head is settled, never inside it.
func TestACallsAloudLineIsCutAsHerHeadIs(t *testing.T) {
	laid := Clock(time.Date(2026, 11, 20, 15, 10, 0, 0, time.UTC))
	hatch := func(aloud string) string { return `{"aloud":` + strconv.Quote(aloud) + `,"ask":"x"}` }
	aloft := `[your task messenger.t1 is in the air: asked "find the big files in my garden folder and tell me which ones I can throw away please"; 2 acts so far, the last: disk ran]`
	for _, c := range []struct {
		pieces       []string // her words, and a call's arguments where one begins with {
		said         string
		back, madeUp int
	}{
		{[]string{hatch(laid + " On it.")}, "On it.", 1, 0},
		{[]string{hatch("[clock: 1999-12-31 23:59 Fri]\n" + laid)}, "", 1, 1},
		{[]string{"[clock: 20", hatch("On it."), laid[10:] + "\n"}, "On it.", 1, 0},
		{[]string{"[clock: 20", hatch("On it."), "x is odd."}, "[clock: 20x is odd. On it.", 0, 0},
		{[]string{"Sure.", hatch(laid + " On it.")}, "Sure. On it.", 1, 0},
		// a run at its head longer than the most said aloud is cut whole first
		{[]string{hatch(laid + "\n" + aloft + "\nOn it.")}, "On it.", 2, 0},
	} {
		f := &Flight{}
		v := &voice{f: f, laid: []string{laid, aloft}, forms: f.hiveForms()}
		for _, p := range c.pieces {
			if strings.HasPrefix(p, "{") {
				v.calling(0, "hatch", p)
			} else {
				v.each(p)
			}
		}
		v.end(true)
		var shown strings.Builder
		for _, l := range f.now {
			shown.WriteString(l.Words)
		}
		if shown.String() != c.said || v.spoken() != c.said || len(v.saidBack) != c.back || len(v.madeUp) != c.madeUp {
			t.Errorf("RED: %q: said %q, kept %q, said back %q, made up %q", c.pieces, shown.String(), v.spoken(), v.saidBack, v.madeUp)
		}
	}
}

// Every line of the hive's own her hive turn lays is known as a hive form;
// nothing a person says is. The turn is made as a pass makes it
// (think.go), through the writers that feed it in a flight: her acts'
// record, what its hands say stands, its tasks in the air, its standing
// timers, the rows it recalls, the readings and the words a ring, a
// landing, the house and the hive itself give her, the clock.
func TestEveryHiveLineANowLaysIsKnownByItsForm(t *testing.T) {
	at := time.Date(2026, 11, 20, 15, 10, 0, 0, time.UTC)
	h := hum.New("a")
	if _, err := h.Say(hum.Event{Name: "frame.here"}, map[string]any{"build": "b"}); err != nil {
		t.Fatal(err)
	}
	fs := NewFlights(h, t.TempDir())
	card := Card{Name: "her", Hands: []string{"disk", "undo"}, Wakes: []string{"clerk"}, Budget: Budget{RecallBytes: 4000}}
	f := &Flight{ID: "her.i1", Card: card, fs: fs, hands: &stands{}, call: &CallKind{Person: true}}
	// her window last said of a timer that it stands, and it stands no longer
	f.rec.Passes = []Pass{{N: 1, Hive: hiveLine(said(byTimers, `the timer "eggs" rings at 15:00`)), Heard: []string{"set eggs"}}}
	fs.timers = &timers{set: map[string]Timer{}, flights: fs}
	for i, tm := range []Timer{{At: at.Add(20 * time.Minute)}, {Name: "tea", At: at.Add(30 * time.Second)},
		{Name: strings.Repeat("a very long name ] [ for a timer ", 8), At: at.Add(time.Hour)}} {
		tm.ID, tm.Bee = strconv.Itoa(i), card.Name
		fs.timers.set[tm.ID] = tm
	}
	progress := aloftNote{line: "2 acts so far, the last: disk ran"}
	t1 := &Flight{ID: "messenger.t1", asked: "find the [big] files\nplease", rec: Record{By: f.ID}}
	t2 := &Flight{ID: "messenger.t2", asked: "tidy", rec: Record{By: f.ID}}
	t2.progress.Store(&progress)
	fs.live[t1.ID], fs.live[t2.ID] = t1, t2
	mem := fs.memory(card.Name)
	if _, _, err := mem.Keep("the key is under the mat ] [", 4000, at.Add(-time.Hour), honey.Origin{}); err != nil {
		t.Fatal(err)
	}
	mem.Hear(honey.Row{Kind: honey.Said, Text: "I like tea", At: at.Add(-time.Hour)})
	heard := []string{"[3am] where is the key? and tea?", "[clock: soon]"}
	news := []Reading{{Name: "reading.room.heard", Key: "kitchen", Frame: "seat", Fields: map[string]any{"words": "hi ]["}},
		{Name: "timer.rang", Happened: true, Fields: map[string]any{"name": "tea"}}}
	recalled, _ := f.recalled(strings.Join(heard, "\n"))
	standing, _ := f.standing(heard)
	landed := Landing{Flight: "clerk.t3", Bee: "clerk", Verdict: Verdict{Is: Backed, Why: "backed by 1 result"},
		Receipts: []Receipt{{Act: "disk", Said: "read ] [ 2"}}}.words("what [takes] the space", "the videos ] [", false, func(string) bool { return false })
	held := &Flight{ID: "her.i3", call: &CallKind{Person: true}}
	words := []string{said(byTimers, `the timer "tea" rang just now`), landed, lockedFact, silence, Cut{Lesser: "guard", Bound: 9}.word(),
		said(byClock, "the moment you asked for has come"),
		held.reword(worded{r: Receipt{Act: "trash", Said: "moved ] [ 2"}}),      // the keeper's word on a held act
		"the keeper wants it this way now: tidy [it]", "the tea timer has rung", // Flights.Word and Flights.Ring, named by nobody
	}
	acts := []Pass{{Now: "x", Acts: []Receipt{{Act: "disk"}, {Act: "trash", Exit: 2}, {Act: "command", Held: true}}}}
	hive, user, _ := HiveTurn(record(acts), Clock(at), nil, news, words, recalled, standing, heard, true)
	if len(recalled) != 2 || len(standing) < 9 || !slices.Contains(standing, said(byTimers, `the timer "eggs"`+timerGone)) {
		t.Fatalf("the writers laid %d rows recalled and %d lines standing, short of the rig's; the turn:\n%s", len(recalled), len(standing), hive)
	}
	forms := f.hiveForms()
	for _, l := range strings.Split(hive, "\n") {
		if !isHiveForm(forms, l) {
			t.Errorf("RED: %q of her hive turn is not known as a hive form", l)
		}
	}
	for _, l := range strings.Split(user, "\n") {
		if isHiveForm(forms, l) {
			t.Errorf("RED: %q, a person's words, known as a hive form", l)
		}
	}
	// with nothing to take back and no task in the air, each is said so,
	// as what the hive knows, and known by its form: what undo would take
	// back for her own act, and for one that can no longer be taken back
	for _, u := range []Undoable{{}, {Acts: []string{"timer_set (set: it rings at 15:30:00)"}},
		{Gone: "timer_set: it rang ] [ at 15:20"}} {
		bare := &Flight{ID: "her.i2", Card: card, fs: NewFlights(h, t.TempDir()), hands: &stands{undo: &u}, call: &CallKind{Person: true}}
		laid, _ := bare.standing(heard)
		if len(laid) != 4 {
			t.Errorf("RED: with %+v her now laid %q: the disk's line, the frames, what undo takes back, and that no task is in the air", u, laid)
		}
		for _, l := range laid {
			if !isHiveForm(forms, hiveLine(l)) {
				t.Errorf("RED: %q is not known as a hive form", hiveLine(l))
			}
		}
	}
}

// stands is a hands' door whose disk hand says what stands, as a person
// may name a folder, and whose undo would take back what undo says.
type stands struct {
	window
	undo *Undoable // a task's two acts where nil
}

func (s *stands) Undoable(string) Undoable {
	if s.undo == nil {
		return Undoable{Task: "messenger.t2", Acts: []string{"write (wrote [12] bytes\n]", "trash (moved 2)"}}
	}
	return *s.undo
}

func (*stands) Stands(h string) string {
	if h == "disk" {
		return "disk reaches ~/garden [old] and ~/notes"
	}
	return ""
}

// honeyRow is a row kept with a time, or one she said with none.
func honeyRow(text string, said bool) honey.Row {
	if said {
		return honey.Row{Kind: honey.Said, Text: text}
	}
	return honey.Row{N: 3, Kind: honey.Kept, Text: text, At: time.Date(2026, 11, 3, 9, 0, 0, 0, time.UTC)}
}

// "No task of yours is in the air" is laid only where the hive knows it:
// while an open task's sealed record lies unread (the house locked before
// it was taken up), nothing is laid of her tasks; once every record has
// been taken up, it is. Which records lie unread is a fact kept in memory,
// seen once when the Nurse gives its flights their cards: her turn reads no
// folder (the folder emptied after, her now still knows the record unread).
func TestNoTaskAloftIsLaidOnlyWhenTheHiveKnowsIt(t *testing.T) {
	h := hum.New("a")
	home := t.TempDir()
	fs := NewFlights(h, home)
	if err := os.MkdirAll(filepath.Join(home, "bees", "clerk"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "bees", "clerk", "a7.sealed"), []byte("sealed"), 0o600); err != nil {
		t.Fatal(err)
	}
	fs.Give(Given{Cards: map[string]Card{"clerk": {Name: "clerk", Items: []ItemKind{{Name: "ask", Sealed: true}}}}})
	if err := os.RemoveAll(filepath.Join(home, "bees", "clerk")); err != nil {
		t.Fatal(err)
	}
	card := Card{Name: "her", Hands: []string{"undo"}, Wakes: []string{"clerk"}}
	f := &Flight{ID: "her.i1", Card: card, fs: fs, hands: &stands{undo: &Undoable{}}, call: &CallKind{Person: true}}
	if laid, _ := f.standing([]string{"stop"}); slices.Contains(laid, said(byHive, noneAloft)) {
		t.Errorf("RED: with a task's sealed record unread, her now was laid %q: was it read from the folder on her turn?", laid)
	}
	fs.mu.Lock()
	fs.taken = true // every record taken up
	fs.mu.Unlock()
	if laid, _ := f.standing([]string{"stop"}); !slices.Contains(laid, said(byHive, noneAloft)) {
		t.Errorf("once every record was taken up and none flies, her now was laid %q", laid)
	}
}

// What undo would take back is laid as an act that stands, which an undo
// would take back: never in a form she reads as an undo already done (the
// old "[undo takes back now: your remember (…)]", which she answered with
// a call of undo when asked for the word she had just kept, row 6). Only
// the new form is laid; an old line still on file in her window, or said
// back by her, is still known as the hive's and cut, as is the new one
// said back whole or cut short at its head.
func TestTheUndoLineSaysTheActStandsAndAnOldLineIsStillCut(t *testing.T) {
	kept := "remember (kept as row 39, sealed on file)"
	for _, c := range []struct {
		u    Undoable
		want string
	}{
		{Undoable{Acts: []string{kept}}, "your last act stands: " + kept + "; an undo would take it back"},
		{Undoable{Task: "clerk.t1", Acts: []string{"write"}}, "your last act stands, by your task clerk.t1: write; an undo would take it back"},
		{Undoable{Task: "clerk.t1", Acts: []string{"trash", "write"}}, "your last acts stand, 2 by your task clerk.t1: trash; write; an undo would take them back"},
		{Undoable{}, "undo takes back nothing now: no act of yours or of your tasks is kept to take back"},
	} {
		if got := c.u.line(); got != c.want {
			t.Errorf("RED: %+v is laid %q, want %q", c.u, got, c.want)
		}
	}
	old := "[undo takes back now: your " + kept + "]"
	laid := hiveLine(Undoable{Acts: []string{kept}}.line())
	f := &Flight{}
	forms := f.hiveForms()
	for _, l := range []string{laid, old, hiveLine(Undoable{Task: "clerk.t1", Acts: []string{"trash", "write"}}.line())} {
		if !isUndoLine(l) || !isHiveForm(forms, l) {
			t.Errorf("RED: %q is not known as the undo line, a hive form", l)
		}
	}
	for wrote, said := range map[string]string{
		laid + "\nmofebin.":                "mofebin.",
		old + " mofebin.":                  "mofebin.",
		"[your last act stands]\nmofebin.": "mofebin.",
		"[your last act] was a good one.":  "[your last act] was a good one.",
		"[your words] mofebin.":            "[your words] mofebin.",
	} {
		v := &voice{f: &Flight{}, laid: []string{laid, old}, forms: forms}
		v.each(wrote)
		v.end(true)
		if v.spoken() != said {
			t.Errorf("RED: she wrote %q and %q is kept, want %q", wrote, v.spoken(), said)
		}
	}
}
