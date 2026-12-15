package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

func TestConversationDoesNotCompactOnDetachedZeroShare(t *testing.T) {
	var attachCalls int32
	var chatCalls int32
	endFirstAttach := make(chan struct{})

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/engine/v1/attach":
			n := atomic.AddInt32(&attachCalls, 1)
			w.Header().Set("Content-Type", "application/x-ndjson")
			w.WriteHeader(http.StatusOK)
			fl, _ := w.(http.Flusher)
			fmt.Fprintf(w, `{"attachment":"att-%d","status":"ok","slots":{"want":1,"min":1,"given":1},"ctx_per_slot":{"asked":262144,"given":262144},"model":{"selected":"bees","usable":true}}`+"\n", n)
			if fl != nil {
				fl.Flush()
			}
			if n == 1 {
				// Simulate easy-engine restart closing the first held attachment.
				<-endFirstAttach
				fmt.Fprintln(w, `{"attachment":"att-1","end":"engine_restart"}`)
				if fl != nil {
					fl.Flush()
				}
				return
			}
			<-r.Context().Done()
		case "/v1/chat/completions":
			atomic.AddInt32(&chatCalls, 1)
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			for _, m := range body.Messages {
				if strings.Contains(m.Content, "[beeKeeper: compaction]") {
					t.Errorf("unexpected compaction request on 262k context after engine restart")
				}
			}
			w.Header().Set("Content-Type", "text/event-stream")
			w.WriteHeader(http.StatusOK)
			_, _ = io.WriteString(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Morning. Quiet in here.\"},\"finish_reason\":\"stop\"}],\"timings\":{\"prompt_n\":1500,\"cache_n\":0,\"predicted_n\":5}}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	eng := engine.NewEasy(srv.URL, "")
	sh, err := eng.Attach(ctx, engine.Profile{Name: "hive-term", Slots: 1, MinSlots: 1, CtxMax: 262144, CtxFloor: 8192})
	if err != nil || sh.Context != 262144 {
		t.Fatalf("initial Attach = (%+v, %v), want Context=262144", sh, err)
	}

	conv := &Conversation{
		Mind:     &Mind{Engine: eng},
		Settings: Defaults(),
		Slot:     -1,
		Name:     "keeper",
	}
	if err := conv.Open(t.TempDir()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conv.Close()

	// Seed prior conversation turns (~2k tokens, tiny vs 262k).
	for i := 0; i < 6; i++ {
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "user", Text: fmt.Sprintf("Prior question %d %s", i, strings.Repeat("word ", 40))})
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "assistant", Text: fmt.Sprintf("Prior reply %d %s", i, strings.Repeat("reply ", 40))})
	}

	// Simulate overnight engine restart wiping Share().Context to 0.
	close(endFirstAttach)
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if eng.Share().Context == 0 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if got := eng.Share().Context; got != 0 {
		t.Fatalf("expected detached share Context=0 after engine restart, got %d", got)
	}

	// Morning turn MUST re-attach cleanly and answer immediately without compacting!
	var facts []string
	reply, err := conv.Say(ctx, "Morning", func(kind, text string) {
		if kind == "fact" {
			facts = append(facts, text)
		}
	})
	if err != nil {
		t.Fatalf("Say(Morning): %v", err)
	}
	if !strings.Contains(reply, "Morning") {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if got := atomic.LoadInt32(&chatCalls); got != 1 {
		t.Fatalf("expected exactly 1 chat call (direct reply, no pre-turn compaction), got %d", got)
	}
	if got := atomic.LoadInt32(&attachCalls); got < 2 {
		t.Fatalf("expected RefreshShare to re-attach (>=2 attach calls), got %d", got)
	}
	if got := eng.Share().Context; got != 262144 {
		t.Fatalf("re-attached Share().Context = %d, want 262144", got)
	}
	for _, f := range facts {
		if strings.Contains(f, "compaction") {
			t.Fatalf("unexpected compaction fact emitted: %q", f)
		}
	}
}

type scriptConvEngine struct {
	mu      sync.Mutex
	ctxSize int
	calls   []string
	blockOn string
	started chan struct{}
}

func (e *scriptConvEngine) Attach(ctx context.Context, p engine.Profile) (engine.Share, error) {
	return e.Share(), nil
}

func (e *scriptConvEngine) Share() engine.Share {
	e.mu.Lock()
	defer e.mu.Unlock()
	return engine.Share{Slots: 1, Context: e.ctxSize, Usable: e.ctxSize > 0, Model: "test"}
}

