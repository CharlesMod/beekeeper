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
	"crypto/ed25519"
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"net"
	"net/http"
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

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	"github.com/CharlesMod/bees/anatomy/ganglia"
	"github.com/CharlesMod/bees/anatomy/ganglia/named"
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
	Bee       string              `json:"bee,omitempty"`
	Role      string              `json:"role,omitempty"`
	Adapter   string              `json:"adapter,omitempty"`
	State     string              `json:"state,omitempty"`
	Grant     string              `json:"grant,omitempty"`
	Way       string              `json:"way,omitempty"`       // tend's socket: her line to the Hive
	Bodies    []string            `json:"body,omitempty"`      // more bodies, each a command line (for an adapter with no body.json)
	BodyArgs  map[string][]string `json:"body_args,omitempty"` // more arguments for an adapter's body, by adapter
	Bridge    string              `json:"bridge,omitempty"`
	Standin   string              `json:"standin,omitempty"`
	Engine     string              `json:"engine,omitempty"`
	Token      string              `json:"token,omitempty"`
	Model      string              `json:"model,omitempty"`
	DeepEngine string              `json:"deep_engine,omitempty"`
	DeepModel  string              `json:"deep_model,omitempty"`
	WardenRow string              `json:"warden_row,omitempty"`
	MemoryOff bool                `json:"memory_off,omitempty"`
	Idle      int                 `json:"idle,omitempty"`
	Ahead     bool                `json:"ahead,omitempty"`
	LeashSock string              `json:"leash_sock,omitempty"`
	LeashKey  string              `json:"leash_key,omitempty"`
	Order     string              `json:"order,omitempty"` // a person's order, given at the start
	Items     int                 `json:"items,omitempty"`
	Results   string              `json:"results,omitempty"`
	AsText    bool                `json:"calls_as_text,omitempty"`
	Window    bool                `json:"window,omitempty"`
	// Start names which of her bodies' starts to use (body.json "starts",
	// such as "replay"); "" is the live one.
	Start string `json:"start,omitempty"`
	// Cast is a folder of character cards a body writes, <safe name>.json
	// each: an item about one of them has that card's voice laid after the
	// kit. Default <state>/cast (read lazily as cards are written).
	Cast string `json:"cast,omitempty"`
	// Serve keeps her up for as long as her bodies are (a game's session):
	// nothing owed that can move is no end, only a wait for the next event.
	Serve bool `json:"serve,omitempty"`
	// StandInPhone gives her a stand-in fingerprint device, plainly marked
	// as one: a flight that scripts a fingerprint hold on purpose shows it
	// proved. Never a real phone, never on a real run.
	StandInPhone bool `json:"standin_phone,omitempty"`
	// KeeperKey is a file: the keeper's public key as tend hands it (leash's
	// FingerKey). It stands in place of the bee.json's keeper_key.
	KeeperKey string `json:"keeper_key,omitempty"`
	// OwnerKey is a file: the owner's order key, JSON {"key": base64
	// Ed25519 public key}. An order signed by it (record.json asked_sig)
	// comes through her owner's door.
	OwnerKey string `json:"owner_key,omitempty"`
}

type list []string

func (l *list) String() string     { return strings.Join(*l, " | ") }
func (l *list) Set(s string) error { *l = append(*l, s); return nil }

