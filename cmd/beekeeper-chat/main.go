// beekeeper-chat is a terminal door to beeKeeper: one thread, kept on disk,
// talked with line by line.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"
	"time"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

const dim, off = "\x1b[2m", "\x1b[0m"

func main() {
	var (
		url     = flag.String("engine", "http://127.0.0.1:47480", "easyEngine base URL")
		token   = flag.String("token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token")
		useStd  = flag.Bool("standin", false, "use the stand-in engine (echoes; no model)")
		thread  = flag.String("thread", "default", "thread name")
		dirFlag = flag.String("dir", "", "base dir (default ~/.local/share/beekeeper)")
		hands   = flag.Bool("hands", true, "offer hands (read, write, edit, run)")
		memory  = flag.Bool("memory", true, "use memory")
		reach   = flag.String("reach", "", "folders the hands may reach, comma separated (default: the folder the door was started in)")
		results = flag.String("results", keeper.ResultsInUser, "how a tool's result is laid for this model: user (in the next user message) or tool (native tool-role messages)")
		notes   = flag.Bool("claim-notes", true, "add a note to a reply when a sentence seems to claim an act no receipt backs")
		asText  = flag.Bool("calls-as-text", false, "with -results user, lay an earlier answer's calls as text in its turn, not as native tool calls (to be measured)")
	)
	flag.Parse()
	set := keeper.Defaults()
	set.Results, set.ClaimNotes, set.CallsAsText = *results, *notes, *asText
	if err := run(*url, *token, *useStd, *thread, *dirFlag, *hands, *memory, folders(*reach), set); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-chat:", err)
		os.Exit(1)
	}
}

// folders is the -reach flag as a list: the folder the door was started in
// when it is empty.
func folders(flag string) []string {
	var out []string
	for _, f := range strings.Split(flag, ",") {
		if f = strings.TrimSpace(f); f != "" {
			if abs, err := filepath.Abs(f); err == nil {
				out = append(out, abs)
			}
		}
	}
	if len(out) == 0 {
		if wd, err := os.Getwd(); err == nil {
			out = append(out, wd)
		}
	}
	return out
}

// owner is the gate with the person at the keyboard as its owner: a held
// act is shown to them, and their yes or no is the owner's word on it. The
// model is then shown the act's real receipt.
type owner struct {
	gate  wire.Gate
	lines <-chan string
}

func (o owner) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	r := o.gate.Act(ctx, c)
	if r.Outcome != "held" || r.HeldAs == "" {
		return r
	}
	args, _ := json.Marshal(c.Args)
	why := ""
	if r.HeldWhy != "" {
		why = " Held because: " + r.HeldWhy + "."
	}
	if d := r.Declaration; d != nil {
		// The gate's declaration, as code wrote it. A tier a typed yes
		// cannot answer is shown and left held: nothing typed here lets it
		// run.
		fmt.Printf("\n[held] %s (%s).%s\n%s\n", c.Act, r.HeldAs, why, keeper.DeclarationLines(d, "keeper"))
		if !d.Typed() {
			fmt.Printf("[held] %s\n", d.Waits())
			return r
		}
		fmt.Print("You are the owner here. Run it? [y/N] ")
	} else {
		fmt.Printf("\n[held] %s %s waits for the owner's word (%s).%s\nWhere its words came from:\n%s\nYou are the owner here. Run it? [y/N] ",
			c.Act, args, r.HeldAs, why, keeper.OriginLines(keeper.Origins(c, "keeper")))
	}
	yes := false
	select {
	case l, ok := <-o.lines:
		yes = ok && strings.HasPrefix(strings.ToLower(strings.TrimSpace(l)), "y")
	case <-ctx.Done():
		fmt.Println()
	}
	// The word comes through the owner's own door, with the reason she
	// was shown: the spine remembers a yes only for that very reason.
	rc, err := o.gate.Spine.WordThrough(ctx, r.HeldAs, "typed:keeper", yes, r.HeldWhy)
	if err != nil {
		fmt.Println("[held] the word could not be given:", err)
		return r
	}
	w := wire.FromReceipt(rc)
	fmt.Printf("[held] %s: %s -> %s\n", r.HeldAs, map[bool]string{true: "yes", false: "no"}[yes], w.Outcome)
	return w
}

