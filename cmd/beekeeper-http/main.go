// beekeeper-http is an HTTP door to beeKeeper in the common chat-completions
// shape, streamed or not. One kept thread per name.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

type thread struct {
	mu sync.Mutex // one Say at a time
	c  *keeper.Conversation
}

type server struct {
	mind    *keeper.Mind
	hands   keeper.Hands
	acts    []keeper.Act
	memory  keeper.Memory
	dir     string
	mu      sync.Mutex
	threads map[string]*thread
	n       atomic.Int64
}

func main() {
	var (
		addr    = flag.String("addr", "127.0.0.1:8088", "listen address")
		url     = flag.String("engine", "http://127.0.0.1:47480", "easyEngine base URL")
		token   = flag.String("token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token")
		useStd  = flag.Bool("standin", false, "use the stand-in engine (echoes; no model)")
		dirFlag = flag.String("dir", "", "base dir (default ~/.local/share/beekeeper)")
		hands   = flag.Bool("hands", true, "offer hands (read, write, edit, run)")
		memory  = flag.Bool("memory", true, "use memory")
	)
	flag.Parse()
	if err := run(*addr, *url, *token, *useStd, *dirFlag, *hands, *memory); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-http:", err)
		os.Exit(1)
	}
}

func run(addr, url, token string, useStd bool, dir string, withHands, withMemory bool) error {
	home, _ := os.UserHomeDir()
	if dir == "" {
		dir = filepath.Join(home, ".local", "share", "beekeeper")
	}
	// Kept alive for the whole process: the Easy client holds its attachment
	// open on this context.
	life := context.Background()

	var eng engine.Engine
	if useStd {
		eng = standin.New(8192)
	} else {
		eng = engine.NewEasy(url, token)
	}
	share, err := eng.Attach(life, engine.Profile{Name: "beekeeper-http", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192})
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Fprintln(os.Stderr, "[engine]", a.Error())
		} else {
			return fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Fprintf(os.Stderr, "[engine] context %d, model %s: %s\n", share.Context, share.Model, share.Why)
	}

	s := &server{dir: dir, threads: map[string]*thread{}}
	s.mind = &keeper.Mind{Engine: eng,
		OnCall: func(r keeper.CallReport) { fmt.Fprintln(os.Stderr, r.String()) },
		OnAway: func(a *engine.Away) { fmt.Fprintln(os.Stderr, "[away]", a.Error()) },
	}
	if withHands {
		// Strictness "held": acts with no undo (run and the like) come back
		// with outcome "held". There is no owner's-word UI in this cut.
		card, err := spine.ParseCard([]byte(`{"bee":"chat","strictness":"held","acts":[{"verb":"read"},{"verb":"write"},{"verb":"edit"},{"verb":"run"}]}`))
		if err != nil {
			return err
		}
		sp := spine.New(card, nil, nil)
		if err := wire.PlugHands(sp, filepath.Join(dir, "keep"), home); err != nil {
			return err
		}
		s.hands = wire.Gate{Spine: sp}
		s.acts = wire.SystemActs()
	}
	if withMemory {
		m, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
		if err != nil {
			return err
		}
		defer m.Close()
		s.memory = wire.Memory{Mem: m}
	}

	mux := http.NewServeMux()
	mux.HandleFunc("/v1/models", s.models)
	mux.HandleFunc("/v1/chat/completions", s.chat)
	fmt.Fprintln(os.Stderr, "[http] listening on", addr)
	err = http.ListenAndServe(addr, mux)
	s.mu.Lock()
	for _, t := range s.threads {
		t.c.Close()
	}
	s.mu.Unlock()
	return err
}

func cors(w http.ResponseWriter) {
	h := w.Header()
	h.Set("Access-Control-Allow-Origin", "*")
	h.Set("Access-Control-Allow-Headers", "Content-Type, Authorization, X-Thread")
	h.Set("Access-Control-Allow-Methods", "GET, POST, OPTIONS")
}

