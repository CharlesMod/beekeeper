package keeper

import (
	"context"
	"crypto/sha1"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/bees/anatomy/calyx"
)

// CheckReceipt records a ground-truth verification run (exit code from code,
// never from the model).
type CheckReceipt struct {
	Command  string
	ExitCode int
	Passed   bool
	Output   string
	At       time.Time
}

// WorkerStatus tracks one active or finished parallel worker / bee task.
type WorkerStatus struct {
	ID     string `json:"id"`
	Label  string `json:"label"`
	Kind   string `json:"kind"` // "worker" or "bee"
	Mind   string `json:"mind"`
	State  string `json:"state"` // "running", "ok", "failed"
	Detail string `json:"detail,omitempty"`
}

// ToolResult is returned to the harness loop and UI from executing one tool call.
type ToolResult struct {
	Output string
	Diff   string // non-empty for file edits / writes
	Check  *CheckReceipt
	Denied bool
}

// TurnNumbers reports live KV-cache and throughput telemetry for a turn.
type TurnNumbers struct {
	Model         string        `json:"model"`
	PromptTokens  int           `json:"prompt_tokens"`
	CachedTokens  int           `json:"cached_tokens"`
	GenTokens     int           `json:"gen_tokens"`
	ContextLength int           `json:"context_length"`
	ContextState  string        `json:"context_state,omitempty"`
	Frame         string        `json:"frame,omitempty"`
	Took          time.Duration `json:"took"`
}

// Event is emitted live by a Harness to any TUI, phone, or script listener.
type Event struct {
	Kind       string        `json:"kind"` // "delta", "tool_call", "tool_result", "diff", "worker", "numbers", "warning", "fact", "sub_fired"
	Text       string        `json:"text,omitempty"`
	Tool       string        `json:"tool,omitempty"`
	Args       string        `json:"args,omitempty"`
	Diff       string        `json:"diff,omitempty"`
	Worker     *WorkerStatus `json:"worker,omitempty"`
	Numbers    *TurnNumbers  `json:"numbers,omitempty"`
	FiredEvent *FiredEvent   `json:"fired_event,omitempty"`
}

// ApproveFunc asks the caller/keeper inline whether a mutating action may run.
type ApproveFunc func(action, why string) bool

// HarnessConfig configures a unified beeKeeper interactive tool-calling Harness.
type HarnessConfig struct {
	// Store persists the branching conversation tree (tree.jsonl) and undo checkpoints.
	Store *SessionStore
	// Band1 is the immutable Band-1 system prompt kept byte-identical for KV-cache hits.
	Band1 string
	// Tools are the native tool declarations offered in Band 1.
	Tools []engine.Tool
	// ReadOnlyTools are offered to read-only parallel workers.
	ReadOnlyTools []engine.Tool
	// Engine returns the active engine, model label, and context window size for each step.
	Engine func() (eng engine.Engine, model string, ctxLen int)
	// ExecTool runs one tool call and returns its receipt.
	ExecTool func(ctx context.Context, name, rawArgs string, readOnly bool) ToolResult
	// PreprocessPrompt optionally transforms user input before appending (e.g. @file expansion).
	PreprocessPrompt func(prompt string) string
	// ClaimsCheck reports whether assistant text claims verification passed.
	// Defaults to ClaimsTestsPassed when nil.
	ClaimsCheck func(text string) bool
	// Compactor optionally offloads context compaction across ready GPU-backed Hive frames.
	Compactor *FleetCompactor
	// Label prefixes harness warnings/nudges (defaults to "beeKeeper").
	Label string
	// OnEvent receives live streaming, tool, diff, worker, and telemetry events.
	OnEvent func(Event)
	// MaxSteps caps tool iterations per user turn (default 40).
	MaxSteps int
	// MaxGenTokens caps cumulative completion tokens across a Turn (0 = unlimited).
	// Enables frame-speed-independent compute budgets across heterogeneous GPUs.
	MaxGenTokens int
	// MaxUncachedPromptTokens caps cumulative uncached prompt tokens across a Turn (0 = unlimited).
	// Charges KV-cache-busting harnesses for real prefill compute while rewarding cached prefixes.
	MaxUncachedPromptTokens int
	// FindSiblingTests optionally maps edited source file paths (e.g. src/host/setup.py)
	// to matching sibling test files in the repo (e.g. tests/test_setup.py) so the
	// anti-overfit gate can catch unverified sibling test modules before completion.
	FindSiblingTests func(editedFiles []string) []string
	// DisableVerifyNudge disables the post-edit verification continuation nudge.
	DisableVerifyNudge bool
	// ContextKey optionally tags all LLM calls from this Harness with a stable
	// KV-cache affinity and parking key (X-Context-Key / X-Hive-Session).
	ContextKey string
	// Calyx optionally attaches the bee's parallel focus traces so active/unseen
	// MBON bubbles are automatically surfaced in Band 3 without altering Band 1.
	Calyx *calyx.Calyx
	// GoalAnchor optionally returns an excerpt of the workspace's active long-term
	// goal/state document (e.g. STATE.md, PLAN.md, GOAL.md) used to re-anchor the
	// model automatically if it falls into a local repetition loop.
	GoalAnchor func() string
	// Todos optionally attaches a persistent per-session TodoStore so active
	// items survive compaction and automatically enrich loop re-anchoring.
	Todos *TodoStore
	// ReasoningEffort sets the default reasoning_effort ("auto", "off", "low",
	// "medium", "high") forwarded on every Harness LLM request when non-empty.
	// In "auto" mode, routine turns run with thinking off (matching minimal-token
	// shell agents) and automatically escalate to "medium" when a check fails,
	// shell attempts repeatedly fail, or loop/stall guards fire.
	ReasoningEffort string
	// ReasoningEffortFunc optionally resolves the live reasoning effort dynamically
	// before each step (e.g. when the user runs /effort mid-session). Takes
	// precedence over ReasoningEffort when non-nil.
	ReasoningEffortFunc func() string
	// AdaptiveMinEffort sets the baseline reasoning effort for routine turns in
	// "auto" mode (default "" -> "off"). Compact/fast models (e.g. 4B-9B) can
	// set "low" so every turn gets a brief synthesis thought without preserving
	// past thinking across turns, while still escalating to "medium" on failures.
	AdaptiveMinEffort string
	// AdaptiveMinEffortFunc optionally resolves AdaptiveMinEffort dynamically
	// before each step (e.g. when switching models mid-session).
	AdaptiveMinEffortFunc func() string
	// PreserveThinking enables KV-cache-preserving multi-turn thinking retention
	// (chat_template_kwargs.preserve_thinking=true + storing Reasoning on tool-call
	// assistant nodes). Leave false when an outer engine wrapper manages thinking.
	PreserveThinking bool
	// Escalate configures code-gated System 1 -> System 2 surprisal escalation.
	Escalate EscalateConfig
	// DeepEngine optionally returns the System 2 ("deep") engine and model name
	// for bounded deliberation steps. When nil and Escalate.Enabled is true,
	// escalation routes through Engine() with Model=Escalate.DeepModel and an
	// isolated ContextKey.
	DeepEngine func() (eng engine.Engine, model string)
	// OnEscalate, if set, is notified after each System 2 deliberation call.
	OnEscalate func(EscalationEvent)
}

// Harness is beeKeeper's unified 3-band KV-cache-preserving interactive agent
// runtime: branching SessionStore, Arm-D structural loop breaking (progress-exempt
// repeat collapse + 1-turn tool schema withholding + period-2 alternation guard),
// post-edit verification guard, premature zero-tool exit guard, unbacked-claim
// verification, 60% pre-warm + 80% cross-frame GPU auto-compaction, and
// read-only parallel worker execution.
type Harness struct {
	cfg   HarnessConfig
	label string

	mu       sync.Mutex
	lastNums TurnNumbers

	nudgeMu sync.Mutex
	nudges  []string
	nudgeCh chan struct{}
}

// NewHarness initializes a Harness with an immutable Band-1 prefix.
func NewHarness(cfg HarnessConfig) *Harness {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 40
	}
	if cfg.ClaimsCheck == nil {
		cfg.ClaimsCheck = ClaimsTestsPassed
	}
	label := strings.TrimSpace(cfg.Label)
	if label == "" {
		label = "beeKeeper"
	}
	return &Harness{
		cfg:     cfg,
		label:   label,
		nudgeCh: make(chan struct{}, 1),
	}
}

// Nudge queues a live user steering message into an active (or upcoming) turn.
// If the model is currently thinking or streaming a step, that step is
// interrupted cleanly and re-prompted with the nudge without cancelling the turn.
// If a tool is executing, the nudge is injected right after the tool results.
func (h *Harness) Nudge(text string) {
	text = strings.TrimSpace(text)
	if text == "" {
		return
	}
	h.nudgeMu.Lock()
	h.nudges = append(h.nudges, text)
	h.nudgeMu.Unlock()
	if h.nudgeCh != nil {
		select {
		case h.nudgeCh <- struct{}{}:
		default:
		}
	}
}

// PendingNudges reports how many live user nudges are currently queued.
func (h *Harness) PendingNudges() int {
	h.nudgeMu.Lock()
	defer h.nudgeMu.Unlock()
	return len(h.nudges)
}

func (h *Harness) drainNudges() []string {
	h.nudgeMu.Lock()
	if len(h.nudges) == 0 {
		h.nudgeMu.Unlock()
		return nil
	}
	out := append([]string(nil), h.nudges...)
	h.nudges = nil
	h.nudgeMu.Unlock()
	if h.nudgeCh != nil {
		select {
		case <-h.nudgeCh:
		default:
		}
	}
	return out
}

func (h *Harness) injectNudges(nudges []string) error {
	if len(nudges) == 0 {
		return nil
	}
	joined := strings.Join(nudges, "\n")
	expanded := joined
	if h.cfg.PreprocessPrompt != nil {
		expanded = h.cfg.PreprocessPrompt(joined)
	}
	h.Emit(Event{Kind: "nudge", Text: joined})
	if st := h.Store(); st != nil {
		_, err := st.Append(TreeNode{
			Role:    "user",
			Content: expanded,
		})
		return err
	}
	return nil
}

// Band1 returns the immutable Band-1 system prompt.
func (h *Harness) Band1() string { return h.cfg.Band1 }

// SetStore swaps the active SessionStore (used when resuming a past session).
func (h *Harness) SetStore(s *SessionStore) {
	h.mu.Lock()
	h.cfg.Store = s
	h.mu.Unlock()
}

// SetContextKey updates the KV-cache affinity and parking key used on LLM calls
// (must be updated when resuming or switching sessions).
func (h *Harness) SetContextKey(key string) {
	h.mu.Lock()
	h.cfg.ContextKey = strings.TrimSpace(key)
	h.mu.Unlock()
}

// SetCalyx swaps the active Calyx parallel focus trace store.
func (h *Harness) SetCalyx(cx *calyx.Calyx) {
	h.mu.Lock()
	h.cfg.Calyx = cx
	h.mu.Unlock()
}

// Store returns the active SessionStore.
func (h *Harness) Store() *SessionStore {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.cfg.Store
}

// LastNumbers returns the most recent turn's token and cache telemetry.
func (h *Harness) LastNumbers() TurnNumbers {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.lastNums
}

// Emit forwards an Event to the configured OnEvent listener.
func (h *Harness) Emit(ev Event) {
	if h.cfg.OnEvent != nil {
		h.cfg.OnEvent(ev)
	}
}

// EmitWorker emits a worker status update event.
func (h *Harness) EmitWorker(ws WorkerStatus) {
	cp := ws
	h.Emit(Event{Kind: "worker", Worker: &cp})
}

