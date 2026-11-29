// beekeeper-run runs one bee from her folder on one machine, with no Hive,
// and is how the Hive's tend starts a flight:
//
//	beekeeper-run -bee DIR -role ROLE -state DIR -grant FILE
//
// It loads the bee as data (caste), narrows her card to the grant, starts
// the bodies her adapters name (body.json) and plugs them into the spine,
// plugs ganglia's hands, gives centralComplex her world, opens her memory,
// and asks the engine for a share. Then it works the agenda on events only:
// a reading arrives; a wake rule fires (or, for a card with no wake rules,
// her start is her wake); code takes the next item; the mind is asked about
// it in a clean window; what it proposes goes to the store and then through
// the gate; the receipt comes back; the check runs on the next reading. An
// act may also come from outside, on a socket in her state folder, and goes
// through the same gate. Nothing in it sleeps or ticks, and it holds nothing
// about any one game or bee.
//
// Everything a flight keeps is under -state, so a flight that rests is
// roused from that folder alone; -state/run.json may give any other flag.
// It exits 0 when she has landed (nothing is owed), 75 when she rests
// (something is owed that cannot move until an event), and 1 when she fell.
package main

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
	"unsafe"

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

// The exit codes tend reads (tend/runner.json and its two constants).
const (
	Landed = 0
	Rests  = 75
	Fell   = 1
)

// conf is every setting of a flight. -state/run.json gives it; a flag given
// on the command line wins.
type conf struct {
	Bee      string              `json:"bee,omitempty"`
	Role     string              `json:"role,omitempty"`
	Adapter  string              `json:"adapter,omitempty"`
	State    string              `json:"state,omitempty"`
	Grant    string              `json:"grant,omitempty"`
	Way      string              `json:"way,omitempty"`       // tend's socket: her line to the Hive
	Bodies   []string            `json:"body,omitempty"`      // more bodies, each a command line (for an adapter with no body.json)
	BodyArgs map[string][]string `json:"body_args,omitempty"` // more arguments for an adapter's body, by adapter
	Bridge   string              `json:"bridge,omitempty"`
	Standin  string              `json:"standin,omitempty"`
	Engine   string              `json:"engine,omitempty"`
	Token    string              `json:"token,omitempty"`
	Order    string              `json:"order,omitempty"` // a person's order, given at the start
	Items    int                 `json:"items,omitempty"`
	Results  string              `json:"results,omitempty"`
	AsText   bool                `json:"calls_as_text,omitempty"`
	Window   bool                `json:"window,omitempty"`
	// WardenModel asks the model for the warden's second answer at
	// strictness warden (keeper.One); without it her rules alone judge.
	WardenModel bool `json:"warden_model,omitempty"`
}

type list []string

