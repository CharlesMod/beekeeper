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

	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
)

// hands runs every act it is asked and says it ran; what a bee's wake says
// is set by the example (said).
type hands struct{ said map[string]string }

func (h hands) Act(_ context.Context, c keeper.Call) keeper.Receipt {
	w := "ok"
	if s, ok := h.said[c.Act]; ok {
		w = s
	}
	return keeper.Receipt{Call: c, Outcome: "ran", Said: w, Facts: map[string]any{"state": "landed"}}
}

func j(v any) string { b, _ := json.Marshal(v); return string(b) }

// session is one conversation kept across turns.
type session struct {
	c   *keeper.Conversation
	e   *standin.Engine
	h   hands
	dir string
}

func newSession() *session {
	dir, err := os.MkdirTemp("", "beekeeper-claims-")
	if err != nil {
		panic(err)
	}
	card, err := keeper.ReadCard([]byte(`{"name":"Rocky","description":"a gruff queen","personality":"speaks of himself by name, drops subjects"}`), "")
	if err != nil {
		panic(err)
	}
	acts := []keeper.Act{
		{Name: "read", Reads: true, Says: "Read a file.", Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file", Required: true}}},
		{Name: "write", Says: "Write a file.", Claims: []string{"wrote", "saved"},
			Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file", Required: true}, {Name: "text", Kind: "text", Says: "its words", Required: true}}},
		{Name: "wake", Says: "Wake a bee.", Params: []keeper.Param{{Name: "bee", Kind: "text", Says: "which bee", Required: true}}},
		{Name: "shopping", Says: "Add an item to the shopping list.", Params: []keeper.Param{{Name: "item", Kind: "text", Says: "the item", Required: true}}},
	}
	s := keeper.Defaults()
	s.ReplyTokens = 256
	h := hands{said: map[string]string{}}
	e := standin.New(4000)
	c := &keeper.Conversation{Mind: &keeper.Mind{Engine: e}, Hands: h, Acts: acts,
		Settings: s, Name: "rocky", Card: card}
	if err := c.Open(filepath.Join(dir, "thread")); err != nil {
		panic(err)
	}
	return &session{c: c, e: e, h: h, dir: dir}
}

func (s *session) turn(name, words string, steps ...standin.Step) {
	fmt.Printf("\n--- %s ---\nperson> %s\n", name, words)
	s.e.Push(steps...)
	var open bool
	_, err := s.c.Say(context.Background(), words, func(kind, text string) {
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
}

func turn(name, words string, steps ...standin.Step) {
	s := newSession()
	defer os.RemoveAll(s.dir)
	defer s.c.Close()
	s.turn(name, words, steps...)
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
	// (g) seen live: turn 1 woke the DJ, her receipt said the song is
	// playing; turn 2 asks, and "It's playing now." stands on that receipt.
	s := newSession()
	defer os.RemoveAll(s.dir)
	defer s.c.Close()
	s.h.said["wake"] = "woke dj; she landed: Evenfall by David Chappell is playing"
	s.turn("(g) turn 1: the DJ is woken", "play something",
		standin.Step{Calls: []standin.Call{{Name: "wake", Args: j(map[string]string{"bee": "dj"})}}},
		standin.Step{Say: "Rocky woke the DJ."})
	s.turn("(g) turn 2: no act, the state stands", "what song is playing now?",
		standin.Step{Say: "Evenfall by David Chappell. It's playing now."})
	// (h) a later receipt of the same act says it stopped: the state is gone.
	s.h.said["wake"] = "woke dj; she stopped the song"
	s.turn("(h) turn 3: the DJ is stopped", "stop the music",
		standin.Step{Calls: []standin.Call{{Name: "wake", Args: j(map[string]string{"bee": "dj"})}}},
		standin.Step{Say: "Rocky stopped her."})
	s.turn("(h) turn 4: a later stop supersedes", "is it still going?",
		standin.Step{Say: "It's playing now. "},
		standin.Step{Say: "No, it stopped."})
}
