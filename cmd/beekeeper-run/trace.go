package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	"github.com/CharlesMod/beekeeper/wire"
)

// work takes items, at a step boundary each, and works each until code ends
// it, until the agenda has nothing to do, the mind is away, or the bound
// (bounded says an item is still ready when the bound ended the pass).
// mended counts, for each goal, the mend items she has taken: her judge is
// asked once for each, the store giving the same goal to be judged again.
var mended = map[string]int{}

func work(ctx context.Context, st *keeper.Steward, most int, over func() bool, hold func(context.CancelFunc), judged func(keeper.Item) bool) (still, bounded bool) {
	for n := 0; n < most && ctx.Err() == nil && !over(); n++ {
		it, err := st.Agenda.Next()
		if err != nil {
			fmt.Println("      the store:", err)
			return false, false
		}
		if it.Kind == "rest" {
			fmt.Printf("\nREST  %s: the mind is not asked\n", it.Says)
			return true, false
		}
		if it.Kind == "judge" {
			// An objective to be judged goes to her judge, not to the mind
			// that made what is judged. Asked once, and once again after each
			// mend: unchecked after it waits for an event.
			fmt.Printf("\nITEM  %s: %s, to be judged\n", it.ID, it.Says)
			if !judged(it) {
				return true, false
			}
			continue
		}
		if it.Kind == "mend" {
			mended[strings.TrimPrefix(it.ID, "mend-")]++
		}
		ictx, cancel := context.WithCancel(ctx)
		hold(cancel)
		end, err := st.WorkItem(ictx, it)
		setDown := ictx.Err() != nil && ctx.Err() == nil
		cancel()
		if setDown {
			fmt.Printf("ENDED %s after %d step(s): set down, an act of it is held for the owner's word\n", it.ID, end.Steps)
			return false, false
		}
		if err != nil {
			fmt.Println("      the steward:", err)
			return false, false
		}
		why := end.Status
		if why == "" && end.Away != nil {
			why = "the mind is away"
		}
		fmt.Printf("ENDED %s after %d step(s): %s\n", it.ID, end.Steps, why)
		if end.Away != nil {
			fmt.Println("      the mind is away; the next wake asks again")
			return true, false
		}
	}
	// The bound is a fairness bound for one pass, not a stop: an item still
	// ready after it is itself an event (nothing else wakes her for it), so
	// the caller goes round again at once.
	if ctx.Err() == nil && !over() {
		if n := st.Agenda.Peek(); n.ID != "" && n.Kind != "rest" {
			return false, true
		}
	}
	return false, false
}

// agenda is the store, saying what the world said before every step: a
// step boundary is where readings enter the board.
type agenda struct {
	wire.Agenda
	apply func()
}

// forChecks keeps, by call id, the facts of a receipt that are for the
// store's checks and never for a window: ganglia's "printed" (everything a
// command printed; "output" is what a mind sees) and the arguments as the
// gate took them ("args"). The hands take them out before the steward lays
// the receipt; the agenda puts them back for the store.
var forChecks = struct {
	sync.Mutex
	m map[string]map[string]any
}{m: map[string]map[string]any{}}

var checksOnly = []string{"printed", "args"}

func withhold(rc *contracts.Receipt) {
	kept := map[string]any{}
	facts := map[string]any{}
	for k, v := range rc.Facts {
		facts[k] = v
	}
	for _, k := range checksOnly {
		if v, ok := facts[k]; ok {
			kept[k] = v
			delete(facts, k)
		}
	}
	rc.Facts = facts
	if len(kept) > 0 {
		forChecks.Lock()
		forChecks.m[rc.Call.ID] = kept
		forChecks.Unlock()
	}
}

func (a agenda) Wake() (keeper.Board, error) { a.apply(); return a.Agenda.Wake() }
func (a agenda) Peek() keeper.Item           { a.apply(); return a.Agenda.Peek() }

