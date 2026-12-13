package keeper

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/bees/anatomy/calyx"
)

// FocusManagerConfig wires a bee's Calyx focus pool to beeKeeper's Harness and
// engine routing.
type FocusManagerConfig struct {
	// Dir stores calyx.jsonl and per-focus SessionStores under traces/<id>/.
	// Empty runs in memory.
	Dir string
	// Bee is the owning bee/session name used to form stable ContextKeys.
	Bee string
	// LocalFrame is the host frame name for emitted FiredEvents.
	LocalFrame string
	// Band1 is the bee's shared immutable Band-1 prefix (preserved byte-for-byte
	// so focuses share KV prefix with the executive thread).
	Band1 string
	// Tools offered to focus harnesses (e.g. read_file, grep, find_files, web_search, web_fetch).
	Tools []engine.Tool
	// ExecTool executes one tool call inside a focus harness.
	ExecTool func(ctx context.Context, name, rawArgs string, readOnly bool) ToolResult
	// ReadOnly restricts focus tool execution to read-only tools when true.
	ReadOnly bool
	// EngineFor resolves the engine, model name, and context length for a focus
	// given its optional mind, optional frame, and stable ContextKey.
	EngineFor func(mind, frame, contextKey string) (eng engine.Engine, model string, ctxLen int)
	// OnEvent receives live worker status events as focuses start, bubble, and finish.
	OnEvent func(Event)
}

type activeFocusRun struct {
	id      string
	store   *SessionStore
	harness *Harness
	cancel  context.CancelFunc
	done    chan struct{}
	running bool
}

// FocusManager owns a bee's Calyx focus traces: running deep, eyes-close-to-the-tree
// child harnesses in parallel across free frames (falling back to KV parking when
// busy), bubbling distilled MBON summaries up to the executive thread, and routing
// downward steering deltas back into active or parked focuses without losing KV.
type FocusManager struct {
	cfg    FocusManagerConfig
	calyx  *calyx.Calyx
	events chan FiredEvent

	bgCtx    context.Context
	bgCancel context.CancelFunc

	mu   sync.Mutex
	runs map[string]*activeFocusRun
}

// NewFocusManager opens (or replays) the Calyx store in cfg.Dir and prepares
// the bee's focus pool.
func NewFocusManager(cfg FocusManagerConfig) (*FocusManager, error) {
	cx, err := calyx.Open(cfg.Dir)
	if err != nil {
		return nil, err
	}
	bgCtx, bgCancel := context.WithCancel(context.Background())
	return &FocusManager{
		cfg:      cfg,
		calyx:    cx,
		events:   make(chan FiredEvent, 32),
		bgCtx:    bgCtx,
		bgCancel: bgCancel,
		runs:     map[string]*activeFocusRun{},
	}, nil
}

// Calyx returns the underlying anatomy/calyx state store.
func (m *FocusManager) Calyx() *calyx.Calyx {
	if m == nil {
		return nil
	}
	return m.calyx
}

// Events returns the reactive channel of completion/blocker events emitted by
// focus traces for the executive thread.
func (m *FocusManager) Events() <-chan FiredEvent {
	if m == nil {
		return nil
	}
	return m.events
}

// Open creates a new eyes-close-to-the-tree focus trace and starts its
// background harness immediately.
func (m *FocusManager) Open(req calyx.OpenRequest) (*calyx.Focus, error) {
	if m == nil || m.calyx == nil {
		return nil, fmt.Errorf("focus manager unavailable")
	}
	if strings.TrimSpace(req.Bee) == "" {
		req.Bee = m.cfg.Bee
	}
	f, err := m.calyx.OpenFocus(req)
	if err != nil {
		return nil, err
	}
	prompt := buildFocusInitialPrompt(f)
	if err := m.launchTurn(f, prompt); err != nil {
		_ = m.calyx.Finish(f.ID, calyx.StateFailed, calyx.Bubble{Status: err.Error()})
		return nil, err
	}
	return f, nil
}

