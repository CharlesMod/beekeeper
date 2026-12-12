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