func (s *server) models(w http.ResponseWriter, r *http.Request) {
	cors(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(map[string]any{"object": "list", "data": []map[string]string{
		{"id": "beekeeper", "object": "model", "owned_by": "beekeeper"}}})
}

// open gives the named thread's conversation, opening it on first use.
func (s *server) open(name string) (*thread, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if t, ok := s.threads[name]; ok {
		return t, nil
	}
	c := &keeper.Conversation{Mind: s.mind, Hands: s.hands, Memory: s.memory, Acts: s.acts, Settings: keeper.Defaults(), Slot: 0,
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "thread", Value: name}}, Name: name}
	if err := c.Open(filepath.Join(s.dir, "threads", name)); err != nil {
		return nil, err
	}
	t := &thread{c: c}
	s.threads[name] = t
	return t, nil
}

type chatBody struct {
	Messages []struct {
		Role    string          `json:"role"`
		Content json.RawMessage `json:"content"`
	} `json:"messages"`
	Stream bool   `json:"stream"`
	User   string `json:"user"`
}

// text reads a message's content: a string, or a list of parts with text.
func text(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var parts []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &parts) == nil {
		var b strings.Builder
		for _, p := range parts {
			b.WriteString(p.Text)
		}
		return b.String()
	}
	return ""
}

// safe keeps a thread name to one plain path element.
func safe(n string) string {
	n = strings.Map(func(r rune) rune {
		if r == '/' || r == '\\' || r == 0 {
			return '_'
		}
		return r
	}, strings.TrimSpace(n))
	if n == "" || n == "." || n == ".." {
		return "default"
	}
	return n
}

func (s *server) chat(w http.ResponseWriter, r *http.Request) {
	cors(w)
	if r.Method == http.MethodOptions {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost {
		http.Error(w, "POST only", http.StatusMethodNotAllowed)
		return
	}
	var body chatBody
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		http.Error(w, "bad body: "+err.Error(), http.StatusBadRequest)
		return
	}
	// beeKeeper keeps the thread whole itself, on disk and across restarts,
	// so only the LAST user message is the person's new turn. The rest of the
	// history a front-end sends is ignored: an edited history is not followed
	// in this cut.
	words, found := "", false
	for i := len(body.Messages) - 1; i >= 0; i-- {
		if body.Messages[i].Role == "user" {
			words, found = text(body.Messages[i].Content), true
			break
		}
	}
	if !found {
		http.Error(w, "no user message", http.StatusBadRequest)
		return
	}
	name := r.Header.Get("X-Thread")
	if name == "" {
		name = body.User
	}
	name = safe(name)
	t, err := s.open(name)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	t.mu.Lock()
	defer t.mu.Unlock()

	id := fmt.Sprintf("bk-%d", s.n.Add(1))
	created := time.Now().Unix()
	chunk := func(delta map[string]string, finish any) []byte {
		b, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": "beekeeper",
			"choices": []map[string]any{{"index": 0, "delta": delta, "finish_reason": finish}}})
		return b
	}

	if !body.Stream {
		var all strings.Builder
		_, err := t.c.Say(r.Context(), words, func(kind, tx string) {
			if kind == "text" {
				all.WriteString(tx)
			} else {
				all.WriteString("\n" + tx + "\n") // facts and acts shown as content, on their own lines
			}
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": id, "object": "chat.completion", "created": created, "model": "beekeeper",
			"choices": []map[string]any{{"index": 0, "message": map[string]string{"role": "assistant", "content": all.String()}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}})
		return
	}

	fl, _ := w.(http.Flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	send := func(b []byte) {
		fmt.Fprintf(w, "data: %s\n\n", b)
		if fl != nil {
			fl.Flush()
		}
	}
	send(chunk(map[string]string{"role": "assistant", "content": ""}, nil))
	_, err = t.c.Say(r.Context(), words, func(kind, tx string) {
		if kind != "text" {
			// A choice: the harness's own lines (facts, acts) are sent as
			// content, wrapped in newlines, so a person sees them.
			tx = "\n" + tx + "\n"
		}
		send(chunk(map[string]string{"content": tx}, nil))
	})
	if err != nil {
		send(chunk(map[string]string{"content": "\n[error] " + err.Error() + "\n"}, nil))
	}
	send(chunk(map[string]string{}, "stop"))
	fmt.Fprint(w, "data: [DONE]\n\n")
	if fl != nil {
		fl.Flush()
	}
}
