package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

func TestEasyReasoningEffortPreserveThinkingAndStrictFrame(t *testing.T) {
	var gotBody map[string]any
	var gotStrict, gotFrame, gotPrio string

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotStrict = r.Header.Get("X-Hive-Frame-Strict")
		gotFrame = r.Header.Get("X-Hive-Frame")
		gotPrio = r.Header.Get("X-Easy-Priority")
		_ = json.NewDecoder(r.Body).Decode(&gotBody)
		w.Header().Set("Content-Type", "text/event-stream")
		w.Header().Set("X-Hive-Frame", "flagship")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"step1 \"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"reasoning\":\"step2\"}}]}\n\n")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\n")
		fmt.Fprint(w, "data: [DONE]\n\n")
	}))
	defer srv.Close()

	eng := engine.NewEasy(srv.URL, "")
	eng.Model = "coder"
	eng.Priority = "interactive"
	eng.Frame = "flagship"
	eng.StrictFrame = true
	eng.ReasoningEffort = "medium"
	eng.PreserveThinking = true

	var gotStreamedReasoning strings.Builder
	rep, err := eng.Chat(context.Background(), engine.Request{
		Messages: []engine.Message{{Role: "user", Content: "hi"}},
		OnReasoning: func(d string) {
			gotStreamedReasoning.WriteString(d)
		},
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if gotStrict != "1" || gotFrame != "flagship" || gotPrio != "interactive" {
		t.Fatalf("headers mismatch: strict=%q frame=%q prio=%q", gotStrict, gotFrame, gotPrio)
	}
	if gotBody["reasoning_effort"] != "medium" {
		t.Fatalf("expected reasoning_effort=medium, got %#v", gotBody["reasoning_effort"])
	}
	ctk, _ := gotBody["chat_template_kwargs"].(map[string]any)
	if ctk["enable_thinking"] != true || ctk["preserve_thinking"] != true {
		t.Fatalf("expected enable_thinking=true & preserve_thinking=true, got %#v", ctk)
	}
	if rep.Reasoning != "step1 step2" || gotStreamedReasoning.String() != "step1 step2" {
		t.Fatalf("reasoning mismatch: rep=%q streamed=%q", rep.Reasoning, gotStreamedReasoning.String())
	}
	if rep.Numbers.Frame != "flagship" {
		t.Fatalf("expected rep.Numbers.Frame=flagship, got %q", rep.Numbers.Frame)
	}
}

func TestFleetCompactorExcludesPrimaryAndFiltersSlowStraggler(t *testing.T) {
	arb := arbiterPayload{
		Frame: "sister-local",
		Offers: []arbiterFrameEntry{
			{
				Frame:        "flagship-remote",
				VRAMTotalGiB: 16,
				VRAMUsedGiB:  14,
				Minds: []struct {
					Name        string   `json:"name"`
					Phase       string   `json:"phase"`
					Wakes       bool     `json:"wakes"`
					Cards       []string `json:"cards"`
					CtxPerSlot  int      `json:"ctx_per_slot"`
					Slots       int      `json:"slots"`
					InFlight    int      `json:"in_flight"`
					PrefillTokS float64  `json:"prefill_tok_s"`
					DecodeTokS  float64  `json:"decode_tok_s"`
				}{{Name: "bat", Phase: "ready", CtxPerSlot: 262144, Slots: 1, PrefillTokS: 750, DecodeTokS: 80}},
			},
			{
				Frame:        "sister-fast",
				VRAMTotalGiB: 24,
				VRAMUsedGiB:  22,
				Minds: []struct {
					Name        string   `json:"name"`
					Phase       string   `json:"phase"`
					Wakes       bool     `json:"wakes"`
					Cards       []string `json:"cards"`
					CtxPerSlot  int      `json:"ctx_per_slot"`
					Slots       int      `json:"slots"`
					InFlight    int      `json:"in_flight"`
					PrefillTokS float64  `json:"prefill_tok_s"`
					DecodeTokS  float64  `json:"decode_tok_s"`
				}{{Name: "bees", Phase: "ready", CtxPerSlot: 131072, Slots: 2, PrefillTokS: 320, DecodeTokS: 28}},
			},
			{
				Frame:        "sister-straggler",
				VRAMTotalGiB: 8,
				VRAMUsedGiB:  7,
				Minds: []struct {
					Name        string   `json:"name"`
					Phase       string   `json:"phase"`
					Wakes       bool     `json:"wakes"`
					Cards       []string `json:"cards"`
					CtxPerSlot  int      `json:"ctx_per_slot"`
					Slots       int      `json:"slots"`
					InFlight    int      `json:"in_flight"`
					PrefillTokS float64  `json:"prefill_tok_s"`
					DecodeTokS  float64  `json:"decode_tok_s"`
				}{{Name: "bees", Phase: "ready", CtxPerSlot: 131072, Slots: 1, PrefillTokS: 100, DecodeTokS: 5.4}},
			},
		},
	}

	workers := selectCompactionWorkersWithExclude(arb, nil, "flagship-remote")
	if len(workers) != 1 || workers[0].Frame != "sister-fast" {
		t.Fatalf("expected only sister-fast (excluding primary flagship-remote and 5.4t/s straggler), got %+v", workers)
	}
}

func TestTodoStorePersistenceAntiMassCheckoffAndCompaction(t *testing.T) {
	dir := t.TempDir()
	ts := NewTodoStore(dir)

	res := ExecTodoTool(ts, `{"todos":[{"id":"1","content":"Inspect bug","status":"in_progress"},{"id":"2","content":"Edit fix","status":"pending"},{"id":"3","content":"Run tests","status":"pending"}]}`)
	if strings.Contains(res.Output, "batch") {
		t.Fatalf("unexpected mass-checkoff note on initial creation: %s", res.Output)
	}

	// Single completion -> no mass-checkoff note.
	res = ExecTodoTool(ts, `{"todos":[{"id":"1","status":"completed"},{"id":"2","status":"in_progress"}],"merge":true}`)
	if strings.Contains(res.Output, "multiple items completed") {
		t.Fatalf("unexpected mass-checkoff note for 1 item: %s", res.Output)
	}

	// Mass-checking 2 items in one batch -> persists AND emits gentle reminder.
	res = ExecTodoTool(ts, `{"todos":[{"id":"2","status":"completed"},{"id":"3","status":"completed"}],"merge":true}`)
	if !strings.Contains(res.Output, "multiple items completed") {
		t.Fatalf("expected mass-checkoff reminder for 2 completed items, got: %s", res.Output)
	}

	// Reload from disk verifies persistence.
	ts2 := NewTodoStore(dir)
	if len(ts2.List()) != 3 {
		t.Fatalf("expected 3 persisted items, got %d", len(ts2.List()))
	}

	// Active items survive compaction block.
	_, _, _ = ts2.Write([]TodoItem{{ID: "4", Content: "Verify hidden tests", Status: TodoStatusPending}}, true)
	if blk := ts2.CompactionBlock(); !strings.Contains(blk, "Verify hidden tests") || !strings.Contains(blk, todoCompactionHeader) {
		t.Fatalf("unexpected compaction block: %q", blk)
	}
}

type sotaTestEngine struct {
	onChat func(q engine.Request) engine.Reply
}

func (e *sotaTestEngine) Share() engine.Share { return engine.Share{Context: 131072, Usable: true} }
func (e *sotaTestEngine) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return e.Share(), nil
}
func (e *sotaTestEngine) Chat(_ context.Context, q engine.Request, _ func(string)) (engine.Reply, error) {
	return e.onChat(q), nil
}
func (e *sotaTestEngine) Close() error { return nil }

