// beekeeper-run runs one bee from her folder on one machine, with no Hive.
//
//	beekeeper-run -bee DIR -body 'CMD ARGS' -standin SCRIPT.json   offline, a scripted stand-in mind
//	beekeeper-run -bee DIR -body 'CMD ARGS' -engine URL -token T   a real engine (NOT YET TRIED)
//
// It loads the bee as data (caste), starts her body as a process speaking
// the spine's wire, plugs it into the spine under her card, gives
// centralComplex her world, opens her memory, and asks the engine for a
// share. Then it works the agenda on events only: a reading arrives and is
// said to the spine and the store; a wake rule fires; code takes the next
// item; the mind is asked about it in a clean window; what it proposes goes
// to the store and then through the gate; the receipt comes back; the check
// runs when the world's next reading arrives. Nothing in it sleeps or ticks.
// It holds nothing about any one game or bee.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"sort"
	"strings"
	"time"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	"github.com/CharlesMod/bees/caste"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

func main() {
	var (
		beeDir   = flag.String("bee", "", "the bee's folder")
		roleName = flag.String("role", "", "which card (role) to run; default her first")
		adName   = flag.String("adapter", "", "which adapter's world to give centralComplex; default the first with one")
		bodyCmd  = flag.String("body", "", "the command that starts her body, a process speaking the spine's wire on stdin/stdout")
		bodyIn   = flag.String("body-dir", "", "where the body's command runs (default here)")
		bridge   = flag.String("bridge", "", "for a live body: its bridge file, passed as RIMWORLD_BRIDGE_JSON... (any NAME=VALUE is passed as it is)")
		script   = flag.String("standin", "", "a stand-in engine answering from this script (no model)")
		url      = flag.String("engine", "http://127.0.0.1:47480", "easyEngine base URL (when not -standin)")
		token    = flag.String("token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token (when not -standin)")
		stateDir = flag.String("dir", "", "where her state is kept (default ~/.local/share/beekeeper/bees/<bee>)")
		items    = flag.Int("items", 8, "items worked at most on one wake")
		results  = flag.String("results", keeper.ResultsInUser, "how a tool's result is laid: user or tool")
		asText   = flag.Bool("calls-as-text", false, "with -results user, lay an earlier answer's calls as text, not native")
		window   = flag.Bool("window", false, "print the whole window of each item's first call")
	)
	flag.Parse()
	if *beeDir == "" || *bodyCmd == "" {
		fmt.Fprintln(os.Stderr, "usage: beekeeper-run -bee DIR -body 'CMD ARGS' (-standin SCRIPT | -engine URL -token T)")
		os.Exit(2)
	}
	if err := run(*beeDir, *roleName, *adName, *bodyCmd, *bodyIn, *bridge, *script, *url, *token, *stateDir, *items, *results, *asText, *window); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-run:", err)
		os.Exit(1)
	}
}

// tally is what the closing account counts as the run goes.
type tally struct {
	outcomes map[string]int
	harness  int // proposals refused before the gate: by the harness or the store
	calls    int
	read     int
	cached   int
	made     int
	took     time.Duration
	wakes    int
}

