package main

import (
	"github.com/CharlesMod/beekeeper/wire"
	"time"

	"bufio"
	"context"
	"fmt"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	"io"
	"path/filepath"
	"strings"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"

	"github.com/CharlesMod/beekeeper/keeper"
)

// converse runs her conversation role: a thread with a person, kept under
// her flight's folder. Each line of words (the -order words, or standard
// input, a line a turn) is one turn: memory records it as a person's words,
// recall finds what was said before by those words (RecallWords), and her
// reply is recorded as hers, said and unchecked. The thread is never closed,
// so the run ends resting (75) when the words end.
func converse(ctx context.Context, cv *keeper.Conversation, sp *spine.Spine, card *spine.Card, dir string, mem *mb.Memory, first string, in io.Reader) (int, error) {
	// Typed words are said through her spine first, as the reading her
	// card's arcs listen on (or typed.words, when she has none), so her
	// reflexes have their chance; only what no arc answers goes to her mind.
	heard, field := "typed.words", "words"
	if a := card.PersonaArcs; a != nil && a.On != "" {
		heard, field = a.On, a.Field
	}
	claimed, mouth, sayer := false, false, "keyboard"
	for _, p := range sp.Plugged() {
		for _, x := range p.Senses {
			if x.Name == heard && !claimed {
				claimed, sayer = true, p.Name // said as the plug that hears it
			}
		}
		for _, d := range p.Does {
			mouth = mouth || d.Verb == "speak"
		}
	}
	// The keyboard says the typed words when nothing else hears them, and
	// keeper.acting, when her turn's first answer is an act, so a reflex
	// may say something while the act runs.
	senses := []contracts.SenseDecl{{Name: "keeper.acting", Kind: contracts.Happening}, {Name: "keeper.thinking", Kind: contracts.Happening}}
	if !claimed {
		senses = append(senses, contracts.SenseDecl{Name: heard, Kind: contracts.Happening})
	}
	if err := sp.Plug(contracts.Plug{Name: "keyboard", Kind: "lobe", Senses: senses}, nil); err != nil {
		return Fell, err
	}
	if !mouth {
		// No mouth plugged in: her speak is printed, and the run says so.
		fmt.Println("== no mouth is plugged in: what she speaks is printed")
		if err := sp.Plug(contracts.Plug{Name: "printed mouth", Kind: "body", Does: []contracts.ActDecl{{Verb: "speak", Realm: contracts.World,
			What: "say words aloud (printed: no mouth plugged in)", Undo: "nothing to undo: words printed",
			Args: []contracts.ArgDecl{{Name: "words", Need: true}}}}},
			spine.HandFunc(func(_ context.Context, c contracts.Call) contracts.Receipt {
				by := "her mind"
				if c.From == contracts.Spine {
					by = "the reflex " + c.Reflex + ", with no mind"
				}
				fmt.Printf("SPOKE %q, by %s (printed: no mouth plugged in)\n", c.Args["words"], by)
				return contracts.Receipt{Said: "printed"}
			})); err != nil {
			return Fell, err
		}
	}
	answeredByArc := func(words string) bool {
		sp.Told() // what the spine did before this turn is not this turn's
		r := contracts.Reading{Name: heard, Kind: contracts.Happening, At: time.Now(), Says: map[string]any{field: words},
			Known: contracts.Known{By: sayer, How: contracts.Told, Route: "typed:keeper"}}
		if _, err := sp.Say(ctx, r); err != nil {
			fmt.Println("      the spine did not take her words:", err)
			return false
		}
		answered := false
		told := sp.Told()
		for _, rc := range told {
			if rc.Call.From == contracts.Spine && rc.Call.Reflex != "" {
				fmt.Printf("ARC   %s, by code (%s)\n", rc.Call.Reflex, rc.Outcome)
				// An arc whose cue is the whole of the words (words_are) has
				// answered the turn; any other is a quick line said while her
				// mind answers.
				answered = answered || rc.Outcome == contracts.Ran && whole(card, rc.Call.Reflex)
			}
		}
		return answered
	}
	speak := func(reply string) {
		rc := sp.Act(ctx, contracts.Call{ID: fmt.Sprintf("say-%d", time.Now().UnixNano()), Act: "speak", Realm: contracts.World,
			From: contracts.Mind, Asked: "typed:keeper", Why: "her reply", Args: map[string]any{"words": reply},
			Sources: map[string]string{"words": "model"}})
		if rc.Outcome != contracts.Ran {
			fmt.Printf("      her reply did not pass her gate: %s %s\n", rc.Outcome, rc.Said)
		}
	}
	m := &talkMemory{mem: mem, speaker: cv.Speaker}
	if m.speaker == "" {
		m.speaker = "keeper"
	}
	base := cv.Memory
	m.base = base
	cv.Memory = m
	if err := cv.Open(filepath.Join(dir, "thread")); err != nil {
		return Fell, fmt.Errorf("her thread: %w", err)
	}
	defer cv.Close()
	turn := func(words string) error {
		fmt.Printf("\nHEARD %s: %s\n", m.speaker, words)
		if answeredByArc(words) {
			// A reflex answered; her mind is not asked. The words are still
			// the person's, kept as such.
			mem.RecordAbout(mb.ByPerson, "words", words, []string{m.speaker})
			return nil
		}
		windowOnce = true // -window: the window of each turn's first call
		reply, err := cv.Say(ctx, words, func(kind, text string) {
			if kind == "thinking" {
				// her mind is first asked this turn: a filler reflex may answer it
				sp.Say(ctx, contracts.Reading{Name: "keeper.thinking", Kind: contracts.Happening, At: time.Now(),
					Says: map[string]any{"thread": text}, Known: contracts.Known{By: "keyboard", How: contracts.Told}})
				fmt.Printf("      keeper.thinking: %s\n", text)
				return
			}
			if kind == "acting" {
				sp.Say(ctx, contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening, At: time.Now(),
					Says: map[string]any{"act": text}, Known: contracts.Known{By: "keyboard", How: contracts.Told}})
				fmt.Printf("      keeper.acting: her first answer is the act %s\n", text)
				return
			}
			if kind != "text" {
				fmt.Printf("      [%s] %s\n", kind, text)
			}
		})
		if strings.TrimSpace(reply) != "" {
			speak(reply) // through her gate and her mouth, like any act (keeper tells memory it was said)
		}
		return err
	}
	if first != "" {
		if err := turn(first); err != nil {
			return Fell, err
		}
	} else {
		sc := bufio.NewScanner(in)
		for sc.Scan() && ctx.Err() == nil {
			if w := strings.TrimSpace(sc.Text()); w != "" {
				if err := turn(w); err != nil {
					return Fell, err
				}
			}
		}
	}
	fmt.Printf("\n== RESTS (%d): the words have ended; her thread is never closed, and the next words rouse her\n", Rests)
	return Rests, nil
}

