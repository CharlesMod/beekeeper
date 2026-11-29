package bee

// whole.go — a turn taken back whole (POST /v1/thread/back {turn, whole}):
// its passes stand marked on her record by their counts, and from her next
// ask on they are not laid in her thread, and never given to her memory,
// whether her window lets them go or her archive is read as she starts.
// Rows they gave already are let go. The mark has a way back ({turn,
// restore}): the passes are laid and given again. Nothing is deleted: her
// archive keeps every pass, marked or not. The marks and their ways back
// by name stand on her record, so both outlive her Nurse.
//
// The route only asks; her own pass lays each mark on her record, before
// it reads anything, so her record has one writer. A mark never runs a
// timer: the route nudges her, and her next pass lays it.
//
// Passes no turn's name reaches (an earlier reading's, put before its
// verb named them) are taken back whole as one by the words said to them
// or their time ({heard, from, to}): her own pass chooses them, from her
// window and her archive, after her words, and the route answers the name
// it made and their count and times, never a word of theirs.

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/CharlesMod/hive/leash"
)

// whole is a turn taken back whole: its passes' counts, oldest first, and
// whether they stand taken back now. Each is kept on her record beside the
// marks, by its name's hash (its caller's name is never written), so its
// way back outlives her Nurse: one that stands taken back is kept as long
// as it stands; one brought back is let go with her newest turns.
type whole struct {
	Turn   string `json:"turn"`  // the SHA-256 of its name, in hex
	First  int    `json:"first"` // its first pass
	Passes []int  `json:"passes"`
	Back   bool   `json:"back,omitempty"`
}

// wholeKey is the key a turn's name is kept by.
func wholeKey(name string) string {
	sum := sha256.Sum256([]byte(name))
	return hex.EncodeToString(sum[:])
}

// holdWholes, under inMu, holds the turns taken back whole its record keeps,
// as a record is laid: their ways back, by name, from its start on.
func (f *Flight) holdWholes() {
	f.wholes = map[string]*whole{}
	for i := range f.rec.Wholes {
		w := f.rec.Wholes[i]
		w.Passes = slices.Clone(w.Passes)
		f.wholes[w.Turn] = &w
	}
}

// backing is a taking back whole (back) or its way back, not yet laid on
// her record.
type backing struct {
	passes []int
	back   bool
}

// backWhole asks, under inMu, that the passes of the turn of that name be
// taken back (hide) or brought back (restore): put says its name still
// stands for its acts, n is its first pass. It says the turn's passes and
// whether the ask changed anything.
func (f *Flight) backWhole(name string, n int, put, hide, restore bool) ([]int, bool) {
	key := wholeKey(name)
	w := f.wholes[key]
	if w == nil && put && hide {
		w = &whole{Turn: key, First: n}
		for p, at := range f.turnOf {
			if at == n {
				w.Passes = append(w.Passes, p)
			}
		}
		slices.Sort(w.Passes)
		if f.wholes == nil {
			f.wholes = map[string]*whole{}
		}
		f.wholes[key] = w
	}
	if w == nil || !hide && !restore || w.Back == hide {
		return nil, false // nothing to take back, or it stands as asked already
	}
	w.Back = hide
	f.backs = append(f.backs, backing{slices.Clone(w.Passes), hide})
	return w.Passes, true
}

// stillWhole, under inMu, takes back pass n with the turn it carries on,
// where that turn stands taken back whole already: a pass it took after it
// was taken back goes with it.
func (f *Flight) stillWhole(n int) {
	for _, w := range f.wholes {
		if w.First == f.turnAt && w.Back && !slices.Contains(w.Passes, n) {
			w.Passes = append(w.Passes, n)
			f.backs = append(f.backs, backing{[]int{n}, true})
		}
	}
}

// follows is the act a word of the hive's follows from, as its receipt
// says it: the hatch of the task whose landing it is, by its flight; the
// setting of the timer whose ring it is, by its id. Empty for any other.
func (w word) follows() (act, fact, is string) {
	switch {
	case w.landed != nil:
		return "hatch", "flight", w.landed.Flight
	case w.rung != "":
		return "timer_set", "id", w.rung
	}
	return "", "", ""
}

