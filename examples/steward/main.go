// Command steward shows beeKeeper's steward working one agenda item on a toy
// world, a garden with three beds, against the scripted stand-in engine.
// Run it and read it:
//
//	go run ./examples/steward
//
// The goal store (centralComplex), the gate (the spine) and memory
// (mushroomBody) are the bees' own pieces; the garden and the model are
// stand-ins. It asserts nothing.
package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

// The world is data: its closed list of checks.
const garden = `{
  "name": "garden",
  "checks": [
    {"name": "bed_wet", "says": "the {bed} bed is wet", "params": ["bed"],
     "on": "picture", "reading": "bed", "key": "{bed}", "field": "wet", "op": "==", "want": true},
    {"name": "act_worked", "says": "{act} worked", "params": ["act"], "on": "receipt", "act": "{act}"}
  ],
  "values": ["growth"],
  "stall_after": 3,
  "max_objectives": 4
}`

var card = cc.Character{
	Bee:  "gardener",
	Long: cc.GoalSpec{ID: "harvest", Says: "the garden grows"},
	Objectives: []cc.GoalSpec{
		{ID: "tomatoes", Says: "the tomato bed is watered", Leans: []string{"growth"},
			Check: &cc.Check{Kind: "bed_wet", Args: map[string]string{"bed": "tomatoes"}}},
	},
	Weights: map[string]float64{"growth": 1},
}

const spineCard = `{"bee": "gardener", "strictness": "held", "acts": [{"verb": "water"}]}`

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