func (l *list) String() string     { return strings.Join(*l, " | ") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	var c conf
	var bodies list
	fs := flag.CommandLine
	fs.StringVar(&c.Bee, "bee", "", "the bee's folder")
	fs.StringVar(&c.Role, "role", "", "which card (role) to run; default her first")
	fs.StringVar(&c.Adapter, "adapter", "", "which adapter's world to give centralComplex; default the first with one")
	fs.StringVar(&c.State, "state", "", "the flight's folder: all she keeps is under it (default ~/.local/share/beekeeper/bees/<bee>)")
	fs.StringVar(&c.State, "dir", "", "the same as -state")
	fs.StringVar(&c.Grant, "grant", "", "the grant's file (leash's grant, or {acts, reach}): what she may do, kept to as well as her card")
	fs.StringVar(&c.Way, "way", "", "tend's socket: dialled, tend is plugged in on it, and a call it sends goes through her gate")
	fs.Var(&bodies, "body", "a body to start, as a command line speaking the spine's wire (may be given again)")
	fs.StringVar(&c.Bridge, "bridge", "", "passed to every body as RIMWORLD_BRIDGE_JSON, or as it is when NAME=VALUE")
	fs.StringVar(&c.Standin, "standin", "", "a stand-in engine answering from this script (no model)")
	fs.StringVar(&c.Engine, "engine", "http://127.0.0.1:47480", "easyEngine base URL (when not -standin)")
	fs.StringVar(&c.Token, "token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token (when not -standin)")
	fs.StringVar(&c.Order, "order", "", "a person's order, given to the store at the start")
	fs.IntVar(&c.Items, "items", 8, "items worked at most on one wake")
	fs.StringVar(&c.Results, "results", keeper.ResultsInUser, "how a tool's result is laid: user or tool")
	fs.BoolVar(&c.AsText, "calls-as-text", false, "with -results user, lay an earlier answer's calls as text, not native")
	fs.BoolVar(&c.WardenModel, "warden-model", false, "at strictness warden, ask the model for the warden's second answer too")
	fs.BoolVar(&c.Window, "window", false, "print the whole window of each item's first call")
	flag.Parse()
	c.Bodies = bodies

	// run.json under -state gives what the command line does not.
	if c.State != "" {
		if b, err := os.ReadFile(filepath.Join(c.State, "run.json")); err == nil {
			var f conf
			if err := json.Unmarshal(b, &f); err != nil {
				fmt.Fprintln(os.Stderr, "beekeeper-run: run.json:", err)
				os.Exit(Fell)
			}
			set := map[string]bool{}
			fs.Visit(func(x *flag.Flag) { set[x.Name] = true })
			pick := func(name string, dst *string, v string) {
				if !set[name] && v != "" {
					*dst = v
				}
			}
			pick("bee", &c.Bee, f.Bee)
			pick("role", &c.Role, f.Role)
			pick("adapter", &c.Adapter, f.Adapter)
			pick("grant", &c.Grant, f.Grant)
			pick("way", &c.Way, f.Way)
			pick("bridge", &c.Bridge, f.Bridge)
			pick("standin", &c.Standin, f.Standin)
			pick("engine", &c.Engine, f.Engine)
			pick("token", &c.Token, f.Token)
			pick("order", &c.Order, f.Order)
			pick("results", &c.Results, f.Results)
			if !set["body"] {
				c.Bodies = f.Bodies
			}
			if !set["items"] && f.Items > 0 {
				c.Items = f.Items
			}
			c.BodyArgs = f.BodyArgs
			c.AsText = c.AsText || f.AsText
			c.WardenModel = c.WardenModel || f.WardenModel
			c.Window = c.Window || f.Window
		}
	}
	if c.Bee == "" {
		fmt.Fprintln(os.Stderr, "usage: beekeeper-run -bee DIR [-role R] [-state DIR] [-grant FILE] [-standin SCRIPT | -engine URL -token T]")
		os.Exit(2)
	}
	code, err := run(c)
	if err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-run:", err)
		os.Exit(Fell)
	}
	os.Exit(code)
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

// grant is the least of leash's grant the runner reads (tend.Grant): the
// verbs she may act with and the folders she may reach. "*" is anything.
type grant struct {
	Flight string   `json:"flight"`
	Acts   []string `json:"acts"`
	Reach  []string `json:"reach"`
	// Links is leash's form: a chain, whose last link says what she may do
	// (leash.Grant's Acts() and Reach()). The runner judges nothing of the
	// chain; tend has, before it started her.
	Links []struct {
		Acts  []string `json:"acts"`
		Reach []string `json:"reach"`
	} `json:"links"`
}

// narrow keeps her card to the grant: only the acts both hold, and the
// folders the grant reaches inside what the card reaches. A card that
// reaches no folder (one the keeper is to fill, as the writer's and the
// queen's) takes the grant's folders, since the grant is the keeper's word.
func narrow(card *spine.Card, g grant) []string {
	var notes []string
	has := func(l []string, s string) bool {
		for _, x := range l {
			if x == s {
				return true
			}
		}
		return false
	}
	if !has(g.Acts, "*") {
		var keep []spine.CardAct
		for _, a := range card.Acts {
			if has(g.Acts, a.Verb) {
				keep = append(keep, a)
			} else {
				notes = append(notes, "act "+a.Verb+" is on her card and not in the grant: left out")
			}
		}
		card.Acts = keep
	}
	if has(g.Reach, "*") {
		return notes
	}
	home, _ := os.UserHomeDir()
	clean := func(p string) string {
		if p == "~" || strings.HasPrefix(p, "~/") {
			p = filepath.Join(home, strings.TrimPrefix(p, "~"))
		}
		return filepath.Clean(p)
	}
	inside := func(a, b string) bool { a, b = clean(a), clean(b); return a == b || strings.HasPrefix(a, b+"/") }
	if len(card.Reach) == 0 {
		for _, r := range g.Reach {
			card.Reach = append(card.Reach, clean(r))
		}
		return notes
	}
	var reach []string
	for _, cr := range card.Reach {
		for _, gr := range g.Reach {
			switch {
			case inside(cr, gr):
				reach = append(reach, clean(cr))
			case inside(gr, cr):
				reach = append(reach, clean(gr))
			}
		}
	}
	if len(reach) < len(card.Reach) {
		notes = append(notes, fmt.Sprintf("reach narrowed to the grant: %v", reach))
	}
	card.Reach = reach
	return notes
}

