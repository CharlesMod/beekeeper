package keeper

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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