func run(beeDir, roleName, adName, bodyCmd, bodyIn, bridge, script, url, token, stateDir string, items int, results string, asText, showWindow bool) error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	t := &tally{outcomes: map[string]int{}}

	// --- the bee, as data ---
	bee, err := caste.Load(beeDir)
	if err != nil {
		return fmt.Errorf("her folder: %w", err)
	}
	role := bee.Roles[0]
	for _, r := range bee.Roles {
		if r.Name == roleName {
			role = r
		}
	}
	var world *cc.World
	for _, a := range bee.Adapters {
		if a.World != nil && (adName == "" || a.Name == adName) && world == nil {
			world = a.World
		}
	}
	if world == nil {
		return fmt.Errorf("no adapter of %s speaks for a world", bee.Name)
	}
	if stateDir == "" {
		home, _ := os.UserHomeDir()
		stateDir = filepath.Join(home, ".local/share/beekeeper/bees", bee.Name)
	}
	fmt.Printf("== %s, role %s, world %s; state under %s\n", bee.Name, role.Name, world.Name, stateDir)

	// --- the spine, under her card, with her body plugged in ---
	sp := spine.New(&role.Card, nil, nil)
	argv := strings.Fields(bodyCmd)
	cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
	cmd.Dir = bodyIn
	cmd.Stderr = os.Stderr
	if bridge != "" {
		kv := bridge
		if !strings.Contains(kv, "=") {
			kv = "RIMWORLD_BRIDGE_JSON=" + bridge
		}
		cmd.Env = append(os.Environ(), kv)
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	if err := cmd.Start(); err != nil {
		return fmt.Errorf("her body: %w", err)
	}
	defer func() { in.Close(); cmd.Wait() }()
	body, err := wire.JoinBody(out, in)
	if err != nil {
		return err
	}
	if err := sp.Plug(body.Plug, body); err != nil {
		return fmt.Errorf("plugging her body: %w", err)
	}
	var verbs []string
	for _, d := range body.Plug.Does {
		verbs = append(verbs, d.Verb)
	}
	fmt.Printf("== her body %q is plugged in: %d senses, acts %s\n", body.Plug.Name, len(body.Plug.Senses), strings.Join(verbs, " "))

	// --- centralComplex, with her world; mushroomBody ---
	store, err := cc.Open(filepath.Join(stateDir, "store"), world, &role.Character)
	if err != nil {
		return err
	}
	defer store.Close()
	mem, err := mb.Open(filepath.Join(stateDir, "memory"), mb.Options{})
	if err != nil {
		return err
	}
	defer mem.Close()

	// --- the engine, and a share ---
	var eng engine.Engine
	if script != "" {
		s, err := standin.LoadScript(script, 16384)
		if err != nil {
			return err
		}
		eng = s
	} else {
		eng = engine.NewEasy(url, token)
	}
	share, err := eng.Attach(ctx, engine.Profile{Name: bee.Name, Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192})
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Println("== [fact]", a.Error())
		} else {
			return fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Printf("== the engine gave a share: context %d, model %s\n", share.Context, share.Model)
	}

	// --- what happens when the world speaks ---
	seenMoved := map[string]bool{}
	verdictSeq := 0
	status := statuses(store)
	wakes := 0
	route := func(ev contracts.Event) {
		t.wakes++
		wakes++
		thing := thingOf(ev.Reading)
		says, _ := json.Marshal(ev.Reading.Says)
		fmt.Printf("\nWAKE  %s (severity %d), on %s %s\n", ev.Rule, ev.Severity, thing, clip(string(says), 120))
		for _, b := range world.Boundaries {
			if b.Reading == ev.Reading.Name {
				fmt.Printf("      a boundary (%s): the store asks for a review\n", b.Name)
				return
			}
		}
		for _, g := range store.Board().Goals {
			if g.Status != cc.Owed && g.Status != cc.Unchecked {
				continue
			}
			for _, a := range g.About { // the picture lines its check reads
				if strings.HasPrefix(a, ev.Reading.Name) {
					fmt.Printf("      %s covers it: %s\n", g.ID, g.Says)
					return
				}
			}
		}
		id, err := store.Ordered("wake: "+ev.Rule, fmt.Sprintf("%s: %s %s", ev.Rule, thing, clip(string(says), 200)))
		if err != nil {
			fmt.Println("      the store did not take it:", err)
			return
		}
		fmt.Printf("      no goal covers it: handed to the store as order %s, by the wake rule\n", id)
	}
	apply := func() {
		rs := body.Take()
		var names []string
		for _, r := range rs {
			news, err := sp.Say(ctx, r)
			if err != nil {
				fmt.Printf("      the spine refused a reading %s: %v\n", thingOf(r), err)
				continue
			}
			if !news {
				continue
			}
			if err := store.Read(r); err != nil {
				fmt.Printf("      the store did not take %s: %v\n", thingOf(r), err)
			}
			names = append(names, readingLine(r))
		}
		if len(names) > 0 {
			fmt.Printf("\nWORLD %d readings: %s\n", len(names), clip(strings.Join(names, "; "), 600))
		}
		b := store.Board()
		for _, m := range b.Moved {
			if !seenMoved[m] && (strings.Contains(m, "settled") || strings.Contains(m, "changed nothing") || strings.Contains(m, "not yet seen")) {
				fmt.Printf("CHECK %s\n", m)
			}
			seenMoved[m] = true
		}
		now := statuses(store)
		for id, st := range now {
			if old, ok := status[id]; ok && old != st {
				fmt.Printf("CHECK %s: %s -> %s\n", id, old, st)
			} else if !ok {
				fmt.Printf("GOAL  %s is new: %s\n", id, st)
			}
		}
		status = now
		// A verdict that landed goes to memory, as a case.
		for _, v := range store.Verdicts(verdictSeq) {
			verdictSeq = v.Seq
			if tier := tierOf(b, v.Objective); strings.TrimSpace(v.Did) == "" || (tier != "objective" && tier != "idle") {
				// Nothing was done for it (a standing goal read off the world):
				// the present state alone is not a case.
				continue
			}
			ev, err := mem.Record("centralComplex", "verdict", fmt.Sprintf("record line %d: %s %s by %s: %s", v.Seq, v.Objective, v.Result, v.Check, v.Came))
			if err != nil {
				fmt.Println("MEMORY did not take the verdict's event:", err)
				continue
			}
			var sit mb.Situation
			for _, p := range v.Situation {
				sit = append(sit, mb.Field{Name: p.Name, Value: p.Value})
			}
			id, err := mem.Settle(mb.Verdict{Situation: sit, Did: v.Did, Came: v.Came, Result: mb.Result(v.Result),
				Check: mb.Check(v.Check), Event: ev, Objective: v.Objective})
			if err != nil {
				fmt.Printf("MEMORY not kept (%s %s): %v\n", v.Objective, v.Result, err)
			} else {
				fmt.Printf("MEMORY case %s kept: on %s, did %s: %s by %s\n", id, v.Objective, clip(v.Did, 80), v.Result, v.Check)
			}
		}
		for _, ev := range sp.Events() {
			route(ev)
		}
	}

	// --- the steward ---
	set := keeper.Defaults()
	set.Results, set.CallsAsText = results, asText
	mind := &keeper.Mind{Engine: traced{eng, showWindow},
		OnCall: func(r keeper.CallReport) {
			t.calls++
			t.read += r.Numbers.Prompt
			t.cached += r.Numbers.Cached
			t.made += r.Numbers.Completion
			t.took += r.Numbers.Took
			fmt.Printf("      tokens: %d read, %d from the cache, %d made, %s\n", r.Numbers.Prompt, r.Numbers.Cached, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond))
		},
		OnAway: func(a *engine.Away) { fmt.Println("      [fact] the mind is away:", a.Error()) }}
	st := &keeper.Steward{Mind: mind,
		Agenda:    agenda{Agenda: wire.Agenda{Store: store, Bee: bee.Name}, apply: apply},
		Hands:     hands{gate: wire.Gate{Spine: sp}, t: t},
		Memory:    memory{wire.Memory{Mem: mem}, store},
		Acts:      wire.WorldActs(body.Plug.Does, world),
		Settings:  set,
		Shelf:     &keeper.Shelf{Dir: filepath.Join(stateDir, "kept")},
		Situation: []keeper.Field{{Name: "bee", Value: bee.Name}, {Name: "world", Value: world.Name}},
		OnStep: func(s string) {
			if strings.HasPrefix(s, "proposed ") && strings.Contains(s, ": refused (") {
				t.harness++
			}
			switch {
			case strings.HasPrefix(s, "item ") && strings.Contains(s, " taken "):
				fmt.Printf("\nITEM  %s\n", strings.TrimPrefix(s, "item "))
			case strings.HasPrefix(s, "act "):
				// the hands print the receipt
			default:
				fmt.Printf("      %s\n", s)
			}
		}}
	if showWindow {
		windowOnce = true
	}

	// --- the run: on events only ---
	for ctx.Err() == nil {
		apply()
		if wakes > 0 {
			wakes = 0
			if away := work(ctx, st, items); away {
				wakes = 0 // what woke during it waits for the next wake
			}
			continue
		}
		if body.Ended() {
			fmt.Println("\n== her body has ended; nothing is waiting")
			break
		}
		select {
		case <-body.Arrived():
		case <-ctx.Done():
		}
	}
	account(store, t)
	return nil
}

