// Command cast shows a flight's speaking cast on beeKeeper against the
// stand-in engine: a narrator with her own voice (a character card) and a
// dozen colonists, each with a card made at run time, each a conversation
// of its own. The kit is shared by all, so a switch between members in one
// slot reads only the member's card and thread again; the narrator keeps
// a slot of her own. Three rounds are run twice: the colonists sharing
// one slot, then each in a slot of its own, and what each switch read is
// printed. Run it and read it:
//
//	go run ./examples/cast
//
// It asserts nothing.
package main

import (
	"context"
	"fmt"
	"os"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
)

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

var colonists = []struct{ name, trait, job string }{
	{"Ada", "patient and dry", "grows the rice"}, {"Bram", "loud, kind", "hauls stone"}, {"Cleo", "curious", "studies the ruins"},
	{"Dov", "gloomy", "cooks"}, {"Esme", "proud", "builds walls"}, {"Finn", "jumpy", "hunts"},
	{"Gus", "slow, steady", "mines"}, {"Hana", "sharp-tongued", "tends the sick"}, {"Ivo", "dreamy", "paints"},
	{"Jun", "careful", "keeps the stores"}, {"Kit", "bold", "guards the gate"}, {"Lior", "gentle", "tames animals"},
}

// cardFor is a colonist's card as a game would make it at run time.
func cardFor(name, trait, job string) *keeper.Card {
	j := fmt.Sprintf(`{"spec": "chara_card_v2", "data": {"name": %q, "description": "{{char}} %s in the colony.",
 "personality": %q, "scenario": "A colony at the edge of the map.",
 "mes_example": "<START>\n{{user}}: How are you?\n{{char}}: Tired. Good tired.", "extensions": {}}}`, name, job, trait)
	c, err := keeper.ReadCard([]byte(j), "the storyteller")
	must(err)
	return c
}

func main() {
	narrator, err := keeper.ReadCard([]byte(`{"spec": "chara_card_v2", "data": {"name": "Cassandra",
 "description": "{{char}} tells the colony's story: what happens, and what it means.",
 "personality": "wry, unhurried", "mes_example": "<START>\n{{user}}: What now?\n{{char}}: Winter, and a long one.", "extensions": {}}}`), "")
	must(err)
	for _, shared := range []bool{true, false} {
		dir, err := os.MkdirTemp("", "beekeeper-cast-")
		must(err)
		eng := standin.New(8192)
		_, err = eng.Attach(context.Background(), engine.Profile{Name: "cast", Slots: 14, MinSlots: 2, CtxMax: 8192, CtxFloor: 2048})
		must(err)
		var calls []keeper.CallReport
		set := keeper.Defaults()
		set.WindowTokens = 3072 // a member's thread kept short: each switch reads it again
		cast := &keeper.Cast{Mind: &keeper.Mind{Engine: eng, OnCall: func(r keeper.CallReport) { calls = append(calls, r) }},
			Settings: set, Dir: dir, Slot: 1}
		must(cast.Join("Cassandra", narrator, 0, "game", "the game"))
		for i, c := range colonists {
			slot := -1 // the shared slot
			if !shared {
				slot = 2 + i
			}
			must(cast.Join(c.name, cardFor(c.name, c.trait, c.job), slot, "game", "the storyteller"))
		}
		how := "the twelve colonists share slot 1"
		if !shared {
			how = "each colonist has a slot of its own"
		}
		fmt.Printf("=== %s; the narrator has slot 0 ===\n", how)
		_, tokens, _ := cast.Member("Ada").Voice()
		fmt.Printf("a colonist's card as laid: %d tokens\n", tokens)
		ctx := context.Background()
		for round := 1; round <= 3; round++ {
			_, err := cast.Say(ctx, "Cassandra", fmt.Sprintf("Day %d begins. What happens?", round), nil)
			must(err)
			for _, c := range colonists {
				_, err := cast.Say(ctx, c.name, fmt.Sprintf("Day %d: what are you doing, %s?", round, c.name), nil)
				must(err)
			}
		}
		var nr, nn, cr, cn int
		seen := map[string]bool{}
		for i, r := range calls {
			reread := r.Numbers.Prompt - r.Numbers.Cached
			first := !seen[r.Item]
			seen[r.Item] = true
			if i >= len(calls)-14 && i < len(calls)-11 {
				fmt.Printf("    %-10s read %4d, cached %4d, read again %4d\n", r.Item, r.Numbers.Prompt, r.Numbers.Cached, reread)
			}
			if first {
				continue // a member's first call is cold in any layout
			}
			if r.Item == "Cassandra" {
				nr, nn = nr+reread, nn+1
			} else {
				cr, cn = cr+reread, cn+1
			}
		}
		fmt.Printf("after each one's first call: the narrator, %d calls, %d tokens read again a call; a colonist, %d calls, %d tokens read again a call\n\n",
			nn, nr/max(nn, 1), cn, cr/max(cn, 1))
		cast.Close()
	}
}