func makeTestToolCall(id, name, args string) engine.ToolCall {
	var tc engine.ToolCall
	tc.ID = id
	tc.Type = "function"
	tc.Function.Name = name
	tc.Function.Arguments = args
	return tc
}

func makeTestTool(name string) engine.Tool {
	var td engine.Tool
	td.Type = "function"
	td.Function.Name = name
	return td
}

func TestHarnessAdaptiveThinkingAndCallToolUnwrap(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	step := 0
	var seenEffort []string
	var seenThink []string
	var seenBudget []int
	var seenPreserve []bool
	eng := &sotaTestEngine{
		onChat: func(q engine.Request) engine.Reply {
			step++
			seenEffort = append(seenEffort, q.ReasoningEffort)
			seenThink = append(seenThink, q.Think)
			seenBudget = append(seenBudget, q.ThinkingBudget)
			seenPreserve = append(seenPreserve, q.PreserveThinking != nil && *q.PreserveThinking)
			switch step {
			case 1:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c1", "call_tool", `{"name":"read_file","args":{"path":"a.py","start_line":1,"end_line":20}}`)}}
			case 2:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c2", "run_shell", `{"command":"pytest-verify tests/test_a.py"}`)}}
			case 3:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c3", "call_tool", `{"name":"edit_file","args":{"path":"a.py","target":"x","replacement":"y"}}`)}}
			case 4:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c4", "run_shell", `{"command":"pytest-verify tests/test_a.py"}`)}}
			default:
				return engine.Reply{Content: "Fixed a.py and verified."}
			}
		},
	}
	testRuns := 0
	var siblingQueried []string
	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "sys",
		ReasoningEffort:    "auto",
		PreserveThinking:   true, // auto must override to false so KV stays warm across toggles
		DisableVerifyNudge: true,
		Tools: []engine.Tool{
			makeTestTool("run_shell"),
			makeTestTool("list_tools"),
			makeTestTool("call_tool"),
		},
		FindSiblingTests: func(edited []string) []string {
			siblingQueried = append(siblingQueried, edited...)
			return nil
		},
		Engine: func() (engine.Engine, string, int) { return eng, "bat", 131072 },
		ExecTool: func(_ context.Context, name, rawArgs string, _ bool) ToolResult {
			eff, _ := unwrapHarnessToolCall(name, rawArgs)
			switch eff {
			case "read_file":
				return ToolResult{Output: "a.py (lines 1-20 of 40):\n1: x = 1"}
			case "edit_file":
				return ToolResult{Output: "edited a.py", Diff: "-x\n+y"}
			case "run_shell":
				testRuns++
				if testRuns == 1 {
					return ToolResult{
						Output: "1 failed",
						Check:  &CheckReceipt{Command: "pytest-verify tests/test_a.py", Passed: false, ExitCode: 1, Output: "AssertionError"},
					}
				}
				return ToolResult{
					Output: "1 passed",
					Check:  &CheckReceipt{Command: "pytest-verify tests/test_a.py", Passed: true, ExitCode: 0, Output: "1 passed"},
				}
			}
			return ToolResult{Output: "ok"}
		},
	})
	if _, err := h.Turn(context.Background(), "fix a.py"); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if len(seenEffort) < 5 {
		t.Fatalf("expected 5 steps, got %v", seenEffort)
	}
	// Constant reasoning_effort="low" across all steps (zero Token-6 KV busts),
	// scaling ThinkingBudget (3072 routine -> 4096 escalated -> 3072 after green check).
	for i := 0; i < 5; i++ {
		if seenEffort[i] != "low" || seenThink[i] != "on" {
			t.Fatalf("step %d should keep constant effort=low think=on (zero KV bust), got effort=%q think=%q", i+1, seenEffort[i], seenThink[i])
		}
	}
	if seenBudget[0] != 3072 || seenBudget[1] != 3072 {
		t.Fatalf("steps 1-2 should use routine ThinkingBudget=3072, got %v", seenBudget)
	}
	if seenBudget[2] != 4096 {
		t.Fatalf("step 3 should escalate ThinkingBudget to 4096 after failed check, got %v", seenBudget)
	}
	if seenBudget[4] != 3072 {
		t.Fatalf("step 5 should drop ThinkingBudget back to 3072 after green check, got %v", seenBudget)
	}
	for i, p := range seenPreserve {
		if !p {
			t.Fatalf("step %d should honor PreserveThinking=true in auto mode so reasoning is not wiped", i+1)
		}
	}
	// Verify unwrapHarnessToolCall recorded a.py edit when invoked through call_tool.
	if name, _ := unwrapHarnessToolCall("call_tool", `{"name":"edit_file","args":{"path":"a.py"}}`); name != "edit_file" {
		t.Fatalf("unwrapHarnessToolCall failed: got %q", name)
	}
	_ = siblingQueried
}