// followsOf, under inMu, makes pass n, which takes word w alone, the pass
// of the turn whose act w follows from (follows), where one ran it and n
// carries no result but of that turn's own calls (carried: the results of
// the calls of the pass before it), and says whether it did: a pass that
// carries another turn's calls, or no one's, holds that turn's answer and
// is no one caller's. The act is read from what stands on her record: the
// pass in her window whose acts' receipts say they ran it. Its turn is the
// put turn that pass was taken into, or, where her Nurse started again
// since (the names of turns are not on file), a turn her record keeps
// taken back whole that holds it. An act whose pass her window let go is
// not read: what follows from it is no one's.
func (f *Flight) followsOf(n int, w word, carried bool) bool {
	act, fact, is := w.follows()
	if act == "" {
		return false
	}
	set := 0
	for _, p := range f.rec.Passes {
		if slices.ContainsFunc(p.Acts, func(r Receipt) bool {
			v, _ := r.Facts[fact].(string)
			return r.Act == act && r.Outcome() == Ran && v == is
		}) {
			set = p.N
		}
	}
	if set == 0 {
		return false
	}
	// the turn a pass was taken into: by its name, or, after a start
	// again, a turn taken back whole her record keeps
	turnOf := func(p int) (int, bool) {
		if at, ok := f.turnOf[p]; ok {
			return at, true
		}
		for _, w := range f.wholes {
			if w.Back && slices.Contains(w.Passes, p) {
				return w.First, true
			}
		}
		return 0, false
	}
	at, ok := turnOf(set)
	if !ok {
		return false
	}
	if carried {
		before := 0 // the pass whose calls' results it carries: the last kept
		if len(f.rec.Passes) > 0 {
			before = f.rec.Passes[len(f.rec.Passes)-1].N
		}
		if c, ok := turnOf(before); !ok || c != at {
			return false // it carries another turn's calls, or no one's
		}
	}
	if f.turns == nil {
		f.turns, f.acts, f.turnOf = map[string]int{}, map[int][]Receipt{}, map[int]int{}
	}
	f.turnAt, f.turnOf[n] = at, at
	f.stillWhole(n)
	return true
}

// takenBack lays the takings back whole asked since its last pass on its
// record: the marks, the tokens its prompt no longer holds (or holds
// again), the rows its memory lets go, and the rows given again to it of
// passes brought back that its window had let go (read from its archive,
// the one read of a file here, and only on a pass that brings one back).
func (f *Flight) takenBack() {
	f.inMu.Lock()
	backs := f.backs
	f.backs = nil
	var kept []whole // the turns taken back whole, and their ways back, as its record keeps them
	if len(backs) > 0 {
		for _, w := range f.wholes {
			kept = append(kept, *w)
			kept[len(kept)-1].Passes = slices.Clone(w.Passes)
		}
	}
	f.inMu.Unlock()
	if len(backs) == 0 {
		return
	}
	slices.SortFunc(kept, func(a, b whole) int { return a.First - b.First })
	f.rec.Wholes = kept
	was := slices.Clone(f.rec.Back)
	hid, again := map[int]bool{}, map[int]bool{}
	for _, b := range backs {
		for _, n := range b.passes {
			i, held := slices.BinarySearch(f.rec.Back, n)
			switch {
			case b.back && !held:
				f.rec.Back = slices.Insert(f.rec.Back, i, n)
			case !b.back && held:
				f.rec.Back = slices.Delete(f.rec.Back, i, i+1)
			}
			hid[n], again[n] = b.back, !b.back
		}
	}
	for _, p := range f.rec.Passes {
		_, before := slices.BinarySearch(was, p.N)
		switch now := f.hidden(p.N); {
		case now && !before:
			f.rec.Prompt -= p.Tokens
		case !now && before:
			f.rec.Prompt += p.Tokens
		}
	}
	if f.dry != nil {
		return // a dry flight gives its memory nothing
	}
	var froms []string
	for n, back := range hid {
		if back && f.hidden(n) {
			froms = append(froms, f.rec.Item+"/"+strconv.Itoa(n))
		}
	}
	if len(froms) > 0 {
		f.fs.memory(f.Card.Name).Unhear(froms...)
	}
	if !f.archiveRead { // its first read of the archive gives them, as it gives every pass not taken back
		return
	}
	first := f.rec.Took + 1 // passes before its window are those its window let go
	if len(f.rec.Passes) > 0 {
		first = f.rec.Passes[0].N
	}
	gone := false // a pass brought back that its window had let go
	for n, a := range again {
		gone = gone || a && n < first
	}
	if !gone {
		return
	}
	var left []Pass
	for _, p := range f.book.cut {
		if again[p.N] && p.N < first {
			left = append(left, p)
		}
	}
	passes, err := archived(f.fs.home, f.Card.Name, f.rec.Item, f.book.sealer)
	var locked leash.Locked
	switch {
	case errors.As(err, &locked):
		f.fs.hum.Fault("the archive of "+f.ID, errors.New("a turn brought back was not given to memory again: the house locked as its archive was read"))
	case err != nil:
		f.fs.hum.Fault("the archive of "+f.ID, err)
	}
	for _, p := range passes {
		if again[p.N] && p.N < first {
			left = append(left, p)
		}
	}
	f.give(left)
}

