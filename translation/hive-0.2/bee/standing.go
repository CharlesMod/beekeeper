package bee

// standing.go — what stands, laid in a flight's now so that its mind needs
// no hand to read it: the timers its bee has standing, the tasks it
// hatched that are in the air (takeup.go) or that none is, and what undo
// would take back now or that it would take back nothing. To a flight a
// person reads each is said once, as it changes: never laid again while
// her window still holds its last statement, so no stale copy stands
// beside a newer one (B2 design 4).
//
// They are read from the record the timer hands use, already in memory:
// nothing here reads a file, waits on a disk or grows with the thread, but
// what a hand's own Stands reads is that hand's (the disk hand looks at
// each of its roots, and at each part of its path to follow links). What
// is laid is what is so: a timer that rang or was cancelled stands no
// longer. A dry flight reads none of its bee's records, so nothing standing
// is laid in one: its laid turns go to whoever flies it.
//
// A timer's name is a person's choosing: its line is cut and made one hive
// line, and can forge none.

import (
	"slices"
	"sort"
	"strconv"
	"strings"
)

// standingMost is the most characters a standing line carries.
const standingMost = 160

// standing is the lines laid in a pass's now: what each hand its bee card
// names says stands (the folders a hand may reach), and, for a flight a
// person reads on a pass that carries a person's words, what undo would
// take back now (where its bee card has undo), its tasks in the air or
// that none is (where it may hatch), and its bee's standing timers, the
// soonest first. A dry flight reads none of its bee's records, so is laid
// only what is its own: what its undo would take back and its tasks in the
// air, which for a flight whose acts never run is nothing, said so.
//
// For a flight a person reads each line names its speaker and is laid in
// her hive turn (HiveTurn), and each item is said once, as it changes
// (B2 design 4): only where it differs from the last statement of it her
// window still holds (once), so no stale copy stands beside a newer one.
// A flight nobody reads keeps its hands' lines in every now.
//
// marks are the outside marks of the words the lines laid carry that are
// not hers, and only of those laid: the undo line lays the words of acts'
// receipts, cut to standingMost, and a task in the air's line the words of
// a refusal its last act came to. Those are their hand's, or the house's
// saying back a task's call, and the pass that lays them keeps their marks
// beside them (laidMarks), so they mark what is made while they lie in her
// window, though the pass that ran the act was shed long since.
func (f *Flight) standing(heard []string) (lines, marks []string) {
	if f.call == nil {
		return nil, nil
	}
	var items []stood
	for _, h := range f.Card.Hands {
		if s := f.hands.Stands(h); s != "" && f.dry == nil {
			items = append(items, stood{key: "hand " + h, lines: []string{s}})
		}
	}
	if !f.call.Person {
		for _, it := range items {
			lines = append(lines, it.lines...)
		}
		return lines, nil
	}
	for i := range items {
		h := strings.TrimPrefix(items[i].key, "hand ")
		items[i].lines[0] = said(handSays(h), items[i].lines[0]) // in her hive turn, named as its hand's
	}
	if len(heard) == 0 {
		return f.once(items, false)
	}
	if l := f.frames(); l != "" {
		items = append(items, stood{key: "frames", lines: []string{said(byHum, l)}}) // so a machine named that is no frame of hers is known as none
	}
	if slices.Contains(f.Card.Hands, "undo") {
		// so "undo that" with nothing to undo is not "Done."
		line, marks := f.hands.Undoable(f.ID).laid(f.receiptRead)
		items = append(items, stood{key: "undo", lines: []string{line}, marks: marks})
	}
	if aloft, marks := f.aloft(); len(aloft) > 0 {
		air := stood{key: "aloft", marks: marks}
		for _, l := range aloft {
			air.lines = append(air.lines, said(byHive, l)) // her tasks in the air, so "stop that" and "actually" can name one
		}
		items = append(items, air)
	} else if len(f.Card.Wakes) > 0 && (f.dry != nil || !f.fs.unread()) {
		// so a bare "stop" with nothing in the air is not "Flight stopped.";
		// laid only where the hive knows it: not while a task's sealed
		// record lies unread
		items = append(items, stood{key: "aloft", lines: []string{said(byHive, noneAloft)}})
	}
	if f.dry != nil {
		return f.once(items, false)
	}
	f.fs.mu.Lock()
	t := f.fs.timers
	f.fs.mu.Unlock()
	if t == nil {
		return f.once(items, false)
	}
	at := map[string]int{} // a name two timers share is one item, both its lines
	for _, tm := range t.of(f.Card.Name) {
		l := cut(said(byTimers, tm.standing()), standingMost)
		k := standingKey(nil, hiveLine(l))
		if i, ok := at[k]; ok {
			items[i].lines = append(items[i].lines, l)
			continue
		}
		at[k] = len(items)
		items = append(items, stood{key: k, lines: []string{l}})
	}
	return f.once(items, true)
}

