package keeper

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

func TestFleetCompactorAnticipatedDraftAndDeltaMerge(t *testing.T) {
	var (
		mu      sync.Mutex
		prompts []string
		frames  []string
	)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/arbiter":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{
				"frame": "node-exec",
				"offers": []map[string]any{
					{
						"frame": "node-busy",
						"cards": []map[string]any{{"id": "card0", "mib": 49152, "free_mib": 10000}},
						"minds": []map[string]any{{"name": "workers", "phase": "ready", "ctx_per_slot": 262144, "slots": 2, "in_flight": 1, "prefill_tok_s": 500, "decode_tok_s": 25}},
					},
					{
						"frame": "node-idle",
						"cards": []map[string]any{{"id": "card0", "mib": 16384, "free_mib": 4000}},
						"minds": []map[string]any{{"name": "workers", "phase": "ready", "ctx_per_slot": 131072, "slots": 1, "in_flight": 0, "prefill_tok_s": 220, "decode_tok_s": 18}},
					},
				},
			})
		case "/v1/chat/completions":
			var body struct {
				Messages []struct {
					Role    string `json:"role"`
					Content string `json:"content"`
				} `json:"messages"`
			}
			_ = json.NewDecoder(r.Body).Decode(&body)
			p := ""
			if len(body.Messages) > 0 {
				p = body.Messages[len(body.Messages)-1].Content
			}
			mu.Lock()
			prompts = append(prompts, p)
			frames = append(frames, r.Header.Get("X-Hive-Frame"))
			callNo := len(prompts)
			mu.Unlock()
			reply := "DRAFT_CHECKPOINT_V1"
			if callNo > 1 {
				reply = "MERGED_CHECKPOINT_V2"
			}
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"" + reply + "\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	fc := NewFleetCompactor(srv.URL, []string{"node-busy", "node-idle"})
	// Idle GPU (node-idle) must be chosen ahead of busy GPU (node-busy).
	workers, err := fc.DiscoverWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 2 || workers[0].Frame != "node-idle" {
		t.Fatalf("expected idle GPU node-idle first, got %+v", workers)
	}

	// Build 18 nodes and trigger anticipatory background compaction (simulating 65% ctx).
	var nodes []TreeNode
	for i := 1; i <= 18; i++ {
		role := "user"
		if i%2 == 0 {
			role = "assistant"
		}
		nodes = append(nodes, TreeNode{
			ID:      "n" + string(rune('a'+i-1)),
			Role:    role,
			Content: "turn content " + string(rune('a'+i-1)),
		})
	}
	readyCh := make(chan string, 1)
	fc.StartSpeculative(nodes, func(_ string, via string, covered int) {
		readyCh <- via
	})
	select {
	case via := <-readyCh:
		if !strings.Contains(via, "node-idle") {
			t.Fatalf("expected anticipatory draft on idle GPU node-idle, got %q", via)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for anticipatory background compaction")
	}

	// Append 4 more turns before hitting 85% context -> CompactNodesWithDraft must
	// fold ONLY the short delta with DRAFT_CHECKPOINT_V1 AND preserve the newest tail verbatim.
	for i := 19; i <= 22; i++ {
		nodes = append(nodes, TreeNode{
			ID:      "n" + string(rune('a'+i-1)),
			Role:    "user",
			Content: "latest critical turn " + string(rune('a'+i-1)),
		})
	}
	summary, via, err := fc.CompactNodesWithDraft(context.Background(), nodes)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(via, "anticipated-delta(") {
		t.Fatalf("expected anticipated-delta via, got %q", via)
	}
	if !strings.Contains(summary, "MERGED_CHECKPOINT_V2") {
		t.Fatalf("expected merged checkpoint in summary, got:\n%s", summary)
	}
	if !strings.Contains(summary, "Most Recent Context (Preserved Verbatim)") || !strings.Contains(summary, "latest critical turn v") {
		t.Fatalf("expected verbatim recent tail preserved in summary, got:\n%s", summary)
	}

	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 {
		t.Fatalf("expected exactly 2 worker calls (1 draft + 1 short delta merge), got %d", len(prompts))
	}
	if !strings.Contains(prompts[1], "DRAFT_CHECKPOINT_V1") {
		t.Fatalf("expected delta merge prompt to reuse DRAFT_CHECKPOINT_V1, got:\n%s", prompts[1])
	}
}

type repeatingMutatingShellEng struct {
	calls        int
	sawReanchor  bool
	pivotOnReset bool
}

func (e *repeatingMutatingShellEng) Share() engine.Share { return engine.Share{Context: 65536} }
func (e *repeatingMutatingShellEng) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return e.Share(), nil
}
func (e *repeatingMutatingShellEng) Chat(_ context.Context, q engine.Request, _ func(string)) (engine.Reply, error) {
	e.calls++
	if len(q.Messages) > 0 && strings.Contains(q.Messages[len(q.Messages)-1].Content, "Long-Term Goal Re-Anchor") {
		e.sawReanchor = true
		if e.pivotOnReset {
			return engine.Reply{Content: "Re-anchored on STATE.md goal and moved forward cleanly."}, nil
		}
	}
	var tc engine.ToolCall
	tc.ID = "tc-rep"
	tc.Type = "function"
	tc.Function.Name = "run_shell"
	tc.Function.Arguments = `{"command":"rm -f out.log && echo hi > test_launch.sh"}`
	return engine.Reply{
		Content:   "Let me write test_launch.sh",
		ToolCalls: []engine.ToolCall{tc},
	}, nil
}

