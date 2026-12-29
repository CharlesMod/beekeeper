package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

func TestApplyEditLadderAndNearMissHint(t *testing.T) {
	src := "def foo(x):\n    y = x + 1\n    return y * 2\n\ndef bar(z):\n    return z - 1\n"

	// 1. Exact match
	out, err := ApplyEdit(src, "    y = x + 1\n    return y * 2", "    y = x + 2\n    return y * 3", "a.py")
	if err != nil || out.RepairClass != "exact" || !strings.Contains(out.NewText, "return y * 3") {
		t.Fatalf("exact edit failed: %+v err=%v", out, err)
	}

	// 2. Display line-number prefix strip ("   2 | " and "2|")
	out, err = ApplyEdit(src, "    2 |     y = x + 1\n    3 |     return y * 2", "    2 |     y = x + 5\n    3 |     return y * 2", "a.py")
	if err != nil || out.RepairClass != "prefix" || !strings.Contains(out.NewText, "y = x + 5") {
		t.Fatalf("prefix edit failed: %+v err=%v", out, err)
	}

	// 3. Indentation shift preservation
	out, err = ApplyEdit(src, "y = x + 1\nreturn y * 2", "y = x + 9\nreturn y * 2", "a.py")
	if err != nil || out.RepairClass != "indent" || !strings.Contains(out.NewText, "    y = x + 9\n    return y * 2") {
		t.Fatalf("indent repair failed: %+v err=%v", out, err)
	}

	// 4. Unambiguous near-miss hint (never auto-applies)
	_, err = ApplyEdit(src, "def foo(x):\n    y = x + 999\n    return y * 2", "x", "a.py")
	if err == nil || !strings.Contains(err.Error(), "lines 1-3") {
		t.Fatalf("expected near-miss hint for lines 1-3, got: %v", err)
	}
}

func TestCheckSyntaxGoPythonJSON(t *testing.T) {
	dir := t.TempDir()
	goBad := filepath.Join(dir, "bad.go")
	_ = os.WriteFile(goBad, []byte("package p\nfunc x( {\n"), 0o644)
	if msg := CheckSyntax(goBad, []byte("package p\nfunc x( {\n")); msg == "" {
		t.Fatal("expected Go syntax error")
	}
	goGood := filepath.Join(dir, "good.go")
	if msg := CheckSyntax(goGood, []byte("package p\nfunc x() {}\n")); msg != "" {
		t.Fatalf("unexpected Go syntax error: %s", msg)
	}
	jsonBad := filepath.Join(dir, "bad.json")
	if msg := CheckSyntax(jsonBad, []byte(`{"a": 1,}`)); msg == "" {
		t.Fatal("expected JSON syntax error")
	}
	pyBad := filepath.Join(dir, "bad.py")
	_ = os.WriteFile(pyBad, []byte("def f(:\n  pass\n"), 0o644)
	if msg := CheckSyntax(pyBad, []byte("def f(:\n  pass\n")); msg == "" {
		t.Fatal("expected Python syntax error")
	}
}

func TestSymbolMapAndHeadTailClip(t *testing.T) {
	var b strings.Builder
	b.WriteString("class Engine:\n")
	for i := 0; i < 400; i++ {
		if i == 200 {
			b.WriteString("    def critical_handler(self, x):\n")
		}
		b.WriteString("        pass\n")
	}
	smap := FormatSymbolMap("engine.py", b.String(), 5)
	if !strings.Contains(smap, "critical_handler") || !strings.Contains(smap, "L202") {
		t.Fatalf("symbol map missing critical_handler line: %s", smap)
	}

	big := strings.Repeat("INFO ok line\n", 400) + "AssertionError: expected 42 got 0\n" + strings.Repeat("INFO tail line\n", 400)
	clipped := ClipOutputHeadTail(big, 800)
	if len(clipped) > 1200 || !strings.Contains(clipped, "AssertionError: expected 42 got 0") {
		t.Fatalf("ClipOutputHeadTail lost failure line or exceeded budget: len=%d\n%s", len(clipped), clipped)
	}
}

