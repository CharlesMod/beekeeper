// beekeeper-http is an HTTP door to beeKeeper in the common chat-completions
// shape, streamed or not. One kept thread per name.
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

// held is an act held for the owner's word: the thread whose act it is,
// and the reason the gate gave, which the owner's route shows.
type held struct {
	thread, why string
	origins     []keeper.Origin // where each argument's words came from, outside words first
	decl        *keeper.Declaration
	// declared and challenge, at the fingerprint tier: the declaration's
	// very bytes and the gate's one-time challenge (hex), which the owner's
	// phone signs.
	declared, challenge string
}

type thread struct {
	mu sync.Mutex // one Say at a time
	c  *keeper.Conversation
	// receipt, while a streamed turn runs, is told each act's receipt as the
	// gate gives it, so the stream sends it in the order things happened.
	receipt func(keeper.Call, keeper.Receipt)
	// live is the thread's chat stream while one is open (guarded by the
	// server's mu): an answer to one of its holds is said on it at once.
	live *tap
}

// tap is one open event stream; send may be called from any goroutine.
type tap struct {
	mu sync.Mutex
	w  http.ResponseWriter
	fl http.Flusher
}

func newTap(w http.ResponseWriter) *tap {
	fl, _ := w.(http.Flusher)
	h := w.Header()
	h.Set("Content-Type", "text/event-stream")
	h.Set("Cache-Control", "no-cache")
	return &tap{w: w, fl: fl}
}

// send writes one event; a client that has gone is not an error to her.
func (p *tap) send(b []byte) {
	p.mu.Lock()
	defer p.mu.Unlock()
	fmt.Fprintf(p.w, "data: %s\n\n", b)
	if p.fl != nil {
		p.fl.Flush()
	}
}

type server struct {
	mind    *keeper.Mind
	gate    *wire.Gate
	spine   *spine.Spine
	set     keeper.Settings
	holds   map[string]held // by hold id
	acts    []keeper.Act
	memory  keeper.Memory
	dir     string
	mu      sync.Mutex
	threads map[string]*thread
	n       atomic.Int64
	// card is her voice (-card), worn in every thread.
	card *keeper.Card
	// life is the conversations' own context: a turn runs on it, so a
	// client that goes does not cut her off.
	life context.Context
	// taps are the owner's open /owner/events streams.
	taps map[*tap]bool
}

func main() {
	var (
		addr     = flag.String("addr", "127.0.0.1:8088", "listen address")
		url      = flag.String("engine", "http://127.0.0.1:47480", "easyEngine base URL")
		token    = flag.String("token", os.Getenv("EASY_ENGINE_TOKEN"), "easyEngine token")
		useStd   = flag.Bool("standin", false, "use the stand-in engine (echoes; no model)")
		dirFlag  = flag.String("dir", "", "base dir (default ~/.local/share/beekeeper)")
		hands    = flag.Bool("hands", true, "offer hands (read, write, edit, run)")
		memory   = flag.Bool("memory", true, "use memory")
		reach    = flag.String("reach", "", "folders the hands may reach, comma separated (default: the folder the door was started in)")
		results  = flag.String("results", keeper.ResultsInUser, "how a tool's result is laid for this model: user (in the next user message) or tool (native tool-role messages)")
		notes    = flag.Bool("claim-notes", true, "add a note to a reply when a sentence seems to claim an act no receipt backs")
		asText   = flag.Bool("calls-as-text", false, "with -results user, lay an earlier answer's calls as text in its turn, not as native tool calls (to be measured)")
		cardPath = flag.String("card", "", "a character card (JSON or PNG) for her voice (her bee folder's persona.json makes her the Messenger)")
		keyFile  = flag.String("keeper-key", "", "the owner's public key, as a bee.json's keeper_key ({\"kind\", \"key\": base64 DER}): a hold at the fingerprint tier is answered on /owner/holds by a signature it checks")
	)
	flag.Parse()
	set := keeper.Defaults()
	set.Results, set.ClaimNotes, set.CallsAsText = *results, *notes, *asText
	if err := run(*addr, *url, *token, *useStd, *dirFlag, *hands, *memory, folders(*reach), set, *keyFile, *cardPath); err != nil {
		fmt.Fprintln(os.Stderr, "beekeeper-http:", err)
		os.Exit(1)
	}
}

// folders is the -reach flag as a list: the folder the door was started in
// when it is empty.
func folders(flag string) []string {
	var out []string
	for _, f := range strings.Split(flag, ",") {
		if f = strings.TrimSpace(f); f != "" {
			if abs, err := filepath.Abs(f); err == nil {
				out = append(out, abs)
			}
		}
	}
	if len(out) == 0 {
		if wd, err := os.Getwd(); err == nil {
			out = append(out, wd)
		}
	}
	return out
}