// Compact summarizes older turns on the active branch without altering Band 1.
func (h *Harness) Compact() string {
	return h.CompactWithContext(context.Background())
}

// CompactWithContext summarizes older turns on the active branch, preferring
// ready GPU-backed Hive frames via FleetCompactor when configured and available,
// and falling back cleanly to local extractive compaction.
func (h *Harness) CompactWithContext(ctx context.Context) string {
	if h.cfg.Store == nil {
		return ""
	}
	todoBlock := ""
	if h.cfg.Todos != nil {
		todoBlock = h.cfg.Todos.CompactionBlock()
	}
	appendTodos := func(summary string) string {
		if todoBlock == "" || summary == "" || strings.Contains(summary, todoCompactionHeader) {
			return summary
		}
		return strings.TrimSpace(summary) + "\n\n" + todoBlock
	}
	if h.cfg.Compactor != nil {
		nodes := h.cfg.Store.Path()
		userMsgs := h.cfg.Store.RootUserMessages()
		cctx, cancel := context.WithTimeout(ctx, 30*time.Second)
		var askIndices []int
		var wg sync.WaitGroup
		if len(userMsgs) >= 2 {
			wg.Add(1)
			go func() {
				defer wg.Done()
				askIndices, _ = h.cfg.Compactor.IdentifyAskIndices(cctx, userMsgs)
			}()
		}
		summary, via, err := h.cfg.Compactor.CompactNodesWithDraft(cctx, nodes)
		wg.Wait()
		cancel()
		if err == nil && summary != "" {
			saved := h.cfg.Store.CompactWithSummaryAndAsk(appendTodos(summary), askIndices)
			if via != "" {
				h.Emit(Event{Kind: "fact", Text: "compacted via " + via + ": " + firstLineClip(saved, 80)})
			}
			return saved
		}
	}
	local := h.cfg.Store.Compact()
	if todoBlock != "" && local != "" && !strings.Contains(local, todoCompactionHeader) {
		return h.cfg.Store.CompactWithSummary(appendTodos(local))
	}
	return local
}

// HandleEvent wakes the Harness on a fired event subscription, presenting
// verified event facts cleanly in Band 3 without invalidating Band 1 KV cache.
func (h *Harness) HandleEvent(ctx context.Context, ev FiredEvent) (string, error) {
	cp := ev
	h.Emit(Event{
		Kind:       "sub_fired",
		Text:       ev.Summary,
		FiredEvent: &cp,
	})
	return h.Turn(ctx, FormatFiredEventPrompt(ev))
}