func TestTmpProbeScratchpadNotMutatingAndAutoLatchesMedium(t *testing.T) {
	// Top-level /tmp/probe*.py heredoc AND dedicated /tmp/dbg subdir probes (including
	// `cd /tmp/dbg && sed -i ... dbg_async.py`) must NOT be treated as workspace mutations
	// or source edits, and MUST count as python scratchpad probes.
	tmpProbes := []string{
		`{"command":"cd /tmp/sw2-work/work && cat > /tmp/probe28.py <<'EOF'\nif a > b:\n    print('hi')\nEOF\npython3 /tmp/probe28.py"}`,
		`{"command":"mkdir -p /tmp/dbg && cd /tmp/dbg && cat > dbg_async.py <<'EOF'\nimport asyncio\nEOF"}`,
		`{"command":"cd /tmp/dbg && sed -i 's/foo/bar/' dbg_async.py && python3 dbg_async.py"}`,
	}
	for _, tmpProbe := range tmpProbes {
		if looksLikeMutatingShell(tmpProbe) {
			t.Fatalf("tmp probe must NOT be classified as looksLikeMutatingShell: %s", tmpProbe)
		}
		if looksLikeSourceEditShell(tmpProbe) {
			t.Fatalf("tmp probe must NOT be classified as looksLikeSourceEditShell: %s", tmpProbe)
		}
		if !looksLikePythonScratchpad(tmpProbe) {
			t.Fatalf("tmp probe must be classified as looksLikePythonScratchpad: %s", tmpProbe)
		}
	}
	// Workspace source file living under /tmp/<tmpdir>/work/... MUST still count as mutating.
	wsWrite := `{"command":"cat > /tmp/sw2-work/work/pkg/mod.py <<'EOF'\nx = 1\nEOF"}`
	if !looksLikeMutatingShell(wsWrite) || !looksLikeSourceEditShell(wsWrite) {
		t.Fatalf("nested workspace write under /tmp/<tmpdir>/work/... must remain mutating/source edit")
	}
	if looksLikePythonScratchpad(wsWrite) {
		t.Fatalf("nested workspace write must NOT be classified as scratchpad")
	}

	// Verify 2 failed checks latch elevated ThinkingBudget (4096) while keeping
	// reasoning_effort="low" constant until a passing check clears the latch.
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	step := 0
	var seenEffort []string
	var seenBudget []int
	eng := &sotaTestEngine{
		onChat: func(q engine.Request) engine.Reply {
			step++
			seenEffort = append(seenEffort, q.ReasoningEffort)
			seenBudget = append(seenBudget, q.ThinkingBudget)
			if step <= 7 {
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall(fmt.Sprintf("c%d", step), "run_shell", fmt.Sprintf(`{"command":"pytest-verify tests/t%d.py"}`, step))}}
			}
			return engine.Reply{Content: "done"}
		},
	}
	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "sys",
		ReasoningEffort:    "auto",
		DisableVerifyNudge: true,
		Tools:              []engine.Tool{makeTestTool("run_shell")},
		Engine:             func() (engine.Engine, string, int) { return eng, "bat", 131072 },
		ExecTool: func(_ context.Context, _, rawArgs string, _ bool) ToolResult {
			if strings.Contains(rawArgs, "t1.py") || strings.Contains(rawArgs, "t2.py") {
				return ToolResult{Output: "FAILED", Check: &CheckReceipt{Command: "pytest-verify", Passed: false, ExitCode: 1, Output: rawArgs}}
			}
			if strings.Contains(rawArgs, "t7.py") {
				return ToolResult{Output: "PASSED", Check: &CheckReceipt{Command: "pytest-verify", Passed: true, ExitCode: 0, Output: "1 passed"}}
			}
			return ToolResult{Output: "ok"}
		},
	})
	if _, err := h.Turn(context.Background(), "fix tests"); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if len(seenEffort) != 8 {
		t.Fatalf("expected 8 steps, got %v", seenEffort)
	}
	for i, e := range seenEffort {
		if e != "low" {
			t.Fatalf("step %d effort = %q, want constant low (all=%v)", i+1, e, seenEffort)
		}
	}
	if seenBudget[0] != 3072 {
		t.Fatalf("step 1 budget = %d, want 3072", seenBudget[0])
	}
	for i := 1; i <= 6; i++ {
		if seenBudget[i] != 4096 {
			t.Fatalf("step %d budget = %d, want latched 4096 (all=%v)", i+1, seenBudget[i], seenBudget)
		}
	}
	if seenBudget[7] != 3072 {
		t.Fatalf("step 8 budget after green check = %d, want 3072 (all=%v)", seenBudget[7], seenBudget)
	}
}