// work takes items, at a step boundary each, and works each until code ends
// it, until the agenda has nothing to do, the mind is away, or the bound.
func work(ctx context.Context, st *keeper.Steward, most int) (away bool) {
	for n := 0; n < most && ctx.Err() == nil; n++ {
		it, err := st.Agenda.Next()
		if err != nil {
			fmt.Println("      the store:", err)
			return false
		}
		if it.Kind == "rest" {
			fmt.Printf("\nREST  %s: the mind is not asked\n", it.Says)
			return false
		}
		end, err := st.WorkItem(ctx, it)
		if err != nil {
			fmt.Println("      the steward:", err)
			return false
		}
		fmt.Printf("ENDED %s after %d step(s): %s\n", it.ID, end.Steps, end.Status)
		if end.Away != nil {
			fmt.Println("      the mind is away; the next wake asks again")
			return true
		}
	}
	return false
}

// agenda is the store, saying what the world said before every step: a
// step boundary is where readings enter the board.
type agenda struct {
	wire.Agenda
	apply func()
}

func (a agenda) Wake() (keeper.Board, error) { a.apply(); return a.Agenda.Wake() }
func (a agenda) Peek() keeper.Item           { a.apply(); return a.Agenda.Peek() }

// Receipt hands the store the receipt first, then what the world said after
// it, so the check runs on the next reading.
func (a agenda) Receipt(r keeper.Receipt) (*keeper.Refusal, error) {
	f, err := a.Agenda.Receipt(r)
	a.apply()
	return f, err
}