func main() {
	ctx := context.Background()
	dir, err := os.MkdirTemp("", "beekeeper-steward-")
	must(err)

	// The goal store, the gate and memory: the bees' own pieces.
	world, err := cc.ParseWorld([]byte(garden))
	must(err)
	store, err := cc.Open(filepath.Join(dir, "store"), world, &card)
	must(err)
	c, err := spine.ParseCard([]byte(spineCard))
	must(err)
	sp := spine.New(c, nil, nil)
	mem, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
	must(err)

	// The toy garden: three beds, each wet or dry. Its one act waters a bed;
	// after it, the garden says the bed's new state, which is how the store
	// comes to know.
	beds := map[string]bool{"tomatoes": false, "roses": false, "herbs": false}
	names := []string{"herbs", "roses", "tomatoes"}
	say := func(bed string) {
		r := contracts.Reading{Name: "bed", Key: bed, Kind: contracts.Level, Says: map[string]any{"wet": beds[bed]},
			Known: contracts.Known{By: "garden", How: contracts.Sensed}, At: time.Now()}
		_, _ = sp.Say(ctx, r)
		must(store.Read(r))
	}
	water := spine.HandFunc(func(_ context.Context, call contracts.Call) contracts.Receipt {
		bed, _ := call.Args["bed"].(string)
		wet, known := beds[bed]
		if !known {
			ref := &contracts.Refusal{Rule: "args", Why: fmt.Sprintf("there is no bed %q in this garden", bed),
				Lifts: "name a bed the garden has", Count: 1, Valid: names}
			return contracts.Receipt{Outcome: contracts.Refused, Exit: 2, Refusal: ref, Said: "no such bed"}
		}
		if wet {
			return contracts.Receipt{Outcome: contracts.AlreadySo, Exit: 0, Said: "the " + bed + " bed was wet already"}
		}
		beds[bed] = true
		say(bed)
		return contracts.Receipt{Outcome: contracts.Ran, Exit: 0, Said: "watered the " + bed + " bed"}
	})
	must(sp.Plug(contracts.Plug{Name: "garden", Kind: "body", Where: "garden",
		Senses: []contracts.SenseDecl{{Name: "bed", Kind: contracts.Level}},
		Does:   []contracts.ActDecl{{Verb: "water", Realm: contracts.World, Undo: "let it dry"}}}, water))
	for _, b := range names {
		say(b)
	}

	// The model: a script. The first call finds the mind away.
	eng := standin.New(4096,
		standin.Step{Away: &engine.Away{Code: "yielded", Why: "the card was handed to a game",
			Lifts: "the game lets the card go", RetryAfter: 300 * time.Millisecond}},
		// An act with expect and no expect_params: the act's own argument
		// "bed" fills the check's param "bed", and the step is accepted.
		standin.Step{Calls: []standin.Call{{Name: "water", Args: `{"bed": "roses", "expect": "bed_wet"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "done", Args: `{"why": "I watered a bed"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "water", Args: `{"bed": "roses"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "water", Args: `{"bed": "tomatos"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "water", Args: `{"bed": "tomatos"}`}}},
		// A model come apart: the call is well formed, but the answer around
		// it loops; it is refused whole and the bed is not watered.
		standin.Step{Say: strings.Repeat("the bed the bed ", 8), Calls: []standin.Call{{Name: "water", Args: `{"bed": "tomatoes"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "water", Args: `{'bed': 'tomatoes',}`}}},
		// The next item asks for idle work: the store ends it when it accepts a proposal.
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "the herbs bed is watered", "check": "bed_wet", "params": "bed=herbs", "kind": "idle"}`}}},
		// Then the keeper's order, a drawing: a goal only an eye can settle names
		// her judge in place of a check; first with neither, refused.
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "a drawing of the garden at dusk that looks like dusk", "kind": "objective"}`}}},
		standin.Step{Calls: []standin.Call{{Name: "propose", Args: `{"says": "a drawing of the garden at dusk that looks like dusk", "judge": "eye", "kind": "objective"}`}}},
	)
	// The script's end is the run's last event: a spent script is the mind
	// away with nothing coming (the stand-in's WaitBack says so), and the
	// steward hands its item back.
	eng.Spent = func(engine.Request) standin.Step {
		return standin.Step{Away: &engine.Away{Code: "script-spent", Why: "the stand-in's script is spent", Lifts: "a new script"}}
	}
	var laid []engine.Message
	seen := 0
	eng.Seen = func(q engine.Request) {
		laid = q.Messages
		seen++
		if seen < 3 {
			return
		}
		// The window is always two messages: the stable prefix and one last
		// message. What the model is shown of its last act is in that last
		// message, under the board, in the harness's lines.
		fmt.Printf("   the window: %d messages; the last one, under the board:\n", len(q.Messages))
		last := q.Messages[len(q.Messages)-1].Content
		if i := strings.Index(last, "[beeKeeper] Done on this item"); i >= 0 {
			fmt.Println(indent("  " + strings.ReplaceAll(strings.TrimSpace(last[i:]), "\n", "\n  ")))
		}
	}
	share, err := eng.Attach(ctx, engine.Profile{Name: "gardener", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 4096})
	must(err)
	fmt.Printf("=== attach: asked %d tokens a slot, given %d. The window is sized from %d.\n\n", share.Asked, share.Context, share.Context)

	var calls []keeper.CallReport
	mind := &keeper.Mind{Engine: eng,
		OnCall: func(r keeper.CallReport) { calls = append(calls, r); fmt.Println("   ", r) },
		OnAway: func(a *engine.Away) { fmt.Println("    [fact]", a.Error()) }}
	acts := []keeper.Act{{Name: "water", Realm: "world", Says: "Water one bed of the garden.",
		Expects: []keeper.Expect{{Check: "bed_wet", Params: []string{"bed"}, Says: "the {bed} bed is wet"}},
		Params:  []keeper.Param{{Name: "bed", Kind: "text", Says: "which bed", Required: true}}}}
	st := &keeper.Steward{Mind: mind, Agenda: wire.Agenda{Store: store, Bee: "gardener"}, Hands: wire.Gate{Spine: sp},
		Memory: wire.Memory{Mem: mem}, Acts: acts, Settings: keeper.Defaults(), Shelf: &keeper.Shelf{Dir: filepath.Join(dir, "kept")},
		Situation: []keeper.Field{{Name: "world", Value: "garden"}},
		Judges:    []string{"eye"}, // her look by eye, through keeper.One
		OnStep:    func(s string) { fmt.Println("--", s) }}

	step := 0
	mind.OnCall = func(r keeper.CallReport) {
		calls = append(calls, r)
		step++
		if step == 1 {
			fmt.Println("\n=== the window of the first call (the bottom band, last message) ===")
			fmt.Println(indent(laid[len(laid)-1].Content))
			fmt.Println("=== the tools offered: their definitions hold no bed names ===")
			for _, a := range acts {
				fmt.Printf("    %s %s\n", a.Name, a.Tool().Function.Parameters)
			}
			fmt.Println()
		}
		fmt.Println("   ", r)
	}

	ends, err := st.Work(ctx, 2)
	must(err)
	// Then the keeper asks for a drawing: only an eye can say it is done.
	_, err = store.Ordered("keeper", "draw me the garden at dusk")
	must(err)
	more, err := st.Work(ctx, 2)
	must(err)
	ends = append(ends, more...)
	for _, e := range ends {
		fmt.Printf("\n=== the item %s ended after %d steps; the store says: %s (code's word, not the model's)\n", e.Item.ID, e.Steps, e.Status)
	}
	fmt.Println("\n=== the board after ===")
	fmt.Println(indent(store.Board().Text()))
	next, err := store.Next()
	must(err)
	fmt.Printf("=== the next item would get a clean window: [%s] %s\n", next.Tier, next.Says)

	fmt.Println("\n=== every call's numbers ===")
	tr, tc := 0, 0
	for _, r := range calls {
		fmt.Printf("    %-9s step %d: read %4d, cached %4d, made %3d, %s\n", r.Role, r.Step, r.Numbers.Prompt, r.Numbers.Cached, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond))
		tr += r.Numbers.Prompt
		tc += r.Numbers.Cached
	}
	fmt.Printf("    in all: %d calls read %d tokens, %d of them (%d%%) from the cache; %d tokens re-read per call\n",
		len(calls), tr, tc, 100*tc/max(tr, 1), (tr-tc)/max(len(calls), 1))
	must(mem.Close())
	must(store.Close())
	fmt.Println("records:", dir)
}

func indent(s string) string {
	return "    " + strings.ReplaceAll(strings.TrimRight(s, "\n"), "\n", "\n    ")
}
