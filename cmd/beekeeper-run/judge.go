package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	"github.com/CharlesMod/bees/caste"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
)

// A judge is the bee's own judge ask, an ask file in one of her adapters'
// folders (writer: reader.json; artist: eye.json) that keeper.LoadAsk
// takes: asked through keeper.One about an objective code has no check
// for, never by her own steward's mind, which made what is judged.
type judge struct {
	name string // the file's name: "reader", "eye"; the verdict's "by"
	ask  *keeper.AskFile
}

// judgesOf finds her judge asks. Until her caste names them in one place,
// they are the ask files in her adapters' folders.
func judgesOf(bee *caste.Caste) []judge {
	var out []judge
	for _, a := range bee.Adapters {
		files, _ := filepath.Glob(filepath.Join(bee.Dir, "adapters", a.Name, "*.json"))
		for _, f := range files {
			if ask, err := keeper.LoadAsk(f); err == nil {
				out = append(out, judge{name: strings.TrimSuffix(filepath.Base(f), ".json"), ask: ask})
			}
		}
	}
	return out
}

// attempt is what an order's acts last made, as their receipts said it:
// what a judge reads.
type attempt struct {
	said  string
	facts map[string]any
}

// judgeItem asks her judge about a judge item's objective and writes the
// answer to the store as the model's verdict (JudgedAs). An answer that
// does not fit is no verdict: the objective stays unchecked, and says so. A
// judge's no leaves it owed, its reason told her on her next item.
func judgeItem(ctx context.Context, one *keeper.One, js []judge, store *cc.Store, it keeper.Item, last map[string]attempt) {
	if len(js) == 0 {
		fmt.Printf("      %s is to be judged, and she has no judge ask: it stays unchecked\n", it.Goal)
		return
	}
	j := js[0]
	var order, says string
	for _, g := range store.Board().Goals {
		if g.ID == it.Goal {
			order, says = g.Order, g.Says
		}
	}
	parts := map[string]string{"the objective": says}
	for _, o := range store.Board().Orders {
		if o.ID == order {
			parts["the keeper's words"] = o.Words
		}
	}
	var pictures []engine.Picture
	if a, ok := last[order]; ok {
		// What her acts made: the receipt's words and facts, and the file
		// they name, read (a picture is looked at; text is given).
		fb, _ := json.MarshalIndent(a.facts, "", "  ")
		made := a.said + "\n" + string(fb)
		for _, k := range []string{"picture", "path", "file"} {
			p, _ := a.facts[k].(string)
			if p == "" {
				continue
			}
			b, err := os.ReadFile(p)
			if err != nil {
				continue
			}
			if strings.HasSuffix(strings.ToLower(p), ".png") || strings.HasSuffix(strings.ToLower(p), ".jpg") {
				pictures = append(pictures, engine.Picture{Data: b, Label: "the attempt, " + filepath.Base(p)})
			} else if len(b) < 64<<10 {
				made += "\n" + string(b)
			}
			break
		}
		for _, l := range q0Lay(j.ask) {
			if _, ok := parts[l]; !ok {
				parts[l] = made // the attempt, the piece: what was made
			}
		}
	}
	q := j.ask.Lay(j.name, it.Goal, parts)
	q.Pictures = pictures
	fmt.Printf("JUDGE %s asked of her %s (keeper.One): %s\n", it.Goal, j.name, says)
	ans, _, err := one.Ask(ctx, q)
	if err != nil {
		fmt.Printf("      no verdict (%v): %s stays unchecked\n", err, it.Goal)
		return
	}
	var a struct {
		Holds bool
		Why   string
		Sees  string
		Words string // the words of what was judged it rests on
	}
	if err := json.Unmarshal(ans, &a); err != nil {
		fmt.Printf("      no verdict (%v): %s stays unchecked\n", err, it.Goal)
		return
	}
	why := a.Why
	if a.Sees != "" {
		why += " (sees: " + a.Sees + ")"
	}
	if a.Words != "" {
		why += fmt.Sprintf(" (on %q)", a.Words)
	}
	if err := store.JudgedAs(it.Goal, j.name, "model", a.Holds, why); err != nil {
		fmt.Printf("      the store did not take the verdict: %v\n", err)
		return
	}
	fmt.Printf("      %s judged by her %s: holds %v, %s\n", it.Goal, j.name, a.Holds, why)
}

func q0Lay(f *keeper.AskFile) []string {
	var out []string
	for _, l := range f.Question.Lay {
		out = append(out, l.Name)
	}
	return out
}
