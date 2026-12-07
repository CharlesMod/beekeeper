package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
)

type scriptedEngine struct {
	mu     sync.Mutex
	steps  []engine.Reply
	idx    int
	band1s []string
}

func (s *scriptedEngine) Share() engine.Share {
	return engine.Share{Slots: 1, Context: 32768, Model: "standin", Usable: true}
}

func (s *scriptedEngine) Attach(context.Context, engine.Profile) (engine.Share, error) {
	return s.Share(), nil
}

func (s *scriptedEngine) Chat(_ context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if len(q.Messages) > 0 && q.Messages[0].Role == "system" {
		s.band1s = append(s.band1s, q.Messages[0].Content)
	}
	if s.idx >= len(s.steps) {
		return engine.Reply{Content: "done", Finish: "stop"}, nil
	}
	rep := s.steps[s.idx]
	s.idx++
	if onDelta != nil && rep.Content != "" {
		onDelta(rep.Content)
	}
	if rep.Numbers.Prompt == 0 {
		rep.Numbers = engine.Numbers{Prompt: 1000, Cached: 900, Completion: 32, Took: 25 * time.Millisecond}
	}
	return rep, nil
}

func tc(id, name string, args map[string]any) engine.ToolCall {
	b, _ := json.Marshal(args)
	var c engine.ToolCall
	c.ID = id
	c.Type = "function"
	c.Function.Name = name
	c.Function.Arguments = string(b)
	return c
}

func main() {
	root, err := os.MkdirTemp("", "beekeeper-harness-*")
	must(err)
	defer os.RemoveAll(root)

	workDir := filepath.Join(root, "work")
	sessDir := filepath.Join(root, "session")
	must(os.MkdirAll(workDir, 0o755))

	// 1. UnifiedDiff + reversible file checkpoint + Undo.
	targetFile := filepath.Join(workDir, "calc.go")
	orig := "package calc\n\nfunc Mul(a, b int) int { return a + b }\n"
	fixed := "package calc\n\nfunc Mul(a, b int) int { return a * b }\n"
	must(os.WriteFile(targetFile, []byte(orig), 0o644))

	store, err := keeper.OpenSessionStore(sessDir)
	must(err)
	_, err = store.SaveCheckpoint(targetFile, "calc.go")
	must(err)
	must(os.WriteFile(targetFile, []byte(fixed), 0o644))
	diff := keeper.UnifiedDiff("calc.go", orig, fixed, 3)
	expect(strings.Contains(diff, "-func Mul(a, b int) int { return a + b }") &&
		strings.Contains(diff, "+func Mul(a, b int) int { return a * b }"),
		"UnifiedDiff produced exact +/- lines")

	resolve := func(rel string) (string, string, error) {
		clean := filepath.Clean(rel)
		if strings.HasPrefix(clean, "..") || filepath.IsAbs(clean) {
			return "", "", fmt.Errorf("escapes workspace: %s", rel)
		}
		return filepath.Join(workDir, clean), clean, nil
	}
	undone, err := store.Undo(resolve, 1)
	must(err)
	afterUndo, err := os.ReadFile(targetFile)
	must(err)
	expect(len(undone) == 1 && string(afterUndo) == orig, "Undo restored calc.go byte-for-byte")

	// 2. Harness: Band-1 KV prefix stability, green receipt exemption, unbacked claim guard,
	//    3-call loop guard, and read-only worker execution.
	eng := &scriptedEngine{steps: []engine.Reply{
		{ToolCalls: []engine.ToolCall{tc("c1", "run_check", map[string]any{"cmd": "go test ./..."})}},
		{Content: "Fixed; all tests pass."},
		{Content: "Done — all tests pass!"},
		{ToolCalls: []engine.ToolCall{tc("l1", "find", map[string]any{"p": "*.go"})}},
		{ToolCalls: []engine.ToolCall{tc("l2", "find", map[string]any{"p": "*.go"})}},
		{ToolCalls: []engine.ToolCall{tc("l3", "find", map[string]any{"p": "*.go"})}},
		{Content: "Broke out of loop cleanly."},
	}}

	var sawWarning bool
	h := keeper.NewHarness(keeper.HarnessConfig{
		Store: store,
		Band1: "You are a surgical beeKeeper agent.",
		Engine: func() (engine.Engine, string, int) {
			return eng, "standin", 32768
		},
		ExecTool: func(_ context.Context, name, _ string, readOnly bool) keeper.ToolResult {
			if name == "run_check" && !readOnly {
				return keeper.ToolResult{
					Output: "PASS",
					Check:  &keeper.CheckReceipt{Command: "go test ./...", Passed: true, At: time.Now().UTC()},
				}
			}
			return keeper.ToolResult{Output: "calc.go"}
		},
		OnEvent: func(ev keeper.Event) {
			if ev.Kind == "warning" {
				sawWarning = true
			}
		},
	})

	ctx := context.Background()
	ans1, err := h.Turn(ctx, "verify calc.go")
	must(err)
	expect(!strings.Contains(ans1, "unbacked claim"), "backed test claim not flagged")

	ans2, err := h.Turn(ctx, "did tests pass?")
	must(err)
	expect(strings.Contains(ans2, "unbacked claim") && sawWarning, "unbacked claim caught and warned")

	ans3, err := h.Turn(ctx, "find files")
	must(err)
	expect(strings.Contains(ans3, "Broke out of loop"), "loop guard stopped 3 identical calls")

	expect(len(eng.band1s) >= 6, "recorded Band-1 across every call")
	for i := 1; i < len(eng.band1s); i++ {
		if eng.band1s[i] != eng.band1s[0] {
			fail("Band-1 prefix drifted")
		}
	}

	// 3. Read-only worker loop.
	workerEng := &scriptedEngine{steps: []engine.Reply{
		{ToolCalls: []engine.ToolCall{tc("w1", "find", map[string]any{"p": "*.go"})}},
		{Content: "Worker inspected calc.go"},
	}}
	wOut, err := h.RunReadOnlyWorker(ctx, workerEng, "read-only worker", "inspect", 4)
	must(err)
	expect(wOut == "Worker inspected calc.go", "read-only worker completed cleanly")

	// 4. Branching tree (/fork, /rewind, /switch) + compaction.
	mainLen := len(store.Path())
	br, err := store.Fork("alt")
	must(err)
	expect(br == "alt", "forked branch alt")
	_, err = store.Append(keeper.TreeNode{Role: "user", Content: "try alt"})
	must(err)
	_, err = store.Append(keeper.TreeNode{Role: "assistant", Content: "alt done"})
	must(err)
	_, dropped, err := store.Rewind(1)
	must(err)
	expect(dropped == 2, "rewound 1 user turn (2 nodes)")
	must(store.Switch("main"))
	expect(len(store.Path()) == mainLen, "main branch preserved intact")
	expect(h.Compact() != "", "compaction summarized Band 2 cleanly")

	fmt.Println("ALL BEEKEEPER HARNESS PROOFS HELD")
}

func must(err error) {
	if err != nil {
		fail(err.Error())
	}
}

func expect(ok bool, msg string) {
	if !ok {
		fail(msg)
	}
}

func fail(msg string) {
	fmt.Fprintln(os.Stderr, "FAIL:", msg)
	os.Exit(1)
}
