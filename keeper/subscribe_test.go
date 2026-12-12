package keeper

import (
	"context"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

type fakeWatchBackend struct {
	mu      sync.Mutex
	emits   map[string]EventEmitFunc
	stopped map[string]bool
}

func newFakeWatchBackend() *fakeWatchBackend {
	return &fakeWatchBackend{
		emits:   make(map[string]EventEmitFunc),
		stopped: make(map[string]bool),
	}
}

func (f *fakeWatchBackend) StartWatch(_ context.Context, sub Subscription, emit EventEmitFunc) (WatchStop, error) {
	f.mu.Lock()
	f.emits[sub.ID] = emit
	f.mu.Unlock()
	return func() {
		f.mu.Lock()
		f.stopped[sub.ID] = true
		delete(f.emits, sub.ID)
		f.mu.Unlock()
	}, nil
}

func (f *fakeWatchBackend) trigger(id, summary string, detail map[string]any) {
	f.mu.Lock()
	fn := f.emits[id]
	f.mu.Unlock()
	if fn != nil {
		fn(summary, detail)
	}
}

func (f *fakeWatchBackend) isStopped(id string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.stopped[id]
}

type subTestEngine struct {
	mu       sync.Mutex
	lastMsgs []engine.Message
	reply    string
}

func (e *subTestEngine) Attach(_ context.Context, _ engine.Profile) (engine.Share, error) {
	return engine.Share{Context: 32768}, nil
}
func (e *subTestEngine) Share() engine.Share { return engine.Share{Context: 32768} }
func (e *subTestEngine) Chat(_ context.Context, req engine.Request, onDelta func(string)) (engine.Reply, error) {
	e.mu.Lock()
	e.lastMsgs = append([]engine.Message(nil), req.Messages...)
	rep := e.reply
	e.mu.Unlock()
	if onDelta != nil {
		onDelta(rep)
	}
	return engine.Reply{Content: rep, Finish: "stop"}, nil
}

func TestLocalSubscriptionManagerTimersAndPersistence(t *testing.T) {
	dir := t.TempDir()
	storePath := filepath.Join(dir, "subs.json")
	mgr, err := NewLocalSubscriptionManager(SubscriptionManagerConfig{
		LocalFrame: "macbook",
		StorePath:  storePath,
	})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	// 1. One-shot timer.after fires promptly and auto-removes itself.
	sub, err := mgr.Subscribe(context.Background(), Subscription{
		Kind:   SubTimerAfter,
		After:  40 * time.Millisecond,
		Prompt: "check build status",
	})
	if err != nil {
		t.Fatalf("subscribe timer.after: %v", err)
	}
	if !sub.Once || sub.Frame != "macbook" {
		t.Fatalf("unexpected sub defaults: %+v", sub)
	}

	select {
	case ev := <-mgr.Events():
		if ev.SubscriptionID != sub.ID || ev.Kind != SubTimerAfter || ev.Prompt != "check build status" {
			t.Fatalf("unexpected fired event: %+v", ev)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("timed out waiting for timer.after event")
	}
	if got := mgr.List(); len(got) != 0 {
		t.Fatalf("expected one-shot timer to auto-remove, got %d remaining", len(got))
	}

	// 2. Future timer.at persists across restart and reloads cleanly.
	future := time.Now().UTC().Add(1 * time.Hour)
	sub2, err := mgr.Subscribe(context.Background(), Subscription{
		Kind:   SubTimerAt,
		At:     future,
		Prompt: "run morning summary",
	})
	if err != nil {
		t.Fatalf("subscribe timer.at: %v", err)
	}
	_ = mgr.Close()

	mgr2, err := NewLocalSubscriptionManager(SubscriptionManagerConfig{
		LocalFrame: "macbook",
		StorePath:  storePath,
	})
	if err != nil {
		t.Fatalf("reload manager: %v", err)
	}
	defer mgr2.Close()

	reloaded := mgr2.List()
	if len(reloaded) != 1 || reloaded[0].ID != sub2.ID {
		t.Fatalf("expected persisted subscription %s, got %+v", sub2.ID, reloaded)
	}
	if err := mgr2.Unsubscribe(context.Background(), sub2.ID); err != nil {
		t.Fatalf("unsubscribe: %v", err)
	}
	if len(mgr2.List()) != 0 {
		t.Fatal("expected empty list after unsubscribe")
	}
}

func TestSubscriptionBackendCooldownOnceAndHarnessHandleEvent(t *testing.T) {
	backend := newFakeWatchBackend()
	mgr, err := NewLocalSubscriptionManager(SubscriptionManagerConfig{
		LocalFrame: "macbook",
		Backend:    backend,
	})
	if err != nil {
		t.Fatalf("new manager: %v", err)
	}
	defer mgr.Close()

	// Persistent file.changed with cooldown deduplicates burst triggers.
	chg, err := mgr.Subscribe(context.Background(), Subscription{
		Kind:     SubFileChanged,
		Frame:    "poe",
		Path:     "/tmp/run.log",
		Cooldown: 200 * time.Millisecond,
		Once:     false,
		Prompt:   "inspect the updated log tail",
	})
	if err != nil {
		t.Fatalf("subscribe file.changed: %v", err)
	}
	backend.trigger(chg.ID, "file.changed on poe: /tmp/run.log", map[string]any{"size": 100})
	backend.trigger(chg.ID, "file.changed on poe: /tmp/run.log", map[string]any{"size": 120}) // gated by cooldown

	var ev1 FiredEvent
	select {
	case ev1 = <-mgr.Events():
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for file.changed")
	}
	select {
	case extra := <-mgr.Events():
		t.Fatalf("expected cooldown to suppress duplicate burst event, got %+v", extra)
	case <-time.After(60 * time.Millisecond):
	}

	// One-shot file.created auto-stops backend watch after firing.
	cr, err := mgr.Subscribe(context.Background(), Subscription{
		Kind:   SubFileCreated,
		Frame:  "poe",
		Path:   "/tmp/out.gguf",
		Once:   true,
		Prompt: "verify the output file size",
	})
	if err != nil {
		t.Fatalf("subscribe file.created: %v", err)
	}
	backend.trigger(cr.ID, "file.created on poe: /tmp/out.gguf (14.8 GiB)", map[string]any{"path": "/tmp/out.gguf", "size": 15912345678})

	var ev2 FiredEvent
	select {
	case ev2 = <-mgr.Events():
	case <-time.After(time.Second):
		t.Fatal("timed out waiting for file.created")
	}
	if !backend.isStopped(cr.ID) {
		t.Fatal("expected one-shot file.created watch to stop after firing")
	}

	// Verify Harness.HandleEvent wakes the LLM cleanly without altering Band 1.
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatalf("open store: %v", err)
	}
	eng := &subTestEngine{reply: "Verified /tmp/out.gguf on poe."}
	var sawSubEvent bool
	h := NewHarness(HarnessConfig{
		Store: st,
		Band1: "You are a helpful Hive assistant.",
		Engine: func() (engine.Engine, string, int) {
			return eng, "test-mind", 32768
		},
		ExecTool: func(context.Context, string, string, bool) ToolResult {
			return ToolResult{Output: "ok"}
		},
		OnEvent: func(e Event) {
			if e.Kind == "sub_fired" && e.FiredEvent != nil && e.FiredEvent.SubscriptionID == ev2.SubscriptionID {
				sawSubEvent = true
			}
		},
	})
	_ = ev1
	reply, err := h.HandleEvent(context.Background(), ev2)
	if err != nil {
		t.Fatalf("HandleEvent: %v", err)
	}
	if !sawSubEvent {
		t.Fatal("expected Harness.HandleEvent to emit sub_fired event")
	}
	if !strings.Contains(reply, "/tmp/out.gguf") {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if h.Band1() != "You are a helpful Hive assistant." {
		t.Fatal("Band 1 must remain immutable across event wakeups")
	}
	eng.mu.Lock()
	defer eng.mu.Unlock()
	if len(eng.lastMsgs) < 2 || !strings.Contains(eng.lastMsgs[len(eng.lastMsgs)-1].Content, "[HIVE EVENT "+ev2.SubscriptionID+"]") {
		t.Fatalf("expected structured HIVE EVENT user message, got %+v", eng.lastMsgs)
	}
}