// Steer sends a downward course correction from the executive thread into focus
// id. If the focus is running, it nudges the active harness in place without
// losing its KV cache; if idle/parked, it wakes the focus on its existing
// SessionStore and ContextKey.
func (m *FocusManager) Steer(id, from, words string) error {
	if m == nil || m.calyx == nil {
		return fmt.Errorf("focus manager unavailable")
	}
	f, ok := m.calyx.Get(id)
	if !ok {
		return fmt.Errorf("unknown focus %q", id)
	}
	words = strings.TrimSpace(words)
	if words == "" {
		return fmt.Errorf("steering words are required")
	}
	if _, err := m.calyx.Steer(f.ID, from, words); err != nil {
		// Allow steering a recently finished focus by resuming its context cleanly.
		if f.State != calyx.StateDone && f.State != calyx.StateFailed {
			return err
		}
	}

	m.mu.Lock()
	run := m.runs[f.ID]
	isRunning := run != nil && run.running && run.harness != nil
	m.mu.Unlock()

	if isRunning {
		_ = m.calyx.DrainSteers(f.ID)
		run.harness.Nudge(fmt.Sprintf("[Executive steer from %s]: %s", focusNonEmpty(from, "executive"), words))
		return nil
	}
	_ = m.calyx.DrainSteers(f.ID)
	return m.launchTurn(f, fmt.Sprintf("[Executive follow-up from %s]: %s", focusNonEmpty(from, "executive"), words))
}

// Ask runs one synchronous interactive turn directly inside focus id's own
// eyes-close-to-the-tree SessionStore and ContextKey (used when zooming into a
// focus with `/focus <id>`), then bubbles the updated summary upward.
func (m *FocusManager) Ask(ctx context.Context, id, prompt string) (string, error) {
	if m == nil || m.calyx == nil {
		return "", fmt.Errorf("focus manager unavailable")
	}
	f, ok := m.calyx.Get(id)
	if !ok {
		return "", fmt.Errorf("unknown focus %q", id)
	}
	m.mu.Lock()
	if r := m.runs[f.ID]; r != nil && r.running {
		m.mu.Unlock()
		return "", fmt.Errorf("focus %s (%s) is currently running; steer it or wait for it to pause/finish before asking directly", f.Name, f.ID)
	}
	m.mu.Unlock()
	st, err := m.openFocusStore(f.ID)
	if err != nil {
		return "", err
	}
	h := m.newFocusHarness(f, st)
	reply, err := h.Turn(ctx, prompt)
	nums := h.LastNumbers()
	if nums.PromptTokens > 0 {
		_ = m.calyx.NoteKV(f.ID, kvLocFromState(nums.ContextState), firstNonEmpty(nums.Frame, firstNonEmpty(f.KVFrame, f.Frame)), nums.PromptTokens)
	}
	if err != nil {
		return reply, err
	}
	_ = m.calyx.UpdateBubble(f.ID, extractBubbleFromReply(reply, nil), f.Steps+1)
	return reply, nil
}

// Cancel stops one running focus (or "all" to stop every running focus).
func (m *FocusManager) Cancel(id string) error {
	if m == nil {
		return nil
	}
	m.mu.Lock()
	var targets []*activeFocusRun
	if strings.EqualFold(strings.TrimSpace(id), "all") {
		for _, r := range m.runs {
			if r.running {
				targets = append(targets, r)
			}
		}
	} else {
		key := id
		if f, ok := m.calyx.Get(id); ok {
			key = f.ID
		}
		if r := m.runs[key]; r != nil && r.running {
			targets = append(targets, r)
		}
	}
	m.mu.Unlock()
	if len(targets) == 0 && !strings.EqualFold(strings.TrimSpace(id), "all") {
		return fmt.Errorf("no running focus %q", id)
	}
	for _, r := range targets {
		if r.cancel != nil {
			r.cancel()
		}
	}
	return nil
}

// Close cancels all running focuses and waits briefly for clean exit.
func (m *FocusManager) Close() error {
	if m == nil {
		return nil
	}
	if m.bgCancel != nil {
		m.bgCancel()
	}
	m.mu.Lock()
	dones := make([]chan struct{}, 0, len(m.runs))
	for _, r := range m.runs {
		if r.done != nil {
			dones = append(dones, r.done)
		}
	}
	m.mu.Unlock()
	deadline := time.After(2 * time.Second)
	for _, ch := range dones {
		select {
		case <-ch:
		case <-deadline:
			return nil
		}
	}
	return nil
}

func (m *FocusManager) openFocusStore(id string) (*SessionStore, error) {
	if m.cfg.Dir == "" {
		return OpenSessionStore("")
	}
	return OpenSessionStore(filepath.Join(m.cfg.Dir, "traces", id))
}