// Turn runs one full user turn: preprocess -> append -> multi-step tool loop
// with Arm-D structural loop breaking, post-edit verification guard,
// premature-narration continuation, unbacked-claim checking, and 60%/80%
// cross-frame compaction.
func (h *Harness) Turn(ctx context.Context, userPrompt string) (string, error) {
	expanded := userPrompt
	if h.cfg.PreprocessPrompt != nil {
		expanded = h.cfg.PreprocessPrompt(userPrompt)
	}
	var absorbedCalyxIDs []string
	if h.cfg.Calyx != nil {
		if digest := h.cfg.Calyx.DigestForExecutive(2800); digest != "" {
			expanded = digest + "\n\n" + expanded
			for _, f := range h.cfg.Calyx.List(false) {
				if (f.State == calyx.StateDone || f.State == calyx.StateFailed) && f.Bubble.Unseen {
					absorbedCalyxIDs = append(absorbedCalyxIDs, f.ID)
				}
			}
		}
	}
	if _, err := h.cfg.Store.Append(TreeNode{Role: "user", Content: expanded}); err != nil {
		return "", err
	}

	seenIdentical := map[string]int{}     // keyed by tool:args -> consecutive identical-output count
	lastOutputHash := map[string]string{} // keyed by tool:args -> hash of last output
	recentSigs := make([]string, 0, 8)
	lastCallSig := ""
	consecutiveSameCall := 0
	consecutiveLoopDenials := 0
	loopReanchors := 0
	_, healthyHeadID := h.cfg.Store.Branch()
	openingGoal := ""
	if h.cfg.Store != nil {
		openingGoal = h.cfg.Store.VerbatimOpeningBlock(2, 1200)
	}
	if openingGoal == "" {
		openingGoal = extractLongTermGoal(h.cfg.Store.Path(), userPrompt)
	}
	readSpans := map[string][][2]int{} // file path -> line spans already read since last edit
	editedFiles := map[string]bool{}   // files modified via edit_file/write_file this turn
	checkedCmds := make([]string, 0, 8)
	scratchpadStreak := 0 // consecutive python -c probes without an edit/check

	hadGreenCheck := false
	dirtySinceCheck := false
	lastCheckFailed := false
	lastCheckSummary := ""
	verifyNudges := 0
	edgeVerifyNudges := 0
	emptyStartNudges := 0
	toolJSONRetries := 0
	hasEditTool := hasAnyTool(h.cfg.Tools, "edit_file", "write_file", "run_shell", "call_tool")
	hasShellTool := hasAnyTool(h.cfg.Tools, "run_shell", "run_check")
	hasWebSearch := hasAnyTool(h.cfg.Tools, "web_search", "call_tool")
	adaptiveThinkTurns := 0
	adaptiveLatched := false
	resolveEffort := func() string {
		if h.cfg.ReasoningEffortFunc != nil {
			if e := strings.TrimSpace(h.cfg.ReasoningEffortFunc()); e != "" {
				return e
			}
		}
		return strings.TrimSpace(h.cfg.ReasoningEffort)
	}
	resolveAdaptiveMinEffort := func() string {
		if h.cfg.AdaptiveMinEffortFunc != nil {
			if e := strings.TrimSpace(h.cfg.AdaptiveMinEffortFunc()); e != "" {
				return strings.ToLower(e)
			}
		}
		return strings.ToLower(strings.TrimSpace(h.cfg.AdaptiveMinEffort))
	}
	consecutiveShellMisses := 0
	webSearchNudged := false
	editFileMisses := map[string]int{}    // path -> consecutive failed edit_file calls (survives interleaved greps)
	failedEditTargets := map[string]int{} // path+"\x00"+hash(target) -> failed count (survives interleaved greps)
	editsMade := 0
	checksRun := 0
	pureReadStreak := 0
	readBudgetNudged := false
	noEditStepNudged := false
	failSpinCount := 0
	failSpinNudged := false
	deadlineNudged := false
	totalGenTokens := 0
	totalUncachedPromptTokens := 0
	justCompacted := false
	budgetGraceSteps := 0
	lastCheckCmd := ""
	seenReadKeys := map[string]bool{}
	newReadsSinceFail := 0
	lastFailSig := ""
	prevFailSig := ""
	zeroProgStreak := 0
	hypothesisResetDone := false
	verifyFailedCount := 0
	stallCount := 0
	priorEscalations := 0
	var failedAttempts []FailedAttempt
	turnStart := time.Now()
	var totalBudget time.Duration
	if dl, ok := ctx.Deadline(); ok {
		totalBudget = time.Until(dl)
	}
	hasComputeBudget := h.cfg.MaxGenTokens > 0 || h.cfg.MaxUncachedPromptTokens > 0
	var lastText string
	maxSteps := h.cfg.MaxSteps

	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return lastText, ctx.Err()
		}
		if pending := h.drainNudges(); len(pending) > 0 {
			if err := h.injectNudges(pending); err != nil {
				return lastText, err
			}
			maxSteps++
		}
		if h.cfg.MaxGenTokens > 0 && totalGenTokens >= h.cfg.MaxGenTokens {
			if dirtySinceCheck && budgetGraceSteps < 2 {
				budgetGraceSteps++
				h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("granting post-edit verification grace step %d/2 (gen=%d/%d)", budgetGraceSteps, totalGenTokens, h.cfg.MaxGenTokens)})
			} else {
				warn := fmt.Sprintf("[%s: reached hardware-invariant gen token budget (%d/%d tokens)]", h.label, totalGenTokens, h.cfg.MaxGenTokens)
				h.Emit(Event{Kind: "warning", Text: warn})
				return lastText + "\n" + warn, nil
			}
		}
		if h.cfg.MaxUncachedPromptTokens > 0 && totalUncachedPromptTokens >= h.cfg.MaxUncachedPromptTokens {
			if dirtySinceCheck && budgetGraceSteps < 2 {
				budgetGraceSteps++
				h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("granting post-edit verification grace step %d/2 (uncached=%d/%d)", budgetGraceSteps, totalUncachedPromptTokens, h.cfg.MaxUncachedPromptTokens)})
			} else {
				warn := fmt.Sprintf("[%s: reached hardware-invariant uncached prefill budget (%d/%d tokens)]", h.label, totalUncachedPromptTokens, h.cfg.MaxUncachedPromptTokens)
				h.Emit(Event{Kind: "warning", Text: warn})
				return lastText + "\n" + warn, nil
			}
		}
		msgs := h.buildWindow()
		eng, model, ctxLen := h.cfg.Engine()

		// Keep the Band-1 tool schema 100% byte-identical across every step so we
		// NEVER invalidate the KV prefix cache (v10: loop guards refuse inside
		// tool execution rather than mutating Tools).
		// Wrap eng.Chat in a per-step context so a live user nudge mid-thought
		// or mid-stream interrupts ONLY this step and immediately steers the next.
		stepCtx, cancelStep := context.WithCancel(ctx)
		stepDone := make(chan struct{})
		var stepNudged atomic.Bool
		if h.nudgeCh != nil {
			go func() {
				select {
				case <-h.nudgeCh:
					stepNudged.Store(true)
					cancelStep()
				case <-stepDone:
				case <-ctx.Done():
				}
			}()
		}
		var streamed strings.Builder
		eff := strings.ToLower(resolveEffort())
		reqEffort := eff
		reqThink := ""
		reqThinkingBudget := 0
		preserveThinking := h.cfg.PreserveThinking
		if eff == "auto" {
			// Adaptive thinking: keep reasoning_effort CONSTANT across turns
			// (defaulting to "low" unless AdaptiveMinEffort explicitly sets
			// "off"/"none" or a custom floor) so models whose chat template embeds
			// "Reasoning effort is set to <effort>." at Token 6 (e.g. bat/Qwen)
			// never suffer a 100% KV-cache bust on mid-session toggles. Instead,
			// scale per-turn ThinkingBudget (3072 routine -> 4096 on hard/latched
			// turns) to prevent 10-minute runaway thinking spirals while preserving
			// full productive diagnosis (e.g. 2.7k-token analysis turns) and
			// ThinkingStore satellite compaction.
			const (
				autoRoutineThinkingBudget   = 3072
				autoEscalatedThinkingBudget = 4096
			)
			minEff := resolveAdaptiveMinEffort()
			if minEff == "off" || minEff == "none" {
				if adaptiveLatched || adaptiveThinkTurns > 0 {
					reqEffort = "medium"
					reqThink = "on"
					reqThinkingBudget = autoEscalatedThinkingBudget
					if adaptiveThinkTurns > 0 {
						adaptiveThinkTurns--
					}
				} else {
					reqEffort = "off"
					reqThink = "off"
					preserveThinking = false
				}
			} else {
				if minEff != "" {
					reqEffort = minEff
				} else {
					reqEffort = "low"
				}
				reqThink = "on"
				if adaptiveLatched || adaptiveThinkTurns > 0 {
					reqThinkingBudget = autoEscalatedThinkingBudget
					if adaptiveThinkTurns > 0 {
						adaptiveThinkTurns--
					}
				} else {
					reqThinkingBudget = autoRoutineThinkingBudget
				}
			}
		} else if eff == "off" || eff == "none" {
			reqEffort = "off"
			reqThink = "off"
			preserveThinking = false
		}
		req := engine.Request{
			Messages:        msgs,
			Tools:           h.cfg.Tools,
			Slot:            -1,
			ContextKey:      h.cfg.ContextKey,
			ReasoningEffort: reqEffort,
			Think:           reqThink,
			ThinkingBudget:  reqThinkingBudget,
			OnReasoning: func(delta string) {
				h.Emit(Event{Kind: "reasoning", Text: delta})
			},
		}
		if preserveThinking {
			pt := true
			req.PreserveThinking = &pt
		}
		rep, err := eng.Chat(stepCtx, req, func(delta string) {
			streamed.WriteString(delta)
			h.Emit(Event{Kind: "delta", Text: delta})
		})
		close(stepDone)
		cancelStep()

		// Live mid-thought / mid-stream nudge: preserve any partial visible reply,
		// append the user's steering message cleanly, and pivot immediately!
		if stepNudged.Load() && ctx.Err() == nil {
			if partial := strings.TrimSpace(streamed.String()); partial != "" {
				if st := h.Store(); st != nil {
					_, _ = st.Append(TreeNode{
						Role:    "assistant",
						Content: partial + "\n[interrupted by user]",
						Model:   model,
					})
				}
			}
			if pending := h.drainNudges(); len(pending) > 0 {
				if aerr := h.injectNudges(pending); aerr != nil {
					return lastText, aerr
				}
				maxSteps++
			}
			continue
		}
		if err != nil {
			// Recover from llama.cpp/OpenAI HTTP 500 caused by a tool call truncated
			// at max_tokens (malformed JSON arguments) instead of aborting the turn.
			if toolJSONRetries < 2 && isTruncatedToolCallErr(err) && step+2 < maxSteps {
				toolJSONRetries++
				h.Emit(Event{Kind: "warning", Text: "recovered from truncated tool-call JSON; retrying with smaller step"})
				if _, aerr := h.Store().Append(TreeNode{
					Role:    "user",
					Content: fmt.Sprintf("[%s: your previous tool call was truncated before its JSON finished. Make smaller, incremental edits or split large writes into smaller steps and continue.]", h.label),
				}); aerr != nil {
					return lastText, err
				}
				continue
			}
			return lastText, err
		}
		// Some Engine implementations (e.g. engine.Easy) convert context
		// cancellation into Reply{Finish: "stopped"}, nil. Propagate parent ctx
		// cancellation explicitly so callers like FocusManager never mistake a
		// cancelled turn for a successful completion.
		if ctx.Err() != nil && (rep.Finish == "stopped" || (strings.TrimSpace(rep.Content) == "" && len(rep.ToolCalls) == 0)) {
			return lastText, ctx.Err()
		}
		if len(absorbedCalyxIDs) > 0 && h.cfg.Calyx != nil {
			for _, cid := range absorbedCalyxIDs {
				_ = h.cfg.Calyx.MarkAbsorbed(cid)
			}
			absorbedCalyxIDs = nil
		}

		// Re-query ctxLen after eng.Chat so failover or first-turn X-Hive-Context-Length
		// headers take effect immediately on this step's compaction checks.
		if _, _, latestCtx := h.cfg.Engine(); latestCtx > 0 {
			ctxLen = latestCtx
		}
		nums := TurnNumbers{
			Model:         model,
			PromptTokens:  rep.Numbers.Prompt,
			CachedTokens:  rep.Numbers.Cached,
			GenTokens:     rep.Numbers.Completion,
			ContextLength: ctxLen,
			ContextState:  rep.Numbers.ContextState,
			Frame:         rep.Numbers.Frame,
			Took:          rep.Numbers.Took,
		}
		if rep.Numbers.Completion > 0 {
			totalGenTokens += rep.Numbers.Completion
		}
		if rep.Numbers.Prompt > 0 {
			uncached := rep.Numbers.Prompt
			if rep.Numbers.Cached > 0 && rep.Numbers.Cached < uncached {
				uncached -= rep.Numbers.Cached
			} else if rep.Numbers.Cached >= uncached {
				uncached = 0
			}
			// v11: do not penalize the hardware-invariant uncached budget for the
			// single re-prefill right after auto-compaction summarizes Band 2.
			if justCompacted {
				justCompacted = false
			} else {
				totalUncachedPromptTokens += uncached
			}
		}
		h.mu.Lock()
		h.lastNums = nums
		h.mu.Unlock()
		if h.cfg.Compactor != nil && strings.TrimSpace(rep.Numbers.Frame) != "" {
			h.cfg.Compactor.SetExcludeFrame(rep.Numbers.Frame)
		}
		h.Emit(Event{Kind: "numbers", Numbers: &nums})

		// Anticipate compaction at 65% context utilization: quietly pre-compact
		// the older prefix on an idle remote GPU frame in the background so
		// hitting 85% only folds the short delta and keeps recent turns intact.
		if h.cfg.Compactor != nil && ctxLen > 0 && rep.Numbers.Prompt > (ctxLen*13)/20 {
			h.cfg.Compactor.StartSpeculative(h.cfg.Store.Path(), func(_ string, via string, covered int) {
				h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("pre-compacted earlier %d turns in background via %s (ready for context limit)", covered, via)})
			})
		}

		// Auto-compact Band 2 if prompt usage crossed 85% of the active context window.
		// v11: clear readSpans & seenIdentical on compaction since compacted file contents
		// are no longer in the model's window (prevents 10-18x false "already read" denials).
		if ctxLen > 0 && rep.Numbers.Prompt > (ctxLen*17)/20 {
			if summary := h.CompactWithContext(ctx); summary != "" {
				readSpans = map[string][][2]int{}
				seenIdentical = map[string]int{}
				lastOutputHash = map[string]string{}
				recentSigs = recentSigs[:0]
				justCompacted = true
				h.Emit(Event{Kind: "fact", Text: "compacted older turns: " + firstLineClip(summary, 90)})
			}
		}

		text := rep.Content
		if text == "" {
			text = streamed.String()
		}
		lastText = text

		// Hard Mechanism: intercept streamed truncated/malformed tool-call JSON
		// BEFORE appending to SessionStore. Persisting invalid JSON inside an
		// assistant tool_call poisons every subsequent turn with HTTP 500 in
		// llama.cpp's chat template parser.
		if badTools := invalidToolCallNames(rep.ToolCalls); len(badTools) > 0 {
			if toolJSONRetries < 3 && step+2 < maxSteps {
				toolJSONRetries++
				reason := rep.Finish
				if reason == "" {
					reason = "truncated"
				}
				h.Emit(Event{Kind: "warning", Text: fmt.Sprintf("discarded invalid/truncated tool-call JSON (%s, finish=%s); retrying", strings.Join(badTools, ", "), reason)})
				recovery := fmt.Sprintf("[%s: your %s call was truncated before its JSON finished (finish=%s) and was discarded so session history stays valid. Retry with smaller arguments.]", h.label, strings.Join(badTools, ", "), reason)
				for _, bt := range badTools {
					if bt == "write_file" || bt == "edit_file" {
						recovery = fmt.Sprintf("[%s: your %s call was truncated before its JSON finished (finish=%s) and was discarded. Keep each write_file chunk <= 4000 bytes and use append=true for continuation chunks, or make smaller targeted edit_file calls.]", h.label, strings.Join(badTools, ", "), reason)
						break
					}
				}
				if _, aerr := h.cfg.Store.Append(TreeNode{
					Role:    "user",
					Content: recovery,
				}); aerr != nil {
					return lastText, aerr
				}
				continue
			}
			return lastText, fmt.Errorf("truncated/invalid tool-call JSON (%s) persisted after %d retries", strings.Join(badTools, ", "), toolJSONRetries)
		}

		if consecutiveLoopDenials == 0 {
			_, healthyHeadID = h.cfg.Store.Branch()
		}
		var savedReasoning string
		if preserveThinking && len(rep.ToolCalls) > 0 && strings.TrimSpace(rep.Reasoning) != "" {
			savedReasoning = rep.Reasoning
		}
		if _, err := h.cfg.Store.Append(TreeNode{
			Role:      "assistant",
			Content:   text,
			Reasoning: savedReasoning,
			ToolCalls: rep.ToolCalls,
			Model:     model,
		}); err != nil {
			return lastText, err
		}

		if len(rep.ToolCalls) == 0 {
			// Guard 1: Premature zero-tool narration / mid-sentence cutoff (v11: generalized
			// beyond step 0 whenever no edits have been applied yet, catching truncated
			// mid-thought stops such as special-token cutoffs on tool-parser source files).
			if emptyStartNudges < 2 && len(h.cfg.Tools) > 0 && step+2 < maxSteps &&
				((step == 0 && looksLikeUnactedPlan(text)) ||
					(editsMade == 0 && hasEditTool && looksLikeTruncatedOrUnactedStop(text))) {
				emptyStartNudges++
				if step == 0 {
					h.Emit(Event{Kind: "fact", Text: "nudging premature zero-tool start"})
				} else {
					h.Emit(Event{Kind: "fact", Text: "nudging premature mid-turn stop with zero edits"})
				}
				if _, err := h.cfg.Store.Append(TreeNode{
					Role:    "user",
					Content: "You stopped before applying the fix. Proceed now and execute edit_file / verification tools directly to solve the task.",
				}); err != nil {
					return lastText, err
				}
				continue
			}

			// Guard 2: Post-edit verification guard — if files were modified since the
			// last passing verification check (or the latest check failed), nudge to
			// actually run verification before concluding.
			if !h.cfg.DisableVerifyNudge && verifyNudges < 2 && step+2 < maxSteps {
				if dirtySinceCheck {
					verifyNudges++
					h.Emit(Event{Kind: "fact", Text: "requesting post-edit verification receipt"})
					if _, err := h.cfg.Store.Append(TreeNode{
						Role:    "user",
						Content: fmt.Sprintf("[%s: you modified files since your last passing check. Run the verification tests (and verify edge cases for every requirement) before finishing.]", h.label),
					}); err != nil {
						return lastText, err
					}
					continue
				}
				if lastCheckFailed && h.cfg.ClaimsCheck != nil && h.cfg.ClaimsCheck(text) {
					verifyNudges++
					h.Emit(Event{Kind: "fact", Text: "blocking false-green claim after failing receipt"})
					if _, err := h.cfg.Store.Append(TreeNode{
						Role:    "user",
						Content: fmt.Sprintf("[%s: your last verification check FAILED (%s). Fix the failure and re-run verification before finishing.]", h.label, lastCheckSummary),
					}); err != nil {
						return lastText, err
					}
					continue
				}
				// Guard 2b (v8/v9): Hidden-test generalization & boundary gate — if the agent
				// edited files and only ran ONE check (or only ran a narrow `::test_foo` node),
				// require ONE concise enclosing-module / boundary-case check before declaring
				// done (without editing working code unless a check fails). Uses frame-invariant
				// compute budget when configured, falling back to wall deadline otherwise.
				remOK := true
				if hasComputeBudget {
					if h.cfg.MaxGenTokens > 0 && (h.cfg.MaxGenTokens-totalGenTokens)*4 < h.cfg.MaxGenTokens {
						remOK = false
					}
					if h.cfg.MaxUncachedPromptTokens > 0 && (h.cfg.MaxUncachedPromptTokens-totalUncachedPromptTokens)*4 < h.cfg.MaxUncachedPromptTokens {
						remOK = false
					}
				} else if dl, ok := ctx.Deadline(); ok {
					remOK = time.Until(dl) > 50*time.Second
				}
				narrowFile := extractNarrowPytestFile(lastCheckCmd)
				var missingSiblings []string
				if h.cfg.FindSiblingTests != nil && len(editedFiles) > 0 {
					editedList := make([]string, 0, len(editedFiles))
					for f := range editedFiles {
						editedList = append(editedList, f)
					}
					for _, sib := range h.cfg.FindSiblingTests(editedList) {
						if !commandMentionsTestFile(checkedCmds, sib) {
							missingSiblings = append(missingSiblings, sib)
						}
					}
				}
				if editsMade > 0 && (checksRun == 1 || narrowFile != "" || len(missingSiblings) > 0) && !dirtySinceCheck && !lastCheckFailed &&
					verifyNudges == 0 && edgeVerifyNudges == 0 && hasShellTool && remOK && step+3 < maxSteps {
					edgeVerifyNudges++
					h.Emit(Event{Kind: "fact", Text: "requesting enclosing-module / sibling-test / boundary check before exit"})
					nudge := fmt.Sprintf("[%s: before finishing, run ONE concise run_shell check (e.g. a short inline test script, not a giant file) testing tricky boundary/edge cases from every requirement in the prompt (negative/backwards inputs, empty/zero values, exact boundaries, invalid inputs). Only edit code if a case fails.]", h.label)
					if len(missingSiblings) > 0 {
						sibList := strings.Join(missingSiblings, " ")
						nudge = fmt.Sprintf("[%s: you edited source modules with unverified sibling test files (%s). Run the relevant test suite for %s before finishing to verify there are no regressions or missed requirements. Only edit code if a test fails.]", h.label, sibList, sibList)
					} else if narrowFile != "" {
						nudge = fmt.Sprintf("[%s: you only verified a single narrow test node. Before finishing, run the enclosing test module (%s) AND check tricky boundary/edge cases for regressions. Only edit code if a test fails.]", h.label, narrowFile)
					}
					if _, err := h.cfg.Store.Append(TreeNode{
						Role:    "user",
						Content: nudge,
					}); err != nil {
						return lastText, err
					}
					continue
				}
			}

			if pending := h.drainNudges(); len(pending) > 0 {
				if err := h.injectNudges(pending); err != nil {
					return lastText, err
				}
				maxSteps++
				continue
			}

			if !hadGreenCheck && h.cfg.ClaimsCheck != nil && h.cfg.ClaimsCheck(text) {
				warn := fmt.Sprintf("[%s: unbacked claim — no passing test/build receipt ran in this turn; use /check or run_check to verify]", h.label)
				h.Emit(Event{Kind: "warning", Text: warn})
				lastText = strings.TrimSpace(text) + "\n\n" + warn
			}
			return lastText, nil
		}

		reanchoredThisStep := false

		// Pre-execute contiguous leading pure-read tool calls concurrently when
		// the model batches >=2 independent read/search calls in one turn.
		// Stops before the first non-read call so reads after edits never see
		// stale files, and consumes results in exact tcIdx order below.
		var preExec []ToolResult
		var preExecOK []bool
		if len(rep.ToolCalls) >= 2 {
			eligible := make([]int, 0, len(rep.ToolCalls))
			seenBatchSig := make(map[string]bool, len(rep.ToolCalls))
			for idx, tc := range rep.ToolCalls {
				effN, effA := unwrapHarnessToolCall(tc.Function.Name, tc.Function.Arguments)
				if !isParallelSafeReadTool(effN) {
					break
				}
				sig := tc.Function.Name + ":" + strings.TrimSpace(tc.Function.Arguments)
				if idx == 0 && sig == lastCallSig {
					continue
				}
				if seenBatchSig[sig] || seenIdentical[sig] >= 1 {
					continue
				}
				if rp, rs, re, ok := parseReadFileSpan(effN, effA); ok && spanAlreadyCovered(readSpans[rp], rs, re) {
					continue
				}
				seenBatchSig[sig] = true
				eligible = append(eligible, idx)
			}
			if len(eligible) >= 2 {
				preExec = make([]ToolResult, len(rep.ToolCalls))
				preExecOK = make([]bool, len(rep.ToolCalls))
				sem := make(chan struct{}, 6)
				var wg sync.WaitGroup
				for _, idx := range eligible {
					tc := rep.ToolCalls[idx]
					wg.Add(1)
					go func(i int, name, rawArgs string) {
						defer wg.Done()
						sem <- struct{}{}
						defer func() { <-sem }()
						preExec[i] = h.cfg.ExecTool(ctx, name, rawArgs, false)
						preExecOK[i] = true
					}(idx, tc.Function.Name, tc.Function.Arguments)
				}
				wg.Wait()
			}
		}

		for tcIdx, tc := range rep.ToolCalls {
			sig := tc.Function.Name + ":" + strings.TrimSpace(tc.Function.Arguments)
			h.Emit(Event{Kind: "tool_call", Tool: tc.Function.Name, Args: clipString(tc.Function.Arguments, 240)})

			if sig == lastCallSig {
				consecutiveSameCall++
			} else {
				lastCallSig = sig
				consecutiveSameCall = 1
				consecutiveLoopDenials = 0
			}

			var res ToolResult
			var mutatingShell bool
			var editMissThisCall bool
			effName, effArgs := unwrapHarnessToolCall(tc.Function.Name, tc.Function.Arguments)
			isScratchpad := effName == "run_shell" && looksLikePythonScratchpad(effArgs)
			readPath, reqStart, reqEnd, hasReadRange := parseReadFileSpan(effName, effArgs)
			editTargetKey := ""
			editFilePath := ""
			if effName == "edit_file" {
				editFilePath = extractPathArg(effArgs)
				if tgt := extractTargetArg(effArgs); editFilePath != "" && tgt != "" {
					editTargetKey = editFilePath + "\x00" + shortHash(tgt)
				}
			}

			if consecutiveSameCall >= 2 {
				// Catch immediate verbatim repeats even for mutating shell commands
				// (which otherwise clear seenIdentical) so neural repetition loops
				// break on step 2 instead of cloning the same shell call forever.
				consecutiveLoopDenials++
				stallCount++
				failedAttempts = append(failedAttempts, FailedAttempt{
					Act:     effName,
					Args:    effArgs,
					Outcome: "stall/repeat",
					Receipt: "repeated identical tool call",
				})
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("loop guard: you JUST ran this exact %s call on the previous step — it already ran; do NOT repeat it. Move to a different step, change your command, or summarize your result now.", effName),
					Denied: true,
				}
			} else if editTargetKey != "" && failedEditTargets[editTargetKey] >= 2 {
				// Cross-turn edit_file loop guard: catch repeated retries of a
				// nonexistent target even when grep/read_file/pytest ran in between.
				consecutiveLoopDenials++
				stallCount++
				editMissThisCall = true
				failedEditTargets[editTargetKey]++
				res = ToolResult{
					Output: fmt.Sprintf("loop guard: edit_file target in %s already failed %d times because that text does not exist in the file — stop retrying it and anchor your edit on an exact existing line from read_file or the excerpt shown earlier.", editFilePath, failedEditTargets[editTargetKey]-1),
					Denied: true,
				}
			} else if seenIdentical[sig] >= 2 {
				// v10 zero-KV-bust loop guard: refuse after 2 identical-output runs
				// without ever mutating Band-1 tool declarations.
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("loop guard: identical call %s already returned the exact same output %d times with no intervening edits — pick a different action or edit the code now.", effName, seenIdentical[sig]-1),
					Denied: true,
				}
			} else if isScratchpad && scratchpadStreak >= 3 {
				// v10 scratchpad spin cap: prevent 10-15x consecutive python -c loops
				// from burning the entire completion token budget before editing.
				h.Emit(Event{Kind: "fact", Text: "blocking python -c scratchpad spin loop"})
				res = ToolResult{
					Output: "scratchpad cap: 3 consecutive python -c probes without an edit or test run — apply your best fix and run the project's verification tests instead.",
					Denied: true,
				}
			} else if hasReadRange && spanAlreadyCovered(readSpans[readPath], reqStart, reqEnd) {
				// v10 read-span dedup: prevent re-reading identical or subset line spans
				// of an unchanged file (preserves step budget and KV context).
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("[already read %s lines %d-%d earlier (unchanged since last edit) — do not re-read; edit the file or inspect a different section]", readPath, reqStart, reqEnd),
					Denied: true,
				}
			} else if isPureReadTool(effName) && seenIdentical[sig] >= 1 {
				// Mechanical no-op deduplication for repeated identical pure read/search calls.
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("[identical to earlier %s result (%dx) — no edits since; omitted — inspect a different range/file or make an edit]", effName, seenIdentical[sig]),
					Denied: true,
				}
			} else {
				if preExecOK != nil && preExecOK[tcIdx] {
					res = preExec[tcIdx]
				} else {
					res = h.cfg.ExecTool(ctx, tc.Function.Name, tc.Function.Arguments, false)
				}
				outHash := shortHash(res.Output)

				// Record actual returned line span for read_file (including auto-expanded spans).
				if effName == "read_file" && !res.Denied {
					if rp, s, e, ok := parseReturnedReadSpan(readPath, res.Output); ok {
						readSpans[rp] = append(readSpans[rp], [2]int{s, e})
					}
				}

				// Progress-exempt rule: any successful file edit/write or genuinely
				// mutating shell command (that exited 0!) clears repeat exhaustion,
				// scratchpad streak, and invalidated read spans. Failed mutating shell
				// commands (e.g. broken heredocs exiting 127/2) must NOT clear loop
				// state or count as forward progress.
				shellFailed := effName == "run_shell" && shellOutputFailed(res.Output)
				mutatingShell = effName == "run_shell" && !shellFailed && !isScratchpad && looksLikeMutatingShell(effArgs)
				if res.Diff != "" || mutatingShell {
					if res.Diff != "" {
						dirtySinceCheck = true
						checkedCmds = checkedCmds[:0]
						if ep := extractPathArg(effArgs); ep != "" {
							editedFiles[ep] = true
							delete(readSpans, ep)
							delete(editFileMisses, ep)
							for k := range failedEditTargets {
								if strings.HasPrefix(k, ep+"\x00") {
									delete(failedEditTargets, k)
								}
							}
						}
					} else {
						if looksLikeSourceEditShell(effArgs) {
							dirtySinceCheck = true
							editFileMisses = map[string]int{}
							failedEditTargets = map[string]int{}
						}
						readSpans = map[string][][2]int{}
						checkedCmds = checkedCmds[:0]
					}
					seenIdentical = map[string]int{}
					lastOutputHash = map[string]string{}
					recentSigs = recentSigs[:0]
					scratchpadStreak = 0
					consecutiveShellMisses = 0
					webSearchNudged = false
				} else {
					if effName == "edit_file" && !res.Denied {
						editMissThisCall = true
						if editFilePath != "" {
							// Clear read-span and identical-read dedup for this file so
							// the model can immediately call read_file to inspect exact
							// lines and recover from a target mismatch instead of being
							// blocked by "[already read ... — do not re-read]".
							delete(readSpans, editFilePath)
							for k := range seenIdentical {
								if strings.Contains(k, "read_file") && strings.Contains(k, editFilePath) {
									delete(seenIdentical, k)
									delete(lastOutputHash, k)
								}
							}
							editFileMisses[editFilePath]++
							if editTargetKey != "" {
								failedEditTargets[editTargetKey]++
							}
							if editFileMisses[editFilePath] >= 2 {
								res.Output += fmt.Sprintf("\n[loop guard: %d consecutive failed edit_file attempts on %s — stop guessing target text; copy an exact existing line from the file excerpt above or call read_file before editing again]", editFileMisses[editFilePath], editFilePath)
							}
						}
					}
					if effName == "web_search" || effName == "web_fetch" {
						consecutiveShellMisses = 0
						webSearchNudged = false
					} else if effName == "run_shell" {
						if shellFailed || shellOutputEmpty(res.Output) {
							consecutiveShellMisses++
							if hasWebSearch && !webSearchNudged && consecutiveShellMisses >= 3 {
								webSearchNudged = true
								res.Output += "\n[hint: 3 consecutive shell attempts failed or had no effect — stop guessing flags/formats and call web_search (or check exact docs/config) before retrying]"
							}
						} else {
							consecutiveShellMisses = 0
							webSearchNudged = false
						}
					}
					if isScratchpad {
						scratchpadStreak++
					} else if res.Check != nil {
						scratchpadStreak = 0
					}
					if prev, ok := lastOutputHash[sig]; ok && prev == outHash {
						seenIdentical[sig]++
						if seenIdentical[sig] >= 2 {
							res.Output = fmt.Sprintf("[identical to earlier %s result (%dx) — omitted; try a different action]", effName, seenIdentical[sig])
						}
					} else {
						lastOutputHash[sig] = outHash
						seenIdentical[sig] = 1
					}
					// Period-2 alternation detector (A, B, A, B, A, B with no edits):
					// inject hard refusal notice without mutating Band-1 tool schema.
					recentSigs = append(recentSigs, sig+"#"+outHash)
					if len(recentSigs) >= 6 {
						k := len(recentSigs)
						if recentSigs[k-1] == recentSigs[k-3] && recentSigs[k-3] == recentSigs[k-5] &&
							recentSigs[k-2] == recentSigs[k-4] && recentSigs[k-4] == recentSigs[k-6] &&
							recentSigs[k-1] != recentSigs[k-2] {
							h.Emit(Event{Kind: "fact", Text: "breaking period-2 tool alternation"})
							res.Output += "\n[loop guard: period-2 tool alternation detected (3 identical A/B cycles with no edits) — break the loop and make a concrete edit or inspect a new file]"
							recentSigs = recentSigs[:0]
						}
					}
				}
			}

			stalledOut := false
			if res.Check != nil {
				checksRun++
				lastCheckCmd = res.Check.Command
				if res.Check.Passed {
					checkedCmds = append(checkedCmds, res.Check.Command)
					hadGreenCheck = true
					dirtySinceCheck = false
					lastCheckFailed = false
					lastCheckSummary = ""
					failSpinCount = 0
					failSpinNudged = false
					zeroProgStreak = 0
					lastFailSig = ""
					prevFailSig = ""
					newReadsSinceFail = 0
					verifyFailedCount = 0
					stallCount = 0
					adaptiveThinkTurns = 0
					adaptiveLatched = false
				} else {
					lastCheckFailed = true
					lastCheckSummary = fmt.Sprintf("cmd=%q exit=%d", res.Check.Command, res.Check.ExitCode)
					verifyFailedCount++
					if strings.EqualFold(resolveEffort(), "auto") {
						if adaptiveThinkTurns < 4 {
							adaptiveThinkTurns = 4
							h.Emit(Event{Kind: "fact", Text: "adaptive thinking: escalated to medium after failing check"})
						}
						if verifyFailedCount >= 2 && !adaptiveLatched {
							adaptiveLatched = true
							h.Emit(Event{Kind: "fact", Text: "adaptive thinking: latched medium after repeated failing checks"})
						}
					}
					failedAttempts = append(failedAttempts, FailedAttempt{
						Act:     effName,
						Args:    res.Check.Command,
						Outcome: fmt.Sprintf("exit=%d", res.Check.ExitCode),
						Receipt: res.Check.Output,
					})
					failSpinCount = 0
					failSpinNudged = false
					// Mechanical zero-progress detector (v9): hash normalized failure lines.
					// If consecutive failing checks repeat the exact same failure signature
					// (or oscillate A->B->A) with no new code explored, trigger a hypothesis
					// reset first, then stop cleanly as STALLED if still stuck.
					fsig := checkFailureSignature(res.Check.Output)
					if editsMade > 0 && fsig != "" && (fsig == lastFailSig || (prevFailSig != "" && fsig == prevFailSig)) && newReadsSinceFail == 0 {
						zeroProgStreak++
					} else if fsig != lastFailSig {
						zeroProgStreak = 0
					}
					prevFailSig = lastFailSig
					lastFailSig = fsig
					newReadsSinceFail = 0
				}
			}
			if res.Diff != "" || (mutatingShell && looksLikeSourceEditShell(effArgs)) {
				editsMade++
				pureReadStreak = 0
				failSpinCount = 0
				failSpinNudged = false
			} else if res.Check != nil {
				pureReadStreak = 0
			} else if isPureReadTool(effName) || looksLikeReadOnlyShell(effName, effArgs) {
				pureReadStreak++
				if !seenReadKeys[sig] {
					seenReadKeys[sig] = true
					if lastCheckFailed {
						newReadsSinceFail++
					}
				}
				if lastCheckFailed {
					failSpinCount++
				}
			} else {
				pureReadStreak = 0
				if lastCheckFailed {
					failSpinCount++
				}
			}
			if strings.EqualFold(resolveEffort(), "auto") {
				if (editMissThisCall || consecutiveLoopDenials > 0 || zeroProgStreak > 0 || failSpinCount >= 2 || scratchpadStreak >= 2) && adaptiveThinkTurns < 3 {
					adaptiveThinkTurns = 3
					h.Emit(Event{Kind: "fact", Text: "adaptive thinking: escalated to medium on edit miss/stall/loop signal"})
				} else if (consecutiveShellMisses >= 2 || pureReadStreak >= 6) && adaptiveThinkTurns < 2 {
					adaptiveThinkTurns = 2
					h.Emit(Event{Kind: "fact", Text: "adaptive thinking: escalated to medium after repeated misses/reads"})
				}
				if !adaptiveLatched && !hadGreenCheck && (step >= 11 || scratchpadStreak >= 3) {
					adaptiveLatched = true
					h.Emit(Event{Kind: "fact", Text: "adaptive thinking: latched medium for sustained debugging"})
				}
			}

			// Hard Mechanisms (runtime circuit breakers; zero Band-1 prompt bloat):
			if tcIdx == len(rep.ToolCalls)-1 {
				// 0. Zero-progress stall detector (v9): 1-shot hypothesis reset on 3 identical
				// failing-check cycles; clean STALLED exit if 2 more zero-progress cycles follow.
				if res.Check != nil && !res.Check.Passed && editsMade > 0 {
					if !hypothesisResetDone && zeroProgStreak >= 3 {
						hypothesisResetDone = true
						zeroProgStreak = 0
						h.Emit(Event{Kind: "fact", Text: "zero-progress stall detected; injecting hypothesis reset"})
						res.Output += fmt.Sprintf("\n[%s: STALL — last 3 edit/check cycles produced the exact same failure signature with no new code read. Stop patching around your current edit; inspect an unread caller/definition or revert and try a fundamentally different root cause.]", h.label)
					} else if hypothesisResetDone && zeroProgStreak >= 2 {
						stalledOut = true
					}
				}
				// 1. Hardware-invariant compute-budget warning (fires once when <=22% budget remains).
				// Uses token/step budgets when configured so pacing is identical across fast & slow frames,
				// falling back to ctx.Deadline() only when no token budget is set.
				if !deadlineNudged {
					if hasComputeBudget {
						genLow := h.cfg.MaxGenTokens > 0 && (h.cfg.MaxGenTokens-totalGenTokens)*100 <= h.cfg.MaxGenTokens*22
						preLow := h.cfg.MaxUncachedPromptTokens > 0 && (h.cfg.MaxUncachedPromptTokens-totalUncachedPromptTokens)*100 <= h.cfg.MaxUncachedPromptTokens*22
						stepsRem := maxSteps - (step + 1)
						stepLow := maxSteps >= 15 && stepsRem*100 <= maxSteps*22
						if genLow || preLow || stepLow {
							deadlineNudged = true
							h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("compute budget warning (gen=%d/%d steps_left=%d)", totalGenTokens, h.cfg.MaxGenTokens, stepsRem)})
							res.Output += fmt.Sprintf("\n[%s: <=22%% compute budget remaining (steps left=%d) — %s]", h.label, stepsRem, lowBudgetDirective(editsMade, hadGreenCheck, dirtySinceCheck, lastCheckFailed))
						}
					} else if dl, ok := ctx.Deadline(); ok && time.Since(turnStart) > 20*time.Second {
						rem := time.Until(dl)
						thresh := 40 * time.Second
						if pct := (totalBudget * 22) / 100; pct > thresh {
							thresh = pct
						}
						if rem > 0 && rem <= thresh {
							deadlineNudged = true
							h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("deadline warning (~%ds left)", int(rem.Seconds()))})
							res.Output += fmt.Sprintf("\n[%s: ~%ds remaining — %s]", h.label, int(rem.Seconds()), lowBudgetDirective(editsMade, hadGreenCheck, dirtySinceCheck, lastCheckFailed))
						}
					}
				}
				// 2. Post-failure debug-spin breaker (stops 5+ consecutive print-debug loops after a failing test).
				if hasEditTool && lastCheckFailed && failSpinCount >= 3 && !failSpinNudged {
					failSpinNudged = true
					h.Emit(Event{Kind: "fact", Text: "nudging after post-failure debug spin with no source edit"})
					res.Output += fmt.Sprintf("\n[%s: %d debug/read calls since the last failing test with no edit — apply the targeted fix with edit_file now and re-run the test.]", h.label, failSpinCount)
				}
				// 3. Pure-read analysis-paralysis breaker (0 edits so far).
				if hasEditTool && editsMade == 0 {
					if checksRun == 0 && pureReadStreak >= 6 && !readBudgetNudged {
						readBudgetNudged = true
						h.Emit(Event{Kind: "fact", Text: "nudging after pure-read streak with no test or edit"})
						res.Output += fmt.Sprintf("\n[%s: %d read/search calls with no test run or edit yet — reproduce the failing test via run_shell/run_check or edit the target file now.]", h.label, pureReadStreak)
					} else if step >= 10 && !noEditStepNudged {
						noEditStepNudged = true
						h.Emit(Event{Kind: "fact", Text: "nudging after 10+ steps with 0 edits"})
						res.Output += fmt.Sprintf("\n[%s: step %d with 0 file edits so far — stop browsing and apply your best targeted edit now, then verify with tests.]", h.label, step+1)
					}
				}
			}

			if res.Diff != "" {
				h.Emit(Event{Kind: "diff", Tool: tc.Function.Name, Diff: res.Diff})
			}
			h.Emit(Event{Kind: "tool_result", Tool: tc.Function.Name, Text: firstLineClip(res.Output, 140)})

			callID := tc.ID
			if callID == "" {
				callID = fmt.Sprintf("call_%d_%s", step, tc.Function.Name)
			}
			if _, err := h.cfg.Store.Append(TreeNode{
				Role:       "tool",
				Content:    res.Output,
				ToolCallID: callID,
				ToolName:   tc.Function.Name,
			}); err != nil {
				return lastText, err
			}
			if consecutiveLoopDenials >= 3 && loopReanchors < 2 {
				loopReanchors++
				// Rewind the toxic cloned repetition turns right back to the last
				// healthy node so the clean pre-loop KV prefix is restored and the
				// repetition gravity well disappears, then re-anchor on the
				// overarching long-term goal + Calyx long-term bubbles + STATE/PLAN doc.
				if healthyHeadID != "" {
					_, _ = h.cfg.Store.RewindTo(healthyHeadID)
				}
				anchorMsg := h.buildLongTermReanchorPrompt(openingGoal, tc.Function.Name, tc.Function.Arguments, consecutiveSameCall)
				if _, aerr := h.cfg.Store.Append(TreeNode{
					Role:    "user",
					Content: anchorMsg,
				}); aerr != nil {
					return lastText, aerr
				}
				h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("re-anchored on long-term goal after local %s loop (rewound toxic repeats)", tc.Function.Name)})
				consecutiveLoopDenials = 0
				consecutiveSameCall = 0
				lastCallSig = ""
				seenIdentical = map[string]int{}
				recentSigs = recentSigs[:0]
				reanchoredThisStep = true
				maxSteps++
				break
			}
			if consecutiveLoopDenials >= 4 {
				warn := fmt.Sprintf("[%s: paused — model remained stuck repeating %s after %d long-term goal re-anchors; steer when ready]", h.label, tc.Function.Name, loopReanchors)
				h.Emit(Event{Kind: "warning", Text: warn})
				return strings.TrimSpace(lastText + "\n\n" + warn), nil
			}
			if stalledOut {
				warn := fmt.Sprintf("[%s: STALLED — zero test-failure progress after hypothesis reset; stopping cleanly]", h.label)
				h.Emit(Event{Kind: "warning", Text: warn})
				return lastText + "\n" + warn, nil
			}
		}
		if reanchoredThisStep {
			continue
		}
		if ok, reason := ShouldEscalate(h.cfg.Escalate, EscalationSignals{
			StallCount:        stallCount,
			VerifyFailedCount: verifyFailedCount,
			PriorEscalations:  priorEscalations,
		}); ok {
			deepCfg := h.cfg.Escalate
			deepEng := eng
			if h.cfg.DeepEngine != nil {
				if de, dm := h.cfg.DeepEngine(); de != nil {
					deepEng = de
					if strings.TrimSpace(deepCfg.DeepModel) == "" && strings.TrimSpace(dm) != "" {
						deepCfg.DeepModel = dm
					}
				}
			}
			deepKey := DeepContextKey(h.cfg.ContextKey, "turn", priorEscalations+1)
			var constraints []string
			if h.cfg.Todos != nil {
				if active := strings.TrimSpace(h.cfg.Todos.ActiveSummary(1200)); active != "" {
					constraints = append(constraints, "Active session checklist:\n"+active)
				}
			}
			if h.cfg.GoalAnchor != nil {
				if ga := strings.TrimSpace(h.cfg.GoalAnchor()); ga != "" {
					constraints = append(constraints, ga)
				}
			}
			delib, pkt, derr := Deliberate(ctx, deepEng, deepCfg, deepKey, PacketInput{
				Bee:            h.label,
				Reason:         reason,
				Goal:           openingGoal,
				FailedAttempts: failedAttempts,
				Constraints:    constraints,
			})
			if h.cfg.OnEscalate != nil {
				h.cfg.OnEscalate(EscalationEvent{
					Reason:       reason,
					Model:        deepCfg.Normalized().DeepModel,
					ContextKey:   deepKey,
					Packet:       pkt,
					Deliberation: delib,
					Err:          derr,
				})
			}
			if derr == nil {
				priorEscalations++
				verifyFailedCount = 0
				stallCount = 0
				h.Emit(Event{Kind: "fact", Text: fmt.Sprintf("surprisal escalation (%s) -> deep guidance from %s", reason, delib.Model)})
				if _, aerr := h.cfg.Store.Append(TreeNode{
					Role:    "user",
					Content: delib.FormatGuidance(),
				}); aerr != nil {
					return lastText, aerr
				}
			}
		}
		if pending := h.drainNudges(); len(pending) > 0 {
			if err := h.injectNudges(pending); err != nil {
				return lastText, err
			}
			maxSteps++
		}
	}
	warn := fmt.Sprintf("[%s: reached max %d tool steps for this turn]", h.label, maxSteps)
	h.Emit(Event{Kind: "warning", Text: warn})
	return lastText + "\n" + warn, nil
}