func main() {
	var c conf
	var bodies list
	var roles string
	fs := flag.CommandLine
	fs.StringVar(&c.Bee, "bee", "", "the bee's folder")
	fs.StringVar(&c.Role, "role", "", "which card (role) to run; default her first")
	fs.StringVar(&roles, "roles", "", "fly each of these roles (a,b,c, or all) as its own flight at once, state <state>/<role>, ending with the worst exit")
	fs.StringVar(&c.Adapter, "adapter", "", "which adapter's world to give centralComplex; default the first with one")
	fs.StringVar(&c.State, "state", "", "the flight's folder: all she keeps is under it (default ~/.local/share/beekeeper/bees/<bee>)")
	fs.StringVar(&c.State, "dir", "", "the same as -state")
	fs.StringVar(&c.Cast, "cast", "", "a folder of character cards (<name>.json) laid after the kit for an item about that character; default <state>/cast")
	fs.StringVar(&c.Grant, "grant", "", "the grant's file (leash's grant, or {acts, reach}): what she may do, kept to as well as her card")
	fs.StringVar(&c.Way, "way", "", "tend's socket: dialled, tend is plugged in on it, and a call it sends goes through her gate")
	fs.Var(&bodies, "body", "a body to start, as a command line speaking the spine's wire (may be given again)")
	fs.StringVar(&c.Bridge, "bridge", "", "passed to every body as RIMWORLD_BRIDGE_JSON, or as it is when NAME=VALUE")
	fs.StringVar(&c.Standin, "standin", "", "a stand-in engine answering from this script (no model); with -roles, a role takes X.<role>.json beside X.json when there is one")
	fs.StringVar(&c.Engine, "engine", "http://127.0.0.1:47480", "easyEngine base URL (when not -standin)")
	fs.StringVar(&c.Token, "token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token (when not -standin)")
	fs.StringVar(&c.Model, "model", "", "the one model she may use on the engine (asked as prefer and can_use); default whatever it gives")
	fs.StringVar(&c.DeepEngine, "deep-engine", "", "optional System 2 (deep) engine base URL for surprisal escalation and Dreamer; default routes over -engine with -deep-model")
	fs.StringVar(&c.DeepModel, "deep-model", keeper.DefaultDeepModel, "System 2 (deep) model/alias for code-gated surprisal escalation")
	fs.StringVar(&c.WardenRow, "warden-row", "", "ask the warden's rubric row NAME (warden/rubric/rows.json at the bee's module) of the real mind, case by case, and end")
	fs.Func("memory", "off: her memory recalls nothing in this flight (an on/off pair from one bee folder)", func(v string) error {
		c.MemoryOff = v == "off"
		return nil
	})
	fs.StringVar(&c.LeashSock, "leash-sock", "", "the frame's secrets socket, handed to her bodies as $LEASH_SOCK (never a secret)")
	fs.StringVar(&c.LeashKey, "leash-key", "", "her key (an Ed25519 seed file), handed to her bodies as $LEASH_KEY; her grant (-grant) as $LEASH_GRANT")
	fs.BoolVar(&c.Ahead, "ahead", true, "her conversation: begin her answer on the person's words so far (heard.partial, heard.likely); false: only on the final words, for comparison")
	fs.IntVar(&c.Idle, "idle", 12, "stop her (exit 1) after this many calls of her mind in a row with no act on the world; 0: never")
	fs.StringVar(&c.Order, "order", "", "a person's order, given to the store at the start")
	fs.IntVar(&c.Items, "items", 8, "items worked at most on one wake")
	fs.StringVar(&c.Results, "results", keeper.ResultsInUser, "how a tool's result is laid: user or tool")
	fs.BoolVar(&c.AsText, "calls-as-text", false, "with -results user, lay an earlier answer's calls as text, not native")
	fs.BoolVar(&c.StandInPhone, "standin-phone", false, "a stand-in fingerprint device (marked as one) proves fingerprint holds: for a scripted flight only")
	fs.StringVar(&c.KeeperKey, "keeper-key", "", "the keeper's public key as tend hands it (a file: JSON {kind,key}, or the key's SPKI DER as base64, hex or PEM); used in place of bee.json's keeper_key")
	fs.StringVar(&c.OwnerKey, "owner-key", "", "the owner's order key (a file: JSON {\"key\": base64 Ed25519}): an order tend hands on signed by it (record.json asked_sig) comes through her owner's door")
	fs.BoolVar(&c.Serve, "serve", false, "stay up while her bodies are, waiting on events (a game's session), instead of resting with 75")
	fs.StringVar(&c.Start, "start", "", "which start of her bodies' body.json (such as replay); default the live one")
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
			pick("cast", &c.Cast, f.Cast)
			pick("grant", &c.Grant, f.Grant)
			pick("way", &c.Way, f.Way)
			pick("bridge", &c.Bridge, f.Bridge)
			pick("standin", &c.Standin, f.Standin)
			pick("engine", &c.Engine, f.Engine)
			pick("token", &c.Token, f.Token)
			pick("model", &c.Model, f.Model)
			pick("deep-engine", &c.DeepEngine, f.DeepEngine)
			pick("deep-model", &c.DeepModel, f.DeepModel)
			pick("leash-sock", &c.LeashSock, f.LeashSock)
			pick("leash-key", &c.LeashKey, f.LeashKey)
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
			pick("start", &c.Start, f.Start)
			pick("keeper-key", &c.KeeperKey, f.KeeperKey)
			pick("owner-key", &c.OwnerKey, f.OwnerKey)
			c.Serve = c.Serve || f.Serve
			c.StandInPhone = c.StandInPhone || f.StandInPhone
			c.Window = c.Window || f.Window
		}
	}
	if c.Bee == "" {
		fmt.Fprintln(os.Stderr, "usage: beekeeper-run -bee DIR [-role R] [-state DIR] [-grant FILE] [-standin SCRIPT | -engine URL -token T]")
		os.Exit(2)
	}
	if roles != "" {
		os.Exit(flyRoles(c, roles, fs))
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
	// idle counts her mind's calls since an act last changed the world;
	// past the flight's -idle she is stopped (code's count, no clock).
	idle    int
	reads   map[string]bool // verbs that only read
	stopped string
	cancel  context.CancelFunc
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
		Acts       []string `json:"acts"`
		Reach      []string `json:"reach"`
		Strictness string   `json:"strictness,omitempty"`
	} `json:"links"`
	underTend bool // tend started her: the grant is never widened
	// Strictness, when set, is the gate's for this flight: no looser than
	// her card's (allowlist, held, warden, loosest first).
	Strictness string `json:"strictness,omitempty"`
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
	if len(card.Reach) == 0 && !g.underTend {
		// Flown by hand, the grant fills a card that reaches no folder.
		// Under tend the grant is taken as it is: an empty reach reaches
		// nothing.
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

func run(c conf) (code int, err error) {
	defer func() {
		// A fall says its reason on her log (standard output, which tend
		// keeps) and in ended.json, not only on standard error.
		if err != nil {
			fmt.Printf("== FELL (%d): %v\n", Fell, err)
			if c.State != "" {
				if b, e := json.MarshalIndent(map[string]any{"over": false, "state": "fell", "why": err.Error()}, "", "  "); e == nil {
					os.WriteFile(filepath.Join(c.State, "ended.json"), append(b, '\n'), 0o644)
				}
			}
		}
	}()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	ctx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	t := &tally{outcomes: map[string]int{}, reads: map[string]bool{}, cancel: cancelRun}
	defer func() { fmt.Println("\n" + t.totals()) }() // the flight's last line

	// --- the bee, as data ---
	bee, err := caste.Load(c.Bee)
	if err != nil {
		return Fell, fmt.Errorf("her folder: %w", err)
	}
	if c.WardenRow != "" {
		return wardenRow(ctx, c, bee.Name, moduleRoot(bee.Dir))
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
	if c.Cast == "" {
		c.Cast = filepath.Join(c.State, "cast")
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
		g.underTend = c.Way != ""
		if n := len(g.Links); n > 0 {
			g.Acts, g.Reach = g.Links[n-1].Acts, g.Links[n-1].Reach
			if g.Links[n-1].Strictness != "" {
				g.Strictness = g.Links[n-1].Strictness
			}
		}
		if g.Strictness != "" {
			want := spine.Card{Strictness: spine.Strictness(g.Strictness)}
			if want.Level() < card.Level() {
				return Fell, fmt.Errorf("her grant asks strictness %s, looser than her card's %s", g.Strictness, card.Strictness)
			}
			card.Strictness = want.Strictness
			fmt.Println("== grant: strictness", g.Strictness)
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
		var note string
		if warden, note, err = wire.LoadWarden(moduleRoot(bee.Dir), nil, nil); err != nil {
			return Fell, err
		}
		fmt.Println("== the warden:", note)
		port = warden
		fmt.Println("== the warden judges at her gate: her rules" + map[bool]string{true: ", and the model's answer", false: ""}[card.WardenModel])
	}
	var phone *spine.StandInPhone
	if c.KeeperKey != "" {
		if c.StandInPhone {
			return Fell, fmt.Errorf("-keeper-key and -standin-phone both name her fingerprint device")
		}
		k, err := loadKeeperKey(c.KeeperKey)
		if err != nil {
			return Fell, fmt.Errorf("keeper key: %w", err)
		}
		card.KeeperKey = k
		fmt.Printf("== the keeper's key in use: %s key from -keeper-key (not bee.json's keeper_key)\n", k.Kind)
	} else if card.KeeperKey != nil {
		fmt.Printf("== the keeper's key in use: %s key from bee.json's keeper_key\n", card.KeeperKey.Kind)
	}
	if c.OwnerKey != "" {
		b, err := os.ReadFile(c.OwnerKey)
		var f struct{ Key string }
		if err == nil {
			err = json.Unmarshal(b, &f)
		}
		k, err2 := base64.StdEncoding.DecodeString(f.Key)
		if err != nil || err2 != nil || len(k) != ed25519.PublicKeySize {
			return Fell, fmt.Errorf("owner key %s: not JSON {\"key\": base64 Ed25519 public key}", c.OwnerKey)
		}
		card.OwnerKey = ed25519.PublicKey(k)
		fmt.Println("== the owner's order key in use: an order signed by it comes through her owner's door")
	}
	// What the keeper approved beside her folder (named.json) is checked
	// against the key his approval was signed with: bee.json's, or tend's,
	// never the stand-in phone's fresh one.
	keyCard := card
	if c.StandInPhone {
		phone = spine.StandIn(&card) // a fresh stand-in key on her card, before her spine
		fmt.Println("== a STAND-IN fingerprint device proves her fingerprint holds: not a phone, never the keeper's")
	}
	sp := spine.New(&card, port, nil)
	sp.Own(bee.Dir) // her own folder: what she reads back from it is her own words
	// Her holds outlive a restart, in her flight's folder.
	if err := sp.KeepHolds(filepath.Join(c.State, "holds.jsonl")); err != nil {
		return Fell, fmt.Errorf("her holds: %w", err)
	}

	// --- what the world says, queued for the store at a step boundary ---
	const maxTappedReadings = 2048
	boundaryNames := map[string]bool{"event.new_day": true}
	for _, b := range world.Boundaries {
		if b.Reading != "" {
			boundaryNames[b.Reading] = true
		}
	}
	var qmu sync.Mutex
	var tapped []contracts.Reading  // said by the spine already (line plugs): for the store
	var own []contracts.Reading     // the runner's own readings and its senses': for the spine and the store
	var outside []contracts.Receipt // receipts of acts that came from outside
	pushTapped := func(r contracts.Reading) {
		qmu.Lock()
		if len(tapped) >= maxTappedReadings {
			// Compact while preserving chronological order and all boundary events.
			nonBoundary := 0
			for _, item := range tapped {
				if !boundaryNames[item.Name] {
					nonBoundary++
				}
			}
			targetDrop := len(tapped) - (maxTappedReadings*3/4 - 1)
			if nonBoundary == 0 {
				tapped = append([]contracts.Reading(nil), tapped[targetDrop:]...)
			} else {
				dropNon := targetDrop
				if dropNon > nonBoundary {
					dropNon = nonBoundary
				}
				kept := make([]contracts.Reading, 0, len(tapped)-dropNon+1)
				dropped := 0
				for _, item := range tapped {
					if !boundaryNames[item.Name] && dropped < dropNon {
						dropped++
						continue
					}
					kept = append(kept, item)
				}
				if len(kept) >= maxTappedReadings {
					kept = kept[len(kept)-(maxTappedReadings-1):]
				}
				tapped = kept
			}
		}
		tapped = append(tapped, r)
		qmu.Unlock()
	}
	poke := make(chan struct{}, 1)
	nudge := func() {
		select {
		case poke <- struct{}{}:
		default:
		}
	}

	// --- her bodies, each a process on the spine's wire ---
	// In her conversation, a body that hears (senses her persona arc's
	// reading, heard.words) gives turns: its tap hands each such reading on.
	heardName := "typed.words"
	if a := card.PersonaArcs; a != nil && a.On != "" {
		heardName = a.On
	}
	// Her words so far, as the ears hear them while the person still talks
	// (heard.partial beside heard.words): her answer is begun ahead on them.
	partialName := strings.TrimSuffix(heardName, ".words") + ".partial"
	likelyName := strings.TrimSuffix(heardName, ".words") + ".likely" // the ears: the turn is likely over here
	hq := newHearing()
	talking := role.Name == "conversation"
	var dreamMu sync.Mutex
	var dreamCancel context.CancelFunc
	var dreamPending bool
	var dreamRunning bool
	var dreamWg sync.WaitGroup
	var onDreamed func()
	cancelDream := func() {
		dreamMu.Lock()
		c := dreamCancel
		dreamMu.Unlock()
		if c != nil {
			c()
		}
	}
	markDreamPending := func() {
		dreamMu.Lock()
		dreamPending = true
		dreamMu.Unlock()
	}
	setOnDreamed := func(fn func()) {
		dreamMu.Lock()
		onDreamed = fn
		dreamMu.Unlock()
	}
	hq.setOnPush(cancelDream)
	var procs []*proc
	movers := 0 // bodies whose stream is open: the world can still move
	var moversMu sync.Mutex
	start := func(name string, argv []string, dir string, env []string) error {
		cmd := exec.CommandContext(ctx, argv[0], argv[1:]...)
		cmd.Dir, cmd.Stderr = dir, os.Stderr
		cmd.Env = append(bodyEnv(), env...)
		cmd.Env = append(cmd.Env, "BEE_ROLE="+role.Name, "BEE_STATE="+c.State, "BEE_CAST="+c.Cast)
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
		// A body that keeps a folder of hers (ganglia's -keep): what she
		// reads back from it is her own words.
		for i, a := range argv {
			if k, ok := strings.CutPrefix(a, "-keep="); ok {
				sp.Own(k)
			} else if a == "-keep" && i+1 < len(argv) {
				sp.Own(argv[i+1])
			}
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
				pushTapped(*m.Reading)
				if m.Reading.Name == "event.new_day" {
					markDreamPending()
					if talking {
						hq.poke()
					}
				}
				if talking {
					isSpeech := m.Reading.Name == heardName ||
						((m.Reading.Name == partialName || m.Reading.Name == likelyName) && partialName != heardName)
					isWho := m.Reading.Name == "seen.who" || m.Reading.Name == "heard.who" || m.Reading.Name == "heard.voice"
					if isSpeech || isWho {
						hq.push(*m.Reading, isSpeech)
					}
				}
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
		hears := false
		for _, x := range lp.Plug.Senses {
			hears = hears || talking && x.Name == heardName
		}
		if hears {
			hq.opened(1)
		}
		go func() {
			<-lp.Done
			moversMu.Lock()
			movers--
			moversMu.Unlock()
			if hears {
				hq.opened(-1)
			}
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
		body := a.Start(c.Start)
		if body == nil || len(c.Bodies) > 0 {
			continue // -body, when given, starts her bodies in place of body.json
		}
		fill := func(x string) string { // her flight's folder, and the bridge a game was started with
			return leashFill(c, strings.NewReplacer("$STATE", c.State, "$BRIDGE", c.Bridge).Replace(x))
		}
		var argv []string
		var dir string
		if body.Go != "" {
			// Prefer a prebuilt adapter binary deployed beside beekeeper-run or in
			// the bee's adapter directory so frames without a Go toolchain (or with
			// a different build-host GOROOT) run adapters reliably without compiling
			// at runtime. Fall back to building with a discovered Go toolchain only
			// when no prebuilt binary exists.
			bin := findPrebuiltBody(bee.Dir, a.Name, c.State)
			if bin == "" {
				bin = filepath.Join(c.State, "bin", a.Name+"-body")
				gobin := findGoToolchain()
				build := exec.CommandContext(ctx, gobin, "build", "-o", bin, body.Go)
				build.Dir, build.Stdout, build.Stderr, build.Env = bee.Dir, os.Stderr, os.Stderr, bodyEnv()
				if err := build.Run(); err != nil {
					return Fell, fmt.Errorf("building %s's body: %w", a.Name, err)
				}
			}
			argv, dir = []string{bin}, moduleRoot(bee.Dir)
		} else {
			argv, dir = append([]string{}, body.Run...), filepath.Join(bee.Dir, "adapters", a.Name)
		}
		for _, x := range body.Args {
			argv = append(argv, fill(x))
		}
		argv = append(argv, c.BodyArgs[a.Name]...)
		var env []string
		for k, v := range body.Env {
			env = append(env, k+"="+fill(v))
		}
		if err := start(a.Name+" body", argv, dir, env); err != nil {
			return Fell, err
		}
	}
	for i, b := range c.Bodies {
		argv := strings.Fields(b)
		for k := range argv {
			argv[k] = leashFill(c, argv[k])
		}
		if err := start(fmt.Sprintf("body %d", i+1), argv, "", nil); err != nil {
			return Fell, err
		}
	}

	// --- tend's line, before her memory: tend seals it ---
	var tend *tendLine // her line to tend, when tend started her
	var recID string   // her flight, as tend's record names it
	if c.Way != "" {
		// Her line to the Hive: tend is a plug on her spine (its first line
		// is its plug, then readings; her "wake" goes to it), and a call it
		// sends up the line is an act from outside, put through her gate and
		// answered with its one receipt.
		conn, err := net.Dial("unix", c.Way)
		if err != nil {
			return Fell, fmt.Errorf("tend's line: %w", err)
		}
		line := &tendLine{conn: conn, proved: make(chan contracts.Receipt, 8), done: make(chan struct{})}
		// Holds kept before a rest are provable again: tend names a hold by
		// its call's id, and KeepHolds has already put them back in the spine.
		if n := line.restore(sp.Waiting()); n > 0 {
			fmt.Printf("== %d kept hold(s) from holds.jsonl are provable through tend's line\n", n)
		}
		tend = line
		defer conn.Close()
		defer line.answered.Wait() // an outside act is answered before she ends
		// Calls up the line are the spine's to gate and answer (Calls): each
		// is from the door, and its one receipt goes back with its id.
		lp, err := sp.PlugLinesWith(ctx, line.up(ctx, sp), line, spine.LineOptions{Calls: true, Tap: func(m contracts.Message) {
			switch {
			case m.Reading != nil:
				pushTapped(*m.Reading)
				if m.Reading.Name == "event.new_day" {
					markDreamPending()
					if talking {
						hq.poke()
					}
				}
				nudge()
			case m.Call != nil:
				line.asked(m.Call.ID)
				fmt.Printf("\nOUTSIDE act %s %v, from %s by tend's line -> her gate\n", m.Call.Act, m.Call.Args, m.Call.From)
			}
		}})
		if err != nil {
			return Fell, fmt.Errorf("plugging tend: %w", err)
		}
		fmt.Printf("== tend's line is up: %q plugged in\n", lp.Plug.Name)
	}

	// (tend is nil with no line.)

	// --- ganglia's hands, under her flight's folder ---
	// A run becomes a "run" reading, once, by its receipt's Becomes, which
	// the hands say through the spine.
	// The narrow hands the keeper named: her folder's named.json and each
	// adapter's, each command its own verb.
	var cmds []named.Command
	for _, p := range append([]string{filepath.Join(bee.Dir, "named.json")}, adapterFiles(bee.Dir, "named.json")...) {
		if !fileThere(p) {
			continue
		}
		// Each file stands only under the keeper's approval, beside it and
		// checked with her card's key: a changed or unapproved one is refused,
		// and her other hands plug as ever.
		cs, err := named.LoadFor(p, &keyCard)
		if err != nil {
			fmt.Printf("== named commands refused: %v\n", err)
			continue
		}
		cmds = append(cmds, cs...)
		fmt.Printf("== named commands from %s (approved): %d\n", p, len(cs))
	}
	// A body may bring ganglia's hands itself (ganglia's Serve, plugged from
	// her body.json): then her hands are that body's, and the runner plugs
	// none of its own beside them (the spine lets one plug do a verb).
	doneBy := map[string]string{}
	for _, p := range sp.Plugged() {
		for _, d := range p.Does {
			doneBy[d.Verb] = p.Name
		}
	}
	var brought, missing []string
	for _, d := range ganglia.Docs {
		if by, ok := doneBy[d.Verb]; ok {
			brought = append(brought, d.Verb+" ("+by+")")
		} else {
			missing = append(missing, d.Verb)
		}
	}
	if len(brought) > 0 {
		fmt.Printf("== ganglia's hands come from her body: %s; the runner plugs none of its own\n", strings.Join(brought, ", "))
		if len(missing) > 0 {
			fmt.Printf("== not plugged, as her body brings none of them: %s\n", strings.Join(missing, " "))
		}
		if len(cmds) > 0 {
			fmt.Printf("== her %d named command(s) are not plugged: they go with the runner's own hands\n", len(cmds))
		}
	} else if err := wire.PlugHandsWith(sp, filepath.Join(c.State, "keep"), cmds...); err != nil {
		return Fell, fmt.Errorf("ganglia's hands: %w", err)
	}

	// --- centralComplex, with her world; mushroomBody ---
	store, err := cc.Open(filepath.Join(c.State, "store"), world, &role.Character)
	if err != nil {
		return Fell, err
	}
	defer store.Close()
	var mopt mb.Options
	if p := filepath.Join(bee.Dir, "memory.json"); fileThere(p) {
		if mopt, err = mb.ReadOptions(p); err != nil { // her own limits
			return Fell, fmt.Errorf("her memory's limits: %w", err)
		}
		fmt.Println("== her memory's limits:", p)
	}
	// Her memory is sealed by tend through a socket of its own in her folder
	// (host plumbing, no act of hers: neither her gate nor the spine's wire),
	// once tend's README says that socket's protocol. Until then, and with
	// no tend, it stays plain.
	if seal := sealSocket(c.State, mb.SealPlace(bee.Name)); seal != nil {
		mopt.Seal = seal
		fmt.Println("== her memory is sealed by tend, through her seal socket")
	} else {
		fmt.Println("== her memory is plain: no seal socket in her folder")
	}
	mem, err := mb.Open(filepath.Join(c.State, "memory"), mopt)
	if err != nil {
		return Fell, err
	}
	if c.MemoryOff {
		mem.SetOff(true) // recall hands back nothing; verdicts are still counted
		fmt.Println("== her memory is off (-memory off): recall hands back nothing")
	}
	defer mem.Close()
	// What an ended flight of hers left her, and what this one leaves.
	if f, err := os.Open(filepath.Join(c.State, "bequest.json")); err == nil {
		if err := mem.Inherit(f); err == nil {
			fmt.Println("== her memory takes in what her last flight left her")
		}
		f.Close()
	}
	defer func() {
		if f, err := os.Create(filepath.Join(c.State, "bequest.json")); err == nil {
			mem.Bequeath(f, filepath.Base(c.State))
			f.Close()
		}
	}()
	defer func() {
		// The count is what memory is judged on or off by: written to her
		// flight's folder at every end.
		f, err := os.Create(filepath.Join(c.State, "count.jsonl"))
		if err != nil {
			fmt.Println("== memory's count was not written:", err)
			return
		}
		mem.WriteCount(f)
		// the flight's mind, on the same file: one JSON line
		tb, _ := json.Marshal(map[string]any{"flight": map[string]any{"wakes": t.wakes, "calls": t.calls,
			"tokens_read": t.read, "cache_n": t.cached, "prompt_n": t.read - t.cached, "made": t.made,
			"on_the_mind_s": t.took.Seconds(), "memory_off": c.MemoryOff}})
		f.Write(append(tb, '\n'))
		f.Close()
		tally, rows := mem.Count()
		tb, _ = json.Marshal(tally)
		fmt.Printf("== memory's count (%d recall rows): %s\n", len(rows), tb)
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
		eng = mindClient(c)
	}
	// Two slots when the engine can give them: her steward keeps slot 0 and
	// her reader and warden slot 1, so neither lays over the other's
	// cached window; with one, all of hers share it.
	clientName := bee.Name
	if len(bee.Roles) > 1 && role.Name != "" {
		clientName = bee.Name + "/" + role.Name
	}
	prof := engine.Profile{Name: clientName, Slots: 2, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192}
	if c.Model != "" {
		prof.Prefer, prof.CanUse = []string{c.Model}, []string{c.Model}
	}
	share, err := eng.Attach(ctx, prof)
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Println("== [fact]", a.Error())
		} else {
			return Fell, fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Printf("== the engine gave a share: %d slot(s), context %d, model %s, pending %v, why: %q\n", share.Slots, share.Context, share.Model, share.Pending, share.Why)
	}
	oneSlot := 0 // her reader's and her warden's slot
	if share.Slots >= 2 {
		oneSlot = 1
	}

	// --- what happens when the world speaks ---
	defer func() {
		cancelDream()
		dreamWg.Wait()
	}()
	seenMoved := map[string]bool{}
	verdictSeq := 0
	stallSeq := 0
	var dreamOne *keeper.One
	maybeDream := func() {
		if mem == nil || dreamOne == nil || ctx.Err() != nil {
			return
		}
		dreamMu.Lock()
		if !dreamPending || dreamRunning {
			dreamMu.Unlock()
			return
		}
		if !mem.DreamOwed() {
			dreamPending = false
			dreamMu.Unlock()
			return
		}
		dctx, dcancel := context.WithCancel(ctx)
		dreamCancel = dcancel
		dreamRunning = true
		dreamWg.Add(1)
		one := dreamOne
		dreamMu.Unlock()

		go func() {
			defer dreamWg.Done()
			defer dcancel()
			askFn := keeper.DreamOneAsk(one)
			prevTo := 0
		dreamLoop:
			for dctx.Err() == nil && mem.DreamOwed() {
				res, err := keeper.RunDreamPass(dctx, mem, askFn)
				switch {
				case err != nil:
					fmt.Printf("MEMORY dreamer pass failed: %v\n", err)
					dreamMu.Lock()
					dreamCancel = nil
					dreamRunning = false
					dreamMu.Unlock()
					return
				case res.Yielded:
					fmt.Println("MEMORY dreamer pass yielded on keeper interruption; nothing half-written")
					dreamMu.Lock()
					dreamCancel = nil
					dreamRunning = false
					dreamMu.Unlock()
					return
				case res.Ran:
					fmt.Printf("MEMORY dreamer pass folded %d events: %d admitted, %d let go, day line #%d\n",
						res.Report.Read, len(res.Report.Admitted), len(res.Report.LetGo), res.Report.Day)
					dreamMu.Lock()
					cb := onDreamed
					dreamMu.Unlock()
					if cb != nil {
						cb()
					}
					if res.Report.To <= prevTo {
						break dreamLoop
					}
					prevTo = res.Report.To
				default:
					break dreamLoop
				}
			}
			dreamMu.Lock()
			dreamCancel = nil
			dreamRunning = false
			if dctx.Err() == nil && !mem.DreamOwed() {
				dreamPending = false
			}
			dreamMu.Unlock()
		}()
	}
	status := statuses(store)
	wakes := 0
	mine := "" // her one task, the order her flight ends with
	route := func(ev contracts.Event) {
		t.wakes++
		wakes++
		thing := thingOf(ev.Reading)
		laid := map[string]any{}
		for k, v := range ev.Reading.Says {
			if k != "printed" { // everything a command printed is for checks, never laid
				laid[k] = v
			}
		}
		says, _ := json.Marshal(laid)
		fmt.Printf("\nWAKE  %s (severity %d), on %s %s\n", ev.Rule, ev.Severity, thing, clip(string(says), 120))
		if len(ev.Leans) > 0 {
			// Her wake says what it leans on: an order it raises weighs so.
			fmt.Printf("      it leans on %s\n", strings.Join(ev.Leans, ", "))
		}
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
		words := fmt.Sprintf("%s: %s %s", ev.Rule, thing, clip(string(says), 200))
		id, err := wokenFor(store, ev, words)
		if err != nil {
			fmt.Println("      the store did not take it:", err)
			return
		}
		fmt.Printf("      no goal covers it: order %s\n", id)
		if mine == "" {
			mine = id // nobody asked at her start: this is her one task
		}
	}
	letGo := map[string]bool{}
	apply := func() {
		qmu.Lock()
		said, ours, outs := tapped, own, outside
		tapped, own, outside = nil, nil, nil
		qmu.Unlock()
		var names []string
		sawNewDay := false
		for _, r := range ours {
			if _, err := sp.Say(ctx, r); err != nil {
				fmt.Printf("      the spine refused a reading %s: %v\n", thingOf(r), err)
				continue
			}
			said = append(said, r)
		}
		for _, r := range said {
			if r.Name == "event.new_day" {
				sawNewDay = true
			}
			if err := store.Read(r); err != nil {
				fmt.Printf("      the store did not take %s: %v\n", thingOf(r), err)
			}
			// A person's words a body heard are an event of memory's, about
			// who said them (the id her ears give as "who"). The runner's own
			// door has recorded the keeper's already.
			// In her conversation the turn keeps them (talkMemory.Heard) and
			// partial/who frames must not pollute memory.
			skipTalkRecord := talking && (r.Name == heardName || r.Name == partialName || r.Name == likelyName ||
				r.Name == "heard.who" || r.Name == "heard.voice" || r.Name == "seen.who")
			if w, ok := r.Says["words"].(string); ok && w != "" && r.Known.By != "door" && !skipTalkRecord {
				var about []string
				for _, f := range []string{"who", "by"} {
					if who, ok := r.Says[f].(string); ok && who != "" && about == nil {
						about = []string{who}
					}
				}
				mem.RecordAbout(mb.ByPerson, "words", w, about)
			}
			names = append(names, readingLine(r))
		}
		// A task that is over lets go of its holds, so a later yes finds
		// nothing to run.
		// (By the order's end, never a goal's: a goal reads as over between
		// a judge's noes.)
		for _, g := range store.Board().Goals {
			if letGo[g.ID] || g.Order == "" || !store.Ended(g.Order).Over {
				continue
			}
			letGo[g.ID] = true
			for _, r := range sp.LetGo(g.ID) {
				fmt.Printf("      %s let go: %s\n", r.HeldAs, r.Refusal.Why)
			}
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
		// A stall goes to memory as a lesson; hidden checks are skipped.
		for _, s := range store.Stalls(stallSeq) {
			stallSeq = s.Seq
			if s.Hidden {
				continue
			}
			id, err := mem.LearnStall(s, "")
			if err != nil {
				fmt.Printf("MEMORY stall lesson not kept (%s): %v\n", s.Objective, err)
			} else {
				fmt.Printf("MEMORY lesson %s kept from stall on %s: %s\n", id, s.Objective, clip(s.Why, 100))
			}
		}
		for _, ev := range sp.Events() {
			route(ev)
		}
		// On a new-day boundary, mark Dreamer pending so it launches
		// asynchronously when idle without blocking any live turn.
		if sawNewDay {
			markDreamPending()
		}
	}

	// What the runner does on a receipt of hers, before the store takes it:
	// a sense told receipts is told, and a run is said as a command.
	var heldNow string                // a hold waiting for the owner's word, if any
	var cancelItem context.CancelFunc // sets the item in hand down
	lastMade := map[string]attempt{}  // order -> what her acts on it last made, for her judge
	after := func(r keeper.Receipt) {
		if r.Outcome == string(contracts.Ran) {
			for _, g := range store.Board().Goals {
				if g.ID == r.Call.Item && g.Order != "" {
					lastMade[g.Order] = attempt{said: r.Said, facts: r.Facts}
				}
			}
		}
		if r.Outcome == string(contracts.Held) {
			args, _ := json.Marshal(r.Call.Args)
			why := ""
			if r.HeldWhy != "" {
				why = ", because " + r.HeldWhy
			}
			fmt.Printf("HELD  %s %s as %s%s: it waits for the owner's word\n", r.Call.Act, args, r.HeldAs, why)
			if r.Declaration != nil {
				fmt.Print(indent(keeper.DeclarationLines(r.Declaration, "the keeper")))
				fmt.Println()
			}
			if tend != nil {
				// Up her line for the keeper; holds.jsonl keeps it past her end.
				tend.held(r, recID)
			}
			heldNow = r.HeldAs
			if cancelItem != nil {
				cancelItem() // nobody to give the word: the item is set down, held
			}
		}
	}

	// --- acts from outside: those left while she rested, then a socket ---
	doOutside := func(call contracts.Call, from string) contracts.Receipt {
		call.From = contracts.Door // an act from outside comes by the door
		rc := sp.Act(ctx, call)
		fmt.Printf("\nOUTSIDE act %s %v (%s) -> %s %s\n", call.Act, call.Args, from, rc.Outcome, clip(rc.Said, 120))
		qmu.Lock()
		outside = append(outside, rc)
		qmu.Unlock()
		nudge()
		return rc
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
			// keeper.acting too, said when a typed order comes, as the
			// conversation's keyboard says it: her reflex may answer it.
			senses := []contracts.SenseDecl{{Name: keeperOrder(world).Reading, Kind: contracts.Happening}}
			if role.Name != "conversation" { // the conversation's keyboard says it there
				senses = append(senses, contracts.SenseDecl{Name: "keeper.acting", Kind: contracts.Happening})
			}
			if err := sp.Plug(contracts.Plug{Name: "door", Kind: "lobe", Senses: senses}, nil); err != nil {
				return Fell, err
			}
		}
	}

	// What her caste names that nothing plugged in does or says: a flight
	// that would wait for it forever says so now.
	if verbs, readings := bee.Unmet(sp.Plugged()); len(verbs)+len(readings) > 0 {
		fmt.Printf("== nothing plugged in does %v or says %v: what waits on them waits for good\n", verbs, readings)
	}

	// --- the steward ---
	set := keeper.Defaults()
	set.Results, set.CallsAsText = c.Results, c.AsText
	mind := &keeper.Mind{Engine: traced{eng, c.Window},
		OnCall: func(r keeper.CallReport) {
			t.calls++
			t.idle++
			if c.Idle > 0 && t.idle >= c.Idle && t.stopped == "" {
				t.stopped = fmt.Sprintf("stopped: %d calls of her mind in a row and no act on the world (-idle %d)", t.idle, c.Idle)
				fmt.Println("== " + t.stopped)
				t.cancel()
			}
			t.read += r.Numbers.Prompt
			t.cached += r.Numbers.Cached
			t.made += r.Numbers.Completion
			t.took += r.Numbers.Took
			fmt.Printf("      tokens: cache_n %d, prompt_n %d (of %d read), %d made, %s%s\n", r.Numbers.Cached, r.Numbers.Prompt-r.Numbers.Cached, r.Numbers.Prompt, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond), firstWord(r.Numbers))
		},
		OnAway: func(a *engine.Away) { fmt.Println("      [fact] the mind is away:", a.Error()) }}
	if warden != nil && card.WardenModel {
		w, _, err := wire.LoadWarden(moduleRoot(bee.Dir), &keeper.One{Mind: mind, Slot: oneSlot, Settings: set}, nil)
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
				if d.Verb == "wake" {
					d = wakeWords(d, bee.Dir)
					fmt.Printf("== wake, as her mind reads it: %s\n", d.What)
				}
				does = append(does, d)
			}
		}
	}
	sort.Slice(does, func(i, j int) bool { return does[i].Verb < does[j].Verb })
	for _, d := range does {
		t.reads[d.Verb] = d.Reads
	}
	kinds := map[string]string{} // "verb.arg" -> list or map, the kinds keeper offers as text
	for _, d := range does {
		for _, x := range d.Args {
			if x.Kind == "list" || x.Kind == "map" {
				kinds[d.Verb+"."+x.Name] = x.Kind
			}
		}
	}
	// Her judges: asked through keeper.One about what code cannot check.
	judges := judgesOf(bee)
	for _, j := range judges {
		fmt.Printf("== her judge: %s\n", j.name)
	}
	var judgeNames []string
	for _, j := range judges {
		judgeNames = append(judgeNames, j.name)
	}
	judgeOne := &keeper.One{Mind: mind, Slot: oneSlot, Settings: set}
	cortex := card.EffectiveCortex()
	var deepEng engine.Engine
	if c.DeepEngine != "" {
		de := engine.NewEasy(c.DeepEngine, c.Token)
		de.Model = c.DeepModel
		deepEng = de
	} else if c.Standin == "" {
		deepEng = eng
	}
	escCfg := keeper.EscalateConfig{
		Enabled:        cortex.Default == spine.CortexFast && cortex.Escalate == spine.CortexDeep && deepEng != nil,
		DeepModel:      c.DeepModel,
		StallThreshold: cortex.StallThreshold,
		MaxPerItem:     2,
	}
	dreamMind := mind
	if c.DeepEngine != "" && deepEng != nil {
		dreamMind = &keeper.Mind{Engine: traced{deepEng, c.Window}, OnCall: mind.OnCall, OnAway: mind.OnAway}
	}
	dreamOne = keeper.NewDreamerOne(dreamMind, oneSlot, set, keeper.DreamDeepModel)
	dreamOne.ContextKey = "dreamer:" + bee.Name
	if escCfg.Enabled {
		fmt.Printf("== cortex: default=%s escalate=%s stall_threshold=%d deep_model=%s\n", cortex.Default, cortex.Escalate, escCfg.StallThreshold, escCfg.Normalized().DeepModel)
	}
	judgedOnce := map[string]bool{}
	// Her role's kit, read once: the files her card names, laid first in her window.
	kitText, err := keeper.LoadKit(bee.Dir, kitPaths(role))
	if err != nil {
		return Fell, fmt.Errorf("her kit: %w", err)
	}
	if kitText != "" {
		fmt.Printf("== her kit: %d bytes laid first in her window\n", len(kitText))
	}
	ctxKey := bee.Name + ":" + role.Name
	st := &keeper.Steward{Mind: mind, Judges: judgeNames, Kit: kitText, Cards: c.Cast,
		ContextKey: ctxKey, Escalate: escCfg, DeepEngine: deepEng,
		Agenda: agenda{Agenda: wire.Agenda{Store: store, Bee: bee.Name}, apply: apply},
		Hands: hands{sp: sp, t: t, kinds: kinds, after: after, owner: ownerAtTerminal(sp), phone: phone,
			becomes: func(r contracts.Reading) { qmu.Lock(); own = append(own, r); qmu.Unlock() },
			record:  func(by, what, words string) { mem.Record(by, what, words) },
			receipt: func(words string, rc contracts.Receipt) { mem.RecordReceipt(words, rc) },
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
		Checks:    wire.Checks(world),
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
	if role.Name == "conversation" {
		// A thread with a person: her words a turn at a time, through the
		// same hands and memory as her steward's.
		in := io.Reader(os.Stdin) // a turn a line; -order - is the same
		if c.Order == "-" {
			c.Order = ""
		}
		cv := &keeper.Conversation{Mind: mind, Hands: st.Hands, Memory: st.Memory, Acts: answering(st.Acts),
			Settings: set, Situation: st.Situation, Name: bee.Name + "/conversation",
			ContextKey: ctxKey, Escalate: escCfg, DeepEngine: deepEng,
			Door: "typed:keeper", Speaker: "keeper",
			// her wake phrases come off a spoken turn before it is laid or kept
			Wake: []string{"hey hive", "hey " + strings.ToLower(bee.Name)},
			// what stands in the house: tasks in the air, and acts held for the keeper
			Standing: func() []string {
				var out []string
				for _, o := range store.Board().Orders {
					if !store.Ended(o.ID).Over {
						out = append(out, fmt.Sprintf("a task in the air: %q, from %s (%s)", o.Words, o.By, o.State))
					}
				}
				for hold, call := range sp.Waiting() {
					out = append(out, fmt.Sprintf("held for the keeper's word: %s (%s)", call.Act, hold))
				}
				sort.Strings(out)
				return out
			}}
		if p := filepath.Join(bee.Dir, "persona.json"); bee.Persona != nil && fileThere(p) {
			// Her character card: her voice laid in the window, as keeper
			// lays it (name, description and anchor once; examples as manner;
			// the fitting register each turn).
			card, err := keeper.LoadCard(p, "")
			if err != nil {
				return Fell, fmt.Errorf("her card: %w", err)
			}
			cv.Card = card
			fmt.Println("== her card:", p)
		}
		aheadOn = c.Ahead
		return converse(ctx, cv, sp, &card, c.State, mem, c.Order, in, hq, func() []string {
			// Before each answer, what her bodies said so far goes to her
			// store, and its picture is what she sees now.
			apply()
			var pic []string
			for _, l := range store.Board().Picture {
				if !strings.Contains(l.Shown, ".organ/") { // her organs' own health is not the room
					pic = append(pic, l.Shown)
				}
			}
			return pic
		}, maybeDream, setOnDreamed)
	}
	if c.Window {
		windowOnce = true
	}
	var verbs []string
	for _, d := range does {
		verbs = append(verbs, d.Verb)
	}
	fmt.Printf("== offered to the mind: %s\n", strings.Join(verbs, " "))
	// Her store knows what she can do: a person's order owes no tell when
	// none of the world's tell acts is among these.
	if err := store.Offered(verbs); err != nil {
		fmt.Println("      the store:", err)
	}

	// Flown by hand, acts left while she rested wait in her inbox. Under
	// tend nothing is left there: an act for a resting bee rouses her and
	// comes up her line from the door.
	inbox := filepath.Join(c.State, "inbox")
	if ents, err := os.ReadDir(inbox); err == nil && c.Way == "" {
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
	var brief map[string]any // an order as a file: all its fields said by the keeper's door
	if strings.HasSuffix(asked, ".json") && fileThere(asked) {
		b, err := os.ReadFile(asked)
		if err != nil || json.Unmarshal(b, &brief) != nil {
			return Fell, fmt.Errorf("the keeper's order %s: not a JSON object", asked)
		}
		asked, _ = brief["words"].(string)
		fmt.Printf("== the keeper's order, as a file: %s\n", c.Order)
	}
	if asked == "-" { // the keeper's words on standard input
		b, err := io.ReadAll(os.Stdin)
		if err != nil {
			return Fell, fmt.Errorf("the keeper's words: %w", err)
		}
		asked = strings.TrimSpace(string(b))
	}
	// heard is the keeper's own words that woke her, when tend says so.
	heard := ""
	rec := filepath.Join(c.State, "record.json") // tend's record of the flight
	if _, err := os.Stat(rec); err != nil {
		rec = filepath.Join(c.State, "flight.json") // its first name
	}
	if b, err := os.ReadFile(rec); err == nil {
		var rec struct {
			ID, Asked, By string
			AskedSig      string `json:"asked_sig"`  // the owner's signature over the order (base64), when he signed it
			Objectives    any    `json:"objectives"` // the waker's objectives, when tend hands them on
			// Heard is the keeper's own words of the turn that woke her, and
			// HeardDoor the door they came through, both set by tend's code
			// from the waker's call (never from a model's argument) and only
			// when the waker's turn was the keeper's own, at the owner's door.
			Heard     string `json:"heard"`
			HeardDoor string `json:"heard_door"`
		}
		json.Unmarshal(b, &rec)
		recID = rec.ID
		if rec.Asked != "" {
			asked, by, door = rec.Asked, "tend", "tend"
			if rec.Objectives != nil && len(world.Orders) > 0 {
				if f := keeperOrder(world).Objectives; f != "" {
					if brief == nil {
						brief = map[string]any{}
					}
					brief[f] = objectivesOf(rec.Objectives) // her order comes with them: no model picks them
				}
			}
			if rec.By != "" {
				by = rec.By // woken by another frame: her task is the one she was woken for
			}
			if rec.AskedSig != "" {
				// Signed by the owner's order key: it comes through her owner's door,
				// not tend's, so it does not rest at the fingerprint tier.
				sig, err := base64.StdEncoding.DecodeString(rec.AskedSig)
				d := ""
				if err == nil {
					d, err = sp.OrderDoor(filepath.Base(c.State), rec.Asked, sig)
				}
				if err == nil {
					by, door = "keeper", d
					fmt.Printf("== the order is signed by the owner: it comes through %s\n", d)
				} else {
					fmt.Println("== the order's signature is not taken, so it comes through tend:", err)
				}
			}
			if rec.Heard != "" && rec.HeardDoor != "" && door == "tend" {
				// Woken on the keeper's own words at the owner's door (tend's
				// record says so, set by its code): her order comes through her
				// own owner rule's first door, as an order the keeper signed
				// does, so her reads and undoable acts run with receipts and
				// what cannot be undone still waits for the keeper's word.
				// The order's words stay the waker's; the keeper's are Heard.
				rule := card.Owner
				if rule == nil {
					rule = &spine.DefaultOwner
				}
				if len(rule.Doors) > 0 {
					by, door, heard = "keeper", rule.Doors[0], rec.Heard
					fmt.Printf("== woken on the keeper's own words (heard at %s): her order comes through %s\n", rec.HeardDoor, door)
				}
			}
		}
	}
	if asked != "" {
		known := false
		for _, o := range store.Board().Orders {
			known = known || o.Words == asked
		}
		if !known {
			// A person's words, word for word, about who said them.
			if heard != "" {
				mem.RecordAbout(mb.ByPerson, "words", heard, []string{"keeper"}) // the keeper's, not the waker's paraphrase
			}
			mem.RecordAbout(mb.ByPerson, "words", asked, []string{by})
			if len(world.Orders) > 0 {
				// Her world takes orders as a happening: the runner is the door
				// that says it, and the store raises the order from it.
				o := keeperOrder(world)
				r := contracts.Reading{Name: o.Reading, Kind: contracts.Happening, At: time.Now(),
					Says:  orderSays(brief, o.Words, asked, o.By, by),
					Known: contracts.Known{By: "door", How: contracts.Told, Route: door}}
				qmu.Lock()
				own = append(own, r)
				if door == "typed:keeper" && role.Name != "conversation" {
					own = append(own, contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening, At: time.Now(),
						Says: map[string]any{"act": "order"}, Known: contracts.Known{By: "door", How: contracts.Told, Route: door}})
				}
				qmu.Unlock()
				fmt.Printf("== asked, by %s, through %s: said as %s\n", by, door, o.Reading)
				if door == "typed:keeper" && role.Name != "conversation" {
					fmt.Println("      keeper.acting: a typed order came")
				}
			} else {
				id, err := store.Ordered(by, asked)
				if err != nil {
					return Fell, err
				}
				fmt.Printf("== asked, by %s: %q (order %s)\n", by, asked, id)
				// The order is the event: with no world reading for it, it
				// wakes her itself, a body plugged or not.
				t.wakes++
				wakes++
			}
		}
	}
	if asked != "" {
		// The keeper's own words in the task, all of them, laid for the
		// warden as hers (Sources.Words).
		st.Sources.Said(by, asked)
		st.AskedFor = st.Sources.Words(by, set.AskedForBytes)
		if heard != "" { // the warden reads what the keeper said, not what the waker made of it
			st.Sources.Said("keeper", heard)
			st.AskedFor = st.Sources.Words("keeper", set.AskedForBytes)
		}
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
	code = Landed
	for ctx.Err() == nil {
		apply()
		if mine != "" && orderOver(store, mine) && !c.Serve {
			break
		}
		if wakes > 0 {
			wakes = 0
			// -state/turn stands while she is working a wake: another flight on the
			// same engine can tell she is in a turn (fly-real.sh refuses then).
			turn := filepath.Join(c.State, "turn")
			_ = os.WriteFile(turn, []byte(fmt.Sprintf("%d\n", os.Getpid())), 0o644)
			_, bounded := work(ctx, st, c.Items, func() bool { return !c.Serve && mine != "" && orderOver(store, mine) },
				func(cancel context.CancelFunc) { cancelItem = cancel },
				func(it keeper.Item) bool {
					// once for each no: after a no and a mend, the store gives
					// the same goal to be judged again, and her reader is asked again
					key := fmt.Sprintf("%s#%d", it.Goal, mended[it.Goal])
					if judgedOnce[key] {
						return false
					}
					judgedOnce[key] = true
					judgeItem(ctx, judgeOne, judges, store, it, lastMade)
					apply()
					return true
				})
			_ = os.Remove(turn)
			if bounded {
				// the pass's item bound ended it with an item still ready: that
				// is the event, so she goes round again at once
				wakes++
			}
			if heldNow != "" && !c.Serve && tend != nil {
				// Under tend the keeper's answer comes up her line: she waits
				// for it (the event), takes its receipt, and works on.
				fmt.Printf("== %s is held for the owner's word: she waits on tend's line for it\n", heldNow)
				select {
				case rc, ok := <-tend.proved:
					if ok {
						if _, err := (wire.Agenda{Store: store, Bee: bee.Name}).Receipt(wire.FromReceipt(rc)); err != nil {
							fmt.Println("      the store:", err)
						}
						fmt.Printf("== %s answered through tend: %s; she works on\n", heldNow, rc.Outcome)
						heldNow = ""
						wakes++
						continue
					}
				case <-tend.done:
				case <-ctx.Done():
				}
			}
			if heldNow != "" && !c.Serve {
				fmt.Printf("== %s is held for the owner's word, and nobody is here to give it: she waits\n", heldNow)
				break
			}
			if heldNow != "" {
				// Serving: the hold waits for the owner's word; she waits for
				// the next event, and the session goes on.
				fmt.Printf("== %s waits for the owner's word; the session goes on\n", heldNow)
				heldNow, wakes = "", 0
			}
			apply()
			if wakes == 0 && !c.Serve {
				// She worked what woke her and nothing new woke her while she
				// did: what is still owed waits for an event, and she rests
				// (tend rouses her with it). A body's stream still open is no
				// reason to stay.
				break
			}
			if wakes > 0 {
				continue
			}
			// Serving: what is owed waits for the next event, here.
		}
		moversMu.Lock()
		m := movers
		moversMu.Unlock()
		if m == 0 {
			break // no body can move the world: what is owed waits for an event
		}
		maybeDream()
		select {
		case <-poke:
		case <-sp.Woken(): // an event is waiting
		case <-ctx.Done():
		}
	}
	apply()
	account(store, t)
	if t.stopped != "" {
		e := map[string]any{"over": true, "state": "blocked", "order": mine, "why": t.stopped}
		if b, err := json.MarshalIndent(e, "", "  "); err == nil {
			os.WriteFile(filepath.Join(c.State, "ended.json"), append(b, '\n'), 0o644)
		}
		fmt.Printf("== FELL (%d): %s\n", Fell, t.stopped)
		return Fell, nil
	}
	if mine != "" && orderOver(store, mine) {
		sp.OrderEnded(mine) // its counts per order are let go
	}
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
func ownerAtTerminal(sp *spine.Spine) func(ctx context.Context, hold, what, why string) (contracts.Receipt, bool) {
	fi, err := os.Stdin.Stat()
	if err != nil || fi.Mode()&os.ModeCharDevice == 0 {
		return nil
	}
	in := bufio.NewReader(os.Stdin)
	return func(ctx context.Context, hold, what, why string) (contracts.Receipt, bool) {
		fmt.Printf("[held] %s (%s): %s. Run it? [y/N] ", what, hold, why)
		line, _ := in.ReadString('\n')
		yes := strings.HasPrefix(strings.ToLower(strings.TrimSpace(line)), "y")
		// What she was shown is passed on: a yes is remembered only for
		// the reason she saw.
		rc, err := sp.WordThrough(ctx, hold, "typed:keeper", yes, why)
		if err != nil {
			fmt.Println("      the word was not taken:", err)
			return rc, false
		}
		return rc, true
	}
}

// moduleRoot is the folder above dir that holds go.mod.
// orderSays is what the keeper's order reading says: a brief's fields
// whole, with its words and who gave it.
func orderSays(brief map[string]any, wordsField, words, byField, by string) map[string]any {
	out := map[string]any{}
	for k, v := range brief {
		out[k] = v
	}
	out[wordsField], out[byField] = words, by
	return out
}

func fileThere(p string) bool { _, err := os.Stat(p); return err == nil }

func moduleRoot(dir string) string {
	d, _ := filepath.Abs(dir)
	for x := d; x != "/"; x = filepath.Dir(x) {
		if _, err := os.Stat(filepath.Join(x, "go.mod")); err == nil {
			return x
		}
	}
	return d
}

// bodyEnv is the runner's environment less the engine's token: a body has
// no business with the engine, and only the runner talks to it.
func bodyEnv() []string {
	var out []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "EASY_ENGINE_TOKEN=") {
			out = append(out, kv)
		}
	}
	return out
}

// findPrebuiltBody checks standard deployment locations for a prebuilt adapter
// body binary matching (bee, adapter) so runtime Go compilation is avoided on
// production frames.
func findPrebuiltBody(beeDir, adapter, stateDir string) string {
	beeName := filepath.Base(filepath.Clean(beeDir))
	var candidates []string
	if exe, err := os.Executable(); err == nil && exe != "" {
		exeDir := filepath.Dir(exe)
		candidates = append(candidates,
			filepath.Join(exeDir, "bee-body-"+beeName+"-"+adapter),
			filepath.Join(exeDir, "bee-bins", beeName+"-"+adapter),
		)
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, "hive03", "home", "bin", "bee-body-"+beeName+"-"+adapter),
			filepath.Join(home, "hive03", "share", "bee-bins", beeName+"-"+adapter),
		)
	}
	candidates = append(candidates,
		filepath.Join(beeDir, "adapters", adapter, adapter+"-body"),
		filepath.Join(stateDir, "bin", adapter+"-body"),
	)
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return ""
}

// findGoToolchain locates a working go binary on PATH or standard install
// prefixes before falling back to the build-host runtime.GOROOT().
func findGoToolchain() string {
	if p, err := exec.LookPath("go"); err == nil && p != "" {
		return p
	}
	var candidates []string
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		candidates = append(candidates,
			filepath.Join(home, "hive03", "go", "bin", "go"),
			filepath.Join(home, ".local", "go", "bin", "go"),
			filepath.Join(home, "go", "bin", "go"),
		)
	}
	candidates = append(candidates,
		"/usr/local/go/bin/go",
		"/opt/homebrew/bin/go",
		"/usr/bin/go",
		filepath.Join(runtime.GOROOT(), "bin", "go"),
	)
	for _, p := range candidates {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() && fi.Mode()&0o111 != 0 {
			return p
		}
	}
	return filepath.Join(runtime.GOROOT(), "bin", "go")
}

