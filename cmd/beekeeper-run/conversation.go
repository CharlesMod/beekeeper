package main

import (
	"bufio"
	"context"
	"fmt"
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
func converse(ctx context.Context, cv *keeper.Conversation, dir string, mem *mb.Memory, first string, in io.Reader) (int, error) {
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
		windowOnce = true // -window: the window of each turn's first call
		reply, err := cv.Say(ctx, words, func(kind, text string) {
			if kind != "text" {
				fmt.Printf("      [%s] %s\n", kind, text)
			}
		})
		if strings.TrimSpace(reply) != "" {
			fmt.Printf("SAID  %s\n", reply)
			mem.Record(mb.ByMind, "said", reply)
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
		r := keeper.Recalled{Kind: string(it.Kind), Text: it.Text, Source: it.Source, Unchecked: it.Unchecked}
		switch it.Kind {
		case mb.KindWords: // a person said it, when
			r.Text = fmt.Sprintf("(a person said, %s) %s", it.At.Format("2 Jan"), it.Text)
		case mb.KindSaid: // she said it; nobody checked it
			r.Text = fmt.Sprintf("(you said, %s, unchecked) %s", it.At.Format("2 Jan"), it.Text)
			r.Unchecked = true
		}
		out = append(out, r)
	}
	return out
}
