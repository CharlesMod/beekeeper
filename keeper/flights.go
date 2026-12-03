package keeper

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

const (
	defaultBeesSockTimeout     = 5 * time.Second
	defaultBeesSockMaxReply    = 2 << 20
	maxRetainedTerminalFlights = 256
	maxFlightInstructions      = 64
	maxListedTerminalFlights   = 20
)

func isTerminalFlightState(state string) bool {
	return state == "over" || state == "stopped"
}

// FlightStatus is the truthful ledger status of one bee flight.
type FlightStatus struct {
	ID         string    `json:"id"`
	Bee        string    `json:"bee"`
	Role       string    `json:"role,omitempty"`
	State      string    `json:"state"` // asked, aloft, rests, held, over, stopped
	Summary    string    `json:"summary,omitempty"`
	StartedAt  time.Time `json:"started_at,omitzero"`
	LastUpdate time.Time `json:"last_update,omitzero"`
	Room       string    `json:"room,omitempty"`
}

// FlightController reads, redirects, and stops bee flights.
type FlightController interface {
	List(ctx context.Context) ([]FlightStatus, error)
	Steer(ctx context.Context, id, instruction string) (FlightStatus, error)
	Stop(ctx context.Context, id string) (FlightStatus, error)
}

// MemoryFlightController is a thread-safe in-memory FlightController for
// offline, embedded, and verification runs.
type MemoryFlightController struct {
	mu           sync.RWMutex
	flights      map[string]*FlightStatus
	instructions map[string][]string
}

// NewMemoryFlightController creates a MemoryFlightController pre-populated
// with any initial flights.
func NewMemoryFlightController(initial ...FlightStatus) *MemoryFlightController {
	c := &MemoryFlightController{
		flights:      map[string]*FlightStatus{},
		instructions: map[string][]string{},
	}
	for _, f := range initial {
		c.Upsert(f)
	}
	return c
}

// Upsert inserts or replaces a flight entry in the in-memory ledger.
func (c *MemoryFlightController) Upsert(f FlightStatus) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now().UTC()
	if f.StartedAt.IsZero() {
		f.StartedAt = now
	}
	if f.LastUpdate.IsZero() {
		f.LastUpdate = now
	}
	cp := f
	c.flights[f.ID] = &cp
	if isTerminalFlightState(cp.State) {
		c.pruneTerminalLocked()
	}
}

func (c *MemoryFlightController) pruneTerminalLocked() {
	var term []*FlightStatus
	for _, f := range c.flights {
		if isTerminalFlightState(f.State) {
			term = append(term, f)
		}
	}
	if len(term) <= maxRetainedTerminalFlights {
		return
	}
	sort.Slice(term, func(i, j int) bool {
		if term[i].LastUpdate.Equal(term[j].LastUpdate) {
			return term[i].ID < term[j].ID
		}
		return term[i].LastUpdate.Before(term[j].LastUpdate)
	})
	drop := len(term) - maxRetainedTerminalFlights
	for i := 0; i < drop; i++ {
		delete(c.flights, term[i].ID)
		delete(c.instructions, term[i].ID)
	}
}

// Instructions returns the steering instructions recorded for flight id.
func (c *MemoryFlightController) Instructions(id string) []string {
	c.mu.RLock()
	defer c.mu.RUnlock()
	return append([]string(nil), c.instructions[id]...)
}