// proc is one body the runner started.
type proc struct {
	name string
	cmd  *exec.Cmd
	in   io.WriteCloser
	line *spine.LinePlug
}

func run(c conf) (int, error) {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	t := &tally{outcomes: map[string]int{}}

	// --- the bee, as data ---
	bee, err := caste.Load(c.Bee)
	if err != nil {
		return Fell, fmt.Errorf("her folder: %w", err)
	}
	role := bee.Roles[0]
	want := c.Role
	if want == "" {
		want = "steward" // her steward, when she has one: the runner works items
	}
	for _, r := range bee.Roles {
		if r.Name == want {
			role = r
		}
	}
	if c.Role != "" && role.Name != c.Role {
		return Fell, fmt.Errorf("%s has no role %q", bee.Name, c.Role)
	}
	if role.Name == "conversation" {
		return Fell, fmt.Errorf("role conversation is a thread with a person, and the runner works a steward's items (owed: a door for a person's words, keeper.Conversation joined to wake rules)")
	}

	var world *cc.World
	for _, a := range bee.Adapters {
		if a.World != nil && (c.Adapter == "" || a.Name == c.Adapter) && world == nil {
			world = a.World
		}
	}
	if world == nil {
		return Fell, fmt.Errorf("no adapter of %s speaks for a world", bee.Name)
	}
	if c.State == "" {
		home, _ := os.UserHomeDir()
		c.State = filepath.Join(home, ".local/share/beekeeper/bees", bee.Name)
	}
	if err := os.MkdirAll(c.State, 0o700); err != nil {
		return Fell, err
	}
	fmt.Printf("== %s, role %s, world %s; her flight's folder %s\n", bee.Name, role.Name, world.Name, c.State)

	// --- her card, kept to her grant ---
	card := role.Card
	if c.Grant != "" {
		b, err := os.ReadFile(c.Grant)
		if err != nil {
			return Fell, fmt.Errorf("her grant: %w", err)
		}
		var g grant
		if err := json.Unmarshal(b, &g); err != nil {
			return Fell, fmt.Errorf("her grant: %w", err)
		}
		if n := len(g.Links); n > 0 {
			g.Acts, g.Reach = g.Links[n-1].Acts, g.Links[n-1].Reach
		}
		for _, n := range narrow(&card, g) {
			fmt.Println("== grant:", n)
		}
		var verbs []string
		for _, a := range card.Acts {
			verbs = append(verbs, a.Verb)
		}
		fmt.Printf("== her grant %s: acts %s; reach %v\n", g.Flight, strings.Join(verbs, " "), card.Reach)
	}
	// At strictness warden the gate asks the warden: her rules from the
	// bees' warden folder, and the model's answer when asked for (below).
	var warden *wire.Warden
	var port spine.WardenPort
	if card.Strictness == "warden" {
		if warden, err = wire.LoadWarden(moduleRoot(bee.Dir), nil); err != nil {
			return Fell, err
		}
		port = warden
		fmt.Println("== the warden judges at her gate: her rules" + map[bool]string{true: ", and the model's answer", false: ""}[c.WardenModel])
	}
	sp := spine.New(&card, port, nil)
	// Her holds outlive a restart, in her flight's folder.
	if err := sp.KeepHolds(filepath.Join(c.State, "holds.jsonl")); err != nil {
		return Fell, fmt.Errorf("her holds: %w", err)
	}

	// --- what the world says, queued for the store at a step boundary ---
	var qmu sync.Mutex
	var tapped []contracts.Reading  // said by the spine already (line plugs): for the store
	var own []contracts.Reading     // the runner's own readings and its senses': for the spine and the store
	var outside []contracts.Receipt // receipts of acts that came from outside
	poke := make(chan struct{}, 1)
	nudge := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}

	// --- her bodies, each a process on the spine's wire ---
	var procs []*proc
	movers := 0 // bodies whose stream is open: the world can still move
	var moversMu sync.Mutex
	start := func(name string, argv []string, dir string, env []string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir, cmd.Stderr = dir, os.Stderr
		cmd.Env = append(os.Environ(), env...)
		if c.Bridge != "" {
			kv := c.Bridge
			if !strings.Contains(kv, "=") {
				kv = "RIMWORLD_BRIDGE_JSON=" + c.Bridge
			}
			cmd.Env = append(cmd.Env, kv)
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
			return fmt.Errorf("%s: %w", name, err)
		}
		p := &proc{name: name, cmd: cmd, in: in}
		procs = append(procs, p)
		br := bufio.NewReader(out)
		first, err := br.ReadBytes('\n')
		if err != nil {
			return fmt.Errorf("%s said nothing before its stream ended", name)
		}
		m, err := contracts.ParseMessage(first)
		if err != nil || m.Plug == nil {
			return fmt.Errorf("%s: its first line is not a plug", name)
		}
		rest := io.MultiReader(bytes.NewReader(first), br)
		lp, err := sp.PlugLinesWith(ctx, rest, in, spine.LineOptions{Tap: func(m contracts.Message) {
			if m.Reading != nil {
				qmu.Lock()
				tapped = append(tapped, *m.Reading)
				qmu.Unlock()
				nudge()
			}
		}})
		if err != nil {
			return fmt.Errorf("plugging %s: %w", name, err)
		}
		p.line = lp
		moversMu.Lock()
		movers++
		moversMu.Unlock()
		go func() {
			<-lp.Done
			moversMu.Lock()
			movers--
			moversMu.Unlock()
			fmt.Printf("\n== %s's stream has ended\n", name)
			nudge()
		}()
		var verbs []string
		for _, d := range lp.Plug.Does {
			verbs = append(verbs, d.Verb)
		}
		fmt.Printf("== %s plugged in: %q, %d senses, acts %s\n", name, lp.Plug.Name, len(lp.Plug.Senses), strings.Join(verbs, " "))
		return nil
	}
	defer func() {
		for _, p := range procs {
			p.in.Close()
			p.cmd.Wait()
		}
	}()
	for _, a := range bee.Adapters {
		if a.Body == nil || len(c.Bodies) > 0 {
			continue // -body, when given, starts her bodies in place of body.json
		}
		var argv []string
		var dir string
		if a.Body.Go != "" {
			// Built from her folder into her flight's folder, and run at the
			// top of the module, where a body's own arguments are read from.
			bin := filepath.Join(c.State, "bin", a.Name+"-body")
			gobin, err := exec.LookPath("go")
			if err != nil {
				gobin = filepath.Join(runtime.GOROOT(), "bin", "go")
			}
			build := exec.CommandContext(ctx, gobin, "build", "-o", bin, a.Body.Go)
			build.Dir, build.Stdout, build.Stderr = bee.Dir, os.Stderr, os.Stderr
			if err := build.Run(); err != nil {
				return Fell, fmt.Errorf("building %s's body: %w", a.Name, err)
			}
			argv, dir = []string{bin}, moduleRoot(bee.Dir)
		} else {
			argv, dir = append([]string{}, a.Body.Run...), filepath.Join(bee.Dir, "adapters", a.Name)
		}
		argv = append(append(argv, a.Body.Args...), c.BodyArgs[a.Name]...)
		var env []string
		for k, v := range a.Body.Env {
			env = append(env, k+"="+v)
		}
		if err := start(a.Name+" body", argv, dir, env); err != nil {
			return Fell, err
		}
	}
	for i, b := range c.Bodies {
		if err := start(fmt.Sprintf("body %d", i+1), strings.Fields(b), "", nil); err != nil {
			return Fell, err
		}
	}

	// --- ganglia's hands, under her flight's folder ---
	// A run becomes a "run" reading, once, by its receipt's Becomes, which
	// the hands say through the spine.
	if err := wire.PlugHandsWith(sp, filepath.Join(c.State, "keep")); err != nil {
		return Fell, err
	}

	// --- centralComplex, with her world; mushroomBody ---
	store, err := cc.Open(filepath.Join(c.State, "store"), world, &role.Character)
	if err != nil {
		return Fell, err
	}
	defer store.Close()
	var mopt mb.Options
	if o, err := mb.ReadOptions(filepath.Join(bee.Dir, "memory.json")); err == nil {
		mopt = o // her own limits
	}
	mem, err := mb.Open(filepath.Join(c.State, "memory"), mopt)
	if err != nil {
		return Fell, err
	}
	defer mem.Close()
	defer func() {
		// The count is what memory is judged by: written at every end.
		if f, err := os.Create(filepath.Join(c.State, "memory", "count.jsonl")); err == nil {
			mem.WriteCount(f)
			f.Close()
		}
	}()

	// --- the engine, and a share ---
	var eng engine.Engine
	if c.Standin != "" {
		s, err := standin.LoadScript(c.Standin, 16384)
		if err != nil {
			return Fell, err
		}
		eng = s
	} else {
		eng = engine.NewEasy(c.Engine, c.Token)
	}
	share, err := eng.Attach(ctx, engine.Profile{Name: bee.Name, Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192})
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Println("== [fact]", a.Error())
		} else {
			return Fell, fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Printf("== the engine gave a share: context %d, model %s\n", share.Context, share.Model)
	}

	// --- what happens when the world speaks ---
	seenMoved := map[string]bool{}
	verdictSeq := 0
	status := statuses(store)
	wakes := 0
	mine := "" // her one task, the order her flight ends with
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
		// A wake no goal covers is an ask: the world's own order when her
		// world's orders or asks name the reading (the wake only wakes), or
		// one raised by the rule, with no person behind it (WokenFor).
		id, err := store.WokenFor(ev.Rule, ev.Reading.Name, fmt.Sprintf("%s: %s %s", ev.Rule, thing, clip(string(says), 200)))
		if err != nil {
			fmt.Println("      the store did not take it:", err)
			return
		}
		fmt.Printf("      no goal covers it: order %s\n", id)
		if mine == "" {
			mine = id // nobody asked at her start: this is her one task
		}
	}
	apply := func() {
		qmu.Lock()
		said, ours, outs := tapped, own, outside
		tapped, own, outside = nil, nil, nil
		qmu.Unlock()
		var names []string
		for _, r := range ours {
			if _, err := sp.Say(ctx, r); err != nil {
				fmt.Printf("      the spine refused a reading %s: %v\n", thingOf(r), err)
				continue
			}
			said = append(said, r)
		}
		for _, r := range said {
			if err := store.Read(r); err != nil {
				fmt.Printf("      the store did not take %s: %v\n", thingOf(r), err)
			}
			names = append(names, readingLine(r))
		}
		if len(names) > 0 {
			fmt.Printf("\nWORLD %d readings: %s\n", len(names), clip(strings.Join(names, "; "), 600))
		}
		for _, rc := range outs {
			if rc.Outcome == contracts.Refused && rc.Refusal != nil {
				store.Refused(rc)
			} else if err := store.Receipt(rc); err != nil {
				fmt.Println("      the store did not take an outside receipt:", err)
			}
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
			id, err := mem.SettleFrom(v) // memory refuses the kinds it does not take
			if err != nil {
				fmt.Printf("MEMORY not a case (%s on %s %s): %v\n", v.On, v.Objective, v.Result, err)
			} else {
				fmt.Printf("MEMORY case %s kept: on %s, did %s: %s by %s\n", id, v.Objective, clip(v.Did, 80), v.Result, v.Check)
			}
		}
		for _, ev := range sp.Events() {
			route(ev)
		}
	}

	// What the runner does on a receipt of hers, before the store takes it:
	// a sense told receipts is told, and a run is said as a command.
	var heldNow string                // a hold waiting for the owner's word, if any
	var cancelItem context.CancelFunc // sets the item in hand down
	after := func(r keeper.Receipt) {
		if r.Outcome == string(contracts.Held) {
			args, _ := json.Marshal(r.Call.Args)
			why := ""
			if r.HeldWhy != "" {
				why = ", because " + r.HeldWhy
			}
			fmt.Printf("HELD  %s %s as %s%s: it waits for the owner's word\n", r.Call.Act, args, r.HeldAs, why)
			heldNow = r.HeldAs
			if cancelItem != nil {
				cancelItem() // nobody to give the word: the item is set down, held
			}
		}
	}

	// --- acts from outside: those left while she rested, then a socket ---
	doOutside := func(call contracts.Call, from string) contracts.Receipt {
		rc := sp.Act(ctx, call)
		fmt.Printf("\nOUTSIDE act %s %v (%s) -> %s %s\n", call.Act, call.Args, from, rc.Outcome, clip(rc.Said, 120))
		qmu.Lock()
		outside = append(outside, rc)
		qmu.Unlock()
		nudge()
		return rc
	}
	if c.Way != "" {
		// Her line to the Hive: tend is a plug on her spine (its first line
		// is its plug, then readings; her "wake" goes to it), and a call it
		// sends up the line is an act from outside, put through her gate and
		// answered with its one receipt.
		conn, err := net.Dial("unix", c.Way)
		if err != nil {
			return Fell, fmt.Errorf("tend's line: %w", err)
		}
		defer conn.Close()
		var wmu sync.Mutex
		w := writerFunc(func(b []byte) (int, error) { wmu.Lock(); defer wmu.Unlock(); return conn.Write(b) })
		plugSide, toPlug := io.Pipe()
		go func() {
			sc := bufio.NewScanner(conn)
			sc.Buffer(make([]byte, 64<<10), 16<<20)
			for sc.Scan() {
				if m, err := contracts.ParseMessage(sc.Bytes()); err == nil && m.Call != nil {
					go func(call contracts.Call) {
						rc := doOutside(call, "from outside, by tend's line")
						w.Write(contracts.Message{Receipt: &rc}.Line())
					}(*m.Call)
					continue
				}
				toPlug.Write(append(append([]byte{}, sc.Bytes()...), '\n'))
			}
			toPlug.Close()
		}()
		lp, err := sp.PlugLinesWith(ctx, plugSide, w, spine.LineOptions{Tap: func(m contracts.Message) {
			if m.Reading != nil {
				qmu.Lock()
				tapped = append(tapped, *m.Reading)
				qmu.Unlock()
				nudge()
			}
		}})
		if err != nil {
			return Fell, fmt.Errorf("plugging tend: %w", err)
		}
		fmt.Printf("== tend's line is up: %q plugged in\n", lp.Plug.Name)
	}

	// The door: the runner says a person's order as the happening her world
	// takes orders by, unless a body says it.
	doors := map[string]string{} // order id -> the door whose words asked
	if len(world.Orders) > 0 {
		claimed := false
		for _, p := range sp.Plugged() {
			for _, x := range p.Senses {
				claimed = claimed || x.Name == keeperOrder(world).Reading
			}
		}
		if !claimed {
			if err := sp.Plug(contracts.Plug{Name: "door", Kind: "lobe",
				Senses: []contracts.SenseDecl{{Name: keeperOrder(world).Reading, Kind: contracts.Happening}}}, nil); err != nil {
				return Fell, err
			}
		}
	}

	// --- the steward ---
	set := keeper.Defaults()
	set.Results, set.CallsAsText = c.Results, c.AsText
	mind := &keeper.Mind{Engine: traced{eng, c.Window},
		OnCall: func(r keeper.CallReport) {
			t.calls++
			t.read += r.Numbers.Prompt
			t.cached += r.Numbers.Cached
			t.made += r.Numbers.Completion
			t.took += r.Numbers.Took
			fmt.Printf("      tokens: %d read, %d from the cache, %d made, %s\n", r.Numbers.Prompt, r.Numbers.Cached, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond))
		},
		OnAway: func(a *engine.Away) { fmt.Println("      [fact] the mind is away:", a.Error()) }}
	if warden != nil && c.WardenModel {
		w, err := wire.LoadWarden(moduleRoot(bee.Dir), &keeper.One{Mind: mind, Slot: 1, Settings: set})
		if err != nil {
			return Fell, err
		}
		*warden = *w
	}
	var does []contracts.ActDecl
	onCard := map[string]bool{}
	for _, a := range card.Acts {
		onCard[a.Verb] = true
	}
	for _, p := range sp.Plugged() {
		for _, d := range p.Does {
			if onCard[d.Verb] {
				does = append(does, d)
			}
		}
	}
	sort.Slice(does, func(i, j int) bool { return does[i].Verb < does[j].Verb })
	lists := map[string]bool{}
	for _, d := range does {
		for _, x := range d.Args {
			if x.Kind == "list" {
				lists[d.Verb+"."+x.Name] = true
			}
		}
	}
	st := &keeper.Steward{Mind: mind,
		Agenda: agenda{Agenda: wire.Agenda{Store: store, Bee: bee.Name}, apply: apply},
		Hands: hands{sp: sp, t: t, lists: lists, after: after, owner: ownerAtTerminal(sp),
			becomes: func(r contracts.Reading) { qmu.Lock(); own = append(own, r); qmu.Unlock() },
			record:  func(s string) { mem.Record("spine", "receipt", s) },
			asked: func(goal string) string {
				for _, g := range store.Board().Goals {
					if g.ID == goal && g.Order != "" {
						return doors[g.Order]
					}
				}
				return ""
			}},
		Memory:    memory{wire.Memory{Mem: mem}, store},
		Acts:      wire.WorldActs(does, world),
		Settings:  set,
		Shelf:     &keeper.Shelf{Dir: filepath.Join(c.State, "kept")},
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
	if c.Window {
		windowOnce = true
	}
	var verbs []string
	for _, d := range does {
		verbs = append(verbs, d.Verb)
	}
	fmt.Printf("== offered to the mind: %s\n", strings.Join(verbs, " "))

	inbox := filepath.Join(c.State, "inbox")
	if ents, err := os.ReadDir(inbox); err == nil {
		for _, e := range ents {
			name := e.Name()
			if !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, ".receipt.json") {
				continue
			}
			b, err := os.ReadFile(filepath.Join(inbox, name))
			var call contracts.Call
			if err == nil {
				err = json.Unmarshal(b, &call)
			}
			if err != nil {
				fmt.Printf("== inbox %s: %v\n", name, err)
				continue
			}
			rc := doOutside(call, "left in her inbox while she rested")
			out, _ := json.MarshalIndent(rc, "", "  ")
			os.WriteFile(filepath.Join(inbox, strings.TrimSuffix(name, ".json")+".receipt.json"), out, 0o600)
			os.Remove(filepath.Join(inbox, name))
		}
	}
	// With no Hive (no -way), acts from outside come on a socket in her folder.
	sock := filepath.Join(c.State, "act.sock")
	var ln net.Listener
	if c.Way == "" {
		os.Remove(sock)
		ln, err = net.Listen("unix", sock)
		if err != nil {
			return Fell, fmt.Errorf("the socket for acts from outside: %w", err)
		}
		defer func() { ln.Close(); os.Remove(sock) }()
	}
	go func() {
		if ln == nil {
			return
		}
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func() {
				defer conn.Close()
				sc := bufio.NewScanner(conn)
				sc.Buffer(make([]byte, 64<<10), 4<<20)
				if !sc.Scan() {
					return
				}
				m, err := contracts.ParseMessage(sc.Bytes())
				if err != nil || m.Call == nil {
					conn.Write([]byte(`{"problem": {"about": "line", "why": "send one line: {\"call\": ...}"}}` + "\n"))
					return
				}
				rc := doOutside(*m.Call, "from outside, on her socket")
				conn.Write(contracts.Message{Receipt: &rc}.Line())
			}()
		}
	}()

	// --- what she was asked ---
	asked, by, door := c.Order, "keeper", "typed:keeper"
	if asked == "-" { // the keeper's words on standard input
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return Fell, fmt.Errorf("the keeper's words: %w", err)
		}
		asked = strings.TrimSpace(string(b))
	}
	rec := filepath.Join(c.State, "record.json") // tend's record of the flight
	if _, err := os.Stat(rec); err != nil {
		rec = filepath.Join(c.State, "flight.json") // its first name
	}
	if b, err := os.ReadFile(rec); err == nil {
		var rec struct{ Asked, By string }
		json.Unmarshal(b, &rec)
		if rec.Asked != "" {
			asked, by, door = rec.Asked, "tend", "tend"
			if rec.By != "" {
				by = rec.By // woken by another frame: her task is the one she was woken for
			}
		}
	}
	if asked != "" {
		known := false
		for _, o := range store.Board().Orders {
			known = known || o.Words == asked
		}
		if !known {
			who := by
			if by == "keeper" {
				who = "person"
			}
			mem.Record(who, "words", by+": "+asked)
			if len(world.Orders) > 0 {
				// Her world takes orders as a happening: the runner is the door
				// that says it, and the store raises the order from it.
				o := keeperOrder(world)
				r := contracts.Reading{Name: o.Reading, Kind: contracts.Happening, At: time.Now(),
					Says:  map[string]any{o.Words: asked, o.By: by},
					Known: contracts.Known{By: "door", How: contracts.Told, Route: door}}
				qmu.Lock()
				own = append(own, r)
				qmu.Unlock()
				fmt.Printf("== asked, by %s, through %s: said as %s\n", by, door, o.Reading)
			} else {
				id, err := store.Ordered(by, asked)
				if err != nil {
					return Fell, err
				}
				fmt.Printf("== asked, by %s: %q (order %s)\n", by, asked, id)
			}
		}
	}
	st.AskedFor = asked // the keeper's own words, laid for the warden as hers
	if warden != nil {
		warden.AskedFor = func(contracts.Call) string { return asked }
	}
	apply()
	for _, o := range store.Board().Orders {
		if o.Words == asked && asked != "" {
			doors[o.ID] = door
			mine = o.ID // her one task: the flight ends when it is over
		}
	}
	if len(card.Wakes) == 0 {
		// A card with no wake rules is woken by being started: tend's start,
		// or a rousing, is the event.
		fmt.Println("\nWAKE  her start: her card has no wake rules, so being flown is what wakes her")
		t.wakes++
		wakes++
	}

	// --- the run: on events only ---
	code := Landed
	for ctx.Err() == nil {
		apply()
		if mine != "" && orderOver(store, mine) {
			break
		}
		if wakes > 0 {
			wakes = 0
			work(ctx, st, c.Items, func() bool { return mine != "" && orderOver(store, mine) },
				func(cancel context.CancelFunc) { cancelItem = cancel })
			if heldNow != "" {
				fmt.Printf("== %s is held for the owner's word, and nobody is here to give it: she waits\n", heldNow)
				break
			}
			apply()
			if wakes == 0 {
				// She worked what woke her and nothing new woke her while she
				// did: what is still owed waits for an event, and she rests
				// (tend rouses her with it). A body's stream still open is no
				// reason to stay.
				break
			}
			continue
		}
		moversMu.Lock()
		m := movers
		moversMu.Unlock()
		if m == 0 {
			break // no body can move the world: what is owed waits for an event
		}
		select {
		case <-poke:
		case <-sp.Woken(): // an event is waiting
		case <-ctx.Done():
		}
	}
	apply()
	account(store, t)
	if mine != "" {
		e := store.Ended(mine)
		// Her task's end, for tend to say to her waker (over, why, order, state).
		if b, err := json.MarshalIndent(e, "", "  "); err == nil {
			os.WriteFile(filepath.Join(c.State, "ended.json"), append(b, '\n'), 0o644)
		}
		if e.Over {
			if e.State == "blocked" {
				fmt.Printf("== FELL (%d): her task %s is blocked: %s\n", Fell, mine, e.Why)
				return Fell, nil
			}
			fmt.Printf("== LANDED (%d): her task %s is over: %s\n", Landed, mine, e.Why)
			return Landed, nil
		}
	}
	if heldNow != "" {
		fmt.Printf("== RESTS (%d): %s waits in %s for the owner's word\n", Rests, heldNow, filepath.Join(c.State, "holds.jsonl"))
		return Rests, nil
	}
	if owed := owedNow(store); len(owed) > 0 {
		code = Rests
		fmt.Printf("== RESTS (%d): owed, and nothing can move it until an event: %s\n", Rests, strings.Join(owed, "; "))
	} else {
		fmt.Printf("== LANDED (%d): nothing is owed\n", Landed)
	}
	return code, nil
}

