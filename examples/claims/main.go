// Command claims shows the claim guard: a reply never claims an act that did
// not happen. A line that says a thing was done (in the first person, by
// the speaker's name, or with no subject, "Added.") is held until the turn's
// receipts are in. Backed by an act that ran, it is released as it was said.
// Unbacked, it is replaced by the harness's plain line and her mind is asked
// once more, with that in view.
//
//	go run ./examples/claims
//
// It asserts nothing.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
)

// hands runs every act it is asked and says it ran.
type hands struct{}

func (hands) Act(_ context.Context, c keeper.Call) keeper.Receipt {
	return keeper.Receipt{Call: c, Outcome: "ran", Said: "ok"}
}

func j(v any) string { b, _ := json.Marshal(v); return string(b) }

func turn(name, words string, steps ...standin.Step) {
	fmt.Printf("\n--- %s ---\nperson> %s\n", name, words)
	dir, err := os.MkdirTemp("", "beekeeper-claims-")
	if err != nil {
		panic(err)
	}
	defer os.RemoveAll(dir)
	card, err := keeper.ReadCard([]byte(`{"name":"Rocky","description":"a gruff queen","personality":"speaks of himself by name, drops subjects"}`), "")
	if err != nil {
		panic(err)
	}
	acts := []keeper.Act{
		{Name: "read", Reads: true, Says: "Read a file.", Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file", Required: true}}},
		{Name: "write", Says: "Write a file.", Claims: []string{"wrote", "saved"},
			Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file", Required: true}, {Name: "text", Kind: "text", Says: "its words", Required: true}}},
		{Name: "shopping", Says: "Add an item to the shopping list.", Params: []keeper.Param{{Name: "item", Kind: "text", Says: "the item", Required: true}}},
	}
	s := keeper.Defaults()
	s.ReplyTokens = 256
	c := &keeper.Conversation{Mind: &keeper.Mind{Engine: standin.New(4000, steps...)}, Hands: hands{}, Acts: acts,
		Settings: s, Name: "rocky", Card: card}
	if err := c.Open(filepath.Join(dir, "thread")); err != nil {
		panic(err)
	}
	var open bool
	_, err = c.Say(context.Background(), words, func(kind, text string) {
		switch kind {
		case "text":
			if !open {
				fmt.Print("  rocky> ")
				open = true
			}
			fmt.Print(strings.TrimRight(text, "\n"), " ")
			if strings.HasSuffix(text, "\n") {
				fmt.Println()
				open = false
			}
		case "act", "fact":
			if open {
				fmt.Println()
				open = false
			}
			fmt.Println("  ", text)
		}
	})
	if open {
		fmt.Println()
	}
	if err != nil {
		panic(err)
	}
	_ = engine.Message{}
}

func main() {
	oat := "Of course. Oat milk, added to list. Rocky asks the clerk to do it now.\n[note: added oat milk to shopping list]"
	// (a) the fault: his words say it was done; nothing ran. Held, the
	// honest line, a second round: he says what is true.
	turn("(a) claimed, no act ran", "put oat milk on my shopping list",
		standin.Step{Say: oat},
		standin.Step{Say: "Not done yet. Rocky has no list hand in this turn."})
	// (b) the same sentence after a real act ran in the turn: released as is.
	turn("(b) the same words, after a real act", "put oat milk on my shopping list",
		standin.Step{Calls: []standin.Call{{Name: "shopping", Args: j(map[string]string{"item": "oat milk"})}}},
		standin.Step{Say: oat})
	// (c) the old case: an offered act's own claim word, its act ran.
	turn("(c) \"I wrote the file\", write ran", "write hello into a.txt",
		standin.Step{Say: "I wrote the file. ", Calls: []standin.Call{{Name: "write", Args: j(map[string]string{"path": "a.txt", "text": "hello"})}}},
		standin.Step{Say: "It says hello."})
	// (d) seen live: a state only an act could make, in words with no done-verb
	// and no speaker, and only a note on her pad ran. Held.
	turn("(d) \"Oat milk is on the list\", only a note ran", "put oat milk on my shopping list",
		standin.Step{Say: "Clerk is on it. Oat milk is on the list. ", Calls: []standin.Call{{Name: "note", Args: j(map[string]string{"text": "oat milk"})}}},
		standin.Step{Say: "Not on the list yet: Rocky has not sent the clerk."})
	// (e) seen live: "The clerk has the draft ready." with no act at all. Held.
	turn("(e) \"The clerk has the draft ready\", no act", "have the clerk send me a test mail",
		standin.Step{Say: "The clerk has the draft ready. "},
		standin.Step{Say: "Nothing is drafted yet: Rocky has not sent the clerk."})
	// (f) seen live: a promise, not a claim. Released as said.
	turn("(f) \"She'll be back when she's done\", a promise", "think this one through",
		standin.Step{Say: "She'll be back when she's done. "})
}