func (e *scriptConvEngine) Chat(ctx context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	last := ""
	if len(q.Messages) > 0 {
		last = q.Messages[len(q.Messages)-1].Content
	}
	kind := "reply"
	if strings.Contains(last, "[beeKeeper: compaction]") {
		kind = "compact"
	}
	e.mu.Lock()
	e.calls = append(e.calls, kind)
	block := e.blockOn == kind
	started := e.started
	e.mu.Unlock()

	if block {
		if started != nil {
			select {
			case started <- struct{}{}:
			default:
			}
		}
		<-ctx.Done()
		return engine.Reply{Finish: "stopped"}, ctx.Err()
	}

	totalChars := 0
	for _, m := range q.Messages {
		totalChars += len(m.Content)
	}
	promptToks := totalChars/3 + 1
	if kind == "compact" {
		js := `{"intent":"chat","decisions":"none","tried":"none","open":"none","person":"brief"}`
		return engine.Reply{Content: js, Finish: "stop", Numbers: engine.Numbers{Prompt: promptToks, Completion: 20}}, nil
	}
	if onDelta != nil {
		onDelta("Good morning.")
	}
	return engine.Reply{Content: "Good morning.", Finish: "stop", Numbers: engine.Numbers{Prompt: promptToks, Completion: 4}}, nil
}

func (e *scriptConvEngine) Look(ctx context.Context, q engine.Look) (engine.Reply, error) {
	return engine.Reply{}, errors.New("unsupported")
}

func TestConversationAnswersBeforePostTurnCompactionAndYieldsOnCancel(t *testing.T) {
	// 4096 context, ReplyTokens=768, High=0.75 -> Fixed ~350, room ~2978,
	// High ~2583, hardCompactLimit ~3072. Seed ~2750 tokens (between High and hardLimit).
	eng := &scriptConvEngine{ctxSize: 4096}
	conv := &Conversation{
		Mind:     &Mind{Engine: eng},
		Settings: Defaults(),
		Slot:     -1,
		Name:     "keeper",
	}
	if err := conv.Open(t.TempDir()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conv.Close()

	for i := 0; i < 16; i++ {
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "user", Text: fmt.Sprintf("u%d %s", i, strings.Repeat("alpha ", 45))})
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "assistant", Text: fmt.Sprintf("a%d %s", i, strings.Repeat("beta ", 45))})
	}

	b := BudgetFor(4096, conv.w.Fixed(&conv.Mind.Meter, conv.tools), conv.Settings)
	toks := conv.Mind.Meter.Tokens(conv.w.Messages(), conv.tools)
	if toks <= b.High || toks > hardCompactLimit(b) {
		t.Fatalf("test setup tokens=%d must lie in (High=%d, hardLimit=%d]", toks, b.High, hardCompactLimit(b))
	}

	// 1. Say("Morning") MUST reply FIRST without blocking on compaction.
	reply, err := conv.Say(context.Background(), "Morning", nil)
	if err != nil {
		t.Fatalf("Say: %v", err)
	}
	if reply != "Good morning." {
		t.Fatalf("reply = %q, want Good morning.", reply)
	}
	if len(eng.calls) != 1 || eng.calls[0] != "reply" {
		t.Fatalf("expected direct reply before compaction, got calls=%v", eng.calls)
	}
	if !conv.NeedsCompact() {
		t.Fatalf("expected NeedsCompact() == true after reply past High mark")
	}

	// 2. Cancelling post-turn CompactIfNeeded mid-summary must abort atomically without mutating thread.
	beforeTurns := len(conv.th.Window())
	started := make(chan struct{}, 1)
	eng.mu.Lock()
	eng.blockOn = "compact"
	eng.started = started
	eng.mu.Unlock()

	bgCtx, bgCancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		_, cerr := conv.CompactIfNeeded(bgCtx, nil)
		done <- cerr
	}()
	<-started
	bgCancel()
	if cerr := <-done; !errors.Is(cerr, context.Canceled) {
		t.Fatalf("cancelled CompactIfNeeded err = %v, want context.Canceled", cerr)
	}
	if got := len(conv.th.Window()); got != beforeTurns {
		t.Fatalf("cancelled compaction mutated thread turns: %d -> %d", beforeTurns, got)
	}

	// 3. Running CompactIfNeeded to completion compacts cleanly post-turn.
	eng.mu.Lock()
	eng.blockOn = ""
	eng.mu.Unlock()
	ran, err := conv.CompactIfNeeded(context.Background(), nil)
	if err != nil || !ran {
		t.Fatalf("CompactIfNeeded = (%v, %v), want (true, nil)", ran, err)
	}
	if len(conv.th.Window()) >= beforeTurns {
		t.Fatalf("expected compacted window to shrink turns from %d, got %d", beforeTurns, len(conv.th.Window()))
	}
}

func TestConversationHardCeilingStillCompactsBeforeOverflow(t *testing.T) {
	eng := &scriptConvEngine{ctxSize: 4096}
	conv := &Conversation{
		Mind:     &Mind{Engine: eng},
		Settings: Defaults(),
		Slot:     -1,
		Name:     "keeper",
	}
	if err := conv.Open(t.TempDir()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conv.Close()

	// Seed past hardCompactLimit (~3400 tokens on 4096 context).
	for i := 0; i < 24; i++ {
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "user", Text: fmt.Sprintf("u%d %s", i, strings.Repeat("alpha ", 45))})
		_ = conv.add(Turn{Seq: conv.th.Next(), Role: "assistant", Text: fmt.Sprintf("a%d %s", i, strings.Repeat("beta ", 45))})
	}

	if _, err := conv.Say(context.Background(), "Still fits?", nil); err != nil {
		t.Fatalf("Say past hard limit: %v", err)
	}
	if len(eng.calls) != 2 || eng.calls[0] != "compact" || eng.calls[1] != "reply" {
		t.Fatalf("expected [compact, reply] when past hard ceiling, got %v", eng.calls)
	}
}