type mockEng struct {
	mu           sync.Mutex
	replies      []engine.Reply
	idx          int
	seenToolSets [][]string
}

func (m *mockEng) Share() engine.Share { return engine.Share{Slots: 1, Context: 32768, Usable: true} }
func (m *mockEng) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return m.Share(), nil
}
func (m *mockEng) Chat(_ context.Context, q engine.Request, _ func(string)) (engine.Reply, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	names := make([]string, 0, len(q.Tools))
	for _, tl := range q.Tools {
		names = append(names, tl.Function.Name)
	}
	m.seenToolSets = append(m.seenToolSets, names)
	if m.idx >= len(m.replies) {
		return engine.Reply{Content: "done"}, nil
	}
	r := m.replies[m.idx]
	m.idx++
	return r, nil
}

func mkTool(name string) engine.Tool {
	var t engine.Tool
	t.Type = "function"
	t.Function.Name = name
	t.Function.Parameters = json.RawMessage(`{"type":"object"}`)
	return t
}

func mkCall(id, name, args string) engine.ToolCall {
	var c engine.ToolCall
	c.ID = id
	c.Type = "function"
	c.Function.Name = name
	c.Function.Arguments = args
	return c
}

func TestArmDWithholdingAndVerifyNudge(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &mockEng{replies: []engine.Reply{
		// Steps 0..3: 4 identical-output read_file calls -> 4th is refused & triggers Arm D 1-turn withhold on Step 4!
		{ToolCalls: []engine.ToolCall{mkCall("1", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("2", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("3", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("4", "read_file", `{"path":"a.py"}`)}},
		// Step 4: read_file MUST be withheld from q.Tools; model edits file -> resets exhaustion & sets dirtySinceCheck!
		{ToolCalls: []engine.ToolCall{mkCall("5", "edit_file", `{"path":"a.py"}`)}},
		// Step 5: read_file MUST be back (1-turn withhold only!); model tries to finish without running check -> VerifyNudge fires!
		{Content: "Fixed it."},
		// Step 6: model runs check -> passes
		{ToolCalls: []engine.ToolCall{mkCall("6", "run_check", `{}`)}},
		// Step 7: final answer
		{Content: "All tests pass now."},
	}}
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("read_file"), mkTool("edit_file"), mkTool("run_check")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(_ context.Context, name, _ string, _ bool) ToolResult {
			switch name {
			case "read_file":
				return ToolResult{Output: "same file contents"}
			case "edit_file":
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			case "run_check":
				return ToolResult{Output: "OK", Check: &CheckReceipt{Command: "pytest", Passed: true, At: time.Now()}}
			}
			return ToolResult{}
		},
	})
	ans, err := h.Turn(context.Background(), "fix a.py")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ans, "All tests pass") || strings.Contains(ans, "unbacked claim") {
		t.Fatalf("unexpected final answer: %q", ans)
	}
	if len(eng.seenToolSets) < 6 {
		t.Fatalf("expected >=6 steps, got %d", len(eng.seenToolSets))
	}
	// v10 zero-KV-bust invariant: EVERY step MUST preserve the full tool schema byte-identically
	// (loop breaking happens via Denied refusal inside tool dispatch, never schema mutation!).
	for s := 0; s < len(eng.seenToolSets); s++ {
		if len(eng.seenToolSets[s]) != 3 {
			t.Fatalf("v10 KV cache busted on step %d: tool set mutated to %v", s, eng.seenToolSets[s])
		}
	}
}

