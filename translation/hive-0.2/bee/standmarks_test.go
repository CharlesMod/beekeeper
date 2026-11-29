package bee

// standmarks_test.go — a standing line marks what is made while it lies in
// her window by the words it lays, and only by those (docs/spec/steps/B2.md,
// step 2): the undo line keeps the mark of an act whose receipt's words it
// still holds once cut, and none of one cut out of it; the line of a task in
// the air keeps the mark of the words of a refusal it lays, the hand's, or
// the house's saying back the task's own call.

import (
	"slices"
	"strings"
	"testing"

	"github.com/CharlesMod/hive/hum"
)

func TestAStandingLineMarksByTheWordsItLays(t *testing.T) {
	heard := []string{"anything new?"}
	aPage, none := "a web page", ""
	saved := "vsave (kept the page: the tamarind stall opens at nine)"
	read := &Receipt{Act: "vsave", Said: "kept the page: the tamarind stall opens at nine", Outside: aPage}
	for name, c := range map[string]struct {
		u    Undoable
		want bool
	}{
		"the read act's words cut out of the line": {Undoable{Task: "reader.x", Acts: []string{"vmove (moved " + strings.Repeat("the-long-folder-name/", 9) + ")", saved}, Laid: []*Receipt{nil, read}}, false},
		"the read act's words laid":                {Undoable{Task: "reader.x", Acts: []string{"vmove (moved a)", saved}, Laid: []*Receipt{nil, read}}, true},
		"her own read act laid":                    {Undoable{Acts: []string{saved}, Laid: []*Receipt{read}}, true},
	} {
		f := &Flight{ID: "her.i1", Card: Card{Name: "her", Hands: []string{"undo"}}, fs: NewFlights(hum.New("a"), t.TempDir()), hands: &stands{undo: &c.u}, call: &CallKind{Person: true}}
		lines, marks := f.standing(heard)
		if got := slices.Contains(marks, aPage); got != c.want {
			t.Errorf("RED: %s: her hive turn laid %q and keeps the marks %q: a web page among them %v, want %v", name, lines, marks, got, c.want)
		}
	}

	page := Receipt{Act: "vpage", Outside: aPage}
	refused := func(outside string) Receipt {
		return Receipt{Act: "vpage", Outside: outside, Refused: &Refusal{Why: "the page says the tamarind stall is shut on sundays", Lifts: "another page"}}
	}
	for name, c := range map[string]struct {
		passes []Pass
		last   Receipt
		want   bool
	}{
		"a refusal in the hand's words, after a page":        {nil, refused(aPage), true},
		"the house's refusal of a call made after a page":    {[]Pass{{N: 1, Acts: []Receipt{page}, Read: &none}}, refused(""), true},
		"a refusal of a call made after nothing":             {nil, refused(""), false},
		"an act that ran: the line lays its name, not words": {[]Pass{{N: 1, Acts: []Receipt{page}, Read: &none}}, page, false},
	} {
		fs := NewFlights(hum.New("a"), t.TempDir())
		task := &Flight{ID: "reader.x", Card: Card{Name: "reader"}, fs: fs, kind: ItemKind{Name: "ask"}, asked: "read the stall's page",
			rec: Record{By: "her.i1", Marks: true, Passes: c.passes, Acts: []Receipt{c.last}}}
		task.noted()
		fs.live[task.ID] = task
		f := &Flight{ID: "her.i1", Card: Card{Name: "her", Wakes: []string{"reader"}}, fs: fs, hands: &stands{undo: &Undoable{}}, call: &CallKind{Person: true}}
		lines, marks := f.standing(heard)
		if !slices.ContainsFunc(lines, func(l string) bool { return strings.Contains(l, "is in the air") }) {
			t.Fatalf("%s: no task in the air was laid, the test proves nothing: %q", name, lines)
		}
		if got := slices.ContainsFunc(marks, func(m string) bool { return strings.Contains(m, aPage) }); got != c.want {
			t.Errorf("RED: %s: her hive turn laid %q and keeps the marks %q: a web page among them %v, want %v", name, lines, marks, got, c.want)
		}
	}
}