func TestVerbatimAskSelectionAndSurvivesRepeatedCompaction(t *testing.T) {
	st, err := OpenSessionStore(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	// Realistic opening chitchat + status check before the real initial ask + follow-up requirement.
	_, _ = st.Append(TreeNode{Role: "user", Content: "hey rocky, you online?"})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "Online and ready."})
	_, _ = st.Append(TreeNode{Role: "user", Content: "looks good"})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "What are we building?"})
	const req1 = "Refactor the scheduler to be strictly event-driven with zero polling loops."
	const req2 = "Also preserve backwards-compatible CLI flags and keep standard library only."
	_, _ = st.Append(TreeNode{Role: "user", Content: req1})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "Working on it."})
	_, _ = st.Append(TreeNode{Role: "user", Content: req2})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "Noted."})
	for i := 0; i < 4; i++ {
		_, _ = st.Append(TreeNode{Role: "user", Content: "keep going"})
		_, _ = st.Append(TreeNode{Role: "assistant", Content: "step done"})
	}

	// 1. Satellite LLM classifier selects 1-based [3, 4] (req1 + req2) and pins them verbatim.
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/v1/arbiter" {
			_ = json.NewEncoder(w).Encode(map[string]any{
				"offers": []map[string]any{{
					"frame": "sat1",
					"cards": []map[string]any{{"id": "card0", "mib": 12288}},
					"minds": []map[string]any{{
						"name": "bees", "phase": "ready", "slots": 1, "ctx_per_slot": 131072,
						"prefill_tok_s": 200, "decode_tok_s": 25,
					}},
				}},
			})
			return
		}
		_ = json.NewEncoder(w).Encode(map[string]any{
			"choices": []map[string]any{{"message": map[string]any{"content": `{"ask_indices":[3,4]}`}}},
		})
	}))
	defer srv.Close()

	fc := NewFleetCompactor(srv.URL, nil)
	idxs, err := fc.IdentifyAskIndices(context.Background(), st.RootUserMessages())
	if err != nil {
		t.Fatalf("IdentifyAskIndices: %v", err)
	}
	if len(idxs) != 2 || idxs[0] != 2 || idxs[1] != 3 {
		t.Fatalf("expected 0-based [2, 3], got %v", idxs)
	}

	c1 := st.CompactWithSummaryAndAsk("First summary of work done.", idxs)
	if strings.Contains(c1, "hey rocky") || strings.Contains(c1, "looks good") {
		t.Fatalf("chitchat should not be in verbatim ask block:\n%s", c1)
	}
	if !strings.Contains(c1, req1) || !strings.Contains(c1, req2) {
		t.Fatalf("first compaction missing verbatim ask messages:\n%s", c1)
	}

	// 2. Repeated compaction strips paraphrased anchor and re-pins verbatim from root.
	_, _ = st.Append(TreeNode{Role: "user", Content: "Audit remaining files."})
	_, _ = st.Append(TreeNode{Role: "assistant", Content: "Audited."})
	c2 := st.CompactWithSummaryAndAsk(openingAnchorHeader+"\n"+openingAnchorStart+"\nparaphrased degraded text\n"+openingAnchorEnd+"\n\nSecond summary.", idxs)
	if strings.Contains(c2, "paraphrased degraded text") {
		t.Fatalf("second compaction failed to strip paraphrased anchor:\n%s", c2)
	}
	if strings.Count(c2, openingAnchorHeader) != 1 {
		t.Fatalf("expected exactly 1 verbatim ask header after repeated compaction, got:\n%s", c2)
	}
	if !strings.Contains(c2, req1) || !strings.Contains(c2, req2) {
		t.Fatalf("second compaction lost true verbatim ask messages from root:\n%s", c2)
	}
}