func TestV10MechanicalGuards(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var results []string
	eng := &mockEng{replies: []engine.Reply{
		// Step 0: read lines 100-220 of setup.py
		{ToolCalls: []engine.ToolCall{mkCall("r1", "read_file", `{"path":"src/setup.py","start_line":100,"end_line":220}`)}},
		// Step 1: attempt redundant subset re-read 120-160 -> must be refused without executing!
		{ToolCalls: []engine.ToolCall{mkCall("r2", "read_file", `{"path":"src/setup.py","start_line":120,"end_line":160}`)}},
		// Steps 2..5: 4 consecutive python -c scratchpad probes -> 4th must hit scratchpad cap!
		{ToolCalls: []engine.ToolCall{mkCall("p1", "run_shell", `{"command":"python -c 'print(1)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("p2", "run_shell", `{"command":"python -c 'print(2)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("p3", "run_shell", `{"command":"python -c 'print(3)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("p4", "run_shell", `{"command":"python -c 'print(4)'"}`)}},
		// Step 6: edit src/setup.py -> clears scratchpad streak & readSpans
		{ToolCalls: []engine.ToolCall{mkCall("e1", "edit_file", `{"path":"src/setup.py"}`)}},
		// Step 7: run only tests/test_cli.py (does NOT cover sibling tests/test_setup.py!)
		{ToolCalls: []engine.ToolCall{mkCall("c1", "run_check", `{"command":"pytest-verify tests/test_cli.py"}`)}},
		// Step 8: model tries to finish -> sibling-test gate must fire requesting tests/test_setup.py!
		{Content: "Done fixing setup."},
		// Step 9: model runs sibling test file tests/test_setup.py -> passes
		{ToolCalls: []engine.ToolCall{mkCall("c2", "run_check", `{"command":"pytest-verify tests/test_setup.py"}`)}},
		// Step 10: clean final answer
		{Content: "All tests pass including tests/test_setup.py."},
	}}

	execCount := map[string]int{}
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("read_file"), mkTool("edit_file"), mkTool("run_shell"), mkTool("run_check")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		FindSiblingTests: func(edited []string) []string {
			for _, f := range edited {
				if strings.HasSuffix(f, "setup.py") {
					return []string{"tests/test_setup.py"}
				}
			}
			return nil
		},
		ExecTool: func(_ context.Context, name, rawArgs string, _ bool) ToolResult {
			execCount[name]++
			switch name {
			case "read_file":
				return ToolResult{Output: "src/setup.py (lines 100-220 of 400):\n  100 | def foo(): pass\n"}
			case "run_shell":
				return ToolResult{Output: "exit_code=0\n" + rawArgs}
			case "edit_file":
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			case "run_check":
				var m map[string]string
				_ = json.Unmarshal([]byte(rawArgs), &m)
				return ToolResult{Output: "1 passed", Check: &CheckReceipt{Command: m["command"], Passed: true, At: time.Now()}}
			}
			return ToolResult{}
		},
		OnEvent: func(ev Event) {
			if ev.Kind == "tool_result" {
				results = append(results, ev.Text)
			}
		},
	})

	ans, err := h.Turn(context.Background(), "fix setup.py")
	if err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if !strings.Contains(ans, "tests/test_setup.py") {
		t.Fatalf("expected sibling-test gate to hold completion until test_setup.py ran, got: %q", ans)
	}
	if execCount["read_file"] != 1 {
		t.Fatalf("read-span dedup failed: expected read_file ExecTool count=1, got %d", execCount["read_file"])
	}
	if execCount["run_shell"] != 3 {
		t.Fatalf("scratchpad cap failed: expected run_shell ExecTool count=3, got %d", execCount["run_shell"])
	}
	if execCount["run_check"] != 2 {
		t.Fatalf("sibling test gate failed: expected 2 run_check calls, got %d", execCount["run_check"])
	}
	// Verify zero KV-cache tool schema mutations across all steps!
	for s, ts := range eng.seenToolSets {
		if len(ts) != 4 {
			t.Fatalf("step %d mutated tool schema: %v", s, ts)
		}
	}
}

func TestFleetCompactorSkipsCPUAndParallelizesTwoGPUFrames(t *testing.T) {
	var mu sync.Mutex
	framesHit := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/arbiter":
			_ = json.NewEncoder(w).Encode(map[string]any{
				"frame": "sprinter",
				"frames": []map[string]any{
					{
						"frame": "poe", "vram_total_gib": 48, "vram_used_gib": 38,
						"minds": []map[string]any{{"name": "bees", "phase": "ready", "ctx_per_slot": 65536, "slots": 2, "prefill_tok_s": 420.0}},
					},
					{
						"frame": "epona", "vram_total_gib": 16, "vram_used_gib": 14,
						"minds": []map[string]any{{"name": "bees", "phase": "ready", "ctx_per_slot": 65536, "slots": 1, "prefill_tok_s": 210.0}},
					},
					{
						// CPU-only frame MUST be skipped!
						"frame": "slowcpu", "vram_total_gib": 16, "vram_used_gib": 0.5,
						"minds": []map[string]any{{"name": "bees", "phase": "ready", "ctx_per_slot": 65536, "slots": 1, "prefill_tok_s": 12.0}},
					},
					{
						// Asleep frame MUST be skipped!
						"frame": "asleepbox", "vram_total_gib": 16, "vram_used_gib": 0,
						"minds": []map[string]any{{"name": "bees", "phase": "asleep", "wakes": true, "ctx_per_slot": 65536}},
					},
				},
			})
		case "/v1/chat/completions":
			fr := r.Header.Get("X-Hive-Frame")
			mu.Lock()
			framesHit[fr]++
			mu.Unlock()
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"Summary from " + fr + "\"}}]}\n\ndata: [DONE]\n\n"))
		}
	}))
	defer srv.Close()

	fc := NewFleetCompactor(srv.URL, []string{"poe", "epona", "slowcpu", "asleepbox"})
	fc.MinParallelChars = 200 // low threshold for test

	workers, err := fc.DiscoverWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 2 || workers[0].Frame != "poe" || workers[1].Frame != "epona" {
		t.Fatalf("expected only [poe, epona] GPU workers, got %+v", workers)
	}

	var nodes []TreeNode
	for i := 0; i < 10; i++ {
		nodes = append(nodes, TreeNode{Role: "user", Content: strings.Repeat("work step detail ", 8)})
	}
	sum, via, err := fc.CompactNodes(context.Background(), nodes)
	if err != nil || sum == "" || !strings.HasPrefix(via, "parallel(") {
		t.Fatalf("expected parallel compaction, got sum=%q via=%q err=%v", sum, via, err)
	}
	if framesHit["poe"] == 0 || framesHit["epona"] == 0 || framesHit["slowcpu"] > 0 {
		t.Fatalf("unexpected frame dispatch counts: %+v", framesHit)
	}
}