// memory recalls for the present situation as the store says it (the
// world, and the objective held with its check), the same fields a verdict
// is kept under, so a case comes back where it was made.
type memory struct {
	wire.Memory
	store *cc.Store
}

func (m memory) Recall(_ []keeper.Field, objective string) []keeper.Recalled {
	var f []keeper.Field
	for _, p := range m.store.Situation() {
		f = append(f, keeper.Field{Name: p.Name, Value: p.Value})
	}
	return m.Memory.Recall(f, objective)
}

// hands is the gate, telling each act and its receipt.
type hands struct {
	gate wire.Gate
	t    *tally
}

func (h hands) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	args, _ := json.Marshal(c.Args)
	ex := ""
	if c.Expect != nil {
		ex = fmt.Sprintf(", expecting %s %v", c.Expect.Kind, c.Expect.Args)
	}
	fmt.Printf("ACT   %s %s%s -> the gate\n", c.Act, args, ex)
	r := h.gate.Act(ctx, c)
	h.t.outcomes[r.Outcome]++
	line := fmt.Sprintf("      receipt: %s", r.Outcome)
	if r.Said != "" {
		line += ": " + clip(r.Said, 160)
	}
	if f := r.Refusal; f != nil {
		line += fmt.Sprintf(" [rule %s; lifts: %s", f.Rule, f.Lifts)
		if len(f.Valid) > 0 {
			line += "; valid: " + strings.Join(f.Valid, ", ")
		}
		line += "]"
	}
	fmt.Println(line)
	return r
}

var windowOnce bool

// traced is the engine, telling what was asked and what was proposed.
type traced struct {
	engine.Engine
	window bool
}