func TestLoopGuardReanchorsToLongTermGoalAndBreaksLoop(t *testing.T) {
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Seed prior multi-turn conversation history so we prove toxic-loop rewind
	// drops ONLY the cloned loop steps and never erases earlier user turns.
	_, _ = st.Append(TreeNode{Role: "user", Content: "Earlier critical requirement: preserve 60fps shader cache"})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "Understood, preserving shader cache."})
	eng := &repeatingMutatingShellEng{pivotOnReset: true}
	execCount := 0
	h := NewHarness(HarnessConfig{
		Store:    st,
		Band1:    "sys",
		Tools:    []engine.Tool{mkTool("run_shell")},
		MaxSteps: 32,
		GoalAnchor: func() string {
			return "STATE.md: Ship playable 60fps build on handheld."
		},
		Engine: func() (engine.Engine, string, int) {
			return eng, "primary", 65536
		},
		ExecTool: func(context.Context, string, string, bool) ToolResult {
			execCount++
			return ToolResult{Output: "exit 0\n"}
		},
	})
	ans, err := h.Turn(context.Background(), "Optimize rendering pipeline for handheld")
	if err != nil {
		t.Fatalf("Turn err: %v", err)
	}
	if execCount != 1 {
		t.Fatalf("expected identical mutating run_shell to execute only once, executed %d times", execCount)
	}
	if !eng.sawReanchor {
		t.Fatal("expected harness to inject Long-Term Goal Re-Anchor message")
	}
	if !strings.Contains(ans, "Re-anchored on STATE.md goal") {
		t.Fatalf("expected autonomous continuation after re-anchor, got: %q", ans)
	}
	// Verify prior user turn AND current turn's user prompt survived rewind intact!
	var sawPrior, sawCurrent bool
	for _, n := range st.Path() {
		if n.Role == "user" && strings.Contains(n.Content, "preserve 60fps shader cache") {
			sawPrior = true
		}
		if n.Role == "user" && strings.Contains(n.Content, "Optimize rendering pipeline for handheld") {
			sawCurrent = true
		}
	}
	if !sawPrior || !sawCurrent {
		t.Fatalf("loop rewind erased session history! sawPrior=%v sawCurrent=%v path=%+v", sawPrior, sawCurrent, st.Path())
	}
}

func TestLooksLikeMutatingShellIgnoresStderrAndNullRedirects(t *testing.T) {
	nonMutating := []string{
		`{"command":"ssh deck@host 'ps aux | grep bin/app | head -3' 2>&1"}`,
		`{"command":"strings shortcuts.vdf 2>/dev/null | grep -A5 app"}`,
		`{"command":"curl -s http://localhost:8080 >/dev/null"}`,
		`{"command":"python3 -c 'print(x >= 10 and y > 0)' 1>&2"}`,
		`{"command":"grep -n 'a->b' src/main.cpp 2>&1"}`,
	}
	for _, cmd := range nonMutating {
		if looksLikeMutatingShell(cmd) {
			t.Errorf("looksLikeMutatingShell(%s) = true, want false", cmd)
		}
	}
	mutating := []string{
		`{"command":"echo hi > out.txt"}`,
		`{"command":"cat >> log.txt << 'EOF'\nhi\nEOF"}`,
		`{"command":"rm -f tmp.sh"}`,
		`{"command":"sed -i 's/a/b/' file.txt"}`,
		`{"command":"ssh deck@host 'cat > ~/Games/start.sh'"}`,
	}
	for _, cmd := range mutating {
		if !looksLikeMutatingShell(cmd) {
			t.Errorf("looksLikeMutatingShell(%s) = false, want true", cmd)
		}
	}
}

type failingShellTrialEng struct {
	calls     int
	sawHint   bool
}

func (e *failingShellTrialEng) Share() engine.Share { return engine.Share{Context: 65536} }
func (e *failingShellTrialEng) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return e.Share(), nil
}
func (e *failingShellTrialEng) Chat(_ context.Context, q engine.Request, _ func(string)) (engine.Reply, error) {
	e.calls++
	for _, m := range q.Messages {
		if strings.Contains(m.Content, "call web_search") {
			e.sawHint = true
			return engine.Reply{Content: "Good catch, calling web_search instead of guessing."}, nil
		}
	}
	var tc engine.ToolCall
	tc.ID = "tc-sh"
	tc.Type = "function"
	tc.Function.Name = "run_shell"
	tc.Function.Arguments = `{"command":"try_guess_` + string(rune('0'+e.calls)) + ` 2>&1"}`
	return engine.Reply{ToolCalls: []engine.ToolCall{tc}}, nil
}

func TestFailedShellStreakNudgesWebSearch(t *testing.T) {
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &failingShellTrialEng{}
	h := NewHarness(HarnessConfig{
		Store:    st,
		Band1:    "sys",
		Tools:    []engine.Tool{mkTool("run_shell"), mkTool("web_search")},
		MaxSteps: 10,
		Engine: func() (engine.Engine, string, int) {
			return eng, "primary", 65536
		},
		ExecTool: func(context.Context, string, string, bool) ToolResult {
			return ToolResult{Output: "exit 127\ncommand failed"}
		},
	})
	ans, err := h.Turn(context.Background(), "trigger shortcut programmatically")
	if err != nil {
		t.Fatal(err)
	}
	if !eng.sawHint || !strings.Contains(ans, "calling web_search") {
		t.Fatalf("expected web_search nudge after 3 failed shell calls, sawHint=%v ans=%q", eng.sawHint, ans)
	}
}