func TestFleetCompactorParsesLiveArbiterOffersSchema(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_ = json.NewEncoder(w).Encode(map[string]any{
			"frame": "sprinter",
			"offers": []map[string]any{
				{
					"frame": "poe",
					"cards": []map[string]any{{"id": "card0", "mib": 24576, "free_mib": 5723}, {"id": "card1", "mib": 24576, "free_mib": 2879}},
					"minds": []map[string]any{{"name": "bees", "phase": "ready", "ctx_per_slot": 262144, "slots": 2, "prefill_tok_s": 763.6, "decode_tok_s": 24.7}},
				},
				{
					"frame": "epona",
					"cards": []map[string]any{{"id": "card0", "mib": 16384, "free_mib": 15869}},
					"minds": []map[string]any{{"name": "bees", "phase": "asleep", "wakes": true, "ctx_per_slot": 262144}},
				},
				{
					"frame": "cpuframe",
					"cards": []map[string]any{{"id": "card0", "mib": 16384, "free_mib": 15900}},
					"minds": []map[string]any{{"name": "bees", "phase": "ready", "ctx_per_slot": 65536, "slots": 1}},
				},
			},
		})
	}))
	defer srv.Close()

	fc := NewFleetCompactor(srv.URL, []string{"poe", "epona", "cpuframe"})
	workers, err := fc.DiscoverWorkers(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(workers) != 1 || workers[0].Frame != "poe" || workers[0].Mind != "bees" {
		t.Fatalf("expected only ready GPU poe/bees from live offers schema, got %+v", workers)
	}
}

type failOnceEng struct {
	calls int
}

func (f *failOnceEng) Share() engine.Share { return engine.Share{Slots: 1, Context: 32768, Usable: true} }
func (f *failOnceEng) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return f.Share(), nil
}
func (f *failOnceEng) Chat(_ context.Context, _ engine.Request, _ func(string)) (engine.Reply, error) {
	f.calls++
	if f.calls == 1 {
		return engine.Reply{}, &engine.Away{Code: "server_error", Why: "Failed to parse tool call arguments as JSON"}
	}
	return engine.Reply{Content: "Recovered cleanly with smaller edit."}, nil
}