func extractLongTermGoal(path []TreeNode, fallbackPrompt string) string {
	for _, n := range path {
		if n.Role == "user" && strings.TrimSpace(n.Content) != "" && !strings.HasPrefix(strings.TrimSpace(n.Content), "[") {
			return clipString(strings.TrimSpace(n.Content), 1200)
		}
		if n.Role == "compact" && strings.TrimSpace(n.Content) != "" {
			return clipString(strings.TrimSpace(n.Content), 1200)
		}
	}
	return clipString(strings.TrimSpace(fallbackPrompt), 1200)
}

func (h *Harness) buildLongTermReanchorPrompt(openingGoal, loopedTool, loopedArgs string, repeats int) string {
	var b strings.Builder
	fmt.Fprintf(&b, "[%s: Long-Term Goal Re-Anchor — broke local repetition loop (%s repeated %dx; redundant repeat turns rewound to restore clean context)]\n", h.label, loopedTool, repeats)
	b.WriteString("Step back from the immediate local rut and reconnect with the overarching long-term objective:\n")
	if strings.TrimSpace(openingGoal) != "" {
		fmt.Fprintf(&b, "\n### Overarching Goal\n%s\n", strings.TrimSpace(openingGoal))
	}
	if h.cfg.Calyx != nil {
		if digest := strings.TrimSpace(h.cfg.Calyx.DigestForExecutive(1800)); digest != "" {
			fmt.Fprintf(&b, "\n### Verified Long-Term Findings (Calyx)\n%s\n", digest)
		}
	}
	if h.cfg.Todos != nil {
		if active := strings.TrimSpace(h.cfg.Todos.ActiveSummary(1600)); active != "" {
			fmt.Fprintf(&b, "\n### Active Session Checklist\n%s\n", active)
		}
	}
	if h.cfg.GoalAnchor != nil {
		if doc := strings.TrimSpace(h.cfg.GoalAnchor()); doc != "" {
			fmt.Fprintf(&b, "\n### Active Workspace Goal Document\n%s\n", clipString(doc, 2200))
		}
	}
	fmt.Fprintf(&b, "\nDo NOT repeat %s(%s). Choose a genuinely different next step that advances the overarching goal above, or report cleanly if blocked on external user action.", loopedTool, firstLineClip(loopedArgs, 100))
	return strings.TrimSpace(b.String())
}