// hidden says whether its pass of count n stands taken back whole.
func (f *Flight) hidden(n int) bool {
	_, ok := slices.BinarySearch(f.rec.Back, n)
	return ok
}

// inThread is its passes and its last pass's results as its prompt lays them:
// passes taken back whole are left out, and so are the results of their
// calls, wherever a pass after them, or this one, opens on them. A pass
// left out that opened on the calls of one laid (a turn taken back whole
// whose pass carried on the turn before) has those results laid on, with
// the next pass laid, or this one: never a call laid without its result.
func (f *Flight) inThread() ([]Pass, []Result) {
	if len(f.rec.Back) == 0 {
		return f.rec.Passes, f.rec.Results
	}
	gone := map[string]bool{}
	kept := func(rs []Result) []Result {
		return slices.DeleteFunc(slices.Clone(rs), func(r Result) bool { return gone[r.ID] })
	}
	var out []Pass
	var on []Result // results of calls laid, opened by a pass left out
	for _, p := range f.rec.Passes {
		if f.hidden(p.N) {
			on = append(on, kept(p.Opened)...)
			for _, d := range p.Calls {
				gone[d.ID] = true
			}
			continue
		}
		p.Opened = append(on, kept(p.Opened)...)
		on = nil
		out = append(out, p)
	}
	return out, append(on, kept(f.rec.Results)...)
}

// counted is its passes as its window counts their tokens: one taken back
// whole holds none in its prompt.
func (f *Flight) counted() []Pass {
	if len(f.rec.Back) == 0 {
		return f.rec.Passes
	}
	out := slices.Clone(f.rec.Passes)
	for i := range out {
		if f.hidden(out[i].N) {
			out[i].Tokens = 0
		}
	}
	return out
}

// setAsk is an ask to take back whole every pass whose heard words equal
// one of heard (folded), or whose time is within from and to, or both,
// where both are given: no turn's name is known for them. Its pass answers
// it once on answer; gone says its caller left before it was laid.
type setAsk struct {
	heard    map[string]bool
	from, to time.Time
	answer   chan setTaken
	gone     bool // under inMu
}

// setTaken is a set ask answered: the name that brings the passes back,
// how many were taken and the first and last one's times; never a word of
// theirs. Locked says the house locked before her pass read them: nothing
// was marked.
type setTaken struct {
	Turn   string     `json:"turn,omitempty"`
	Count  int        `json:"count"`
	First  *time.Time `json:"first,omitempty"`
	Last   *time.Time `json:"last,omitempty"`
	locked bool
}