func run(url, token string, useStd bool, name, dir string, withHands, withMemory bool, reach []string, set keeper.Settings) error {
	home, _ := os.UserHomeDir()
	if dir == "" {
		dir = filepath.Join(home, ".local", "share", "beekeeper")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // the hands' keep must be a whole path
	}

	// The attach context lives for the whole process: the Easy client holds
	// its attachment open on it.
	life, stop := context.WithCancel(context.Background())
	defer stop()

	var eng engine.Engine
	if useStd {
		eng = standin.New(8192)
	} else {
		eng = engine.NewEasy(url, token)
	}
	share, err := eng.Attach(life, engine.Profile{Name: "beekeeper-chat", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192})
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Fprintln(os.Stderr, "[engine]", a.Error())
		} else {
			return fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "[engine] context %d, model %s: %s\n", share.Context, share.Model, share.Why)
	}

	mind := &keeper.Mind{Engine: eng,
		OnCall: func(r keeper.CallReport) { fmt.Fprintf(os.Stderr, "%s%s%s\n", dim, r.String(), off) },
		OnAway: func(a *engine.Away) { fmt.Fprintln(os.Stderr, "[away]", a.Error()) },
	}

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()

	c := &keeper.Conversation{Mind: mind, Memory: nil, Settings: set, Slot: 0,
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "thread", Value: name}}, Name: name}

	var said *spine.Spine // the spine the person's words are said to, when there are hands
	if withHands {
		// Strictness "held": an act with no undo (run and the like) waits for
		// the owner's word, which the person at the keyboard gives. The
		// hands reach only the folders of -reach.
		if len(reach) == 0 {
			return fmt.Errorf("no folder for the hands to reach; give -reach")
		}
		card, err := wire.Card("chat", "held", reach)
		if err != nil {
			return err
		}
		// The terminal is the owner's own door: a word through it is hers.
		card.Owner = &spine.OwnerRule{Name: "keeper", Doors: []string{"typed:keeper"}}
		sp := spine.New(card, nil, nil)
		// The door is a sense of its own: it says the person's words as the
		// reading keeper.order, through the door they came by.
		if err := sp.Plug(contracts.Plug{Name: "typed:keeper", Kind: "lobe", Where: "this door",
			Senses: []contracts.SenseDecl{{Name: "keeper.order", Kind: contracts.Happening}, {Name: "keeper.acting", Kind: contracts.Happening}, {Name: "keeper.thinking", Kind: contracts.Happening}}}, nil); err != nil {
			return err
		}
		if err := wire.PlugHands(sp, filepath.Join(dir, "keep"), reach[0]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "[hands] read, write, edit and run, reaching %s\n", strings.Join(reach, ", "))
		c.Hands = owner{gate: wire.Gate{Spine: sp}, lines: lines}
		said = sp
		c.Acts = keeper.OnlyVerbs(wire.SystemActs(), cardVerbs(card)) // only the verbs her card names
		c.Owner = func(door string) bool { by, _ := sp.Owner(door); return by.Owner }
	}
	// The person at the keyboard is the keeper: her words come through the
	// door "typed:keeper", on every call (Call.Asked) and as an order.
	c.Door, c.Speaker = "typed:keeper", "keeper"
	if withMemory {
		m, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
		if err != nil {
			return err
		}
		defer m.Close()
		c.Memory = wire.Memory{Mem: m}
	}
	if err := c.Open(filepath.Join(dir, "threads", name)); err != nil {
		return err
	}
	defer c.Close()

	// Ctrl-C: while a reply streams it stops that reply; at the prompt it
	// asks the main loop to leave.
	var mu sync.Mutex
	var cancel context.CancelFunc
	quit := make(chan struct{})
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, os.Interrupt)
	go func() {
		for range sig {
			mu.Lock()
			if cancel != nil {
				cancel()
				mu.Unlock()
				continue
			}
			mu.Unlock()
			select {
			case <-quit:
			default:
				close(quit)
			}
		}
	}()

	for {
		fmt.Print("you> ")
		var line string
		select {
		case <-quit:
			fmt.Println()
			return nil
		case l, ok := <-lines:
			if !ok {
				fmt.Println()
				return nil
			}
			line = strings.TrimSpace(l)
		}
		switch line {
		case "":
			continue
		case "/quit":
			return nil
		case "/window":
			fmt.Println(c.Outline())
			continue
		}
		ctx, cn := context.WithCancel(life)
		mu.Lock()
		cancel = cn
		mu.Unlock()
		open := false // whether a "bee> " line is open
		if said != nil {
			if _, err := said.Say(ctx, order("typed:keeper", "keeper", line)); err != nil {
				fmt.Fprintln(os.Stderr, "[spine]", err)
			}
		}
		// Her words are printed token by token, as her mind makes them.
		c.OnToken = func(text string) {
			if !open {
				fmt.Print("bee> ")
				open = true
			}
			fmt.Print(text)
		}
		_, err := c.Say(ctx, line, func(kind, text string) {
			switch kind {
			case "thinking":
				// her mind is asked: a reflex may say a filler if she is silent
				if said != nil {
					r := acting("typed:keeper", "", name)
					r.Name, r.Says = "keeper.thinking", map[string]any{"thread": name}
					said.Say(ctx, r)
				}
			case "acting":
				// her mind answered with an act and no words: a reflex may
				// speak while it runs
				if said != nil {
					if _, err := said.Say(ctx, acting("typed:keeper", text, name)); err != nil {
						fmt.Fprintln(os.Stderr, "[spine]", err)
					}
				}
				fmt.Fprintf(os.Stderr, "%s[acting] %s: her first move is an act (keeper.acting)%s\n", dim, text, off)
			case "text":
				// already printed token by token (OnToken)
			default:
				if open {
					fmt.Println()
					open = false
				}
				fmt.Printf("[%s] %s\n", kind, text)
			}
		})
		mu.Lock()
		cancel = nil
		mu.Unlock()
		if open {
			fmt.Println()
		}
		if ctx.Err() != nil {
			fmt.Println("[stopped]")
		}
		cn()
		if err != nil {
			fmt.Fprintln(os.Stderr, "error:", err)
		}
	}
}

// order is a person's typed words as the reading keeper.order (words, by),
// told through door: the queen's world takes an order from it.
func order(door, by, words string) contracts.Reading {
	return contracts.Reading{Name: "keeper.order", Kind: contracts.Happening, Says: map[string]any{"words": words, "by": by},
		Known: contracts.Known{By: door, How: contracts.Told}, At: time.Now()}
}

// acting is the reading keeper.acting (act, thread): her mind's first move
// this turn is an act and no words, said before the act runs, so a reflex
// can say something while it does. It claims nothing: the act has not run.
func acting(door, act, thread string) contracts.Reading {
	return contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening, Says: map[string]any{"act": act, "thread": thread},
		Known: contracts.Known{By: door, How: contracts.Computed}, At: time.Now()}
}

// cardVerbs are the verbs her card names.
func cardVerbs(c *spine.Card) []string {
	var v []string
	for _, a := range c.Acts {
		v = append(v, a.Verb)
	}
	return v
}
