// beekeeper-chat is a terminal door to beeKeeper: one thread, kept on disk,
// talked with line by line.
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"sync"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"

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
	)
	flag.Parse()
	if err := run(*url, *token, *useStd, *thread, *dirFlag, *hands, *memory); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-chat:", err)
		os.Exit(1)
	}
}

func run(url, token string, useStd bool, name, dir string, withHands, withMemory bool) error {
	home, _ := os.UserHomeDir()
	if dir == "" {
		dir = filepath.Join(home, ".local", "share", "beekeeper")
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

	c := &keeper.Conversation{Mind: mind, Memory: nil, Settings: keeper.Defaults(), Slot: 0,
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "thread", Value: name}}, Name: name}

	if withHands {
		// Strictness "held": acts with no undo (run and the like) come back
		// with outcome "held". There is no owner's-word UI in this cut.
		card, err := spine.ParseCard([]byte(`{"bee":"chat","strictness":"held","acts":[{"verb":"read"},{"verb":"write"},{"verb":"edit"},{"verb":"run"}]}`))
		if err != nil {
			return err
		}
		sp := spine.New(card, nil, nil)
		if err := wire.PlugHands(sp, filepath.Join(dir, "keep"), home); err != nil {
			return err
		}
		c.Hands = wire.Gate{Spine: sp}
		c.Acts = wire.SystemActs()
	}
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

	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(os.Stdin)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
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
		_, err := c.Say(ctx, line, func(kind, text string) {
			switch kind {
			case "text":
				if !open {
					fmt.Print("bee> ")
					open = true
				}
				fmt.Print(text)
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