// Fold is words as a taking back by words compares them: lower case, every
// rune not a letter or a digit a space, the spaces between words one.
func Fold(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(c rune) rune {
		if unicode.IsLetter(c) || unicode.IsDigit(c) {
			return unicode.ToLower(c)
		}
		return ' '
	}, s)), " ")
}

// matches says whether the ask chose a pass: its time within the window,
// where one is given; and, where words are given, every word said to it
// equal to one asked (and some said), or it only carries on calls of a pass
// chosen (carried).
func (a *setAsk) matches(p Pass, carried bool) bool {
	if !a.from.IsZero() && (p.At.IsZero() || p.At.Before(a.from) || p.At.After(a.to)) {
		return false
	}
	if a.heard == nil || carried {
		return true
	}
	for _, h := range p.Heard {
		if !a.heard[Fold(h)] {
			return false
		}
	}
	return len(p.Heard) > 0
}

// takeSets takes up the set asks made since its last pass: it reads its
// passes as they stand, its window and those let go to its archive (read
// as its own pass reads it, while the house is open), takes back whole as
// one, by a new name, those each ask chose with the passes that only carry
// on their calls, and lays the marks on its record. A pass taken back
// already is not taken again; an ask that chose nothing marks nothing. It
// says how to answer them, which its pass does once its record is written.
func (f *Flight) takeSets() (answer func()) {
	f.inMu.Lock()
	asks := f.sets
	f.sets = nil
	f.inMu.Unlock()
	answers := make([]setTaken, len(asks))
	answer = func() {
		for i, a := range asks {
			a.answer <- answers[i]
		}
	}
	if len(asks) == 0 {
		return answer
	}
	refused := func() func() {
		for i := range answers {
			answers[i] = setTaken{locked: true}
		}
		return answer
	}
	if f.shut() || f.book.unread {
		return refused()
	}
	var all []Pass
	if f.dry == nil && f.book.path != "" {
		old, err := archived(f.fs.home, f.Card.Name, f.rec.Item, f.book.sealer)
		var locked leash.Locked
		switch {
		case errors.As(err, &locked):
			return refused()
		case err != nil: // what could be read is chosen from; the rest is said
			f.fs.hum.Fault("the archive of "+f.ID, err)
		}
		all = append(old, f.book.cut...)
	}
	all = append(all, f.rec.Passes...)
	slices.SortStableFunc(all, func(a, b Pass) int { return a.N - b.N })
	all = slices.CompactFunc(all, func(a, b Pass) bool { return a.N == b.N })
	for i, a := range asks {
		var t setTaken
		var chosen []int
		calls := map[string]bool{} // the calls of the passes chosen
		for _, p := range all {
			carried := len(p.Heard) == 0 && len(p.Opened) > 0 && !slices.ContainsFunc(p.Opened, func(r Result) bool { return !calls[r.ID] })
			if !a.matches(p, carried) {
				continue
			}
			for _, d := range p.Calls {
				calls[d.ID] = true
			}
			if f.hidden(p.N) {
				continue // taken back already: not taken twice
			}
			chosen = append(chosen, p.N)
			if t.Count == 0 {
				t.First = &p.At
			}
			t.Count, t.Last = t.Count+1, &p.At
		}
		f.inMu.Lock()
		if len(chosen) == 0 || a.gone {
			f.inMu.Unlock()
			continue // nothing chosen, or nobody to tell its name: nothing marked
		}
		t.Turn = turnName()
		w := &whole{Turn: wholeKey(t.Turn), First: chosen[0], Passes: chosen, Back: true}
		if f.wholes == nil {
			f.wholes = map[string]*whole{}
		}
		f.wholes[w.Turn] = w
		f.backs = append(f.backs, backing{slices.Clone(chosen), true})
		f.inMu.Unlock()
		f.takenBack() // laid now, so the next ask does not take them twice
		answers[i] = t
	}
	return answer
}