// RunReadOnlyWorker executes a bounded read-only sub-agent turn loop on eng
// using the harness's ReadOnlyTools and ExecTool(..., true), with truncated
// tool-call JSON recovery, repeat-call loop guarding, and read-span dedup.
func (h *Harness) RunReadOnlyWorker(ctx context.Context, eng engine.Engine, systemPrompt, prompt string, maxSteps int) (string, error) {
	if maxSteps <= 0 {
		maxSteps = 8
	}
	msgs := []engine.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: prompt},
	}
	seenIdentical := map[string]int{}
	readSpans := map[string][][2]int{}
	lastCallSig := ""
	consecutiveSame := 0
	jsonRetries := 0
	var lastText string

	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return lastText, ctx.Err()
		}
		rep, err := eng.Chat(ctx, engine.Request{
			Messages:   msgs,
			Tools:      h.cfg.ReadOnlyTools,
			Slot:       -1,
			ContextKey: h.cfg.ContextKey,
		}, nil)
		if err != nil {
			if jsonRetries < 2 && isTruncatedToolCallErr(err) && step+1 < maxSteps {
				jsonRetries++
				msgs = append(msgs, engine.Message{
					Role:    "user",
					Content: "[worker: previous tool call JSON was truncated; retry with a smaller tool call.]",
				})
				continue
			}
			return lastText, err
		}
		if ctx.Err() != nil && (rep.Finish == "stopped" || (strings.TrimSpace(rep.Content) == "" && len(rep.ToolCalls) == 0)) {
			return lastText, ctx.Err()
		}
		if rep.Content != "" {
			lastText = rep.Content
		}
		if bad := invalidToolCallNames(rep.ToolCalls); len(bad) > 0 {
			if jsonRetries < 2 && step+1 < maxSteps {
				jsonRetries++
				msgs = append(msgs, engine.Message{
					Role:    "user",
					Content: fmt.Sprintf("[worker: invalid/truncated JSON in %s; retry with valid JSON arguments.]", strings.Join(bad, ", ")),
				})
				continue
			}
			return lastText, fmt.Errorf("truncated tool-call JSON (%s)", strings.Join(bad, ", "))
		}
		msgs = append(msgs, engine.Message{Role: "assistant", Content: rep.Content, ToolCalls: rep.ToolCalls})
		if len(rep.ToolCalls) == 0 {
			return rep.Content, nil
		}
		for _, tc := range rep.ToolCalls {
			sig := tc.Function.Name + ":" + strings.TrimSpace(tc.Function.Arguments)
			if sig == lastCallSig {
				consecutiveSame++
			} else {
				lastCallSig = sig
				consecutiveSame = 1
			}
			readPath, reqStart, reqEnd, hasRange := parseReadFileSpan(tc.Function.Name, tc.Function.Arguments)

			var res ToolResult
			switch {
			case consecutiveSame >= 2 || seenIdentical[sig] >= 2:
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("loop guard: repeated %s call already ran — inspect a different file/range or summarize your findings now.", tc.Function.Name),
					Denied: true,
				}
			case hasRange && spanAlreadyCovered(readSpans[readPath], reqStart, reqEnd):
				seenIdentical[sig]++
				res = ToolResult{
					Output: fmt.Sprintf("[already read %s lines %d-%d earlier — inspect a different section or summarize now]", readPath, reqStart, reqEnd),
					Denied: true,
				}
			default:
				res = h.cfg.ExecTool(ctx, tc.Function.Name, tc.Function.Arguments, true)
				seenIdentical[sig]++
				if tc.Function.Name == "read_file" && !res.Denied {
					if rp, s, e, ok := parseReturnedReadSpan(readPath, res.Output); ok {
						readSpans[rp] = append(readSpans[rp], [2]int{s, e})
					}
				}
			}
			callID := tc.ID
			if callID == "" {
				callID = fmt.Sprintf("wcall_%d_%s", step, tc.Function.Name)
			}
			msgs = append(msgs, engine.Message{Role: "tool", Content: res.Output, ToolCallID: callID, Name: tc.Function.Name})
		}
	}
	return lastText, nil
}