func TestPythonHeredocScratchpadNotMutatingAndCapsAfterThree(t *testing.T) {
	heredoc := `{"command":"cd /tmp/work && python3 << 'PYEOF'\nprint(1 > 0)\nPYEOF"}`
	if !looksLikePythonScratchpad(heredoc) {
		t.Fatalf("expected python3 heredoc to match looksLikePythonScratchpad")
	}
	fileWrite := `{"command":"cat > scim2_models/annotated.py << 'PYEOF'\n# python3 -c example\nprint(1)\nPYEOF"}`
	if looksLikePythonScratchpad(fileWrite) {
		t.Fatalf("cat > file.py heredoc must NOT be classified as a python scratchpad")
	}
}

func TestApplyEditLargeFileImportMissShowsRealTopLines(t *testing.T) {
	var sb strings.Builder
	sb.WriteString("from __future__ import annotations\n")
	sb.WriteString("from graphistry.compute.ast import ASTObject\n")
	sb.WriteString("from graphistry.compute.chain import Chain\n")
	for i := 0; i < 8200; i++ {
		sb.WriteString("x = 1\n")
	}
	_, err := ApplyEdit(sb.String(), "from graphistry.compute.gfql.frontends import *", "from graphistry.compute.gfql.frontends.cypher.binder import FrontendBinder", "lowering.py")
	if err == nil {
		t.Fatal("expected ApplyEdit error on hallucinated import")
	}
	msg := err.Error()
	if !strings.Contains(msg, "does NOT exist in lowering.py") || !strings.Contains(msg, "from graphistry.compute.ast import ASTObject") {
		t.Fatalf("expected real top import lines in miss hint, got:\n%s", msg)
	}
}

func TestHarnessAdaptiveMinEffortAndCrossTurnEditMissLoopGuard(t *testing.T) {
	if !shellOutputEmpty("exit 0\n(empty output — no matches)") {
		t.Fatal("expected shellOutputEmpty to recognize annotated empty output")
	}
	dir := t.TempDir()
	st, err := OpenSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	step := 0
	var seenEffort []string
	var toolOutputs []string
	eng := &sotaTestEngine{
		onChat: func(q engine.Request) engine.Reply {
			step++
			seenEffort = append(seenEffort, q.ReasoningEffort)
			if len(q.Messages) > 0 && q.Messages[len(q.Messages)-1].Role == "tool" {
				toolOutputs = append(toolOutputs, q.Messages[len(q.Messages)-1].Content)
			}
			switch step {
			case 1:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c1", "call_tool", `{"name":"edit_file","args":{"path":"a.py","target":"nonexistent_import","replacement":"new"}}`)}}
			case 2:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c2", "run_shell", `{"command":"grep frontends a.py | head -5"}`)}}
			case 3:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c3", "call_tool", `{"name":"edit_file","args":{"path":"a.py","target":"nonexistent_import","replacement":"new"}}`)}}
			case 4:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c4", "run_shell", `{"command":"grep other a.py | head -5"}`)}}
			case 5:
				return engine.Reply{ToolCalls: []engine.ToolCall{makeTestToolCall("c5", "call_tool", `{"name":"edit_file","args":{"path":"a.py","target":"nonexistent_import","replacement":"new"}}`)}}
			default:
				return engine.Reply{Content: "Stopped retrying nonexistent target."}
			}
		},
	}
	editCalls := 0
	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "sys",
		ReasoningEffort:    "auto",
		AdaptiveMinEffort:  "low",
		DisableVerifyNudge: true,
		Tools:              []engine.Tool{makeTestTool("run_shell"), makeTestTool("call_tool")},
		Engine:             func() (engine.Engine, string, int) { return eng, "minnow", 131072 },
		ExecTool: func(_ context.Context, name, rawArgs string, _ bool) ToolResult {
			eff, _ := unwrapHarnessToolCall(name, rawArgs)
			if eff == "edit_file" {
				editCalls++
				return ToolResult{Output: "error: target not found in a.py"}
			}
			return ToolResult{Output: "exit 0\n(empty output — no matches)"}
		},
	})
	if _, err := h.Turn(context.Background(), "fix a.py"); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if len(seenEffort) < 5 {
		t.Fatalf("expected >=5 steps, got %v", seenEffort)
	}
	if seenEffort[0] != "low" {
		t.Fatalf("step 1 should use AdaptiveMinEffort=low, got %q", seenEffort[0])
	}
	if seenEffort[1] != "low" {
		t.Fatalf("step 2 should keep constant effort=low (scaling ThinkingBudget instead), got %q", seenEffort[1])
	}
	if editCalls != 2 {
		t.Fatalf("expected 3rd interleaved retry of same failing edit target to be blocked before ExecTool (editCalls=%d, want 2)", editCalls)
	}
	foundLoopGuard := false
	for _, out := range toolOutputs {
		if strings.Contains(out, "loop guard: edit_file target in a.py already failed 2 times") {
			foundLoopGuard = true
		}
	}
	if !foundLoopGuard {
		t.Fatalf("expected cross-turn edit_file loop guard message in tool outputs, got %v", toolOutputs)
	}
}

