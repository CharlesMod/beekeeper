// Command rulewords shows what a mind off its own model is told when a rule
// refuses its proposal: the world's values and checks said plainly, quoted,
// never as a raw Go slice. A stand-in mind sends leans "asked safe" with no
// check (the live coder bee did, on a Qwen), then a value the world does not
// list, then a JSON list of listed values with a check. Run it and read it:
//
//	go run ./examples/rulewords
//
// It asserts nothing.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

const world = `{
  "name": "coder",
  "checks": [
    {"name": "exits_clean", "says": "{act} exits clean", "params": ["act"], "on": "receipt", "act": "{act}"},
    {"name": "file_holds", "says": "{act} left the file in place", "params": ["act"], "on": "receipt", "act": "{act}"}
  ],
  "values": ["asked", "safe"],
  "stall_after": 3,
  "max_objectives": 4
}`

var card = cc.Character{Bee: "coder", Long: cc.GoalSpec{ID: "serve", Says: "the project builds"},
	Weights: map[string]float64{"asked": 1, "safe": 1}}

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

func main() {
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "beekeeper-rulewords-")
	must(err)
	w, err := cc.ParseWorld([]byte(world))
	must(err)
	store, err := cc.Open(filepath.Join(dir, "store"), w, &card)
	must(err)
	c, err := spine.ParseCard([]byte(`{"bee": "coder", "strictness": "held", "acts": []}`))
	must(err)
	sp := spine.New(c, nil, nil)
	mem, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
	must(err)

	eng := standin.New(4096,
		// No check, leans written as one string of two values.
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "the build passes", "leans": "asked safe"}`}}},
		// A check, and a lean the world does not list.
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "the build passes", "check": "exits_clean", "params": "act=go_build", "leans": "code"}`}}},
		// Listed values as a JSON list, and a check.
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "the build passes", "check": "exits_clean", "params": "act=go_build", "leans": ["asked", "safe"]}`}}},
	)
	eng.Spent = func(engine.Request) standin.Step {
		return standin.Step{Away: &engine.Away{Code: "script-spent", Why: "the script is spent", Lifts: "a new script"}}
	}
	eng.Seen = func(q engine.Request) {
		last := q.Messages[len(q.Messages)-1].Content
		if i := strings.Index(last, "[beeKeeper] refused"); i >= 0 {
			fmt.Println("   the mind is told:")
			for _, l := range strings.Split(strings.TrimSpace(last[i:]), "\n") {
				fmt.Println("     " + l)
			}
		}
	}
	_, err = eng.Attach(ctx, engine.Profile{Name: "coder", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 4096})
	must(err)

	mind := &keeper.Mind{Engine: eng}
	st := &keeper.Steward{Mind: mind, Agenda: wire.Agenda{Store: store, Bee: "coder"}, Hands: wire.Gate{Spine: sp},
		Memory: wire.Memory{Mem: mem}, Settings: keeper.Defaults(), Shelf: &keeper.Shelf{Dir: filepath.Join(dir, "kept")},
		Situation: []keeper.Field{{Name: "world", Value: "coder"}},
		Checks:    []keeper.CheckLine{{Name: "exits_clean", Params: []string{"act"}, Says: "{act} exits clean"}, {Name: "file_holds", Params: []string{"act"}, Says: "{act} left the file in place"}},
		OnStep:    func(s string) { fmt.Println("--", s) }}

	_, err = store.Ordered("keeper", "make the build pass")
	must(err)
	ends, err := st.Work(ctx, 2)
	must(err)
	for _, e := range ends {
		fmt.Printf("\n=== the item %s ended after %d steps; the store says: %s\n", e.Item.ID, e.Steps, e.Status)
	}
	fmt.Println(strings.TrimRight(store.Board().Text(), "\n"))
	must(mem.Close())
	must(store.Close())
}