func (h *Harness) buildWindow() []engine.Message {
	msgs := make([]engine.Message, 0, 16)
	msgs = append(msgs, engine.Message{Role: "system", Content: h.cfg.Band1})
	if h.cfg.Store != nil {
		for _, m := range h.cfg.Store.Messages() {
			if len(m.ToolCalls) > 0 {
				sanitized := make([]engine.ToolCall, len(m.ToolCalls))
				copy(sanitized, m.ToolCalls)
				for i := range sanitized {
					a := strings.TrimSpace(sanitized[i].Function.Arguments)
					if a == "" || !json.Valid([]byte(a)) {
						sanitized[i].Function.Arguments = "{}"
					}
				}
				m.ToolCalls = sanitized
			}
			msgs = append(msgs, m)
		}
	}
	return msgs
}

func invalidToolCallNames(calls []engine.ToolCall) []string {
	var bad []string
	for _, tc := range calls {
		a := strings.TrimSpace(tc.Function.Arguments)
		if a != "" && !json.Valid([]byte(a)) {
			name := tc.Function.Name
			if name == "" {
				name = "tool"
			}
			bad = append(bad, name)
		}
	}
	return bad
}

func unwrapHarnessToolCall(name, rawArgs string) (string, string) {
	if name != "call_tool" {
		return name, rawArgs
	}
	var m map[string]any
	if json.Unmarshal([]byte(rawArgs), &m) != nil {
		return name, rawArgs
	}
	inner, _ := m["name"].(string)
	inner = strings.TrimSpace(inner)
	if inner == "" {
		return name, rawArgs
	}
	if sub, ok := m["args"]; ok && sub != nil {
		if b, err := json.Marshal(sub); err == nil {
			return inner, string(b)
		}
	}
	return inner, "{}"
}

