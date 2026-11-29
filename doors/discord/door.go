package discord

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/keeper"
	"github.com/CharlesMod/beekeeper/wire"
)

// The doors: the keeper's own account, and everyone else.
const (
	OwnerDoor = "discord:keeper"
	OtherDoor = "discord"
)

// Door is the conversation role behind a Discord bot. One thread for each
// channel and person, kept on disk under Dir. A held act is posted to its
// channel with why it was held, where its words came from, and the gate's
// declaration when there is one; the keeper answers "yes hold-1" or "no
// hold-1" from her own account. A hold whose tier is fingerprint is never
// answered by a typed word.
type Door struct {
	Mind     *keeper.Mind
	Settings keeper.Settings
	Memory   keeper.Memory
	Dir      string
	Owner    string // the keeper's own Discord user id
	// Spine and Gate are the hands' gate (nil: no hands). Gate is the
	// door the acts go through; a host may wrap it.
	Spine *spine.Spine
	Gate  keeper.Hands
	Acts  []keeper.Act
	Card  *keeper.Card // her voice, if any
	// DMOnly: a message in a server is not heard, only direct messages.
	DMOnly bool

	Bot *Bot

	mu      sync.Mutex
	threads map[string]*thread
	holds   map[string]held
}

type thread struct {
	mu sync.Mutex
	c  *keeper.Conversation
}

type held struct {
	thread, channel, why string
	decl                 *keeper.Declaration
}

// OwnDoor names the keeper's account her own door on card (its owner
// rule), before the spine is made from it.
func OwnDoor(card *spine.Card) {
	if card.Owner == nil {
		card.Owner = &spine.OwnerRule{Name: "keeper"}
	}
	card.Owner.Doors = append(card.Owner.Doors, OwnerDoor)
}

// PlugInto plugs the door into sp as a sense, named for the keeper's own
// account: it says her words as keeper.order and her mind's first act as
// keeper.acting. Another person's words are not an order to the queen's
// world, so they are said to the conversation only.
func PlugInto(sp *spine.Spine) error {
	return sp.Plug(contracts.Plug{Name: OwnerDoor, Kind: "lobe", Where: "the Discord door",
		Senses: []contracts.SenseDecl{{Name: "keeper.order", Kind: contracts.Happening}, {Name: "keeper.acting", Kind: contracts.Happening}, {Name: "keeper.thinking", Kind: contracts.Happening}}}, nil)
}

var word = regexp.MustCompile(`(?i)^\s*(yes|y|no|n)\s+(\S+)\s*$`)

// Heard is one message, as the bot heard it.
func (d *Door) Heard(ctx context.Context, m Message) {
	if d.DMOnly && m.GuildID != "" {
		return
	}
	door, speaker := OtherDoor, "discord:"+m.Author.Username
	if m.Author.ID == d.Owner && d.Owner != "" {
		door, speaker = OwnerDoor, "keeper"
	}
	if w := word.FindStringSubmatch(m.Content); w != nil && d.isHold(w[2]) {
		d.answer(ctx, m, door, w[2], strings.HasPrefix(strings.ToLower(w[1]), "y"))
		return
	}
	t, err := d.open(m.ChannelID, m.Author.ID, door, speaker)
	if err != nil {
		d.say(ctx, m.ChannelID, "[beeKeeper] the thread could not be opened: "+err.Error())
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if d.Spine != nil && door == OwnerDoor {
		if _, err := d.Spine.Say(ctx, contracts.Reading{Name: "keeper.order", Kind: contracts.Happening,
			Says: map[string]any{"words": m.Content, "by": speaker}, Known: contracts.Known{By: door, How: contracts.Told}, At: time.Now()}); err != nil {
			fmt.Println("[spine]", err)
		}
	}
	var facts []string
	reply, err := t.c.Say(ctx, m.Content, func(kind, text string) {
		switch kind {
		case "thinking":
			if d.Spine != nil && door == OwnerDoor {
				d.Spine.Say(ctx, contracts.Reading{Name: "keeper.thinking", Kind: contracts.Happening,
					Says: map[string]any{"thread": t.c.Name}, Known: contracts.Known{By: door, How: contracts.Computed}, At: time.Now()})
			}
		case "acting":
			if d.Spine != nil && door == OwnerDoor {
				d.Spine.Say(ctx, contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening,
					Says: map[string]any{"act": text, "thread": t.c.Name}, Known: contracts.Known{By: door, How: contracts.Computed}, At: time.Now()})
			}
		case "act", "fact":
			facts = append(facts, text)
		}
	})
	if err != nil {
		d.say(ctx, m.ChannelID, "[beeKeeper] "+err.Error())
		return
	}
	fmt.Printf("[discord] heard %s in %s: %q\n[discord] said: %q\n", speaker, m.ChannelID, m.Content, reply)
	out := reply
	if len(facts) > 0 {
		out = strings.Join(facts, "\n") + "\n" + reply
	}
	d.say(ctx, m.ChannelID, out)
}