func TestTruncatedToolCallJSONRecovery(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &failOnceEng{}
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("write_file")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(context.Context, string, string, bool) ToolResult { return ToolResult{} },
	})
	ans, err := h.Turn(context.Background(), "write big file")
	if err != nil {
		t.Fatalf("expected recovery from truncated tool call JSON, got err=%v", err)
	}
	if !strings.Contains(ans, "Recovered cleanly") || eng.calls != 2 {
		t.Fatalf("unexpected recovery result: calls=%d ans=%q", eng.calls, ans)
	}
}

func TestSessionListAndResumeMeta(t *testing.T) {
	root := t.TempDir()
	s1, err := OpenSessionStore(filepath.Join(root, "alpha"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s1.Append(TreeNode{Role: "user", Content: "first task"})
	s1.UpdateMeta("Alpha Session", "qwen4", "sprinter")
	time.Sleep(10 * time.Millisecond)

	s2, err := OpenSessionStore(filepath.Join(root, "beta"))
	if err != nil {
		t.Fatal(err)
	}
	_, _ = s2.Append(TreeNode{Role: "user", Content: "second task"})
	_, _ = s2.Fork("exp")
	_, _ = s2.Append(TreeNode{Role: "user", Content: "branched prompt"})
	s2.UpdateMeta("Beta Session", "bonfire", "poe")

	list, err := ListSessions(root)
	if err != nil || len(list) != 2 {
		t.Fatalf("ListSessions got %+v err=%v", list, err)
	}
	if list[0].Name != "beta" || list[0].Frame != "poe" || list[0].ActiveBranch != "exp" {
		t.Fatalf("expected beta most recent on exp/poe, got %+v", list[0])
	}
	latest, err := LatestSession(root)
	if err != nil || latest != "beta" {
		t.Fatalf("LatestSession got %q err=%v", latest, err)
	}

	// Re-open beta and verify active branch & model/frame restored!
	reopened, err := OpenSessionStore(filepath.Join(root, "beta"))
	if err != nil {
		t.Fatal(err)
	}
	br, _ := reopened.Branch()
	if br != "exp" || reopened.Meta().Frame != "poe" {
		t.Fatalf("resume failed: branch=%q meta=%+v", br, reopened.Meta())
	}
}

type strictJSONEng struct {
	calls int
}

func (s *strictJSONEng) Share() engine.Share { return engine.Share{Slots: 1, Context: 32768, Usable: true} }
func (s *strictJSONEng) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return s.Share(), nil
}
func (s *strictJSONEng) Chat(_ context.Context, q engine.Request, _ func(string)) (engine.Reply, error) {
	// Simulate llama.cpp's strict Jinja parser: fail with HTTP 500 if any historical
	// assistant tool_call carries malformed JSON arguments!
	for _, m := range q.Messages {
		for _, tc := range m.ToolCalls {
			if !json.Valid([]byte(tc.Function.Arguments)) {
				return engine.Reply{}, errors.New("HTTP 500: Failed to parse tool call arguments as JSON")
			}
		}
	}
	s.calls++
	if s.calls == 1 {
		return engine.Reply{
			Finish:    "length",
			ToolCalls: []engine.ToolCall{mkCall("c1", "write_file", `{"path":"big.py","content":"unterminated`)},
		}, nil
	}
	return engine.Reply{Content: "Split into small chunks cleanly."}, nil
}

func TestStreamedTruncatedToolCallDoesNotPoisonStore(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &strictJSONEng{}
	execCalls := 0
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("write_file")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(context.Context, string, string, bool) ToolResult {
			execCalls++
			return ToolResult{}
		},
	})
	ans, err := h.Turn(context.Background(), "create big test file")
	if err != nil {
		t.Fatalf("expected clean recovery without poisoning store, got err=%v", err)
	}
	if execCalls != 0 {
		t.Fatalf("malformed tool call must not execute, got execCalls=%d", execCalls)
	}
	if !strings.Contains(ans, "Split into small chunks") || eng.calls != 2 {
		t.Fatalf("unexpected recovery: calls=%d ans=%q", eng.calls, ans)
	}
	for _, m := range store.Messages() {
		for _, tc := range m.ToolCalls {
			if !json.Valid([]byte(tc.Function.Arguments)) {
				t.Fatalf("poisoned invalid JSON found in SessionStore: %q", tc.Function.Arguments)
			}
		}
	}
}