func isPureReadTool(name string) bool {
	switch name {
	case "read_file", "grep", "find_files":
		return true
	default:
		return false
	}
}

func isParallelSafeReadTool(name string) bool {
	switch name {
	case "read_file", "grep", "find_files", "list_tools", "web_search", "web_fetch":
		return true
	default:
		return false
	}
}

func hasAnyTool(tools []engine.Tool, names ...string) bool {
	for _, t := range tools {
		for _, n := range names {
			if t.Function.Name == n {
				return true
			}
		}
	}
	return false
}

func filterTools(tools []engine.Tool, withheld map[string]bool) []engine.Tool {
	if len(withheld) == 0 || len(tools) == 0 {
		return tools
	}
	out := make([]engine.Tool, 0, len(tools))
	for _, t := range tools {
		if !withheld[t.Function.Name] {
			out = append(out, t)
		}
	}
	// Never withhold ALL tools at once — if everything was withheld, keep full set.
	if len(out) == 0 {
		return tools
	}
	return out
}

var unactedPlanRe = regexp.MustCompile(`(?i)^\s*(let me|i['’]?ll|i will|first[,\s]+(?:let me|i['’]?ll|i will)|checking |inspecting |reading |looking at |now i understand|now let me|i need to )`)

func looksLikeUnactedPlan(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" || len(trimmed) > 500 {
		return false
	}
	return unactedPlanRe.MatchString(trimmed)
}

// looksLikeTruncatedOrUnactedStop detects mid-turn zero-tool stops where the model
// either stopped mid-sentence (e.g. unbalanced backtick/paren or trailing colon) or
// narrated an unacted plan without having made any edits yet.
func looksLikeTruncatedOrUnactedStop(text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	if looksLikeUnactedPlan(trimmed) {
		return true
	}
	// Truncated mid-sentence / unbalanced inline code backtick or open paren.
	if len(trimmed) < 600 {
		last := trimmed[len(trimmed)-1]
		if last == ':' || last == '(' || last == '`' || strings.Count(trimmed, "`")%2 == 1 {
			return true
		}
	}
	return false
}

func lowBudgetDirective(editsMade int, hadGreenCheck, dirtySinceCheck, lastCheckFailed bool) string {
	switch {
	case editsMade == 0:
		return "stop exploratory debugging, apply your pending source fix with edit_file now, and re-run verification."
	case hadGreenCheck && !dirtySinceCheck && !lastCheckFailed:
		return "verification is already green — wrap up and report your final summary now."
	default:
		return "finish your targeted fix and run verification now, then report your final summary."
	}
}

func looksLikeSourceEditShell(rawArgs string) bool {
	cmd := extractCommandArg(rawArgs)
	if cmd == "" {
		cmd = rawArgs
	}
	if isTmpScratchCommand(cmd) {
		return false
	}
	s := strings.ToLower(stripHeredocBodies(cmd))
	for _, phrase := range []string{"sed -i", "git apply"} {
		if hasShellCommandPhrase(s, phrase) {
			return true
		}
	}
	if hasShellCommandWord(s, "patch") {
		return true
	}
	if hasFileOutputRedirect(s) {
		for _, ext := range []string{".py", ".go", ".ts", ".tsx", ".js", ".jsx", ".rs", ".c", ".cc", ".cpp", ".h", ".hpp", ".java", ".rb", ".php", ".cs", ".swift", ".kt"} {
			if strings.Contains(s, ext) {
				return true
			}
		}
	}
	return false
}