// objectivesOf reads a waker's objectives as her store takes them, each
// {says, check: {kind, args}}: an objective a mind wrote as one line,
// "says=..., check=name, params=a=x, b=y", is read into that form; one
// already in it is left as it is.
func objectivesOf(v any) any {
	var list []any
	switch x := v.(type) {
	case []any:
		list = x
	case []string:
		for _, s := range x {
			list = append(list, s)
		}
	case string:
		s := strings.TrimSpace(x)
		if s == "" {
			return nil
		}
		if strings.HasPrefix(s, "[") {
			var parsed []any
			if json.Unmarshal([]byte(s), &parsed) == nil {
				list = parsed
			} else {
				list = []any{s}
			}
		} else if strings.HasPrefix(s, "{") {
			var parsed map[string]any
			if json.Unmarshal([]byte(s), &parsed) == nil {
				list = []any{parsed}
			} else {
				list = []any{s}
			}
		} else {
			list = []any{s}
		}
	case map[string]any:
		list = []any{x}
	default:
		return v
	}
	out := make([]any, 0, len(list))
	for _, x := range list {
		line, ok := x.(string)
		if !ok {
			out = append(out, x)
			continue
		}
		g := map[string]any{"says": line}
		says, rest, _ := strings.Cut(line, ", check=")
		g["says"] = strings.TrimPrefix(strings.TrimSpace(says), "says=")
		if rest != "" {
			name, params, _ := strings.Cut(rest, ", params=")
			name, _, _ = strings.Cut(name, "(") // a name with its own signature
			args := map[string]string{}
			last := ""
			for _, part := range strings.Split(params, ",") {
				k, val, ok := strings.Cut(strings.TrimSpace(part), "=")
				if ok && !strings.Contains(strings.TrimSpace(k), " ") {
					last = strings.TrimSpace(k)
					args[last] = strings.TrimSpace(val)
				} else if last != "" {
					args[last] += "," + part
				}
			}
			g["check"] = map[string]any{"kind": strings.TrimSpace(name), "args": args}
		}
		out = append(out, g)
	}
	return out
}