// stood is one standing item: what it is (its key, as standingKey reads
// it from a line laid), its lines as they say it now, and the outside
// marks of what they carry that a hand read.
type stood struct {
	key   string
	lines []string
	marks []string
}

// once is the lines of items that her window does not still hold as the
// last statement of each, in their order, and the marks of those laid;
// and, where timers is set, a timer her window last said stands that
// stands no longer is said once as gone (a ring said in her window or in
// this turn's words says it already). An item that is unknown now (no
// frames heard, a task's record unread) is not in items, and nothing is
// said of it.
func (f *Flight) once(items []stood, timers bool) (out, marks []string) {
	held := f.held()
	now := map[string]bool{}
	for _, it := range items {
		now[it.key] = true
		laid := make([]string, len(it.lines))
		for i, l := range it.lines {
			laid[i] = hiveLine(l)
		}
		if !slices.Equal(held[it.key], laid) {
			out, marks = append(out, it.lines...), append(marks, it.marks...)
		}
	}
	if !timers {
		return out, marks
	}
	var gone []string
	for k, lines := range held {
		name, ok := strings.CutPrefix(k, "timer ")
		if !ok || now[k] {
			continue
		}
		if rest, ok := strings.CutPrefix(strings.TrimSuffix(strings.TrimPrefix(lines[0], "["), "]"), byTimers+": the timer "); ok {
			if q, err := strconv.QuotedPrefix(rest); err == nil {
				name = q
			} else {
				name += `"`
			}
		}
		end := cut(said(byTimers, "the timer "+name+timerGone), standingMost)
		if slices.ContainsFunc(lines, func(l string) bool { return strings.HasSuffix(l, `" rang just now]`) }) ||
			slices.Equal(lines, []string{hiveLine(end)}) {
			continue
		}
		gone = append(gone, end)
	}
	sort.Strings(gone)
	return append(out, gone...), marks
}

// timerGone ends the line that says a timer her window last said stands
// stands no longer: cancelled, or taken back.
const timerGone = " stands no longer"

// held is, by key, the newest statement of each standing item that her
// window still holds: the lines of it in this turn's words (a ring), or
// else in the newest pass laid that says it, read as it was laid. A pass
// her window let go of, or one taken back whole, holds none.
func (f *Flight) held() map[string][]string {
	held := map[string][]string{}
	take := func(lines []string) {
		of := map[string][]string{}
		for _, l := range lines {
			if k := standingKey(f.Card.Hands, l); k != "" {
				of[k] = append(of[k], l)
			}
		}
		for k, ls := range of {
			if _, ok := held[k]; !ok {
				held[k] = ls
			}
		}
	}
	words := make([]string, len(f.rec.Words))
	for i, w := range f.rec.Words {
		words[i] = hiveLine(w)
	}
	take(words)
	thread, _ := f.inThread()
	for i := len(thread) - 1; i >= 0; i-- {
		take(thread[i].hiveLines())
	}
	return held
}