// stripHeredocBodies removes lines inside shell heredoc bodies (e.g. <<'EOF'...EOF)
// so Python comparison operators like `a > b` inside a probe script are never
// mistaken for shell file-output redirections.
func stripHeredocBodies(cmd string) string {
	lines := strings.Split(cmd, "\n")
	var out []string
	var delim string
	for _, line := range lines {
		if delim != "" {
			if strings.TrimSpace(line) == delim {
				delim = ""
			}
			continue
		}
		out = append(out, line)
		if idx := strings.Index(line, "<<"); idx >= 0 {
			rest := line[idx+2:]
			if strings.HasPrefix(rest, "<") {
				continue // here-string <<<
			}
			rest = strings.TrimLeft(rest, "- \t")
			if rest == "" {
				continue
			}
			var tok string
			if rest[0] == '\'' || rest[0] == '"' {
				q := rest[0]
				if end := strings.IndexByte(rest[1:], q); end > 0 {
					tok = rest[1 : 1+end]
				}
			} else {
				fields := strings.FieldsFunc(rest, func(r rune) bool {
					return r == ' ' || r == '\t' || r == ';' || r == '&' || r == '|' || r == ')'
				})
				if len(fields) > 0 {
					tok = strings.TrimPrefix(fields[0], `\`)
				}
			}
			if tok != "" {
				delim = tok
			}
		}
	}
	return strings.Join(out, "\n")
}

// isTmpOnlyShellWrite reports whether a shell command's file redirects write
// exclusively to top-level temporary probe files (/tmp/<file> or $TMPDIR/<file>)
// and perform no in-place workspace edits. Writing /tmp/probe*.py scratch scripts
// must not count as workspace source progress or reset loop/scratchpad guards,
// while writes inside workspaces living under /tmp/<tmpdir>/work/... still count.
func isTmpOnlyShellWrite(cmd string) bool {
	shellLines := stripHeredocBodies(cmd)
	s := strings.ToLower(shellLines)
	for _, phrase := range []string{"sed -i", "git checkout", "git reset", "git apply"} {
		if hasShellCommandPhrase(s, phrase) {
			return false
		}
	}
	for _, verb := range []string{"rm", "mv", "cp", "tee", "chmod", "mkdir", "touch"} {
		if hasShellCommandWord(s, verb) {
			return false
		}
	}
	cleaned := s
	for _, harmless := range []string{
		"2>&1", "1>&2", ">&1", ">&2",
		"&>/dev/null", "&> /dev/null",
		"2>/dev/null", "2> /dev/null",
		">/dev/null", "> /dev/null",
	} {
		cleaned = strings.ReplaceAll(cleaned, harmless, " ")
	}
	foundRedirect := false
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] != '>' {
			continue
		}
		if i > 0 && cleaned[i-1] == '>' {
			continue
		}
		if i > 0 {
			prev := cleaned[i-1]
			if prev == '-' || prev == '=' || prev == '<' {
				continue
			}
		}
		if i+1 < len(cleaned) {
			next := cleaned[i+1]
			if next == '=' || next == '&' {
				continue
			}
		}
		j := i + 1
		if j < len(cleaned) && cleaned[j] == '>' {
			j++
		}
		for j < len(cleaned) && (cleaned[j] == ' ' || cleaned[j] == '\t') {
			j++
		}
		if j >= len(cleaned) {
			continue
		}
		c := cleaned[j]
		if c >= '0' && c <= '9' {
			continue
		}
		foundRedirect = true
		rest := strings.TrimLeft(cleaned[j:], `"'`)
		end := strings.IndexAny(rest, " \t\n;&|)'\"")
		target := rest
		if end >= 0 {
			target = rest[:end]
		}
		var rel string
		switch {
		case strings.HasPrefix(target, "/tmp/"):
			rel = strings.TrimPrefix(target, "/tmp/")
		case strings.HasPrefix(target, "$tmpdir/"):
			rel = strings.TrimPrefix(target, "$tmpdir/")
		case strings.HasPrefix(target, "${tmpdir}/"):
			rel = strings.TrimPrefix(target, "${tmpdir}/")
		default:
			return false
		}
		// Reject nested workspace paths like /tmp/sw2-xxx/work/src/foo.py.
		if rel == "" || strings.Contains(rel, "/") {
			return false
		}
	}
	return foundRedirect
}

// isTmpScratchCommand reports whether a shell command operates exclusively in
// scratch temp paths (/tmp/<file>, $TMPDIR/<file>, or a dedicated temp scratch
// subdir like `cd /tmp/dbg && cat > dbg2.py` or `cd /tmp/dbg && sed -i ...`),
// while returning false for real workspaces that happen to live under
// `/tmp/<tmpdir>/work/...`.
func isTmpScratchCommand(cmd string) bool {
	if isTmpOnlyShellWrite(cmd) {
		return true
	}
	shellLines := strings.ToLower(stripHeredocBodies(cmd))
	// Reject if any segment explicitly references a repo workspace path (/work).
	if strings.Contains(shellLines, "/work") || strings.Contains(shellLines, "git apply") ||
		strings.Contains(shellLines, "git checkout") || strings.Contains(shellLines, "git reset") {
		return false
	}
	// Detect commands whose working directory is explicitly switched into /tmp
	// or a dedicated scratch subdir under /tmp/ (e.g. `cd /tmp/dbg && ...`).
	for _, seg := range strings.FieldsFunc(shellLines, func(r rune) bool {
		return r == '\n' || r == ';' || r == '&' || r == '|'
	}) {
		fields := strings.Fields(seg)
		if len(fields) >= 2 && fields[0] == "cd" {
			dir := strings.Trim(fields[1], `"'`)
			if dir == "/tmp" || dir == "$tmpdir" || dir == "${tmpdir}" {
				return true
			}
			for _, pfx := range []string{"/tmp/", "$tmpdir/", "${tmpdir}/"} {
				if strings.HasPrefix(dir, pfx) {
					sub := strings.TrimSuffix(strings.TrimPrefix(dir, pfx), "/")
					if sub != "" && !strings.Contains(sub, "/") {
						return true
					}
				}
			}
		}
	}
	return false
}

func looksLikeMutatingShell(rawArgs string) bool {
	cmd := extractCommandArg(rawArgs)
	if cmd == "" {
		cmd = rawArgs
	}
	if isTmpScratchCommand(cmd) {
		return false
	}
	s := strings.ToLower(stripHeredocBodies(cmd))
	if hasFileOutputRedirect(s) {
		return true
	}
	for _, verb := range []string{"rm", "mv", "cp", "tee", "chmod", "mkdir", "touch"} {
		if hasShellCommandWord(s, verb) {
			return true
		}
	}
	for _, phrase := range []string{"sed -i", "git checkout", "git reset", "git apply"} {
		if hasShellCommandPhrase(s, phrase) {
			return true
		}
	}
	return false
}

// hasShellCommandWord matches a standalone shell command word (e.g. `rm -rf`,
// `&& mv a b`) while rejecting flags or substrings like `docker run --rm --network`.
func hasShellCommandWord(s, word string) bool {
	wlen := len(word)
	for i := 0; i+wlen <= len(s); {
		idx := strings.Index(s[i:], word)
		if idx < 0 {
			return false
		}
		pos := i + idx
		beforeOK := pos == 0 || isShellCmdBoundary(s[pos-1])
		end := pos + wlen
		afterOK := end < len(s) && (s[end] == ' ' || s[end] == '\t')
		if beforeOK && afterOK {
			return true
		}
		i = pos + 1
	}
	return false
}

func hasShellCommandPhrase(s, phrase string) bool {
	plen := len(phrase)
	for i := 0; i+plen <= len(s); {
		idx := strings.Index(s[i:], phrase)
		if idx < 0 {
			return false
		}
		pos := i + idx
		beforeOK := pos == 0 || isShellCmdBoundary(s[pos-1])
		end := pos + plen
		afterOK := end == len(s) || s[end] == ' ' || s[end] == '\t' || s[end] == ';' || s[end] == '&' || s[end] == '|' || s[end] == ')'
		if beforeOK && afterOK {
			return true
		}
		i = pos + 1
	}
	return false
}

func isShellCmdBoundary(b byte) bool {
	return b == ' ' || b == '\t' || b == '\n' || b == ';' || b == '&' || b == '|' || b == '(' || b == '"' || b == '\''
}

func extractCommandArg(rawArgs string) string {
	var m map[string]any
	if json.Unmarshal([]byte(rawArgs), &m) == nil {
		if c, ok := m["command"].(string); ok {
			return c
		}
	}
	return ""
}

// hasFileOutputRedirect detects genuine shell file-write redirections (> file,
// >> file) while ignoring harmless stderr/null redirects (2>&1, 1>&2, 2>/dev/null,
// >/dev/null, &>/dev/null) and comparison/arrow operators (>=, ->, =>, !=).
func hasFileOutputRedirect(s string) bool {
	cleaned := s
	for _, harmless := range []string{
		"2>&1", "1>&2", ">&1", ">&2",
		"&>/dev/null", "&> /dev/null",
		"2>/dev/null", "2> /dev/null",
		">/dev/null", "> /dev/null",
	} {
		cleaned = strings.ReplaceAll(cleaned, harmless, " ")
	}
	for i := 0; i < len(cleaned); i++ {
		if cleaned[i] != '>' {
			continue
		}
		// Skip >> second char (already inspected on first >).
		if i > 0 && cleaned[i-1] == '>' {
			continue
		}
		// Ignore arrows and comparison operators: ->, =>, >=, <>
		if i > 0 {
			prev := cleaned[i-1]
			if prev == '-' || prev == '=' || prev == '<' {
				continue
			}
		}
		if i+1 < len(cleaned) {
			next := cleaned[i+1]
			if next == '=' || next == '&' {
				continue
			}
		}
		// Ignore > inside simple python/grep expressions like "x > 0" where > is
		// followed by space + digit (unlikely file target compared to redirect).
		j := i + 1
		if j < len(cleaned) && cleaned[j] == '>' {
			j++
		}
		for j < len(cleaned) && (cleaned[j] == ' ' || cleaned[j] == '\t') {
			j++
		}
		if j >= len(cleaned) {
			continue
		}
		// Must look like a file path / quote / var / tilde, not a bare number comparison.
		c := cleaned[j]
		if c >= '0' && c <= '9' {
			continue
		}
		return true
	}
	return false
}

func shellOutputFailed(out string) bool {
	first := firstLineClip(strings.TrimSpace(out), 80)
	if !strings.HasPrefix(first, "exit ") {
		return false
	}
	rest := strings.TrimSpace(strings.TrimPrefix(first, "exit "))
	fields := strings.Fields(rest)
	return len(fields) > 0 && fields[0] != "0"
}

func shellOutputEmpty(out string) bool {
	trimmed := strings.TrimSpace(out)
	return trimmed == "" || trimmed == "exit 0" || strings.HasPrefix(trimmed, "exit 0\n(empty output")
}

func extractTargetArg(rawArgs string) string {
	var m map[string]any
	if json.Unmarshal([]byte(rawArgs), &m) != nil {
		return ""
	}
	if s, ok := m["target"].(string); ok {
		return s
	}
	return ""
}

func isTruncatedToolCallErr(err error) bool {
	if err == nil {
		return false
	}
	s := strings.ToLower(err.Error())
	return strings.Contains(s, "parse tool call") ||
		strings.Contains(s, "tool call arguments") ||
		(strings.Contains(s, "server_error") && strings.Contains(s, "json"))
}

func shortHash(s string) string {
	sum := sha1.Sum([]byte(s))
	return hex.EncodeToString(sum[:6])
}

var timingNoiseRe = regexp.MustCompile(`\b\d+\.\d+s\b`)
var narrowPytestRe = regexp.MustCompile(`([A-Za-z0-9_./-]+\.py)::[A-Za-z0-9_.:-]+`)

// checkFailureSignature extracts a timing-stripped hash of key failure/error lines
// from test output so identical failure loops are detected deterministically.
func checkFailureSignature(output string) string {
	var sigLines []string
	for _, raw := range strings.Split(output, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		if strings.HasPrefix(line, "FAILED ") ||
			strings.HasPrefix(line, "ERROR ") ||
			strings.HasPrefix(line, "E   ") ||
			strings.HasPrefix(line, "--- FAIL:") ||
			strings.Contains(line, "AssertionError") ||
			strings.Contains(line, "TypeError:") ||
			strings.Contains(line, "ValueError:") ||
			strings.Contains(line, "AttributeError:") ||
			strings.Contains(line, "KeyError:") ||
			strings.Contains(line, " failed") {
			norm := timingNoiseRe.ReplaceAllString(line, "Xs")
			sigLines = append(sigLines, norm)
			if len(sigLines) >= 12 {
				break
			}
		}
	}
	if len(sigLines) == 0 {
		trimmed := strings.TrimSpace(timingNoiseRe.ReplaceAllString(output, "Xs"))
		if trimmed == "" {
			return ""
		}
		if len(trimmed) > 512 {
			trimmed = trimmed[len(trimmed)-512:]
		}
		return shortHash(trimmed)
	}
	return shortHash(strings.Join(sigLines, "\n"))
}

// extractNarrowPytestFile returns the enclosing test file when a command targeted
// a single pytest node (e.g. `pytest-verify tests/foo_test.py::TestA::test_b`),
// and "" when the command already ran a whole file or directory.
func extractNarrowPytestFile(cmd string) string {
	if !strings.Contains(cmd, "pytest") {
		return ""
	}
	m := narrowPytestRe.FindStringSubmatch(cmd)
	if len(m) < 2 {
		return ""
	}
	return m[1]
}

var pythonScratchpadRe = regexp.MustCompile(`(?i)\bpython3?\s+(-c\b|[^\n]*<<)`)
var readOnlyShellProbeRe = regexp.MustCompile(`(?i)(?:^|[;&|]\s*)(grep|rg|sed\s+-n|cat|head|tail|awk|find|ls|git\s+(?:status|diff|log|show))\b`)
var readHeaderSpanRe = regexp.MustCompile(`^([^\n(]+?)\s+\(lines\s+(\d+)-(\d+)\s+of\s+\d+\):`)

func looksLikePythonScratchpad(rawArgs string) bool {
	cmd := extractCommandArg(rawArgs)
	if cmd == "" {
		cmd = rawArgs
	}
	lowFull := strings.ToLower(cmd)
	if isTmpScratchCommand(cmd) && !strings.Contains(lowFull, "pytest") && !strings.Contains(lowFull, "unittest") &&
		(strings.Contains(lowFull, ".py") || strings.Contains(lowFull, "python")) {
		return true
	}
	firstLine := cmd
	if nl := strings.IndexByte(firstLine, '\n'); nl >= 0 {
		firstLine = firstLine[:nl]
	}
	if !pythonScratchpadRe.MatchString(firstLine) {
		return false
	}
	low := strings.ToLower(firstLine)
	if strings.Contains(low, "pytest") || strings.Contains(low, "unittest") {
		return false
	}
	if strings.Contains(low, "<<") {
		return true
	}
	if strings.Contains(low, "sed -i") || strings.Contains(low, "git apply") || strings.Contains(low, " rm ") {
		return false
	}
	return true
}

func looksLikeReadOnlyShell(toolName, rawArgs string) bool {
	if toolName != "run_shell" {
		return false
	}
	low := strings.ToLower(rawArgs)
	if strings.Contains(low, "pytest") || strings.Contains(low, "unittest") ||
		strings.Contains(low, "go test") || looksLikeMutatingShell(low) ||
		looksLikePythonScratchpad(rawArgs) {
		return false
	}
	return readOnlyShellProbeRe.MatchString(rawArgs)
}

func extractPathArg(rawArgs string) string {
	var m map[string]any
	if json.Unmarshal([]byte(rawArgs), &m) != nil {
		return ""
	}
	p, _ := m["path"].(string)
	return strings.TrimPrefix(strings.TrimSpace(p), "./")
}

func parseReadFileSpan(toolName, rawArgs string) (path string, start, end int, ok bool) {
	if toolName != "read_file" {
		return "", 0, 0, false
	}
	var m map[string]any
	if json.Unmarshal([]byte(rawArgs), &m) != nil {
		return "", 0, 0, false
	}
	p, _ := m["path"].(string)
	p = strings.TrimPrefix(strings.TrimSpace(p), "./")
	if p == "" {
		return "", 0, 0, false
	}
	sVal, hasS := m["start_line"].(float64)
	eVal, hasE := m["end_line"].(float64)
	if !hasS || !hasE {
		return p, 0, 0, false
	}
	s, e := int(sVal), int(eVal)
	if s < 1 {
		s = 1
	}
	if e < s {
		e = s
	}
	return p, s, e, true
}

func parseReturnedReadSpan(fallbackPath, output string) (path string, start, end int, ok bool) {
	m := readHeaderSpanRe.FindStringSubmatch(output)
	if len(m) != 4 {
		return "", 0, 0, false
	}
	p := strings.TrimPrefix(strings.TrimSpace(m[1]), "./")
	if p == "" {
		p = fallbackPath
	}
	var s, e int
	if _, err := fmt.Sscanf(m[2]+" "+m[3], "%d %d", &s, &e); err != nil || s < 1 || e < s {
		return "", 0, 0, false
	}
	return p, s, e, true
}

func spanAlreadyCovered(spans [][2]int, start, end int) bool {
	for _, sp := range spans {
		if sp[0] <= start && sp[1] >= end {
			return true
		}
	}
	return false
}

func commandMentionsTestFile(cmds []string, testPath string) bool {
	if len(cmds) == 0 || testPath == "" {
		return false
	}
	norm := strings.TrimPrefix(strings.TrimSpace(testPath), "./")
	base := norm
	if i := strings.LastIndex(base, "/"); i >= 0 {
		base = base[i+1:]
	}
	for _, c := range cmds {
		if strings.Contains(c, norm) || (base != "" && strings.Contains(c, base)) {
			// A narrow node run (`test_setup.py::test_one`) does not count as covering the whole sibling file.
			if strings.Contains(c, base+"::") {
				continue
			}
			return true
		}
	}
	return false
}

var testClaimRe = regexp.MustCompile(`(?i)\b(all tests pass(?:ed|ing)?|tests? (?:now )?pass(?:ed|ing)?|build succeeded|compiled cleanly|go test .* passed)\b`)

// ClaimsTestsPassed reports whether text asserts that tests or builds succeeded.
func ClaimsTestsPassed(text string) bool {
	return testClaimRe.MatchString(text)
}

func firstLineClip(s string, maxLen int) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return clipString(s, maxLen)
}

func clipString(s string, maxLen int) string {
	if maxLen <= 0 || len(s) <= maxLen {
		return s
	}
	if maxLen <= 3 {
		return s[:maxLen]
	}
	return s[:maxLen-3] + "..."
}