func (e traced) Chat(ctx context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	last := q.Messages[len(q.Messages)-1].Content
	lines := strings.Split(strings.TrimSpace(last), "\n")
	asked := lines[len(lines)-1]
	var told []string
	for i, l := range lines[:len(lines)-1] {
		if strings.HasSuffix(l, "Still owed:") {
			for _, o := range lines[i+1 : len(lines)-1] {
				if !strings.HasPrefix(o, "  ") {
					break
				}
				l += " " + strings.TrimSpace(o)
			}
		}
		if strings.HasPrefix(l, "[beeKeeper] ") && !strings.HasPrefix(l, "[beeKeeper] The board") && !strings.HasPrefix(l, "[beeKeeper] Done on") &&
			!strings.HasPrefix(l, "[beeKeeper] What your last") && !strings.Contains(l, "):") {
			told = append(told, l)
		}
	}
	fmt.Printf("ASKED %s\n", strings.TrimPrefix(asked, "[beeKeeper] "))
	for _, l := range told {
		fmt.Printf("      told: %s\n", clip(strings.TrimPrefix(l, "[beeKeeper] "), 300))
	}
	if e.window && windowOnce {
		windowOnce = false
		for _, m := range q.Messages {
			fmt.Printf("      ---- %s ----\n%s\n", m.Role, indent(m.Content))
		}
	}
	rep, err := e.Engine.Chat(ctx, q, onDelta)
	if err != nil {
		return rep, err
	}
	for _, c := range rep.ToolCalls {
		fmt.Printf("PROP  %s %s\n", c.Function.Name, c.Function.Arguments)
	}
	if len(rep.ToolCalls) == 0 && rep.Content != "" {
		fmt.Printf("PROP  (words) %s\n", clip(rep.Content, 200))
	}
	return rep, nil
}

func statuses(s *cc.Store) map[string]string {
	out := map[string]string{}
	for _, g := range s.Board().Goals {
		if g.Tier == "long" {
			continue
		}
		st := string(g.Status)
		if g.Stalled {
			st += ", stalled"
		}
		if g.Dropped {
			st += ", dropped"
		}
		if g.Backing != nil {
			st += " (" + g.Backing.Rung + ")"
		}
		out[g.ID] = st
	}
	return out
}

func account(s *cc.Store, t *tally) {
	b := s.Board()
	fmt.Println("\n== the account")
	group := map[string][]string{}
	for _, g := range b.Goals {
		if g.Tier != "objective" && g.Tier != "idle" {
			continue
		}
		k := string(g.Status)
		switch {
		case g.Dropped:
			k = "dropped"
		case g.Stalled:
			k = "stalled"
		}
		group[k] = append(group[k], g.ID+" ("+g.Says+")")
	}
	for _, k := range []string{"backed", "failed", "stalled", "no attempt", "dropped", "owed", "unchecked"} {
		if len(group[k]) > 0 {
			fmt.Printf("objectives %-10s %s\n", k+":", strings.Join(group[k], "; "))
		}
	}
	var outs []string
	for k, n := range t.outcomes {
		outs = append(outs, fmt.Sprintf("%s %d", k, n))
	}
	sort.Strings(outs)
	fmt.Printf("acts through the gate: %s; proposals refused before the gate (harness or store): %d\n", strings.Join(outs, ", "), t.harness)
	for _, o := range b.Orders {
		fmt.Printf("order %s by %s: %s (%s)\n", o.ID, o.By, o.State, clip(o.Why, 120))
	}
	pct := 0
	if t.read > 0 {
		pct = 100 * t.cached / t.read
	}
	fmt.Printf("totals: %d wakes, %d calls, %d tokens read, %d from the cache (%d%%), %d made, %s on the mind\n",
		t.wakes, t.calls, t.read, t.cached, pct, t.made, t.took.Round(time.Millisecond))
}

func tierOf(b cc.Board, goal string) string {
	for _, g := range b.Goals {
		if g.ID == goal {
			return g.Tier
		}
	}
	return ""
}

func thingOf(r contracts.Reading) string {
	if r.Key != "" {
		return r.Name + "/" + r.Key
	}
	return r.Name
}

func readingLine(r contracts.Reading) string {
	switch {
	case r.Unknown:
		return thingOf(r) + " unknown"
	case r.Gone:
		return thingOf(r) + " gone"
	case r.Unseen:
		return thingOf(r) + " unseen"
	}
	return thingOf(r)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "..."
}

func indent(s string) string { return "      " + strings.ReplaceAll(s, "\n", "\n      ") }