// leashFill hands a body what it asks the frame's secrets socket with: the
// socket's path, her key and her grant (her card lists secret:NAME among her
// acts, and her grant carries it), never the secret itself. An argument
// "$LEASH_SOCK", "$LEASH_KEY" or "$LEASH_GRANT" in body.json or -body is
// filled; with none given, it is empty, and the body asks no secret.
func leashFill(c conf, x string) string {
	return strings.NewReplacer("$LEASH_SOCK", c.LeashSock, "$LEASH_KEY", c.LeashKey, "$LEASH_GRANT", c.Grant).Replace(x)
}

// adapterFiles is name in each of her adapters' folders, where it is.
func adapterFiles(dir, name string) []string {
	ps, _ := filepath.Glob(filepath.Join(dir, "adapters", "*", name))
	sort.Strings(ps)
	return ps
}

// answering is her conversation's acts: a copy of acts with her mouth's
// speak marked as answering the person by its words, so a turn she
// answers by speaking ends once it has run (keeper.Act.Answers).
func answering(acts []keeper.Act) []keeper.Act {
	out := append([]keeper.Act(nil), acts...)
	for i := range out {
		if out[i].Name == "speak" {
			out[i].Answers = "words"
		}
	}
	return out
}

// mindClient is her client of the engine. With FLY_TASK set (fly-real.sh
// exports it from the road's priority table), every call to the mind says
// X-Easy-Priority, so the engine answers the lowest task first.
func mindClient(c conf) *engine.Easy {
	e := engine.NewEasy(c.Engine, c.Token)
	if t := os.Getenv("FLY_TASK"); t != "" {
		e.Client.Transport = priority{task: t, next: http.DefaultTransport}
	}
	return e
}