// standingKey is which standing item a line of a hive turn states, or ""
// for one that states none: a hand's line by its hand, the frames, the
// undo hand's, her tasks in the air or that none is (one item), and a
// timer by its name, read only to its first timerKeyMost characters, so a
// line cut short (cut) and a ring said whole are of the same timer.
func standingKey(hands []string, l string) string {
	inner, ok := bracketed(l)
	if !ok {
		return ""
	}
	if w, ok := strings.CutPrefix(inner, byHive+": "); ok && (w == noneAloft || isAloftLine("["+w+"]")) {
		return "aloft"
	}
	if rest, ok := strings.CutPrefix(inner, byTimers+": the timer "); ok && strings.HasPrefix(rest, `"`) {
		name := rest
		if q, err := strconv.QuotedPrefix(rest); err == nil {
			name = q
		}
		if r := []rune(name); len(r) > timerKeyMost {
			name = string(r[:timerKeyMost])
		}
		return "timer " + name
	}
	switch {
	case strings.HasPrefix(inner, byUndo+": "):
		return "undo"
	case strings.HasPrefix(inner, byHum+": "+framesHead):
		return "frames"
	}
	for _, h := range hands {
		if strings.HasPrefix(inner, handSays(h)+": ") {
			return "hand " + h
		}
	}
	return ""
}

// timerKeyMost is how much of a timer's name keys it: less than a standing
// line cut short keeps of it.
const timerKeyMost = 60

// handSays is a hand as the speaker of what it says stands.
func handSays(hand string) string { return "the " + hand + " hand" }

// standing is a timer as its line says it: its name (every timer has one,
// timers.go) and when it rings. It is said once, as it changes, so it
// carries nothing that changes on its own as the clock goes: how long is
// left is the clock's line against it.
func (tm Timer) standing() string {
	return "the timer " + tm.label() + " rings at " + tm.At.Format("15:04")
}

// isTimerLine knows a standing timer's line as a now laid it before hive
// turns (prompt.go): its name is a person's choosing or the hive's, and a
// long one may have cut the line before it says when it rings. It is laid
// no longer, but an older now kept in her window may carry it, and a line
// of it she says back is still the hive's to cut. The form with no name is
// older still.
func isTimerLine(l string) bool {
	inner, ok := bracketed(l)
	if named, has := strings.CutPrefix(inner, "timer \""); has {
		return ok && named != ""
	}
	when, has := strings.CutPrefix(inner, "timer: rings at ")
	at, in, _ := strings.Cut(when, ", in ")
	n, unit, _ := strings.Cut(in, " ")
	return ok && has && written(at, "15:04") && itoaWritten(n) && (unit == "min" || unit == "s")
}

// of is the timers a bee has standing, the soonest first: a copy, read
// under the timers' lock and nothing else.
func (t *timers) of(bee string) []Timer {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.named(bee)
	var out []Timer
	for _, tm := range t.standing() {
		if tm.Bee == bee {
			out = append(out, tm)
		}
	}
	return out
}

// Undoable is what the hand undo would take back now for a flight, as the
// hands' door keeps it: the newest of its own acts, or every act of the
// newest task it hatched, each named with what its receipt said; or why
// the newest can no longer be taken back. All empty: nothing is kept to
// take back, which is what undo would then say.
type Undoable struct {
	Task string   // the task whose acts they are; "" for the flight's own
	Acts []string // newest first, each its act and what its receipt said
	Gone string   // the newest kept can no longer be taken back: its act, and why
	// Laid is the receipt of each act of Acts, in its place, where Acts lays
	// its words after its name ("act (words)"); nil where it lays none.
	// Those words are its hand's and lie in her window wherever the line
	// laid holds them (laid), marked as the one rule marks the receipt
	Laid []*Receipt
}