// talkMemory is memory for a conversation: a person's words are recorded
// about who said them, and recall adds what the record holds that the
// person's latest words find (RecallWords), worded for her window.
type talkMemory struct {
	mem     *mb.Memory
	base    keeper.Memory
	speaker string
	last    string
	lastAt  int // the record's line of the words just heard, never recalled to themselves
}

func (m *talkMemory) Heard(words string) error {
	m.last = words
	seq, err := m.mem.RecordAbout(mb.ByPerson, "words", words, []string{m.speaker})
	m.lastAt = seq
	return err
}

// Said keeps her reply, recalled later as said (keeper.Sayer).
func (m *talkMemory) Said(words string) error {
	_, err := m.mem.Record(mb.ByMind, "said", words)
	return err
}

func (m *talkMemory) Note(text string, s []keeper.Field) (string, error) {
	return m.base.Note(text, s)
}

func (m *talkMemory) Recall(s []keeper.Field, objective string) []keeper.Recalled {
	out := m.base.Recall(s, objective)
	if m.last == "" {
		return out
	}
	for _, it := range m.mem.RecallWords(m.last) {
		if it.Pointer != nil && it.Pointer.Event == m.lastAt {
			continue // the words just said, not something said before
		}
		r := wire.Recalled(it) // keeper words words and said as their own kinds
		out = append(out, r)
	}
	return out
}

// whole says whether a reflex's cue is the whole of what was said: every
// condition on it is words_are.
func whole(card *spine.Card, name string) bool {
	for _, x := range card.Reflexes {
		if x.Name != name || len(x.When) == 0 {
			continue
		}
		for _, w := range x.When {
			if w.Op != "words_are" {
				return false
			}
		}
		return true
	}
	return false
}