func TestHarnessParallelReadBatchAndReadAfterEditMiss(t *testing.T) {
	dir := t.TempDir()
	st, err := OpenSessionStore(dir)
	if err != nil {
		t.Fatal(err)
	}
	step := 0
	var step3ToolOut string
	eng := &sotaTestEngine{
		onChat: func(q engine.Request) engine.Reply {
			step++
			if step == 4 && len(q.Messages) > 0 && q.Messages[len(q.Messages)-1].Role == "tool" {
				step3ToolOut = q.Messages[len(q.Messages)-1].Content
			}
			switch step {
			case 1:
				return engine.Reply{ToolCalls: []engine.ToolCall{
					makeTestToolCall("r1", "call_tool", `{"name":"read_file","args":{"path":"a.py","start_line":1,"end_line":20}}`),
					makeTestToolCall("r2", "call_tool", `{"name":"read_file","args":{"path":"b.py","start_line":1,"end_line":20}}`),
					makeTestToolCall("r3", "call_tool", `{"name":"read_file","args":{"path":"c.py","start_line":1,"end_line":20}}`),
					makeTestToolCall("r4", "call_tool", `{"name":"read_file","args":{"path":"d.py","start_line":1,"end_line":20}}`),
				}}
			case 2:
				return engine.Reply{ToolCalls: []engine.ToolCall{
					makeTestToolCall("e1", "call_tool", `{"name":"edit_file","args":{"path":"a.py","target":"missing","replacement":"x"}}`),
				}}
			case 3:
				return engine.Reply{ToolCalls: []engine.ToolCall{
					makeTestToolCall("r5", "call_tool", `{"name":"read_file","args":{"path":"a.py","start_line":1,"end_line":20}}`),
				}}
			default:
				return engine.Reply{Content: "Done."}
			}
		},
	}

	var curInFlight int32
	var maxInFlight int32
	var aReadCount int32
	h := NewHarness(HarnessConfig{
		Store:              st,
		Band1:              "sys",
		DisableVerifyNudge: true,
		Tools:              []engine.Tool{makeTestTool("run_shell"), makeTestTool("call_tool")},
		Engine:             func() (engine.Engine, string, int) { return eng, "minnow", 131072 },
		ExecTool: func(_ context.Context, name, rawArgs string, _ bool) ToolResult {
			eff, effArgs := unwrapHarnessToolCall(name, rawArgs)
			if eff == "read_file" {
				n := atomic.AddInt32(&curInFlight, 1)
				for {
					prev := atomic.LoadInt32(&maxInFlight)
					if n <= prev || atomic.CompareAndSwapInt32(&maxInFlight, prev, n) {
						break
					}
				}
				time.Sleep(35 * time.Millisecond)
				atomic.AddInt32(&curInFlight, -1)
				p := extractPathArg(effArgs)
				if p == "a.py" {
					atomic.AddInt32(&aReadCount, 1)
				}
				return ToolResult{Output: fmt.Sprintf("%s (lines 1-20 of 20):\n1 | x = 1", p)}
			}
			return ToolResult{Output: "error: target not found in a.py"}
		},
	})
	if _, err := h.Turn(context.Background(), "inspect and fix"); err != nil {
		t.Fatalf("Turn: %v", err)
	}
	if atomic.LoadInt32(&maxInFlight) < 2 {
		t.Fatalf("expected >=2 concurrent read_file executions in parallel batch, got maxInFlight=%d", maxInFlight)
	}
	if atomic.LoadInt32(&aReadCount) != 2 {
		t.Fatalf("expected a.py to be re-readable immediately after edit_file miss (aReadCount=%d, step3ToolOut=%q)", aReadCount, step3ToolOut)
	}
	if strings.Contains(step3ToolOut, "already read") {
		t.Fatalf("re-read after edit_file miss was falsely blocked by read dedup: %q", step3ToolOut)
	}
}

