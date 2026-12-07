package keeper

import (
	"context"
	"fmt"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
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
	Took          time.Duration `json:"took"`
}

// Event is emitted live by a Harness to any TUI, phone, or script listener.
type Event struct {
	Kind    string        `json:"kind"` // "delta", "tool_call", "tool_result", "diff", "worker", "numbers", "warning", "fact"
	Text    string        `json:"text,omitempty"`
	Tool    string        `json:"tool,omitempty"`
	Args    string        `json:"args,omitempty"`
	Diff    string        `json:"diff,omitempty"`
	Worker  *WorkerStatus `json:"worker,omitempty"`
	Numbers *TurnNumbers  `json:"numbers,omitempty"`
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
	// Label prefixes harness warnings/nudges (defaults to "beeKeeper").
	Label string
	// OnEvent receives live streaming, tool, diff, worker, and telemetry events.
	OnEvent func(Event)
	// MaxSteps caps tool iterations per user turn (default 24).
	MaxSteps int
}

// Harness is beeKeeper's unified 3-band KV-cache-preserving interactive agent
// runtime: branching SessionStore, loop control, unbacked-claim verification,
// auto-compaction at 80% context, and read-only worker execution.
type Harness struct {
	cfg   HarnessConfig
	label string

	mu       sync.Mutex
	lastNums TurnNumbers
}

// NewHarness initializes a Harness with an immutable Band-1 prefix.
func NewHarness(cfg HarnessConfig) *Harness {
	if cfg.MaxSteps <= 0 {
		cfg.MaxSteps = 24
	}
	if cfg.ClaimsCheck == nil {
		cfg.ClaimsCheck = ClaimsTestsPassed
	}
	label := strings.TrimSpace(cfg.Label)
	if label == "" {
		label = "beeKeeper"
	}
	return &Harness{cfg: cfg, label: label}
}

// Band1 returns the immutable Band-1 system prompt.
func (h *Harness) Band1() string { return h.cfg.Band1 }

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
	if h.cfg.Store == nil {
		return ""
	}
	return h.cfg.Store.Compact()
}