func TestCheckWriteGuardAndReadDedup(t *testing.T) {
	dir := t.TempDir()
	bigPath := filepath.Join(dir, "big.py")
	bigBody := strings.Repeat("x = 1 # padding line to exceed byte and line guard threshold\n", 90)
	if err := os.WriteFile(bigPath, []byte(bigBody), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := CheckWriteGuard(bigPath, "big.py", false); err == nil {
		t.Fatal("expected CheckWriteGuard to refuse whole-file overwrite of large existing file")
	}
	if err := CheckWriteGuard(bigPath, "big.py", true); err != nil {
		t.Fatalf("expected append=true to bypass overwrite guard, got: %v", err)
	}
	if err := CheckWriteGuard(filepath.Join(dir, "new.py"), "new.py", false); err != nil {
		t.Fatalf("expected new file creation to pass, got: %v", err)
	}

	// Verify pure-read dedup avoids re-executing identical read_file with no intervening edits.
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &mockEng{replies: []engine.Reply{
		{ToolCalls: []engine.ToolCall{mkCall("1", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("2", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("3", "edit_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("4", "read_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("5", "run_check", `{}`)}},
		{Content: "Done."},
	}}
	readExecs := 0
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("read_file"), mkTool("edit_file"), mkTool("run_check")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(_ context.Context, name, _ string, _ bool) ToolResult {
			switch name {
			case "read_file":
				readExecs++
				return ToolResult{Output: "file body"}
			case "edit_file":
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			case "run_check":
				return ToolResult{Output: "ok", Check: &CheckReceipt{Command: "pytest", Passed: true, At: time.Now()}}
			}
			return ToolResult{}
		},
	})
	if _, err := h.Turn(context.Background(), "fix a.py"); err != nil {
		t.Fatal(err)
	}
	// Call 1 executes, call 2 is deduplicated (0 exec), edit resets dedup, call 4 executes -> total 2!
	if readExecs != 2 {
		t.Fatalf("expected exactly 2 read_file executions (2nd deduplicated, 4th ran after edit), got %d", readExecs)
	}
}

func TestPureReadBudgetBreaker(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var replies []engine.Reply
	for i := 1; i <= 7; i++ {
		replies = append(replies, engine.Reply{
			ToolCalls: []engine.ToolCall{mkCall(fmt.Sprintf("r%d", i), "read_file", fmt.Sprintf(`{"path":"f%d.py"}`, i))},
		})
	}
	replies = append(replies, engine.Reply{Content: "Finished."})
	eng := &mockEng{replies: replies}
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("read_file"), mkTool("edit_file")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(_ context.Context, _ string, args string, _ bool) ToolResult {
			return ToolResult{Output: "body:" + args}
		},
	})
	if _, err := h.Turn(context.Background(), "fix bug"); err != nil {
		t.Fatal(err)
	}
	nudges := 0
	for _, m := range store.Messages() {
		if m.Role == "tool" && strings.Contains(m.Content, "read/search calls with no test run or edit yet") {
			nudges++
		}
	}
	if nudges != 1 {
		t.Fatalf("expected exactly 1 pure-read budget nudge at streak 6, got %d", nudges)
	}
}