// Hello opens a direct message with the keeper and has her say hello
// first, once: only when that thread is new, so a restart does not greet
// again. why is the harness's word to her of what this is.
func (d *Door) Hello(ctx context.Context, why string) error {
	ch, err := d.Bot.DM(ctx, d.Owner)
	if err != nil {
		return err
	}
	t, err := d.open(ch, d.Owner, OwnerDoor, "keeper")
	if err != nil {
		return err
	}
	t.mu.Lock()
	defer t.mu.Unlock()
	if !t.c.Fresh() {
		fmt.Println("[discord] the DM with the keeper is", ch, "(no hello: the thread is under way)")
		return nil
	}
	reply, err := t.c.Greet(ctx, why, nil)
	if err != nil {
		return err
	}
	fmt.Printf("[discord] hello in %s: %q\n", ch, reply)
	d.say(ctx, ch, reply)
	return nil
}

func (d *Door) isHold(id string) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	_, ok := d.holds[id]
	return ok
}

// answer is a typed word on a hold. Only the owner's door counts (the
// spine says so); a fingerprint tier is never answered by it.
func (d *Door) answer(ctx context.Context, m Message, door, id string, yes bool) {
	d.mu.Lock()
	h := d.holds[id]
	d.mu.Unlock()
	if !h.decl.Typed() {
		d.say(ctx, m.ChannelID, "[beeKeeper] not taken: "+h.decl.Waits())
		return
	}
	var saw []string
	if h.why != "" {
		saw = []string{h.why} // the reason the hold's post showed
	}
	rc, err := d.Spine.WordThrough(ctx, id, door, yes, saw...)
	if err != nil {
		d.say(ctx, m.ChannelID, fmt.Sprintf("[beeKeeper] the word on %s was not taken: %v", id, err))
		return
	}
	r := wire.FromReceipt(rc)
	d.mu.Lock()
	delete(d.holds, id)
	t := d.threads[h.thread]
	d.mu.Unlock()
	w := map[bool]string{true: "yes", false: "no"}[yes]
	args, _ := json.Marshal(r.Call.Args)
	line := fmt.Sprintf("[beeKeeper] The owner answered %s (%s %s) with %s: it %s.", id, r.Call.Act, args, w, r.Outcome)
	if r.Said != "" {
		line += " The hand says: " + r.Said
	}
	if t != nil {
		t.mu.Lock()
		t.c.Tell(line)
		t.mu.Unlock()
	}
	d.say(ctx, m.ChannelID, line)
}

// open gives the thread of one person in one channel.
func (d *Door) open(channel, author, door, speaker string) (*thread, error) {
	name := "discord-" + channel + "-" + author
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.threads == nil {
		d.threads, d.holds = map[string]*thread{}, map[string]held{}
	}
	if t, ok := d.threads[name]; ok {
		return t, nil
	}
	c := &keeper.Conversation{Mind: d.Mind, Memory: d.Memory, Acts: d.Acts, Settings: d.Settings, Card: d.Card,
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "thread", Value: name}}, Name: name,
		Door: door, Speaker: speaker}
	if d.Spine != nil {
		sp := d.Spine
		c.Owner = func(door string) bool { by, _ := sp.Owner(door); return by.Owner }
	}
	if d.Gate != nil {
		c.Hands = holding{d, name, channel}
		c.Standing = func() []string { return d.waiting(name) }
	}
	if err := c.Open(filepath.Join(d.Dir, "threads", name)); err != nil {
		return nil, err
	}
	t := &thread{c: c}
	d.threads[name] = t
	return t, nil
}

// holding is the gate for one thread: a held act is posted to its channel
// for the keeper to read before her word.
type holding struct {
	d             *Door
	name, channel string
}

func (h holding) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	r := h.d.Gate.Act(ctx, c)
	if r.Outcome != "held" || r.HeldAs == "" {
		return r
	}
	h.d.mu.Lock()
	if h.d.holds == nil {
		h.d.holds = map[string]held{}
	}
	h.d.holds[r.HeldAs] = held{h.name, h.channel, r.HeldWhy, r.Declaration}
	h.d.mu.Unlock()
	var b strings.Builder
	fmt.Fprintf(&b, "[beeKeeper] held as %s", r.HeldAs)
	if r.HeldWhy != "" {
		fmt.Fprintf(&b, ", because %s", r.HeldWhy)
	}
	b.WriteString(".\n")
	if r.Declaration != nil {
		b.WriteString("```\n" + keeper.DeclarationLines(r.Declaration, "keeper") + "\n```\n")
	} else {
		args, _ := json.Marshal(c.Args)
		fmt.Fprintf(&b, "%s %s\nWhere its words came from:\n%s\n", c.Act, args, keeper.OriginLines(keeper.Origins(c, "keeper")))
	}
	if r.Declaration.Typed() {
		fmt.Fprintf(&b, "The keeper answers from her own account: `yes %s` or `no %s`.", r.HeldAs, r.HeldAs)
	} else {
		b.WriteString(r.Declaration.Waits())
	}
	h.d.say(ctx, h.channel, b.String())
	return r
}

func (d *Door) say(ctx context.Context, channel, words string) {
	if err := d.Bot.Say(ctx, channel, words); err != nil {
		fmt.Println("[discord]", err)
	}
}

// waiting is what stands for a thread: its holds still waiting for the
// keeper's word (Conversation.Standing).
func (d *Door) waiting(thread string) []string {
	d.mu.Lock()
	defer d.mu.Unlock()
	var out []string
	for id, h := range d.holds {
		if h.thread == thread {
			out = append(out, fmt.Sprintf("%s waits for the keeper's word (%s)", id, h.why))
		}
	}
	sort.Strings(out)
	return out
}