// Turn runs one full user turn: preprocess -> append -> multi-step tool loop
// with loop breaking, unbacked-claim checking, and 80% auto-compaction.
func (h *Harness) Turn(ctx context.Context, userPrompt string) (string, error) {
	expanded := userPrompt
	if h.cfg.PreprocessPrompt != nil {
		expanded = h.cfg.PreprocessPrompt(userPrompt)
	}
	if _, err := h.cfg.Store.Append(TreeNode{Role: "user", Content: expanded}); err != nil {
		return "", err
	}

	seenCalls := map[string]int{}
	hadGreenCheck := false
	var lastText string

	for step := 0; step < h.cfg.MaxSteps; step++ {
		if ctx.Err() != nil {
			return lastText, ctx.Err()
		}
		msgs := h.buildWindow()
		eng, model, ctxLen := h.cfg.Engine()

		var streamed strings.Builder
		rep, err := eng.Chat(ctx, engine.Request{
			Messages: msgs,
			Tools:    h.cfg.Tools,
			Slot:     0,
		}, func(delta string) {
			streamed.WriteString(delta)
			h.Emit(Event{Kind: "delta", Text: delta})
		})
		if err != nil {
			return lastText, err
		}

		nums := TurnNumbers{
			Model:         model,
			PromptTokens:  rep.Numbers.Prompt,
			CachedTokens:  rep.Numbers.Cached,
			GenTokens:     rep.Numbers.Completion,
			ContextLength: ctxLen,
			Took:          rep.Numbers.Took,
		}
		h.mu.Lock()
		h.lastNums = nums
		h.mu.Unlock()
		h.Emit(Event{Kind: "numbers", Numbers: &nums})

		// Auto-compact Band 2 if prompt usage crossed 80% of the active context window.
		if ctxLen > 0 && rep.Numbers.Prompt > (ctxLen*4)/5 {
			if summary := h.Compact(); summary != "" {
				h.Emit(Event{Kind: "fact", Text: "compacted older turns: " + firstLineClip(summary, 90)})
			}
		}

		text := rep.Content
		if text == "" {
			text = streamed.String()
		}
		lastText = text

		if _, err := h.cfg.Store.Append(TreeNode{
			Role:      "assistant",
			Content:   text,
			ToolCalls: rep.ToolCalls,
			Model:     model,
		}); err != nil {
			return lastText, err
		}

		if len(rep.ToolCalls) == 0 {
			if !hadGreenCheck && h.cfg.ClaimsCheck != nil && h.cfg.ClaimsCheck(text) {
				warn := fmt.Sprintf("[%s: unbacked claim — no passing test/build receipt ran in this turn; use /check or run_check to verify]", h.label)
				h.Emit(Event{Kind: "warning", Text: warn})
				lastText = strings.TrimSpace(text) + "\n\n" + warn
			}
			return lastText, nil
		}

		for _, tc := range rep.ToolCalls {
			sig := tc.Function.Name + ":" + strings.TrimSpace(tc.Function.Arguments)
			seenCalls[sig]++
			h.Emit(Event{Kind: "tool_call", Tool: tc.Function.Name, Args: clipString(tc.Function.Arguments, 240)})

			var res ToolResult
			if seenCalls[sig] >= 3 {
				res = ToolResult{
					Output: fmt.Sprintf("loop guard: repeated identical call %s %d times; stop repeating this call and try a different approach or summarize what is blocked.", tc.Function.Name, seenCalls[sig]),
					Denied: true,
				}
			} else {
				res = h.cfg.ExecTool(ctx, tc.Function.Name, tc.Function.Arguments, false)
				if seenCalls[sig] == 2 {
					res.Output += fmt.Sprintf("\n[%s: you just ran this exact call twice — change your approach if you are stuck]", h.label)
				}
			}
			if res.Check != nil && res.Check.Passed {
				hadGreenCheck = true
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
		}
	}
	warn := fmt.Sprintf("[%s: reached max %d tool steps for this turn]", h.label, h.cfg.MaxSteps)
	h.Emit(Event{Kind: "warning", Text: warn})
	return lastText + "\n" + warn, nil
}

// RunReadOnlyWorker executes a bounded read-only sub-agent turn loop on eng
// using the harness's ReadOnlyTools and ExecTool(..., true).
func (h *Harness) RunReadOnlyWorker(ctx context.Context, eng engine.Engine, systemPrompt, prompt string, maxSteps int) (string, error) {
	if maxSteps <= 0 {
		maxSteps = 8
	}
	msgs := []engine.Message{
		{Role: "system", Content: systemPrompt},
		{Role: "user", Content: prompt},
	}
	for step := 0; step < maxSteps; step++ {
		if ctx.Err() != nil {
			return "", ctx.Err()
		}
		rep, err := eng.Chat(ctx, engine.Request{
			Messages: msgs,
			Tools:    h.cfg.ReadOnlyTools,
			Slot:     0,
		}, nil)
		if err != nil {
			return "", err
		}
		msgs = append(msgs, engine.Message{Role: "assistant", Content: rep.Content, ToolCalls: rep.ToolCalls})
		if len(rep.ToolCalls) == 0 {
			return rep.Content, nil
		}
		for _, tc := range rep.ToolCalls {
			res := h.cfg.ExecTool(ctx, tc.Function.Name, tc.Function.Arguments, true)
			callID := tc.ID
			if callID == "" {
				callID = fmt.Sprintf("wcall_%d_%s", step, tc.Function.Name)
			}
			msgs = append(msgs, engine.Message{Role: "tool", Content: res.Output, ToolCallID: callID, Name: tc.Function.Name})
		}
	}
	return msgs[len(msgs)-1].Content, nil
}

func (h *Harness) buildWindow() []engine.Message {
	msgs := make([]engine.Message, 0, 16)
	msgs = append(msgs, engine.Message{Role: "system", Content: h.cfg.Band1})
	if h.cfg.Store != nil {
		msgs = append(msgs, h.cfg.Store.Messages()...)
	}
	return msgs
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