func run(addr, url, token string, useStd bool, dir string, withHands, withMemory bool, reach []string, set keeper.Settings, keyFile, cardPath string) error {
	home, _ := os.UserHomeDir()
	if dir == "" {
		dir = filepath.Join(home, ".local", "share", "beekeeper")
	}
	if abs, err := filepath.Abs(dir); err == nil {
		dir = abs // the hands' keep must be a whole path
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

	s := &server{dir: dir, threads: map[string]*thread{}, set: set, holds: map[string]held{}, life: life, taps: map[*tap]bool{}}
	if cardPath != "" {
		c, err := keeper.LoadCard(cardPath, "")
		if err != nil {
			return err
		}
		s.card = c
		fmt.Fprintln(os.Stderr, "[http] wearing the card of", c.Name)
	}
	s.mind = &keeper.Mind{Engine: eng,
		OnCall: func(r keeper.CallReport) { fmt.Fprintln(os.Stderr, r.String()) },
		OnAway: func(a *engine.Away) { fmt.Fprintln(os.Stderr, "[away]", a.Error()) },
	}
	if withHands {
		// Strictness "held": an act with no undo (run and the like) is held,
		// the reply says so, and the owner answers it on /owner/holds. The
		// hands reach only the folders of -reach.
		if len(reach) == 0 {
			return fmt.Errorf("no folder for the hands to reach; give -reach")
		}
		card, err := wire.Card("chat", "held", reach)
		if err != nil {
			return err
		}
		// The owner's route (loopback, /owner/holds) is her own door; a
		// thread's words come through "http", which is not.
		card.Owner = &spine.OwnerRule{Name: "keeper", Doors: []string{"http:owner"}}
		if keyFile != "" {
			// The owner's key, which the spine checks a fingerprint against
			// (as bee.json's keeper_key would give it).
			b, err := os.ReadFile(keyFile)
			if err != nil {
				return err
			}
			var k contracts.KeeperKey
			if err := json.Unmarshal(b, &k); err != nil {
				return fmt.Errorf("-keeper-key %s: %w", keyFile, err)
			}
			card.KeeperKey = &k
			fmt.Fprintf(os.Stderr, "[keeper] a fingerprint is checked against the %s key of %s\n", k.Kind, keyFile)
		}
		sp := spine.New(card, nil, nil)
		// The door is a sense of its own: it says the person's words as the
		// reading keeper.order, through the door they came by.
		if err := sp.Plug(contracts.Plug{Name: "http", Kind: "lobe", Where: "this door",
			Senses: []contracts.SenseDecl{{Name: "keeper.order", Kind: contracts.Happening}, {Name: "keeper.acting", Kind: contracts.Happening}, {Name: "keeper.thinking", Kind: contracts.Happening}}}, nil); err != nil {
			return err
		}
		if err := wire.PlugHands(sp, filepath.Join(dir, "keep"), reach[0]); err != nil {
			return err
		}
		fmt.Fprintf(os.Stderr, "[hands] read, write, edit and run, reaching %s\n", strings.Join(reach, ", "))
		s.gate, s.spine = &wire.Gate{Spine: sp}, sp
		s.acts = keeper.OnlyVerbs(wire.SystemActs(), cardVerbs(card)) // only the verbs her card names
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
	mux.HandleFunc("/owner/holds", s.owner)
	mux.HandleFunc("/owner/holds/", s.owner) // /owner/holds/<id>: that one hold
	mux.HandleFunc("/owner/events", s.events)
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
	c := &keeper.Conversation{Mind: s.mind, Memory: s.memory, Acts: s.acts, Settings: s.set, Slot: -1,
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "thread", Value: name}}, Name: name,
		// The HTTP door does not know who is at the other end: its words come
		// through "http", and the card's owner rule says whose they are.
		Door: "http", Speaker: "http:" + name, Card: s.card}
	if s.spine != nil {
		c.Owner = func(door string) bool { by, _ := s.spine.Owner(door); return by.Owner }
	}
	t := &thread{c: c}
	if s.gate != nil {
		c.Hands = holding{s, name, t}
		c.Standing = func() []string { return s.waiting(name) }
	}
	if err := c.Open(filepath.Join(s.dir, "threads", name)); err != nil {
		return nil, err
	}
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

	if s.spine != nil {
		if _, err := s.spine.Say(s.life, order("http", "http:"+name, words)); err != nil {
			fmt.Fprintln(os.Stderr, "[spine]", err)
		}
	}
	if !body.Stream {
		// One block, because the client asked for one (stream: false):
		// the mind is still streamed, and her words gathered here.
		var all strings.Builder
		facts := []string{}
		_, err := t.c.Say(s.life, words, func(kind, tx string) {
			if kind == "thinking" {
				s.edge(s.life, "keeper.thinking", map[string]any{"thread": name})
				return
			}
			if kind == "acting" {
				s.acting(s.life, tx, name)
				return
			}
			if kind == "text" {
				all.WriteString(tx)
			} else {
				// the harness's own lines (facts, acts) are never her
				// reply's content: they go in "facts" beside it
				facts = append(facts, tx)
			}
		})
		if err != nil {
			http.Error(w, err.Error(), http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]any{"id": id, "object": "chat.completion", "created": created, "model": "beekeeper",
			"choices": []map[string]any{{"index": 0, "message": map[string]string{"role": "assistant", "content": all.String()}, "finish_reason": "stop"}},
			"usage":   map[string]int{"prompt_tokens": 0, "completion_tokens": 0, "total_tokens": 0}, "facts": facts})
		return
	}

	live := newTap(w)
	send := live.send
	s.mu.Lock()
	t.live = live
	s.mu.Unlock()
	defer func() { s.mu.Lock(); t.live = nil; s.mu.Unlock() }()
	send(chunk(map[string]string{"role": "assistant", "content": ""}, nil))
	// Beside the OpenAI-shaped chunks, one chunk of beeKeeper's own per
	// receipt, as she acts: {"receipt": {"act", "outcome", "hold"}}, hold
	// being the id /owner/holds answers, empty when the act was not held.
	// It is shaped as OpenAI's own chunk with no choices (as its usage chunk
	// is), so a client that knows only OpenAI's chunks reads nothing from it.
	t.receipt = func(c keeper.Call, rc keeper.Receipt) {
		hold := ""
		if rc.Outcome == "held" {
			hold = rc.HeldAs
		}
		b, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": "beekeeper",
			"choices": []any{}, "receipt": map[string]string{"act": c.Act, "outcome": rc.Outcome, "hold": hold}})
		send(b)
	}
	defer func() { t.receipt = nil }()
	// Her words go out as they come, a sentence at a time (the "text"
	// kind), not token by token: each sentence is read first, so no line
	// of the harness's own that she echoes is ever passed on.
	_, err = t.c.Say(s.life, words, func(kind, tx string) {
		if kind == "thinking" {
			s.edge(s.life, "keeper.thinking", map[string]any{"thread": name})
			return
		}
		if kind == "acting" {
			s.acting(s.life, tx, name)
			return
		}
		if kind == "act" {
			return // her acts go as their receipt chunks: her reply is her words
		}
		if kind != "text" {
			// The harness's own facts (the mind away, a cut, a stop, a
			// compaction) are never her reply's content: each goes as a
			// chunk of its own with no choices, {"fact": "..."}, as the
			// receipts do, for a client to show apart from her words.
			b, _ := json.Marshal(map[string]any{"id": id, "object": "chat.completion.chunk", "created": created, "model": "beekeeper",
				"choices": []any{}, "fact": tx})
			send(b)
			return
		}
		send(chunk(map[string]string{"content": tx}, nil))
	})
	if err != nil {
		send(chunk(map[string]string{"content": "\n[error] " + err.Error() + "\n"}, nil))
	}
	send(chunk(map[string]string{}, "stop"))
	send([]byte("[DONE]"))
}