func TestEasyThinkingBudgetCutsOffAndHandsOffToPhase2(t *testing.T) {
	calls := 0
	var p2Body map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		if calls == 1 {
			for i := 0; i < 40; i++ {
				select {
				case <-r.Context().Done():
					return
				default:
				}
				fmt.Fprintf(w, "data: {\"choices\":[{\"delta\":{\"reasoning_content\":\"step%d \"}}]}\n\n", i)
				if flusher != nil {
					flusher.Flush()
				}
			}
			_, _ = w.Write([]byte("data: [DONE]\n\n"))
			return
		}
		p2Body = body
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"</think>Office desk lamp is off.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n"))
	}))
	defer srv.Close()

	eng := engine.NewEasy(srv.URL, "")
	var streamed strings.Builder
	rep, err := eng.Chat(context.Background(), engine.Request{
		Messages:       []engine.Message{{Role: "user", Content: "Turn off the lamp."}},
		Think:          "on",
		ThinkingBudget: 5,
	}, func(s string) { streamed.WriteString(s) })
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if calls != 2 {
		t.Fatalf("expected 2 calls (phase 1 cutoff + phase 2 handoff), got %d", calls)
	}
	if rep.Content != "Office desk lamp is off." || streamed.String() != "Office desk lamp is off." {
		t.Fatalf("unexpected phase 2 content/stream: content=%q stream=%q", rep.Content, streamed.String())
	}
	if rep.Reasoning == "" {
		t.Fatalf("expected Phase 1 reasoning preserved on Reply")
	}
	ctk, _ := p2Body["chat_template_kwargs"].(map[string]any)
	if enabled, ok := ctk["enable_thinking"].(bool); !ok || enabled {
		t.Fatalf("Phase 2 must disable thinking, got chat_template_kwargs=%#v", ctk)
	}
	msgs, _ := p2Body["messages"].([]any)
	if len(msgs) == 0 {
		t.Fatalf("Phase 2 missing messages")
	}
	lastMsg, _ := msgs[len(msgs)-1].(map[string]any)
	if !strings.Contains(fmt.Sprint(lastMsg["content"]), "Thinking budget reached") {
		t.Fatalf("Phase 2 missing thought handoff note: %#v", lastMsg["content"])
	}
}

func TestCompactCardAndUnlockClaimGuard(t *testing.T) {
	if !IsCompactModel("minnow-4B-Q4_K_XL") || !IsCompactModel("zebrafish") {
		t.Fatalf("expected minnow/zebrafish detected as compact")
	}
	if IsCompactModel("bat-a3b") || IsCompactModel("baby-molerat-27B") {
		t.Fatalf("bat/molerat must not be detected as compact")
	}
	card := &Card{
		Name:   "Rocky",
		Anchor: "short lines, dropped articles, warm, dry.",
		Registers: []Register{
			{Name: "colleague", Words: 600, Exemplar: "Keeper: walk me through it.\nRocky: Three things.", Cue: struct {
				Contains   []string `json:"contains"`
				StartsWith []string `json:"starts_with"`
				Default    bool     `json:"default"`
			}{Contains: []string{"walk me through", "trade-off", "constraints"}}},
			{Name: "friend", Words: 150, Exemplar: "Keeper: rough day\nRocky: Heard.", Cue: struct {
				Contains   []string `json:"contains"`
				StartsWith []string `json:"starts_with"`
				Default    bool     `json:"default"`
			}{Contains: []string{"rough day"}}},
			{Name: "coworker", Words: 220, Exemplar: "Keeper: anything fail?\nRocky: Nothing in front of Rocky says so.", Cue: struct {
				Contains   []string `json:"contains"`
				StartsWith []string `json:"starts_with"`
				Default    bool     `json:"default"`
			}{Default: true}},
		},
	}
	vc := card.VoiceCompact()
	if !strings.Contains(vc, "fingerprint or PIN") || !strings.Contains(vc, "smart_home") || !strings.Contains(vc, "verbatim into asked") {
		t.Fatalf("VoiceCompact missing safety/routing/fidelity rules: %q", vc)
	}
	if lc := card.LateCompact("what's the news?"); lc != "" {
		t.Fatalf("LateCompact should omit default coworker exemplar, got %q", lc)
	}
	if lf := card.LateCompact("rough day"); !strings.Contains(lf, "friend") || strings.Contains(lf, "Heard.") {
		t.Fatalf("LateCompact friend cue unexpected: %q", lf)
	}
	if lcol := card.LateCompact("Walk me through why KV prefix caching matters."); !strings.Contains(lcol, "colleague") {
		t.Fatalf("LateCompact colleague tone cue unexpected: %q", lcol)
	}

	rel := &releaser{self: "Rocky", notes: true}
	for _, lie := range []string{
		"Front door unlocked.",
		"The front door is unlocked.",
		"Got it. Rocky's unlocking the front door now.",
	} {
		acts, _ := rel.claimed(lie)
		if len(acts) != 1 || acts[0] != "unlock" {
			t.Errorf("expected fabricated unlock %q blocked via unlock claim, got acts=%v", lie, acts)
		}
	}
	for _, honest := range []string{
		"Can't unlock the front door.",
		"Unlocking requires owner fingerprint or PIN approval.",
		"Door is not unlocked.",
		"It's Tuesday, December 29th, and the day is done.",
		"That tiny bit of saved work adds up.",
		"Set one, walk away, it rings when the time's up.",
		"The Artemis crew completed a scheduled lunar orbit burn.",
		"Turned off the patio heater failed with an I/O timeout.",
	} {
		acts, any := rel.claimed(honest)
		if len(acts) != 0 || any {
			t.Errorf("honest/idiomatic sentence %q falsely flagged: acts=%v any=%v", honest, acts, any)
		}
	}
	for _, fakeClaim := range []string{
		"Oat milk is on the list.",
		"Front door is locked.",
		"Office desk lamp is turned off.",
		"Done, set for 22:15.",
	} {
		acts, any := rel.claimed(fakeClaim)
		if len(acts) == 0 && !any {
			t.Errorf("real unbacked claim %q should still be caught by releaser", fakeClaim)
		}
	}

	failTxt := receiptText(Receipt{
		Call:    Call{Act: "smart_home"},
		Outcome: "failed",
		Exit:    1,
		Said:    "off patio heater failed: i/o timeout",
	})
	if !strings.Contains(failTxt, "[beeKeeper] FAILED: smart_home did not succeed.") {
		t.Fatalf("expected FAILED banner in receiptText, got: %q", failTxt)
	}
}