// Receipt hands the store the receipt first, then what the world said after
// it, so the check runs on the next reading.
func (a agenda) Receipt(r keeper.Receipt) (*keeper.Refusal, error) {
	forChecks.Lock()
	kept := forChecks.m[r.Call.ID]
	delete(forChecks.m, r.Call.ID)
	forChecks.Unlock()
	if len(kept) > 0 {
		facts := map[string]any{}
		for k, v := range r.Facts {
			facts[k] = v
		}
		for k, v := range kept {
			facts[k] = v
		}
		r.Facts = facts
	}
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

func (m memory) situation() []keeper.Field {
	var f []keeper.Field
	for _, p := range m.store.Situation() {
		f = append(f, keeper.Field{Name: p.Name, Value: p.Value})
	}
	return f
}

func (m memory) Recall(_ []keeper.Field, objective string) []keeper.Recalled {
	rs := m.Memory.Recall(m.situation(), objective)
	for _, r := range rs {
		fmt.Printf("RECALL %s %s %s: %s\n", r.Kind, r.Origin, r.ID, clip(strings.ReplaceAll(r.Text, "\n", " "), 80))
	}
	return rs
}

// Note keeps a pad note under the same situation recall asks for, so it
// comes back.
func (m memory) Note(text string, _ []keeper.Field) (string, error) {
	return m.Memory.Note(text, m.situation())
}

// hands is the gate, telling each act and its receipt.
type hands struct {
	sp      *spine.Spine
	t       *tally
	kinds   map[string]string            // "verb.arg" declared a list or a map
	after   func(keeper.Receipt)         // what the runner does on a receipt, before the store takes it
	becomes func(contracts.Reading)      // a receipt that is also a reading: said after the store takes it
	record  func(by, what, words string) // an event to memory's record
	// receipt keeps an act's receipt in memory's record: words a fetch read
	// from outside are marked fetched (memory reads the declaration).
	receipt func(words string, rc contracts.Receipt)
	asked   func(goal string) string // the door whose words asked for the goal's order, if a person's
	owner   func(ctx context.Context, hold, what, why string) (contracts.Receipt, bool)
	phone   *spine.StandInPhone      // a stand-in fingerprint device, for a scripted flight
	source  func(item string) string // where the words of her item came from, as her store carries it // the owner at a terminal, if one is there
}

func (h hands) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	args, _ := json.Marshal(c.Args)
	ex := ""
	if c.Expect != nil {
		ex = fmt.Sprintf(", expecting %s %v", c.Expect.Kind, c.Expect.Args)
	}
	fmt.Printf("ACT   %s %s%s -> the gate\n", c.Act, args, ex)
	call := wire.ToCall(c)
	// An argument with no source is the model's (Call.Said), where nothing
	// more exact is known; keeper carries her store's sources itself.
	for k := range call.Args {
		if call.Sources[k] == "" {
			if call.Sources == nil {
				call.Sources = map[string]string{}
			}
			call.Sources[k] = "model"
		}
	}
	// Where the call's text came from is keeper's to say (keeper.Sources);
	// the door that asked is the order's this item serves, as the runner
	// knows it.
	if h.asked != nil {
		if d := h.asked(c.Item); d != "" {
			call.Asked = d
		}
	}
	for k, v := range call.Args {
		s, ok := v.(string)
		if !ok {
			continue
		}
		switch h.kinds[c.Act+"."+k] {
		case "list": // one line given for a list is its words
			call.Args[k] = strings.Fields(s)
		case "map": // a map given as JSON text, or as "name=value, name=value"
			m := map[string]any{}
			if json.Unmarshal([]byte(s), &m) == nil {
				call.Args[k] = m
				continue
			}
			for _, kv := range strings.FieldsFunc(s, func(r rune) bool { return r == ',' || r == ';' }) {
				if n, val, ok := strings.Cut(strings.TrimSpace(kv), "="); ok {
					val = strings.TrimSpace(val)
					if i, err := strconv.Atoi(val); err == nil {
						m[strings.TrimSpace(n)] = i
					} else {
						m[strings.TrimSpace(n)] = val
					}
				}
			}
			call.Args[k] = m
		}
	}
	rc := h.sp.Act(ctx, call)
	if rc.Outcome == contracts.Ran {
		// Every act's declaration, as the spine attaches it (a free act's too).
		if d := wire.Declaration(rc.Declaration, c.Why); d != nil {
			fmt.Print(indent(keeper.DeclarationLines(d, "the keeper")))
		}
	}
	if rc.Outcome == contracts.Ran && !h.t.reads[c.Act] {
		h.t.idle = 0 // an act on the world: she is not idle
	}
	if rc.Facts == nil {
		rc.Facts = map[string]any{}
	}
	if _, ok := rc.Facts["args"]; !ok && rc.Call.Args != nil {
		// The arguments as the gate and hand took them, so a logged
		// prediction settles on them, not on the mind's words.
		rc.Facts["args"] = rc.Call.Args
	}
	if rc.Outcome == contracts.Held && h.phone != nil && !wire.Declaration(rc.Declaration, c.Why).Typed() {
		fmt.Printf("      %s proved by the STAND-IN fingerprint device (marked; not the keeper's phone)\n", rc.HeldAs)
		rc = h.phone.Yes(ctx, h.sp, rc)
	} else if rc.Outcome == contracts.Held && h.owner != nil && !wire.Declaration(rc.Declaration, c.Why).Typed() {
		// A typed yes is never taken for this tier: it waits for the
		// keeper's fingerprint over its declaration.
		fmt.Printf("      %s waits for the keeper's fingerprint (tier %s): no typed yes is asked\n", rc.HeldAs, rc.Declaration.Needs)
	} else if rc.Outcome == contracts.Held && h.owner != nil {
		what := fmt.Sprintf("%s %s", c.Act, args)
		if d := wire.Declaration(rc.Declaration, c.Why); d != nil {
			what += "\n" + keeper.DeclarationLines(d, "the keeper") // shown whole, before her word
		}
		if w, ok := h.owner(ctx, rc.HeldAs, what, rc.HeldWhy); ok {
			rc = w
		}
	}
	withhold(&rc) // what is for checks only never reaches her window
	r := wire.FromReceipt(rc)
	if rc.Becomes != nil && h.becomes != nil {
		h.becomes(*rc.Becomes)
	}
	if h.record != nil {
		words := fmt.Sprintf("%s %s -> %s: %s", c.Act, args, r.Outcome, clip(r.Said, 200))
		if h.receipt != nil {
			h.receipt(words, rc)
		} else {
			h.record("spine", "receipt", words)
		}
		if c.Act == "speak" && r.Outcome == string(contracts.Ran) {
			// What she said aloud is her reply, as memory keeps it.
			for _, k := range []string{"text", "words"} {
				if w, ok := c.Args[k].(string); ok && w != "" {
					h.record(mb.ByMind, "said", w)
				}
			}
		}
	}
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
	if h.after != nil {
		h.after(r)
	}
	return r
}