// holding is the gate for one thread: a held act is remembered as that
// thread's, so the owner's answer can be told to it.
type holding struct {
	s    *server
	name string
	t    *thread
}

func (h holding) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	r := h.s.gate.Act(ctx, c)
	if r.Outcome == "held" && r.HeldAs != "" {
		h.s.mu.Lock()
		h.s.holds[r.HeldAs] = held{h.name, r.HeldWhy, keeper.Origins(c, "keeper"), r.Declaration, r.Declared, r.Challenge}
		h.s.mu.Unlock()
		if r.Challenge != "" {
			fmt.Fprintf(os.Stderr, "[held] %s for thread %s, because %s: it takes the owner's fingerprint: GET /owner/holds/%s gives declared and challenge, POST /owner/holds {\"id\": %q, \"sig\": <base64>, \"by\": <device>} answers it\n", r.HeldAs, h.name, r.HeldWhy, r.HeldAs, r.HeldAs)
		} else {
			fmt.Fprintf(os.Stderr, "[held] %s for thread %s, because %s: answer with POST /owner/holds {\"id\": %q, \"yes\": true, \"saw\": <its held_why>}\n", r.HeldAs, h.name, r.HeldWhy, r.HeldAs)
		}
	}
	if h.t.receipt != nil {
		h.t.receipt(c, r)
	}
	return r
}