func TestV8FailSpinAndEdgeCaseGate(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &mockEng{replies: []engine.Reply{
		{ToolCalls: []engine.ToolCall{mkCall("1", "run_check", `{}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("2", "run_shell", `{"command":"python3 -c 'print(1)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("3", "run_shell", `{"command":"python3 -c 'print(2)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("4", "run_shell", `{"command":"python3 -c 'print(3)'"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("5", "edit_file", `{"path":"a.py"}`)}},
		{ToolCalls: []engine.ToolCall{mkCall("6", "run_check", `{}`)}},
		{Content: "All done."},
		{ToolCalls: []engine.ToolCall{mkCall("7", "run_shell", `{"command":"python3 -c 'assert True'"}`)}},
		{Content: "Verified edge cases and done."},
	}}
	checkN := 0
	h := NewHarness(HarnessConfig{
		Store: store,
		Band1: "sys",
		Tools: []engine.Tool{mkTool("edit_file"), mkTool("run_shell"), mkTool("run_check")},
		Engine: func() (engine.Engine, string, int) {
			return eng, "qwen4", 32768
		},
		ExecTool: func(_ context.Context, name, _ string, _ bool) ToolResult {
			switch name {
			case "run_check":
				checkN++
				if checkN == 1 {
					return ToolResult{Output: "FAIL", Check: &CheckReceipt{Command: "pytest", ExitCode: 1, Passed: false, At: time.Now()}}
				}
				return ToolResult{Output: "OK", Check: &CheckReceipt{Command: "pytest", ExitCode: 0, Passed: true, At: time.Now()}}
			case "edit_file":
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			default:
				return ToolResult{Output: "ok"}
			}
		},
	})
	ans, err := h.Turn(context.Background(), "fix bug")
	if err != nil {
		t.Fatal(err)
	}
	spinNudges := 0
	for _, m := range store.Messages() {
		if m.Role == "tool" && strings.Contains(m.Content, "debug/read calls since the last failing test") {
			spinNudges++
		}
	}
	if spinNudges != 1 {
		t.Fatalf("expected 1 fail-spin nudge, got %d", spinNudges)
	}
	if !strings.Contains(ans, "All done.") && !strings.Contains(ans, "Verified edge cases") {
		t.Fatalf("unexpected final answer: %q", ans)
	}
}

func TestV9HardwareInvariantBudgetAndNarrowPytestGate(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	eng := &mockEng{replies: []engine.Reply{
		{Numbers: engine.Numbers{Prompt: 1000, Cached: 0, Completion: 400}, ToolCalls: []engine.ToolCall{mkCall("1", "edit_file", `{"path":"a.py"}`)}},
		{Numbers: engine.Numbers{Prompt: 1200, Cached: 1000, Completion: 400}, ToolCalls: []engine.ToolCall{mkCall("2", "run_check", `{"command":"pytest-verify tests/test_foo.py::test_bar"}`)}},
		{Numbers: engine.Numbers{Prompt: 1400, Cached: 1200, Completion: 300}, Content: "Done."},
		{Numbers: engine.Numbers{Prompt: 1600, Cached: 1400, Completion: 300}, ToolCalls: []engine.ToolCall{mkCall("3", "run_check", `{"command":"pytest-verify tests/test_foo.py"}`)}},
		{Numbers: engine.Numbers{Prompt: 1800, Cached: 1600, Completion: 100}, Content: "Verified full module."},
	}}
	h := NewHarness(HarnessConfig{
		Store:                   store,
		Band1:                   "sys",
		Tools:                   []engine.Tool{mkTool("edit_file"), mkTool("run_shell"), mkTool("run_check")},
		MaxGenTokens:            3000,
		MaxUncachedPromptTokens: 20000,
		Engine:                  func() (engine.Engine, string, int) { return eng, "qwen4", 32768 },
		ExecTool: func(_ context.Context, name, args string, _ bool) ToolResult {
			if name == "edit_file" {
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			}
			cmd := "pytest-verify tests/test_foo.py::test_bar"
			if !strings.Contains(args, "::") {
				cmd = "pytest-verify tests/test_foo.py"
			}
			return ToolResult{Output: "1 passed", Check: &CheckReceipt{Command: cmd, ExitCode: 0, Passed: true, At: time.Now()}}
		},
	})
	ans, err := h.Turn(context.Background(), "fix foo")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ans, "Verified full module") {
		t.Fatalf("expected narrow pytest enclosing-module gate to fire, got %q", ans)
	}
	foundEnclosing := false
	for _, m := range store.Messages() {
		if m.Role == "user" && strings.Contains(m.Content, "tests/test_foo.py") {
			foundEnclosing = true
		}
	}
	if !foundEnclosing {
		t.Fatalf("expected enclosing test file tests/test_foo.py in anti-overfit nudge")
	}
}

func TestV9ZeroProgressStallResetAndCleanStop(t *testing.T) {
	store, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	var replies []engine.Reply
	for i := 1; i <= 7; i++ {
		replies = append(replies,
			engine.Reply{ToolCalls: []engine.ToolCall{mkCall(fmt.Sprintf("e%d", i), "edit_file", fmt.Sprintf(`{"path":"a.py","v":%d}`, i))}},
			engine.Reply{ToolCalls: []engine.ToolCall{mkCall(fmt.Sprintf("c%d", i), "run_check", `{}`)}},
		)
	}
	eng := &mockEng{replies: replies}
	h := NewHarness(HarnessConfig{
		Store:  store,
		Band1:  "sys",
		Tools:  []engine.Tool{mkTool("edit_file"), mkTool("run_check")},
		Engine: func() (engine.Engine, string, int) { return eng, "qwen4", 32768 },
		ExecTool: func(_ context.Context, name, _ string, _ bool) ToolResult {
			if name == "edit_file" {
				return ToolResult{Output: "edited", Diff: "-a\n+b\n"}
			}
			return ToolResult{
				Output: "FAILED tests/test_x.py::test_one - AssertionError: 1 != 2\n1 failed in 0.42s",
				Check: &CheckReceipt{
					Command:  "pytest",
					ExitCode: 1,
					Passed:   false,
					Output:   "FAILED tests/test_x.py::test_one - AssertionError: 1 != 2\n1 failed in 0.42s",
					At:       time.Now(),
				},
			}
		},
	})
	ans, err := h.Turn(context.Background(), "fix impossible")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(ans, "STALLED") {
		t.Fatalf("expected clean STALLED termination, got %q", ans)
	}
	resets := 0
	for _, m := range store.Messages() {
		if m.Role == "tool" && strings.Contains(m.Content, "STALL — last 3 edit/check cycles") {
			resets++
		}
	}
	if resets != 1 {
		t.Fatalf("expected 1 hypothesis reset before clean STALLED exit, got %d", resets)
	}
}

func TestLooksLikeMutatingShellAndLowBudgetDirective(t *testing.T) {
	nonMutating := []string{
		`{"command":"docker run --rm --network none -v $PWD:/testbed img python -m mypy src/a.py 2>&1 | tail -5"}`,
		`{"command":"pytest-verify tests/test_sources.py tests/test_wheels.py"}`,
		`{"command":"git log --format=%s -n 5"}`,
		`{"command":"command -v mypy"}`,
	}
	for _, raw := range nonMutating {
		if looksLikeMutatingShell(raw) {
			t.Errorf("looksLikeMutatingShell(%s) = true, want false", raw)
		}
	}
	mutating := []string{
		`{"command":"rm -rf tmp/foo"}`,
		`{"command":"cd /repo && mv a.py b.py"}`,
		`{"command":"sed -i 's/foo/bar/' file.py"}`,
		`{"command":"git checkout -- a.py"}`,
		`{"command":"echo hi > out.txt"}`,
	}
	for _, raw := range mutating {
		if !looksLikeMutatingShell(raw) {
			t.Errorf("looksLikeMutatingShell(%s) = false, want true", raw)
		}
	}

	if got := lowBudgetDirective(0, false, false, false); !strings.Contains(got, "apply your pending source fix") {
		t.Errorf("0 edits directive = %q", got)
	}
	if got := lowBudgetDirective(2, true, false, false); !strings.Contains(got, "already green") || strings.Contains(got, "apply your pending source fix") {
		t.Errorf("green verified directive = %q", got)
	}
	if got := lowBudgetDirective(2, false, true, false); !strings.Contains(got, "run verification") || strings.Contains(got, "already green") {
		t.Errorf("dirty unverified directive = %q", got)
	}
}