func (m *FocusManager) newFocusHarness(f *calyx.Focus, st *SessionStore) *Harness {
	var (
		stepMu    sync.Mutex
		steps     = f.Steps
		artifacts []string
	)
	engFn := func() (engine.Engine, string, int) {
		if m.cfg.EngineFor != nil {
			return m.cfg.EngineFor(f.Mind, f.Frame, f.ContextKey)
		}
		return nil, f.Mind, 81920
	}
	execFn := func(ctx context.Context, name, rawArgs string, _ bool) ToolResult {
		if m.cfg.ExecTool == nil {
			return ToolResult{Output: "error: no tool executor configured"}
		}
		res := m.cfg.ExecTool(ctx, name, rawArgs, m.cfg.ReadOnly)
		stepMu.Lock()
		steps++
		curStep := steps
		if path := focusPathArg(rawArgs); path != "" {
			artifacts = appendUniqueStr(artifacts, path, 8)
		}
		artsCopy := append([]string(nil), artifacts...)
		stepMu.Unlock()

		// Periodically bubble live progress upward so executive queries ("how's progress?")
		// always have fresh status without interrupting the focus.
		status := fmt.Sprintf("step %d: %s", curStep, name)
		if path := focusPathArg(rawArgs); path != "" {
			status += " (" + path + ")"
		}
		_ = m.calyx.UpdateBubble(f.ID, calyx.Bubble{
			Status:    status,
			Artifacts: artsCopy,
		}, curStep)
		return res
	}

	return NewHarness(HarnessConfig{
		Store:              st,
		Band1:              m.cfg.Band1,
		Tools:              m.cfg.Tools,
		Engine:             engFn,
		ExecTool:           execFn,
		Label:              "calyx/" + f.ID,
		MaxSteps:           f.MaxSteps,
		DisableVerifyNudge: true,
		ContextKey:         f.ContextKey,
		OnEvent: func(ev Event) {
			if ev.Kind == "numbers" && ev.Numbers != nil {
				loc := kvLocFromState(ev.Numbers.ContextState)
				_ = m.calyx.NoteKV(f.ID, loc, firstNonEmpty(ev.Numbers.Frame, firstNonEmpty(f.KVFrame, f.Frame)), ev.Numbers.PromptTokens)
			}
		},
	})
}

func (m *FocusManager) launchTurn(f *calyx.Focus, prompt string) error {
	st, err := m.openFocusStore(f.ID)
	if err != nil {
		return err
	}
	h := m.newFocusHarness(f, st)
	ctx, cancel := context.WithTimeout(m.bgCtx, 15*time.Minute)
	run := &activeFocusRun{
		id:      f.ID,
		store:   st,
		harness: h,
		cancel:  cancel,
		done:    make(chan struct{}),
		running: true,
	}

	m.mu.Lock()
	if prev := m.runs[f.ID]; prev != nil && prev.running && prev.cancel != nil {
		prev.cancel()
	}
	m.runs[f.ID] = run
	m.mu.Unlock()

	m.emitWorker(WorkerStatus{
		ID:     f.ID,
		Label:  f.Name,
		Kind:   "focus",
		Mind:   focusNonEmpty(f.Mind, "auto"),
		State:  "running",
		Detail: firstLineClip(f.Goal, 70),
	})

	go func() {
		defer close(run.done)
		defer cancel()
		defer func() {
			m.mu.Lock()
			if m.runs[f.ID] == run {
				run.running = false
			}
			m.mu.Unlock()
		}()

		// Drain any steers queued right after Open.
		if steers := m.calyx.DrainSteers(f.ID); len(steers) > 0 {
			for _, s := range steers {
				prompt += "\n[Executive steer]: " + s.Words
			}
		}

		reply, rerr := h.Turn(ctx, prompt)
		nums := h.LastNumbers()
		if nums.PromptTokens > 0 {
			_ = m.calyx.NoteKV(f.ID, kvLocFromState(nums.ContextState), firstNonEmpty(nums.Frame, firstNonEmpty(f.KVFrame, f.Frame)), nums.PromptTokens)
		}

		cur, _ := m.calyx.Get(f.ID)
		var existingArts []string
		if cur != nil {
			existingArts = cur.Bubble.Artifacts
		}

		if rerr != nil {
			b := calyx.Bubble{
				Status:    "failed: " + rerr.Error(),
				Artifacts: existingArts,
				Blockers:  []string{rerr.Error()},
			}
			_ = m.calyx.Finish(f.ID, calyx.StateFailed, b)
			m.emitWorker(WorkerStatus{
				ID:     f.ID,
				Label:  f.Name,
				Kind:   "focus",
				Mind:   focusNonEmpty(f.Mind, "auto"),
				State:  "failed",
				Detail: firstLineClip(rerr.Error(), 70),
			})
			m.pushDoneEvent(f, calyx.StateFailed, reply, rerr)
			return
		}

		finalBubble := extractBubbleFromReply(reply, existingArts)
		_ = m.calyx.Finish(f.ID, calyx.StateDone, finalBubble)
		m.emitWorker(WorkerStatus{
			ID:     f.ID,
			Label:  f.Name,
			Kind:   "focus",
			Mind:   focusNonEmpty(f.Mind, "auto"),
			State:  "ok",
			Detail: firstLineClip(finalBubble.Status, 70),
		})
		m.pushDoneEvent(f, calyx.StateDone, reply, nil)
	}()
	return nil
}