type priority struct {
	task string
	next http.RoundTripper
}

func (p priority) RoundTrip(r *http.Request) (*http.Response, error) {
	r = r.Clone(r.Context())
	if r.Header.Get("X-Easy-Priority") == "" {
		r.Header.Set("X-Easy-Priority", p.task)
	}
	return p.next.RoundTrip(r)
}

// kitPaths is the files a role's card names as its kit, relative to the bee's
// folder (the caste loader has checked them).
func kitPaths(role caste.Role) []string {
	var out []string
	for _, k := range role.Kit {
		out = append(out, k.Path)
	}
	return out
}

// wokenFor raises the order a wake no goal covers, carrying the event's
// subject (who it is about) when the event has one and the store takes one.
// It reads the field by name, so it builds against a bees whose event or
// store has no subject yet and then makes the order as it always did.
func wokenFor(store *cc.Store, ev contracts.Event, words string) (string, error) {
	return store.WokenForSubject(ev.Rule, ev.Reading.Name, ev.Subject, words, ev.Leans...)
}

// firstWord is the call's first streamed word and the engine's reading of the
// prompt (its prompt_ms), as the trace's tokens line ends: what a person
// waits before the reply starts. Empty when the engine said neither.
func firstWord(n engine.Numbers) string {
	out := ""
	if n.First > 0 {
		out += ", first word " + n.First.Round(time.Millisecond).String()
	}
	if n.Reading > 0 {
		out += ", prompt read " + n.Reading.Round(time.Millisecond).String()
	}
	return out
}
