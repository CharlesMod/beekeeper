package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestEasySlotAndNoCacheDefaults(t *testing.T) {
	var lastBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		lastBody = nil
		if err := json.NewDecoder(r.Body).Decode(&lastBody); err != nil {
			http.Error(w, err.Error(), http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	e := NewEasy(srv.URL, "")
	ctx := context.Background()

	// 1. Zero-value Request must resolve id_slot=-1 (never accidental slot 0) with cache_prompt=true.
	if _, err := e.Chat(ctx, Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil); err != nil {
		t.Fatalf("Chat default: %v", err)
	}
	if got := int(lastBody["id_slot"].(float64)); got != -1 {
		t.Fatalf("zero-value Request id_slot = %d, want -1", got)
	}
	if got := lastBody["cache_prompt"].(bool); !got {
		t.Fatalf("zero-value Request cache_prompt = %v, want true", got)
	}

	// 2. NoCache=true must send cache_prompt=false and id_slot=-1.
	if _, err := e.Chat(ctx, Request{Messages: []Message{{Role: "user", Content: "incognito"}}, NoCache: true}, nil); err != nil {
		t.Fatalf("Chat NoCache: %v", err)
	}
	if got := int(lastBody["id_slot"].(float64)); got != -1 {
		t.Fatalf("NoCache Request id_slot = %d, want -1", got)
	}
	if got := lastBody["cache_prompt"].(bool); got {
		t.Fatalf("NoCache Request cache_prompt = %v, want false", got)
	}

	// 3. Positive Slot pins that slot; PinSlot=SlotRef(0) explicitly pins slot 0.
	if _, err := e.Chat(ctx, Request{Messages: []Message{{Role: "user", Content: "s1"}}, Slot: 1}, nil); err != nil {
		t.Fatalf("Chat Slot=1: %v", err)
	}
	if got := int(lastBody["id_slot"].(float64)); got != 1 {
		t.Fatalf("Slot=1 id_slot = %d, want 1", got)
	}
	if _, err := e.Chat(ctx, Request{Messages: []Message{{Role: "user", Content: "pin0"}}, PinSlot: SlotRef(0)}, nil); err != nil {
		t.Fatalf("Chat PinSlot=0: %v", err)
	}
	if got := int(lastBody["id_slot"].(float64)); got != 0 {
		t.Fatalf("PinSlot=0 id_slot = %d, want 0", got)
	}

	// 4. Look also defaults to id_slot=-1 and honors NoCache.
	if _, err := e.Look(ctx, Look{Pictures: []Picture{{Data: []byte("png"), Label: "a.png"}}, Question: "what?", NoCache: true}); err != nil {
		t.Fatalf("Look NoCache: %v", err)
	}
	if got := int(lastBody["id_slot"].(float64)); got != -1 {
		t.Fatalf("Look id_slot = %d, want -1", got)
	}
	if got := lastBody["cache_prompt"].(bool); got {
		t.Fatalf("Look NoCache cache_prompt = %v, want false", got)
	}
}

func TestEasySessionAffinityAndGatewayContextTracking(t *testing.T) {
	var gotSessHdr string
	var gotBody map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/v1/models":
			w.Header().Set("Content-Type", "application/json")
			fmt.Fprint(w, `{"data":[]}`)
		case "/v1/chat/completions":
			gotSessHdr = r.Header.Get("X-Hive-Session")
			gotBody = nil
			_ = json.NewDecoder(r.Body).Decode(&gotBody)
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("X-Hive-Frame", "sprinter")
			w.Header().Set("X-Hive-Mind", "qwen4")
			w.Header().Set("X-Hive-Context-Length", "110592")
			fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"hi\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
		default:
			http.NotFound(w, r)
		}
	}))
	defer srv.Close()

	e := NewEasy(srv.URL, "")
	e.Model = "keeper"
	e.Session = "hive-messenger:keeper"
	ctx := context.Background()

	// Empty /v1/models returns *Away instead of a hard fatal error.
	if _, err := e.Attach(ctx, Profile{Name: "hive-term", Slots: 1, MinSlots: 1, CtxMax: 262144, CtxFloor: 8192}); err == nil {
		t.Fatalf("expected *Away when /v1/models is empty")
	} else if _, ok := err.(*Away); !ok {
		t.Fatalf("expected *Away, got %T (%v)", err, err)
	}

	// Chat sends X-Hive-Session and prompt_cache_key, and tracks X-Hive-Context-Length.
	rep, err := e.Chat(ctx, Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if rep.Numbers.Frame != "sprinter" {
		t.Fatalf("rep.Numbers.Frame = %q, want sprinter", rep.Numbers.Frame)
	}
	if gotSessHdr != "hive-messenger:keeper" {
		t.Fatalf("X-Hive-Session = %q, want hive-messenger:keeper", gotSessHdr)
	}
	if gotBody["prompt_cache_key"] != "hive-messenger:keeper" {
		t.Fatalf("prompt_cache_key = %v, want hive-messenger:keeper", gotBody["prompt_cache_key"])
	}
	if sh := e.Share(); sh.Context != 110592 || !sh.Usable || sh.Model != "qwen4" {
		t.Fatalf("Share after X-Hive-Context-Length = %+v, want Context=110592 Usable=true Model=qwen4", sh)
	}
}