type captureMessagesEngine struct {
	mu      sync.Mutex
	history [][]engine.Message
}

func (e *captureMessagesEngine) Attach(ctx context.Context, p engine.Profile) (engine.Share, error) {
	return e.Share(), nil
}
func (e *captureMessagesEngine) Share() engine.Share {
	return engine.Share{Slots: 1, Context: 110592, Usable: true, Model: "qwen4"}
}
func (e *captureMessagesEngine) Chat(ctx context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	cp := append([]engine.Message(nil), q.Messages...)
	e.mu.Lock()
	e.history = append(e.history, cp)
	e.mu.Unlock()
	if onDelta != nil {
		onDelta("Got it.")
	}
	return engine.Reply{Content: "Got it.", Finish: "stop", Numbers: engine.Numbers{Prompt: 200, Completion: 2}}, nil
}
func (e *captureMessagesEngine) Look(ctx context.Context, q engine.Look) (engine.Reply, error) {
	return engine.Reply{}, errors.New("unsupported")
}

func TestConversationKeepsKVCachePrefixAndDeduplicatesCardLate(t *testing.T) {
	eng := &captureMessagesEngine{}
	card := &Card{
		Name:   "Rocky",
		Anchor: "warm and direct",
		Registers: []Register{
			{
				Name:     "urgent",
				Exemplar: "On it right now.",
				Words:    15,
				Cue: struct {
					Contains   []string `json:"contains"`
					StartsWith []string `json:"starts_with"`
					Default    bool     `json:"default"`
				}{Contains: []string{"urgent"}},
			},
			{
				Name:     "casual",
				Exemplar: "Hey there, what's up?",
				Words:    40,
				Cue: struct {
					Contains   []string `json:"contains"`
					StartsWith []string `json:"starts_with"`
					Default    bool     `json:"default"`
				}{Default: true},
			},
		},
	}
	conv := &Conversation{
		Mind:     &Mind{Engine: eng},
		Settings: Defaults(),
		Slot:     -1,
		Name:     "keeper",
		Card:     card,
	}
	if err := conv.Open(t.TempDir()); err != nil {
		t.Fatalf("Open: %v", err)
	}
	defer conv.Close()

	// Turn 1 (casual): emits casual register.
	if _, err := conv.Say(context.Background(), "Morning", nil); err != nil {
		t.Fatalf("turn 1: %v", err)
	}
	// Turn 2 (casual again): MUST keep Turn 1's message byte-for-byte (Window.Kept == true)
	// AND omit the unchanged casual register exemplar.
	if _, err := conv.Say(context.Background(), "How are you?", nil); err != nil {
		t.Fatalf("turn 2: %v", err)
	}
	// Turn 3 (urgent): register changes, so urgent exemplar IS emitted.
	if _, err := conv.Say(context.Background(), "This is urgent", nil); err != nil {
		t.Fatalf("turn 3: %v", err)
	}
	// Turn 4 (casual again): switched back from urgent -> casual exemplar IS re-emitted.
	if _, err := conv.Say(context.Background(), "All good now", nil); err != nil {
		t.Fatalf("turn 4: %v", err)
	}

	if len(eng.history) != 4 {
		t.Fatalf("expected 4 calls, got %d", len(eng.history))
	}
	// Prefix immutability: turn 1's user message (index 1) must be identical in turns 2, 3, and 4!
	turn1User := eng.history[0][1].Content
	if !strings.Contains(turn1User, "Rocky's register for this answer: casual") {
		t.Fatalf("turn 1 missing casual register: %q", turn1User)
	}
	for i := 1; i < 4; i++ {
		if eng.history[i][1].Content != turn1User {
			t.Fatalf("KV prefix mutated on turn %d:\nwant: %q\ngot:  %q", i+1, turn1User, eng.history[i][1].Content)
		}
	}
	// Turn 2 user message (index 3) must NOT repeat casual register.
	turn2User := eng.history[1][3].Content
	if strings.Contains(turn2User, "Rocky's register for this answer:") {
		t.Fatalf("turn 2 unexpectedly repeated unchanged register: %q", turn2User)
	}
	// Turn 3 user message (index 5) MUST emit urgent register.
	turn3User := eng.history[2][5].Content
	if !strings.Contains(turn3User, "Rocky's register for this answer: urgent") {
		t.Fatalf("turn 3 missing urgent register: %q", turn3User)
	}
	// Turn 4 user message (index 7) MUST re-emit casual register after switch back.
	turn4User := eng.history[3][7].Content
	if !strings.Contains(turn4User, "Rocky's register for this answer: casual") {
		t.Fatalf("turn 4 missing casual register after switching back: %q", turn4User)
	}
}
