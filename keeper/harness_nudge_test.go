package keeper

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

type nudgeScriptEngine struct {
	mu      sync.Mutex
	calls   int
	onCall  func(call int, ctx context.Context, req engine.Request, emit func(string)) (engine.Reply, error)
}

func (e *nudgeScriptEngine) Attach(ctx context.Context, p engine.Profile) (engine.Share, error) {
	return engine.Share{}, nil
}

func (e *nudgeScriptEngine) Share() engine.Share { return engine.Share{} }

func (e *nudgeScriptEngine) Chat(ctx context.Context, req engine.Request, emit func(string)) (engine.Reply, error) {
	e.mu.Lock()
	e.calls++
	n := e.calls
	e.mu.Unlock()
	return e.onCall(n, ctx, req, emit)
}

func TestHarnessMidStreamNudgeInterruptsAndSteers(t *testing.T) {
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	startedStep1 := make(chan struct{})
	var seenMsgsStep2 []engine.Message
	var nudgeEvents []string
	var evMu sync.Mutex

	eng := &nudgeScriptEngine{
		onCall: func(call int, ctx context.Context, req engine.Request, emit func(string)) (engine.Reply, error) {
			if call == 1 {
				if emit != nil {
					emit("I am going to configure postgres")
				}
				close(startedStep1)
				<-ctx.Done()
				return engine.Reply{}, ctx.Err()
			}
			seenMsgsStep2 = append([]engine.Message(nil), req.Messages...)
			if emit != nil {
				emit("Switched to sqlite cleanly.")
			}
			return engine.Reply{Content: "Switched to sqlite cleanly."}, nil
		},
	}

	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "You are a test agent.",
		DisableVerifyNudge: true,
		Engine:             func() (engine.Engine, string, int) { return eng, "test-mind", 65536 },
		OnEvent: func(ev Event) {
			if ev.Kind == "nudge" {
				evMu.Lock()
				nudgeEvents = append(nudgeEvents, ev.Text)
				evMu.Unlock()
			}
		},
	})

	done := make(chan struct{})
	var reply string
	var turnErr error
	go func() {
		reply, turnErr = h.Turn(context.Background(), "Set up the database.")
		close(done)
	}()

	select {
	case <-startedStep1:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for step 1 to start streaming")
	}

	// Nudge mid-thought / mid-stream!
	h.Nudge("actually use sqlite instead of postgres")

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for steered turn to finish")
	}
	if turnErr != nil {
		t.Fatalf("Turn returned unexpected error: %v", turnErr)
	}
	if reply != "Switched to sqlite cleanly." {
		t.Fatalf("unexpected final reply: %q", reply)
	}
	evMu.Lock()
	defer evMu.Unlock()
	if len(nudgeEvents) != 1 || nudgeEvents[0] != "actually use sqlite instead of postgres" {
		t.Fatalf("unexpected nudge events: %+v", nudgeEvents)
	}

	// Verify step 2 received both the interrupted partial assistant text and the live user nudge.
	var sawPartial, sawNudge bool
	for _, m := range seenMsgsStep2 {
		if m.Role == "assistant" && strings.Contains(m.Content, "configure postgres") && strings.Contains(m.Content, "interrupted by user") {
			sawPartial = true
		}
		if m.Role == "user" && strings.Contains(m.Content, "use sqlite instead of postgres") {
			sawNudge = true
		}
	}
	if !sawPartial || !sawNudge {
		t.Fatalf("step 2 missing partial (%v) or nudge (%v): %+v", sawPartial, sawNudge, seenMsgsStep2)
	}
}

func TestHarnessMidToolNudgeInjectsAfterToolResult(t *testing.T) {
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}

	toolStarted := make(chan struct{})
	toolRelease := make(chan struct{})
	var step2Msgs []engine.Message

	eng := &nudgeScriptEngine{
		onCall: func(call int, ctx context.Context, req engine.Request, emit func(string)) (engine.Reply, error) {
			if call == 1 {
				tc := engine.ToolCall{ID: "call_1", Type: "function"}
				tc.Function.Name = "run_shell"
				tc.Function.Arguments = `{"command":"echo ok"}`
				return engine.Reply{ToolCalls: []engine.ToolCall{tc}}, nil
			}
			step2Msgs = append([]engine.Message(nil), req.Messages...)
			return engine.Reply{Content: "Skipped slow tests per nudge."}, nil
		},
	}

	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "You are a test agent.",
		DisableVerifyNudge: true,
		Engine:             func() (engine.Engine, string, int) { return eng, "test-mind", 65536 },
		ExecTool: func(ctx context.Context, name, rawArgs string, readOnly bool) ToolResult {
			close(toolStarted)
			<-toolRelease
			return ToolResult{Output: "ok"}
		},
	})

	done := make(chan struct{})
	var reply string
	var turnErr error
	go func() {
		reply, turnErr = h.Turn(context.Background(), "Run the test suite.")
		close(done)
	}()

	<-toolStarted
	h.Nudge("skip slow integration tests")
	if h.PendingNudges() != 1 {
		t.Fatalf("expected 1 pending nudge, got %d", h.PendingNudges())
	}
	close(toolRelease)

	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for turn after mid-tool nudge")
	}
	if turnErr != nil {
		t.Fatalf("Turn error: %v", turnErr)
	}
	if reply != "Skipped slow tests per nudge." {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if len(step2Msgs) < 2 || step2Msgs[len(step2Msgs)-1].Role != "user" || !strings.Contains(step2Msgs[len(step2Msgs)-1].Content, "skip slow integration tests") {
		t.Fatalf("expected user nudge right after tool result in step 2, got: %+v", step2Msgs)
	}
}