func TestEasyReadsNumericSSEComputeError(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"error\":{\"code\":500,\"message\":\"Compute error.\",\"type\":\"server_error\"}}\n\n")
	}))
	defer srv.Close()

	e := NewEasy(srv.URL, "")
	rep, err := e.Chat(context.Background(), Request{Messages: []Message{{Role: "user", Content: "hi"}}}, nil)
	if err != nil {
		t.Fatalf("Chat err: %v", err)
	}
	if rep.Finish != "cut" || rep.Cut != "500: Compute error." {
		t.Fatalf("rep = (Finish=%q, Cut=%q), want (cut, 500: Compute error.)", rep.Finish, rep.Cut)
	}
}

func TestEasyPerRequestModelAndPriorityOverride(t *testing.T) {
	var gotModel, gotPriority, gotCtxKey string
	var gotCachePrompt bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		gotModel, _ = body["model"].(string)
		gotCachePrompt, _ = body["cache_prompt"].(bool)
		gotPriority = r.Header.Get("X-Easy-Priority")
		gotCtxKey = r.Header.Get("X-Context-Key")
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"ok\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	e := NewEasy(srv.URL, "")
	e.Model = "bees"
	e.Priority = "interactive"
	e.Session = "fast:coder:1"

	// Single deep/background override must not mutate Easy's fast defaults.
	_, err := e.Chat(context.Background(), Request{
		Messages:   []Message{{Role: "user", Content: "deliberate"}},
		Model:      "molerat",
		Priority:   "background",
		ContextKey: "deep:coder:1",
		NoCache:    true,
	}, nil)
	if err != nil {
		t.Fatalf("Chat deep override: %v", err)
	}
	if gotModel != "molerat" || gotPriority != "background" || gotCtxKey != "deep:coder:1" || gotCachePrompt {
		t.Fatalf("override headers/body = (model=%q priority=%q ctx=%q cache=%v), want (molerat, background, deep:coder:1, false)",
			gotModel, gotPriority, gotCtxKey, gotCachePrompt)
	}

	// Next fast call still uses Easy's original fast model, priority, and cache_prompt=true.
	_, err = e.Chat(context.Background(), Request{
		Messages:   []Message{{Role: "user", Content: "continue"}},
		ContextKey: "fast:coder:1",
	}, nil)
	if err != nil {
		t.Fatalf("Chat fast follow-up: %v", err)
	}
	if gotModel != "bees" || gotPriority != "interactive" || gotCtxKey != "fast:coder:1" || !gotCachePrompt {
		t.Fatalf("fast call mutated = (model=%q priority=%q ctx=%q cache=%v), want (bees, interactive, fast:coder:1, true)",
			gotModel, gotPriority, gotCtxKey, gotCachePrompt)
	}
}

func TestEasyThinkingBudgetHandoffPreservesSlotKVCacheAndHeadTail(t *testing.T) {
	var callNum int
	var bodies []map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		callNum++
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		bodies = append(bodies, body)
		w.Header().Set("Content-Type", "text/event-stream")
		if callNum == 1 {
			// Emit > ThinkingBudget (4) reasoning chunks with distinct head, middle, and tail.
			head := "HEAD_MARKER_PLAN: inspect param/reactive.py carefully. "
			mid := ""
			for i := 0; i < 60; i++ {
				mid += "intermediate analysis filler sentence number twenty. "
			}
			tail := "TAIL_MARKER_CONCLUSION: edit rx._resolve_async now!"
			chunks := []string{head, mid[:len(mid)/2], mid[len(mid)/2:], tail, "extra1", "extra2"}
			for _, ch := range chunks {
				b, _ := json.Marshal(map[string]any{
					"choices": []map[string]any{{
						"delta": map[string]any{"reasoning_content": ch},
					}},
				})
				fmt.Fprintf(w, "data: %s\n\n", b)
				if f, ok := w.(http.Flusher); ok {
					f.Flush()
				}
			}
			fmt.Fprint(w, "data: [DONE]\n\n")
			return
		}
		fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"done\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n")
	}))
	defer srv.Close()

	e := NewEasy(srv.URL, "")
	rep, err := e.Chat(context.Background(), Request{
		Messages:        []Message{{Role: "user", Content: "solve it"}},
		Think:           "on",
		ThinkingBudget:  815,
		ReasoningEffort: "low",
	}, nil)
	if err != nil {
		t.Fatalf("Chat: %v", err)
	}
	if rep.Content != "done" {
		t.Fatalf("rep.Content = %q, want done", rep.Content)
	}
	if len(bodies) != 2 {
		t.Fatalf("expected 2 requests (phase 1 + budget handoff), got %d", len(bodies))
	}
	if got := bodies[0]["cache_prompt"].(bool); !got {
		t.Fatalf("phase 1 cache_prompt = %v, want true", got)
	}
	if got := bodies[1]["cache_prompt"].(bool); got {
		t.Fatalf("phase 2 handoff cache_prompt = %v, want false (must not evict warm slot 0 KV)", got)
	}
	msgs, _ := bodies[1]["messages"].([]any)
	if len(msgs) < 1 {
		t.Fatalf("expected messages in phase 2, got %d", len(msgs))
	}
	lastMsg, _ := msgs[len(msgs)-1].(map[string]any)
	content, _ := lastMsg["content"].(string)
	if !containsAll(content, "HEAD_MARKER_PLAN", "TAIL_MARKER_CONCLUSION") {
		t.Fatalf("phase 2 handoff must retain both head and tail of thinking, got:\n%s", content)
	}
}

func containsAll(s string, subs ...string) bool {
	for _, sub := range subs {
		if len(sub) == 0 {
			continue
		}
		found := false
		for i := 0; i+len(sub) <= len(s); i++ {
			if s[i:i+len(sub)] == sub {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
