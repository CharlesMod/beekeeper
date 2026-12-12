package keeper

import (
	"context"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/bees/anatomy/calyx"
)

type focusTestEngine struct {
	mu           sync.Mutex
	seenCtxKeys  []string
	seenMessages [][]engine.Message
	holdFirst    chan struct{}
	firstStarted chan struct{}
	calls        int
}

func (e *focusTestEngine) Attach(ctx context.Context, p engine.Profile) (engine.Share, error) {
	return engine.Share{}, nil
}
func (e *focusTestEngine) Share() engine.Share { return engine.Share{} }

func (e *focusTestEngine) Chat(ctx context.Context, req engine.Request, onDelta func(string)) (engine.Reply, error) {
	e.mu.Lock()
	e.calls++
	n := e.calls
	e.seenCtxKeys = append(e.seenCtxKeys, req.ContextKey)
	cp := append([]engine.Message(nil), req.Messages...)
	e.seenMessages = append(e.seenMessages, cp)
	hold := e.holdFirst
	started := e.firstStarted
	e.mu.Unlock()

	if n == 1 && hold != nil {
		if started != nil {
			close(started)
		}
		select {
		case <-hold:
		case <-ctx.Done():
			return engine.Reply{}, ctx.Err()
		}
	}
	ans := "- Found submit barrier at gpu/vk/cmd.c:142\n- Batched queue submit cuts overhead"
	if onDelta != nil {
		onDelta(ans)
	}
	return engine.Reply{
		Content: ans,
		Numbers: engine.Numbers{Prompt: 4200, Cached: 1000, Completion: 30},
	}, nil
}

func TestFocusManagerParallelSteerBubbleAndExecutiveDigest(t *testing.T) {
	dir := t.TempDir()
	focusEng := &focusTestEngine{
		holdFirst:    make(chan struct{}),
		firstStarted: make(chan struct{}),
	}
	fm, err := NewFocusManager(FocusManagerConfig{
		Dir:        dir,
		Bee:        "rocky",
		LocalFrame: "sprinter",
		Band1:      "Shared Band-1 Bee Kit",
		EngineFor: func(mind, frame, contextKey string) (engine.Engine, string, int) {
			return focusEng, "bees", 131072
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer fm.Close()

	f, err := fm.Open(calyx.OpenRequest{
		Name: "VK Audit",
		Goal: "Inspect command submission batching",
		Mind: "bees",
	})
	if err != nil {
		t.Fatal(err)
	}

	select {
	case <-focusEng.firstStarted:
	case <-time.After(2 * time.Second):
		t.Fatal("focus never started")
	}

	// Downward steer from executive pivots the running focus in place.
	if err := fm.Steer(f.ID, "executive", "focus specifically on udmabuf"); err != nil {
		t.Fatalf("Steer failed: %v", err)
	}
	close(focusEng.holdFirst)

	select {
	case ev := <-fm.Events():
		if ev.Kind != "calyx.done" {
			t.Fatalf("unexpected focus event: %+v", ev)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("focus never emitted calyx.done event")
	}

	// Verify ContextKey was forwarded onto engine.Request for KV affinity/parking.
	focusEng.mu.Lock()
	keys := append([]string(nil), focusEng.seenCtxKeys...)
	focusEng.mu.Unlock()
	if len(keys) == 0 || keys[0] != "calyx:rocky:vk-audit" {
		t.Fatalf("expected ContextKey calyx:rocky:vk-audit, got %+v", keys)
	}

	// Now wire the same Calyx into an Executive Harness and verify Band-3 digest injection!
	execEng := &focusTestEngine{}
	execStore, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	execH := NewHarness(HarnessConfig{
		Store:      execStore,
		Band1:      "Shared Band-1 Bee Kit",
		ContextKey: "calyx:rocky:exec",
		Calyx:      fm.Calyx(),
		Engine: func() (engine.Engine, string, int) {
			return execEng, "main", 196608
		},
	})
	if _, err := execH.Turn(context.Background(), "how did the audit go?"); err != nil {
		t.Fatalf("exec Turn failed: %v", err)
	}

	execEng.mu.Lock()
	if len(execEng.seenCtxKeys) != 1 || execEng.seenCtxKeys[0] != "calyx:rocky:exec" {
		t.Fatalf("expected executive ContextKey calyx:rocky:exec, got %+v", execEng.seenCtxKeys)
	}
	if len(execEng.seenMessages) == 0 || len(execEng.seenMessages[0]) < 2 {
		t.Fatalf("unexpected executive messages: %+v", execEng.seenMessages)
	}
	userMsg := execEng.seenMessages[0][1].Content
	execEng.mu.Unlock()
	if !strings.Contains(userMsg, "[Calyx — Focus Traces]") || !strings.Contains(userMsg, "gpu/vk/cmd.c:142") {
		t.Fatalf("expected executive Band-3 prompt to include Calyx MBON bubble, got:\n%s", userMsg)
	}
}