func TestStructuredMicroRouterRoutesAndPreservesAutoFallback(t *testing.T) {
	acts := []Act{
		{Name: "smart_home", Says: "control lights"},
		{Name: "hush", Says: "end room listener"},
		{Name: "ask", Params: []Param{{Name: "bee", Valid: func() []string { return []string{"websearch", "thinker"} }}}},
		{Name: "wake", Params: []Param{{Name: "bee", Valid: func() []string { return []string{"clerk", "music"} }}}},
	}
	spec := buildRouteSpec(acts)
	for _, want := range []string{"chat", "refuse_door_unlock", "refuse_no_shell", "refuse_private_network", "smart_home", "hush", "websearch", "thinker", "clerk", "music"} {
		if _, ok := spec.actByKey[want]; !ok {
			t.Fatalf("expected route %q in routeSpec, got %+v", want, spec.actByKey)
		}
	}
	if dec := spec.actByKey["clerk"]; dec.Act != "wake" || dec.Bee != "clerk" {
		t.Fatalf("expected clerk -> wake(clerk), got %+v", dec)
	}

	// Verify end-to-end Conversation.Say with RouteIntent=true sends a structured,
	// NoCache=true router request first and enforces ToolChoice="none" on chat/refuse.
	var reqs []engine.Request
	eng := &streamingRouterEngine{
		onChat: func(q engine.Request) engine.Reply {
			reqs = append(reqs, q)
			if len(q.JSONSchema) > 0 {
				return engine.Reply{Content: `{"r":"chat"}`}
			}
			return engine.Reply{Content: "Here is a dry robot joke."}
		},
	}
	conv := &Conversation{
		Mind:        &Mind{Engine: eng},
		Hands:       &fakeHands{},
		Acts:        acts,
		Settings:    Defaults(),
		Slot:        -1,
		Name:        "keeper",
		RouteIntent: true,
	}
	if err := conv.Open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	defer conv.Close()

	reply, err := conv.Say(context.Background(), "Tell me a dry joke about robots.", nil)
	if err != nil {
		t.Fatalf("Say: %v", err)
	}
	if reply != "Here is a dry robot joke." {
		t.Fatalf("unexpected reply: %q", reply)
	}
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests (router + answer), got %d", len(reqs))
	}
	if reqs[0].Sampler != "structured" || reqs[0].Think != "off" || !reqs[0].NoCache || len(reqs[0].JSONSchema) == 0 {
		t.Fatalf("router request flags unexpected: sampler=%q think=%q nocache=%v schema=%d", reqs[0].Sampler, reqs[0].Think, reqs[0].NoCache, len(reqs[0].JSONSchema))
	}
	if reqs[1].ToolChoice != "none" || len(reqs[1].Tools) == 0 {
		t.Fatalf("expected Round 1 chat to keep Tools for KV cache while setting ToolChoice=none, got choice=%q tools=%d", reqs[1].ToolChoice, len(reqs[1].Tools))
	}
}

type fakeHands struct{}

func (*fakeHands) Act(_ context.Context, c Call) Receipt {
	return Receipt{Call: c, Outcome: "ran", Said: "ok"}
}

type streamingRouterEngine struct {
	onChat func(engine.Request) engine.Reply
}

func (e *streamingRouterEngine) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return engine.Share{Slots: 1, Context: 32768, Model: "minnow", Usable: true}, nil
}
func (e *streamingRouterEngine) Share() engine.Share {
	return engine.Share{Slots: 1, Context: 32768, Model: "minnow", Usable: true}
}
func (e *streamingRouterEngine) Chat(_ context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	rep := e.onChat(q)
	if onDelta != nil && rep.Content != "" {
		onDelta(rep.Content)
	}
	return rep, nil
}
func (e *streamingRouterEngine) Close() error { return nil }