var (
	windowOnce       bool
	lastWindowSystem string
)

// traced is the engine, telling what was asked and what was proposed.
type traced struct {
	engine.Engine
	window bool
}

// callsN numbers the requests kept under $BEEKEEPER_CALLS, one file each,
// to see what a window lays byte for byte.
var callsN int

func (e traced) Chat(ctx context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	if d := os.Getenv("BEEKEEPER_CALLS"); d != "" {
		callsN++
		if b, err := json.MarshalIndent(q, "", " "); err == nil {
			_ = os.MkdirAll(d, 0o755)
			_ = os.WriteFile(filepath.Join(d, fmt.Sprintf("%d-%03d.json", os.Getpid(), callsN)), b, 0o644)
		}
	}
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
			!strings.HasPrefix(l, "[beeKeeper] What your last") && !strings.HasSuffix(l, "):") { // an act's own header line, not a refusal whose valid checks are signatures
			told = append(told, l)
		}
	}
	fmt.Printf("ASKED %s\n", strings.TrimPrefix(asked, "[beeKeeper] "))
	for _, l := range told {
		fmt.Printf("      told: %s\n", clip(strings.TrimPrefix(l, "[beeKeeper] "), 300))
	}
	if e.window {
		sys := ""
		for _, m := range q.Messages {
			if m.Role == "system" {
				sys = m.Content
				break
			}
		}
		if windowOnce || (sys != "" && sys != lastWindowSystem) {
			windowOnce = false
			lastWindowSystem = sys
			for _, m := range q.Messages {
				fmt.Printf("      ---- %s ----\n%s\n", m.Role, indent(m.Content))
			}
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
	fmt.Println(t.totals())
}

// totals is the flight's count of the mind: cache_n is what the engine read
// from its cache, prompt_n what it read fresh.
func (t *tally) totals() string {
	pct := 0
	if t.read > 0 {
		pct = 100 * t.cached / t.read
	}
	return fmt.Sprintf("totals: %d wakes, %d calls, cache_n %d, prompt_n %d (%d%% of %d read from the cache), %d made, %s on the mind",
		t.wakes, t.calls, t.cached, t.read-t.cached, pct, t.read, t.made, t.took.Round(time.Millisecond))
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

// Look hands a look at pictures to the engine underneath, when it can look
// (Easy does, by its look route or one chat call with the pictures).
func (e traced) Look(ctx context.Context, q engine.Look) (engine.Reply, error) {
	lk, ok := e.Engine.(engine.Looker)
	if !ok {
		return engine.Reply{}, fmt.Errorf("this engine cannot look at pictures")
	}
	fmt.Printf("LOOK  %d picture(s): %s\n", len(q.Pictures), clip(strings.ReplaceAll(q.Question, "\n", " "), 160))
	return lk.Look(ctx, q)
}

var _ engine.Looker = traced{} // her eye looks through the trace