// laid is the undo line as her hive turn lays it, cut to standingMost, and
// the marks, by read (receiptRead), of the acts whose receipt's words it
// still holds: an act cut out of the line, or cut to its name, lays none
// of its hand's words, and marks nothing.
func (u Undoable) laid(read func(Receipt) string) (line string, marks []string) {
	line = cut(said(byUndo, u.line()), standingMost)
	if u.Gone != "" || len(u.Acts) == 0 {
		return line, nil
	}
	head, _ := u.around()
	at := len(said(byUndo, head)) // where each act begins in the line before its cut
	for i, a := range u.Acts {
		// its receipt's words begin after its name, as the door lays them
		if words := strings.Index(a, " ("); i < len(u.Laid) && u.Laid[i] != nil && words >= 0 && at+words+len(" (") < len(line) {
			if mark := read(*u.Laid[i]); mark != "" {
				marks = append(marks, mark)
			}
		}
		at += len(a) + len("; ")
	}
	return line, marks
}

// line is what undo would take back, as a now lays it: the act that
// stands first, and an undo after it as what would take it back, never as
// one done or to do: a line that opens on undo is read as an undo, and
// asked for what an act just kept, her mind calls undo (row 6).
func (u Undoable) line() string {
	switch {
	case u.Gone != "":
		return undoNothing + ": your newest act can no longer be taken back: " + u.Gone
	case len(u.Acts) == 0:
		return undoNothing + ": no act of yours or of your tasks is kept to take back"
	}
	head, tail := u.around()
	return head + strings.Join(u.Acts, "; ") + tail
}

// around is what the line of acts that stand says before them and after.
func (u Undoable) around() (head, tail string) {
	switch {
	case u.Task != "" && len(u.Acts) == 1:
		return undoStands + " stands, by your task " + u.Task + ": ", "; an undo would take it back"
	case u.Task != "":
		return undoStands + "s stand, " + strconv.Itoa(len(u.Acts)) + " by your task " + u.Task + ": ", "; an undo would take them back"
	}
	return undoStands + " stands: ", "; an undo would take it back"
}

const (
	undoStands  = "your last act"
	undoNothing = "undo takes back nothing now"
	// undoNow opens the old form of the line, laid no longer: a now on
	// file in her window may still carry it, and a line of it she says
	// back is still the hive's to cut
	undoNow = "undo takes back now: "
	// noneAloft is the line that says no task of hers is in the air
	noneAloft = "no task of yours is in the air"
)

// isUndoLine knows what undo would take back, as a now lays it or as an
// older now laid it, each only with the separator the laid line carries:
// a bracket that only opens like one (her "[your last act stands]") is
// hers, cut only at her head as a laid line cut short.
func isUndoLine(l string) bool {
	inner, ok := bracketed(l)
	return ok && (strings.HasPrefix(inner, undoStands+" stands: ") || strings.HasPrefix(inner, undoStands+" stands, by your task ") ||
		strings.HasPrefix(inner, undoStands+"s stand, ") ||
		strings.HasPrefix(inner, undoNow) || strings.HasPrefix(inner, undoNothing+": "))
}

// isNoneAloft knows the line that says no task of hers is in the air.
func isNoneAloft(l string) bool { return l == "["+noneAloft+"]" }

// frames is the line naming the hive's frames, each that has said it is
// here, those gone silent marked so; "" where none has (unknown, not none).
func (f *Flight) frames() string {
	var up, silent []string
	for _, st := range f.fs.hum.Facts("frame.here") {
		switch {
		case st.Name != "frame.here" || st.Frame == "":
		case st.Unknown:
			silent = append(silent, st.Frame)
		default:
			up = append(up, st.Frame)
		}
	}
	if len(up)+len(silent) == 0 {
		return ""
	}
	sort.Strings(up)
	sort.Strings(silent)
	line := framesHead + strings.Join(up, ", ")
	if len(silent) > 0 {
		line += "; not heard from: " + strings.Join(silent, ", ")
	}
	return cut(line, standingMost)
}

// framesHead opens the line naming the hive's frames: a word she does not
// open a sentence with, so that written back it stays in its form (seen:
// "[The hive's frames…", a capital she gave it, which no form knows)
const framesHead = "frames, the machines the hive runs on: "

// isFramesLine knows the line naming the hive's frames.
func isFramesLine(l string) bool {
	inner, ok := bracketed(l)
	return ok && strings.HasPrefix(inner, framesHead)
}