// List returns all flights ordered deterministically by ID.
func (c *MemoryFlightController) List(ctx context.Context) ([]FlightStatus, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	c.mu.RLock()
	defer c.mu.RUnlock()
	out := make([]FlightStatus, 0, len(c.flights))
	for _, f := range c.flights {
		out = append(out, *f)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Steer redirects a live or resting flight with a new instruction.
func (c *MemoryFlightController) Steer(ctx context.Context, id, instruction string) (FlightStatus, error) {
	if err := ctx.Err(); err != nil {
		return FlightStatus{}, err
	}
	id = strings.TrimSpace(id)
	instruction = strings.TrimSpace(instruction)
	if id == "" || instruction == "" {
		return FlightStatus{}, errors.New("flight id and instruction are required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.flights[id]
	if !ok {
		return FlightStatus{}, fmt.Errorf("no flight %q", id)
	}
	if isTerminalFlightState(f.State) {
		return FlightStatus{}, fmt.Errorf("flight %s is already %s and cannot be steered", id, f.State)
	}
	f.Summary = instruction
	f.LastUpdate = time.Now().UTC()
	hist := append(c.instructions[id], instruction)
	if len(hist) > maxFlightInstructions {
		trimmed := make([]string, maxFlightInstructions)
		copy(trimmed, hist[len(hist)-maxFlightInstructions:])
		hist = trimmed
	}
	c.instructions[id] = hist
	return *f, nil
}

// Stop cancels a running or resting flight.
func (c *MemoryFlightController) Stop(ctx context.Context, id string) (FlightStatus, error) {
	if err := ctx.Err(); err != nil {
		return FlightStatus{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return FlightStatus{}, errors.New("flight id is required")
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	f, ok := c.flights[id]
	if !ok {
		return FlightStatus{}, fmt.Errorf("no flight %q", id)
	}
	f.State = "stopped"
	f.Summary = "stopped by keeper"
	f.LastUpdate = time.Now().UTC()
	res := *f
	c.pruneTerminalLocked()
	return res, nil
}

// BeesSockController talks Hive's JSON-lines protocol over <home>/bees.sock
// (matching hive/cmd/hive/bee.go: ls, order, land).
type BeesSockController struct {
	SocketPath    string
	Timeout       time.Duration
	MaxReplyBytes int
}

// NewBeesSockController returns a FlightController speaking to socketPath.
func NewBeesSockController(socketPath string) *BeesSockController {
	return &BeesSockController{SocketPath: socketPath}
}

type beesSockAsk struct {
	Do     string `json:"do"`
	Flight string `json:"flight,omitempty"`
	Asked  string `json:"asked,omitempty"`
}

type beesSockRecord struct {
	ID    string `json:"id"`
	Bee   string `json:"bee"`
	Role  string `json:"role"`
	Asked string `json:"asked"`
	State string `json:"state"`
	Says  string `json:"says"`
	Room  string `json:"room"`
}

type beesSockSaid struct {
	Refused string           `json:"refused,omitempty"`
	Flight  string           `json:"flight,omitempty"`
	Flights []beesSockRecord `json:"flights,omitempty"`
}

func (c *BeesSockController) call(ctx context.Context, req beesSockAsk) (beesSockSaid, error) {
	if strings.TrimSpace(c.SocketPath) == "" {
		return beesSockSaid{}, errors.New("bees.sock path is empty")
	}
	if err := ctx.Err(); err != nil {
		return beesSockSaid{}, err
	}
	timeout := c.Timeout
	if timeout <= 0 {
		timeout = defaultBeesSockTimeout
	}
	maxBytes := c.MaxReplyBytes
	if maxBytes <= 0 {
		maxBytes = defaultBeesSockMaxReply
	}
	callCtx := ctx
	var cancel context.CancelFunc
	if dl, ok := ctx.Deadline(); !ok || time.Until(dl) > timeout {
		callCtx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	var d net.Dialer
	conn, err := d.DialContext(callCtx, "unix", c.SocketPath)
	if err != nil {
		if ctx.Err() != nil {
			return beesSockSaid{}, ctx.Err()
		}
		if callCtx.Err() != nil {
			return beesSockSaid{}, callCtx.Err()
		}
		return beesSockSaid{}, fmt.Errorf("dial %s: %w", c.SocketPath, err)
	}
	defer conn.Close()
	if dl, ok := callCtx.Deadline(); ok {
		_ = conn.SetDeadline(dl)
	}
	stopClose := context.AfterFunc(callCtx, func() { _ = conn.Close() })
	defer stopClose()

	if err := json.NewEncoder(conn).Encode(req); err != nil {
		if ctx.Err() != nil {
			return beesSockSaid{}, ctx.Err()
		}
		if callCtx.Err() != nil {
			return beesSockSaid{}, callCtx.Err()
		}
		return beesSockSaid{}, err
	}
	initBuf := min(4096, maxBytes)
	sc := bufio.NewScanner(io.LimitReader(conn, int64(maxBytes)+1))
	sc.Buffer(make([]byte, initBuf), maxBytes)
	if !sc.Scan() {
		if ctx.Err() != nil {
			return beesSockSaid{}, ctx.Err()
		}
		if callCtx.Err() != nil {
			return beesSockSaid{}, callCtx.Err()
		}
		if err := sc.Err(); err != nil {
			return beesSockSaid{}, err
		}
		return beesSockSaid{}, errors.New("bees.sock closed without reply")
	}
	var said beesSockSaid
	if err := json.Unmarshal(sc.Bytes(), &said); err != nil {
		return beesSockSaid{}, err
	}
	if said.Refused != "" {
		return said, errors.New(said.Refused)
	}
	return said, nil
}

func (c *BeesSockController) lookup(ctx context.Context, id string) (FlightStatus, bool) {
	said, err := c.call(ctx, beesSockAsk{Do: "ls"})
	if err != nil {
		return FlightStatus{}, false
	}
	for _, r := range said.Flights {
		if r.ID == id {
			return recordToFlightStatus(r), true
		}
	}
	return FlightStatus{}, false
}

func recordToFlightStatus(r beesSockRecord) FlightStatus {
	summary := strings.TrimSpace(r.Asked)
	if r.Says != "" {
		if summary != "" {
			summary += " (" + r.Says + ")"
		} else {
			summary = r.Says
		}
	}
	return FlightStatus{
		ID:      r.ID,
		Bee:     r.Bee,
		Role:    r.Role,
		State:   r.State,
		Summary: summary,
		Room:    r.Room,
	}
}

// List queries "ls" over bees.sock.
func (c *BeesSockController) List(ctx context.Context) ([]FlightStatus, error) {
	said, err := c.call(ctx, beesSockAsk{Do: "ls"})
	if err != nil {
		return nil, err
	}
	out := make([]FlightStatus, 0, len(said.Flights))
	for _, r := range said.Flights {
		out = append(out, recordToFlightStatus(r))
	}
	sort.Slice(out, func(i, j int) bool { return out[i].ID < out[j].ID })
	return out, nil
}

// Steer sends "order" over bees.sock to redirect flight id.
func (c *BeesSockController) Steer(ctx context.Context, id, instruction string) (FlightStatus, error) {
	id = strings.TrimSpace(id)
	instruction = strings.TrimSpace(instruction)
	if id == "" || instruction == "" {
		return FlightStatus{}, errors.New("flight id and instruction are required")
	}
	if _, err := c.call(ctx, beesSockAsk{Do: "order", Flight: id, Asked: instruction}); err != nil {
		return FlightStatus{}, err
	}
	// Read back truthful ledger status if available.
	if f, ok := c.lookup(ctx, id); ok {
		return f, nil
	}
	return FlightStatus{ID: id, State: "aloft", Summary: instruction, LastUpdate: time.Now().UTC()}, nil
}

// Stop sends "land" over bees.sock to cancel flight id.
func (c *BeesSockController) Stop(ctx context.Context, id string) (FlightStatus, error) {
	id = strings.TrimSpace(id)
	if id == "" {
		return FlightStatus{}, errors.New("flight id is required")
	}
	if _, err := c.call(ctx, beesSockAsk{Do: "land", Flight: id}); err != nil {
		return FlightStatus{}, err
	}
	if f, ok := c.lookup(ctx, id); ok {
		return f, nil
	}
	return FlightStatus{ID: id, State: "stopped", Summary: "landed", LastUpdate: time.Now().UTC()}, nil
}

// FlightHandler exposes live Rocky hands (flights, flight_steer, flight_stop)
// backed by a FlightController. It implements keeper.Hands and can also be
// plugged directly onto a spine.Spine.
type FlightHandler struct {
	ctrl FlightController
}

// FlightHands returns live Rocky hands for truthful flight status, mid-flight
// steering, and mid-flight cancellation.
func FlightHands(ctrl FlightController) *FlightHandler {
	return &FlightHandler{ctrl: ctrl}
}

// Acts returns the keeper.Act definitions for flights, flight_steer, and flight_stop.
func (h *FlightHandler) Acts() []Act {
	return []Act{
		{
			Name:  "flights",
			Says:  "List active and recent bee flights from the truthful flight ledger (use when asked what you are working on).",
			Realm: "system",
			Reads: true,
		},
		{
			Name:   "flight_steer",
			Says:   "Redirect an in-flight or resting bee task with a new instruction.",
			Realm:  "system",
			Claims: []string{"redirected", "steered", "updated the flight"},
			Params: []Param{
				{Name: "id", Kind: "text", Says: "flight id to steer", Required: true, Aliases: []string{"flight"}},
				{Name: "instruction", Kind: "text", Says: "new instruction for the flight", Required: true, Aliases: []string{"asked", "order"}},
			},
		},
		{
			Name:   "flight_stop",
			Says:   "Stop and cancel an active or resting bee flight.",
			Realm:  "system",
			Claims: []string{"stopped", "canceled", "cancelled", "landed"},
			Params: []Param{
				{Name: "id", Kind: "text", Says: "flight id to stop", Required: true, Aliases: []string{"flight"}},
			},
		},
	}
}

// Act executes flights, flight_steer, or flight_stop and returns a truthful Receipt.
func (h *FlightHandler) Act(ctx context.Context, c Call) Receipt {
	now := time.Now().UTC()
	if h == nil || h.ctrl == nil {
		return Receipt{Call: c, Outcome: "failed", Said: "no flight controller configured", At: now}
	}
	switch c.Act {
	case "flights":
		list, err := h.ctrl.List(ctx)
		if err != nil {
			return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
		}
		if len(list) == 0 {
			return Receipt{
				Call:    c,
				Outcome: "ran",
				Said:    "No flights in the ledger.",
				Facts:   map[string]any{"count": 0, "flights": list},
				Settled: "receipt",
				At:      now,
			}
		}
		var active, terminal []FlightStatus
		for _, f := range list {
			if isTerminalFlightState(f.State) {
				terminal = append(terminal, f)
			} else {
				active = append(active, f)
			}
		}
		if len(terminal) > maxListedTerminalFlights {
			sort.Slice(terminal, func(i, j int) bool {
				if terminal[i].LastUpdate.Equal(terminal[j].LastUpdate) {
					return terminal[i].ID > terminal[j].ID
				}
				return terminal[i].LastUpdate.After(terminal[j].LastUpdate)
			})
			terminal = terminal[:maxListedTerminalFlights]
		}
		shown := make([]FlightStatus, 0, len(active)+len(terminal))
		shown = append(shown, active...)
		shown = append(shown, terminal...)
		sort.Slice(shown, func(i, j int) bool { return shown[i].ID < shown[j].ID })

		lines := make([]string, 0, len(shown))
		for _, f := range shown {
			line := fmt.Sprintf("%s (%s", f.ID, f.Bee)
			if f.Role != "" {
				line += "/" + f.Role
			}
			line += "): " + f.State
			if f.Room != "" {
				line += " in " + f.Room
			}
			if f.Summary != "" {
				line += " — " + f.Summary
			}
			lines = append(lines, line)
		}
		return Receipt{
			Call:    c,
			Outcome: "ran",
			Said:    strings.Join(lines, "\n"),
			Facts:   map[string]any{"count": len(shown), "total": len(list), "flights": shown},
			Settled: "receipt",
			At:      now,
		}

	case "flight_steer":
		id := stringArg(c.Args, "id", "flight")
		instr := stringArg(c.Args, "instruction", "asked", "order")
		if id == "" || instr == "" {
			return Receipt{
				Call:    c,
				Outcome: "refused",
				Refusal: &Refusal{Rule: "args", Why: "flight_steer requires id and instruction", Lifts: "provide id and instruction", Count: 1},
				At:      now,
			}
		}
		st, err := h.ctrl.Steer(ctx, id, instr)
		if err != nil {
			return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
		}
		return Receipt{
			Call:    c,
			Outcome: "ran",
			Said:    fmt.Sprintf("Redirected flight %s (%s): %s", st.ID, st.Bee, st.Summary),
			Facts:   map[string]any{"id": st.ID, "bee": st.Bee, "state": st.State, "summary": st.Summary, "flight": st},
			Settled: "receipt",
			At:      now,
		}

	case "flight_stop":
		id := stringArg(c.Args, "id", "flight")
		if id == "" {
			return Receipt{
				Call:    c,
				Outcome: "refused",
				Refusal: &Refusal{Rule: "args", Why: "flight_stop requires id", Lifts: "provide flight id", Count: 1},
				At:      now,
			}
		}
		st, err := h.ctrl.Stop(ctx, id)
		if err != nil {
			return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
		}
		return Receipt{
			Call:    c,
			Outcome: "ran",
			Said:    fmt.Sprintf("Stopped flight %s (%s): state is now %s", st.ID, st.Bee, st.State),
			Facts:   map[string]any{"id": st.ID, "bee": st.Bee, "state": st.State, "summary": st.Summary, "flight": st},
			Settled: "receipt",
			At:      now,
		}

	default:
		return Receipt{Call: c, Outcome: "not known", Said: "unknown flight act: " + c.Act, At: now}
	}
}

// Plug registers flights, flight_steer, and flight_stop on a spine.Spine.
func (h *FlightHandler) Plug(sp *spine.Spine) error {
	return sp.Plug(contracts.Plug{
		Name: "flights",
		Kind: "hand",
		Does: []contracts.ActDecl{
			{Verb: "flights", Realm: contracts.System, Reads: true, What: "list active and recent flights from the ledger", Undo: "read only"},
			{Verb: "flight_steer", Realm: contracts.System, What: "redirect an active or resting flight", Undo: "steer again or stop",
				Args: []contracts.ArgDecl{
					{Name: "id", Need: true, Means: "flight id", Aliases: []string{"flight"}},
					{Name: "instruction", Need: true, Means: "new instruction", Aliases: []string{"asked", "order"}},
				}},
			{Verb: "flight_stop", Realm: contracts.System, What: "stop a running or resting flight", Undo: "fly a new flight",
				Args: []contracts.ArgDecl{
					{Name: "id", Need: true, Means: "flight id", Aliases: []string{"flight"}},
				}},
		},
	}, spine.HandFunc(func(ctx context.Context, c contracts.Call) contracts.Receipt {
		r := h.Act(ctx, Call{ID: c.ID, Act: c.Act, Realm: string(c.Realm), Args: c.Args, Why: c.Why, Asked: c.Asked})
		out := contracts.Receipt{Call: c, Outcome: contracts.Outcome(r.Outcome), Said: r.Said, Facts: r.Facts, At: r.At}
		if r.Refusal != nil {
			out.Refusal = &contracts.Refusal{Rule: r.Refusal.Rule, Why: r.Refusal.Why, Lifts: r.Refusal.Lifts, Count: r.Refusal.Count}
		}
		return out
	}))
}

func stringArg(args map[string]any, keys ...string) string {
	for _, k := range keys {
		v, ok := args[k]
		if !ok || v == nil {
			continue
		}
		switch x := v.(type) {
		case string:
			if s := strings.TrimSpace(x); s != "" {
				return s
			}
		default:
			if s := strings.TrimSpace(fmt.Sprint(v)); s != "" && s != "<nil>" {
				return s
			}
		}
	}
	return ""
}
