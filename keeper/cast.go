package keeper

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
)

// Cast is a flight's speaking characters: a narrator, colonists, anyone
// who brings a card at run time. Each member is a Conversation of its own
// (its card and its thread), opened on first word. They share the kit, so
// the start of every window is the same: in a slot shared by several, a
// switch keeps the kit cached and reads the member's card and thread
// again. A member given a slot of its own keeps its whole prefix cached.
type Cast struct {
	Mind     *Mind
	Settings Settings // each member's; WindowTokens keeps a shared member's thread short
	Dir      string   // threads under Dir/<name>
	Memory   Memory
	Hands    Hands
	Acts     []Act
	Slot     int // the slot members share, unless Join gives one
	Owner    func(door string) bool

	members map[string]*Conversation
}

// Join opens a member's conversation with its card (any card in the
// common form, from the flight at run time: ReadCard or LoadCard), on the
// cast's shared slot, or on slot when slot >= 0 (-1: the shared one).
// door and speaker are who speaks to it, as for a Conversation.
func (c *Cast) Join(name string, card *Card, slot int, door, speaker string) error {
	if c.members == nil {
		c.members = map[string]*Conversation{}
	}
	if slot < 0 {
		slot = c.Slot
	}
	m := &Conversation{Mind: c.Mind, Memory: c.Memory, Hands: c.Hands, Acts: c.Acts, Settings: c.Settings, Slot: slot,
		Situation: []Field{{Name: "character", Value: name}}, Name: name, Card: card, Door: door, Speaker: speaker, Owner: c.Owner}
	if err := m.Open(filepath.Join(c.Dir, safeName(name))); err != nil {
		return err
	}
	c.members[name] = m
	return nil
}

// Say has a member answer words.
func (c *Cast) Say(ctx context.Context, name, words string, out Out) (string, error) {
	m, ok := c.members[name]
	if !ok {
		return "", fmt.Errorf("no one named %q has joined the cast", name)
	}
	return m.Say(ctx, words, out)
}

// Member is a member's conversation, for its outline or its voice.
func (c *Cast) Member(name string) *Conversation { return c.members[name] }

// Close closes every member's thread.
func (c *Cast) Close() {
	for _, m := range c.members {
		m.Close()
	}
}

func safeName(n string) string {
	return strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 || r == ' ' {
			return '_'
		}
		return r
	}, n)
}