// owner is the owner's route, the door "http:owner": GET lists the acts
// held, each with its held_why and where each argument's words came from
// (origins: whose "yours", "the model's" or "outside", outside words
// first), and, when the gate wrote one, its declaration (declaration, and
// laid: as the terminal shows it; typed_yes false and waits when its tier
// is fingerprint, with declared and challenge, the bytes and the hex the
// owner's phone signs); GET /owner/holds/<id> gives that one hold; POST
// {"id", "sig", "by"} answers a fingerprint hold, sig (base64) checked by
// the spine against -keeper-key; POST {"id", "yes", "saw"}
// answers any other, saw being the held_why
// she was shown (a yes is remembered only for that very reason; without
// saw it runs once and is not remembered). It answers only on loopback,
// and only a JSON body, so a page
// in a browser cannot post to it without a preflight this door never
// grants. This is the simplest thing that lets the owner answer, not a
// design for trust: whoever can reach loopback is the owner here.
func (s *server) owner(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		http.Error(w, "the owner's route answers on loopback only", http.StatusForbidden)
		return
	}
	if s.gate == nil {
		http.Error(w, "no hands", http.StatusNotFound)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	switch r.Method {
	case http.MethodGet:
		only := strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, "/owner/holds"), "/")
		out := map[string]any{}
		s.mu.Lock()
		for id, act := range s.gate.Waiting() {
			if only != "" && id != only {
				continue
			}
			h := s.holds[id]
			one := map[string]any{"act": act, "held_why": h.why, "origins": h.origins, "typed_yes": h.decl.Typed()}
			if h.decl != nil {
				one["declaration"] = h.decl
				one["laid"] = keeper.DeclarationLines(h.decl, "keeper")
				if !h.decl.Typed() {
					one["waits"] = h.decl.Waits()
				}
			}
			if h.challenge != "" {
				// what the phone signs: these very bytes, and this challenge
				one["declared"], one["challenge"] = h.declared, h.challenge
			}
			out[id] = one
		}
		s.mu.Unlock()
		if only != "" {
			one, ok := out[only]
			if !ok {
				http.Error(w, "nothing waits as "+only, http.StatusNotFound)
				return
			}
			json.NewEncoder(w).Encode(one)
			return
		}
		json.NewEncoder(w).Encode(out)
	case http.MethodPost:
		if !strings.HasPrefix(r.Header.Get("Content-Type"), "application/json") {
			http.Error(w, "send JSON: {\"id\": \"hold-1\", \"yes\": true}", http.StatusUnsupportedMediaType)
			return
		}
		var a struct {
			ID  string `json:"id"`
			Yes bool   `json:"yes"`
			Saw string `json:"saw"`
			Sig []byte `json:"sig"` // a fingerprint: base64 of the ASN.1 signature
			By  string `json:"by"`  // the device that signed, as the phone names it
		}
		if err := json.NewDecoder(r.Body).Decode(&a); err != nil || a.ID == "" {
			http.Error(w, "send JSON: {\"id\": \"hold-1\", \"yes\": true}", http.StatusBadRequest)
			return
		}
		s.mu.Lock()
		h, known := s.holds[a.ID]
		s.mu.Unlock()
		var sr contracts.Receipt
		var err error
		if len(a.Sig) > 0 {
			// The owner's fingerprint, through her own door: the spine
			// checks it against her key and the hold's challenge, and runs
			// the very act once; one that does not check leaves it held.
			sr, err = s.spine.ProofThrough(s.life, a.ID, "http:owner", contracts.Proof{Hold: a.ID, Sig: a.Sig})
			a.Yes = err == nil
			if err == nil {
				fmt.Fprintf(os.Stderr, "[proof] %s answered by fingerprint (%s)\n", a.ID, a.By)
			}
		} else {
			if known && a.Yes && !h.decl.Typed() {
				// a fingerprint, or never: no typed yes answers it (a no
				// needs no proof on any tier: it only refuses)
				http.Error(w, "not taken: "+h.decl.Waits(), http.StatusForbidden)
				return
			}
			var saw []string
			if a.Saw != "" {
				saw = []string{a.Saw}
			}
			sr, err = s.spine.WordThrough(s.life, a.ID, "http:owner", a.Yes, saw...)
		}
		rc := wire.FromReceipt(sr)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		s.mu.Lock()
		t := s.threads[s.holds[a.ID].thread]
		delete(s.holds, a.ID)
		s.mu.Unlock()
		word := map[bool]string{true: "yes", false: "no"}[a.Yes]
		if len(a.Sig) > 0 {
			word = "a fingerprint"
		}
		s.answered(t, a.ID, word, rc)
		if t != nil {
			line := keeper.Answered(a.ID, word, rc)
			t.mu.Lock()
			t.c.Tell(line)
			t.mu.Unlock()
		}
		json.NewEncoder(w).Encode(map[string]any{"id": a.ID, "word": word, "outcome": rc.Outcome, "said": rc.Said, "facts": rc.Facts})
	default:
		http.Error(w, "GET or POST", http.StatusMethodNotAllowed)
	}
}