// orderOver says whether an order is done or blocked.
// keeperOrder is the order source the keeper's words are said as: the one
// her world reads from "keeper.order", or else her world's first.
func keeperOrder(w *cc.World) cc.OrderSource {
	for _, x := range w.Orders {
		if x.Reading == "keeper.order" {
			return x
		}
	}
	return w.Orders[0]
}

func orderOver(s *cc.Store, id string) bool { return s.Ended(id).Over }

// owedNow is what is still owed: an open order, or an objective or idle goal
// open and neither stalled nor dropped.
func owedNow(s *cc.Store) []string {
	b := s.Board()
	var out []string
	for _, o := range b.Orders {
		if o.State == "open" {
			out = append(out, "order "+o.ID)
		}
	}
	for _, g := range b.Goals {
		if (g.Tier == "objective" || g.Tier == "idle") && (g.Status == cc.Owed || g.Status == cc.Unchecked) && !g.Stalled && !g.Dropped {
			out = append(out, g.ID)
		}
	}
	return out
}

// ownerAtTerminal is the owner's word through the door "typed:keeper" when
// the person at a terminal started the run; nil when nobody is there.
func ownerAtTerminal(sp *spine.Spine) func(ctx context.Context, hold, what string) (contracts.Receipt, bool) {
	var tio syscall.Termios // a terminal answers TCGETS; /dev/null and pipes do not
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, os.Stdin.Fd(), syscall.TCGETS, uintptr(unsafe.Pointer(&tio))); e != 0 {
		return nil
	}
	in := bufio.NewReader(os.Stdin)
	return func(ctx context.Context, hold, what string) (contracts.Receipt, bool) {
		fmt.Printf("[held] %s (%s). Run it? [y/N] ", what, hold)
		line, _ := in.ReadString('\n')
		yes := strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
		rc, err := sp.WordThrough(ctx, hold, "typed:keeper", yes)
		if err != nil {
			fmt.Println("      the word was not taken:", err)
			return rc, false
		}
		return rc, true
	}
}

type writerFunc func([]byte) (int, error)

func (f writerFunc) Write(b []byte) (int, error) { return f(b) }

// moduleRoot is the folder above dir that holds go.mod.
func moduleRoot(dir string) string {
	d, _ := filepath.Abs(dir)
	for x := d; x != "/"; x = filepath.Dir(x) {
		if _, err := os.Stat(filepath.Join(x, "go.mod")); err == nil {
			return x
		}
	}
	return d
}