func (m *FocusManager) emitWorker(ws WorkerStatus) {
	if m.cfg.OnEvent != nil {
		cp := ws
		m.cfg.OnEvent(Event{Kind: "worker", Worker: &cp})
	}
}

func kvLocFromState(state string) calyx.KVLocation {
	low := strings.ToLower(strings.TrimSpace(state))
	switch {
	case strings.Contains(low, "ram"), strings.Contains(low, "park"), strings.Contains(low, "swap"):
		return calyx.KVRAM
	default:
		return calyx.KVVRAM
	}
}

func (m *FocusManager) pushDoneEvent(f *calyx.Focus, st calyx.State, reply string, err error) {
	if m.events == nil {
		return
	}
	summary := fmt.Sprintf("focus %s (%s) %s", f.Name, f.ID, st)
	if err != nil {
		summary += ": " + firstLineClip(err.Error(), 80)
	} else if line := firstLineClip(reply, 80); line != "" {
		summary += " — " + line
	}
	detail := map[string]any{
		"focus_id":    f.ID,
		"name":        f.Name,
		"context_key": f.ContextKey,
		"state":       string(st),
		"findings":    m.calyx.ForLongTerm(f.ID),
		"reply":       clipFocusText(reply, 12000),
	}
	if err != nil {
		detail["error"] = err.Error()
	}
	ev := FiredEvent{
		SubscriptionID: "calyx-" + f.ID,
		Kind:           "calyx.done",
		Frame:          m.cfg.LocalFrame,
		At:             time.Now(),
		Summary:        summary,
		Detail:         detail,
		Prompt:         fmt.Sprintf("Focus trace %q (%s) finished. Integrate its distilled findings concisely for the keeper.", f.Name, f.ID),
	}
	select {
	case m.events <- ev:
	default:
	}
}

func buildFocusInitialPrompt(f *calyx.Focus) string {
	return fmt.Sprintf(
		"[Calyx Focus: %s (%s)]\n"+
			"You are an eyes-close-to-the-tree focus trace working on one bounded sub-problem.\n"+
			"Goal: %s\n\n"+
			"Work thoroughly with your tools (always pass narrow paths when searching), keep findings grounded in real file:line citations or fetched sources, and end with concise bullet points summarizing key verified findings.",
		f.Name, f.ID, f.Goal,
	)
}

func extractBubbleFromReply(reply string, artifacts []string) calyx.Bubble {
	reply = strings.TrimSpace(reply)
	b := calyx.Bubble{
		Status:    firstLineClip(reply, 180),
		Artifacts: artifacts,
	}
	for _, rawLine := range strings.Split(reply, "\n") {
		line := strings.TrimSpace(rawLine)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "- ") || strings.HasPrefix(line, "* ") {
			item := strings.TrimSpace(line[2:])
			if item == "" {
				continue
			}
			b.Findings = append(b.Findings, calyx.Finding{
				Text:     item,
				Verified: strings.Contains(item, ":") || strings.Contains(item, "http"),
			})
			if len(b.Findings) >= 6 {
				break
			}
		}
	}
	if len(b.Findings) == 0 && reply != "" {
		b.Findings = []calyx.Finding{{Text: firstLineClip(reply, 220), Verified: true}}
	}
	return b
}

func focusPathArg(rawArgs string) string {
	for _, key := range []string{`"path":"`, `"dir":"`, `"url":"`} {
		if idx := strings.Index(rawArgs, key); idx >= 0 {
			rest := rawArgs[idx+len(key):]
			if end := strings.IndexByte(rest, '"'); end > 0 {
				return rest[:end]
			}
		}
	}
	return ""
}

func appendUniqueStr(dst []string, v string, limit int) []string {
	for _, x := range dst {
		if x == v {
			return dst
		}
	}
	if len(dst) >= limit {
		return dst
	}
	return append(dst, v)
}

func focusNonEmpty(v, def string) string {
	if strings.TrimSpace(v) != "" {
		return strings.TrimSpace(v)
	}
	return def
}

func firstNonEmpty(a, b string) string {
	if strings.TrimSpace(a) != "" {
		return strings.TrimSpace(a)
	}
	return strings.TrimSpace(b)
}

func clipFocusText(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	return s[:maxBytes] + "\n... (clipped)"
}