// order is a person's typed words as the reading keeper.order (words, by),
// told through door: the queen's world takes an order from it.
func order(door, by, words string) contracts.Reading {
	return contracts.Reading{Name: "keeper.order", Kind: contracts.Happening, Says: map[string]any{"words": words, "by": by},
		Known: contracts.Known{By: door, How: contracts.Told}, At: time.Now()}
}

// acting says the reading keeper.acting (act, thread) through the door:
// her mind's first move this turn is an act and no words, before the act
// runs, so a reflex can say something while it does.
func (s *server) acting(ctx context.Context, act, thread string) {
	if s.spine == nil {
		return
	}
	rd := contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening, Says: map[string]any{"act": act, "thread": thread},
		Known: contracts.Known{By: "http", How: contracts.Computed}, At: time.Now()}
	if _, err := s.spine.Say(ctx, rd); err != nil {
		fmt.Fprintln(os.Stderr, "[spine]", err)
	}
}

// waiting is what stands for a thread: its holds still waiting for the
// owner's word (Conversation.Standing).
func (s *server) waiting(thread string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []string
	for id, h := range s.holds {
		if h.thread == thread {
			what := "word"
			if h.challenge != "" {
				what = "fingerprint"
			}
			out = append(out, fmt.Sprintf("%s waits for the owner's %s (%s)", id, what, h.why))
		}
	}
	sort.Strings(out)
	return out
}

// cardVerbs are the verbs her card names.
func cardVerbs(c *spine.Card) []string {
	var v []string
	for _, a := range c.Acts {
		v = append(v, a.Verb)
	}
	return v
}

// edge says a reading of hers through the door (keeper.thinking: her mind
// is asked), for a reflex to hang on.
func (s *server) edge(ctx context.Context, name string, says map[string]any) {
	if s.spine == nil {
		return
	}
	s.spine.Say(ctx, contracts.Reading{Name: name, Kind: contracts.Happening, Says: says,
		Known: contracts.Known{By: "http", How: contracts.Computed}, At: time.Now()})
}

// answered says an owner's answer to a hold (a word, a no or a proof) on
// the open streams at once: the hold's thread's chat stream, if one is
// open, and every /owner/events stream. Its chunk has no choices, as the
// receipts' does: {"answered": {hold, word, outcome, said}}.
func (s *server) answered(t *thread, hold, word string, rc keeper.Receipt) {
	fmt.Fprintf(os.Stderr, "[answered] %s with %s: %s\n", hold, word, rc.Outcome)
	b, _ := json.Marshal(map[string]any{"object": "chat.completion.chunk", "created": time.Now().Unix(), "model": "beekeeper", "choices": []any{},
		"answered": map[string]string{"hold": hold, "word": word, "outcome": rc.Outcome, "said": rc.Said}})
	s.mu.Lock()
	var to []*tap
	if t != nil && t.live != nil {
		to = append(to, t.live)
	}
	for p := range s.taps {
		to = append(to, p)
	}
	s.mu.Unlock()
	for _, p := range to {
		p.send(b)
	}
}

// events is the owner's own open stream (GET /owner/events, loopback
// only, as the holds route): each answer to a hold, as it is given.
func (s *server) events(w http.ResponseWriter, r *http.Request) {
	host, _, _ := net.SplitHostPort(r.RemoteAddr)
	if ip := net.ParseIP(host); ip == nil || !ip.IsLoopback() {
		http.Error(w, "the owner's route answers on loopback only", http.StatusForbidden)
		return
	}
	p := newTap(w)
	s.mu.Lock()
	s.taps[p] = true
	s.mu.Unlock()
	p.send([]byte(`{"open": true}`))
	<-r.Context().Done() // the client going is the event this stream ends on
	s.mu.Lock()
	delete(s.taps, p)
	s.mu.Unlock()
}
