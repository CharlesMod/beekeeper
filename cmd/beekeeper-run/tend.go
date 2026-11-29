package main

import (
	"context"
	"io"

	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	"net"
	"os"
	"path/filepath"
	"sync"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"

	"github.com/CharlesMod/beekeeper/keeper"
)

// tendLine is her line to tend as the spine writes it: every write is one
// whole line, so the runner's own held message never splits the spine's; and
// it sees each receipt go down, so an outside act is answered before she
// ends.
type tendLine struct {
	conn     net.Conn
	mu       sync.Mutex
	answered sync.WaitGroup
	pending  map[string]bool
	holds    map[string]string // a held call's id -> its hold, for a proof or word tend brings back
	// proved carries each receipt of a hold tend answered, for her run to
	// take up where it waits.
	proved chan contracts.Receipt
	done   chan struct{} // closed when tend's line ends
}

// up is her line as the spine reads it, less what tend hands the runner:
// {"proof": {"call", "sig", "by"}} and {"word": {"call", "yes"}} for a held
// call, each answered down the line with that call's receipt.
func (l *tendLine) up(ctx context.Context, sp *spine.Spine) io.Reader {
	pr, pw := io.Pipe()
	go func() {
		sc := bufio.NewScanner(l.conn)
		sc.Buffer(make([]byte, 64<<10), 16<<20)
		for sc.Scan() {
			var m struct {
				Proof *proofUp `json:"proof"`
				Word  *wordUp  `json:"word"`
			}
			if json.Unmarshal(sc.Bytes(), &m) == nil && (m.Proof != nil || m.Word != nil) {
				// Its own goroutine: the held act it runs may be done by tend's
				// plug on this same line, whose receipt this reader must read.
				go l.answer(ctx, sp, m.Proof, m.Word)
				continue
			}
			pw.Write(append(append([]byte{}, sc.Bytes()...), '\n'))
		}
		pw.Close()
		close(l.done)
	}()
	return pr
}

type proofUp = struct {
	Call string `json:"call"`
	Sig  []byte `json:"sig"`
}

type wordUp = struct {
	Call string `json:"call"`
	Yes  bool   `json:"yes"`
}

// answer takes tend's proof or word for a held call through her spine, and
// says its receipt down the line and to her run.
func (l *tendLine) answer(ctx context.Context, sp *spine.Spine, proof *proofUp, word *wordUp) {
	var rc contracts.Receipt
	var err error
	if proof != nil {
		hold := l.holdOf(proof.Call)
		rc, err = sp.ProofThrough(ctx, hold, "tend", contracts.Proof{Hold: hold, Sig: proof.Sig})
	} else if !word.Yes {
		// The keeper's no, from his phone through leash's Decline: tend is
		// not a door of hers, but a no only refuses, so it is taken as the
		// owner's. A yes by word from tend stays refused (WordThrough).
		rc, err = sp.Word(ctx, l.holdOf(word.Call), spine.Principal{Name: "tend", Owner: true}, false)
	} else {
		rc, err = sp.WordThrough(ctx, l.holdOf(word.Call), "tend", word.Yes)
	}
	if err != nil {
		fmt.Println("== tend's answer to a hold was not taken:", err)
		return
	}
	fmt.Printf("\nPROVED %s through tend -> %s %s\n", rc.Call.ID, rc.Outcome, rc.Said)
	b, _ := json.Marshal(contracts.Message{Receipt: &rc})
	l.Write(append(b, '\n'))
	l.proved <- rc // buffered: her run takes it when it waits, or after
}

// restore fills the call -> hold map from the holds the spine kept (hold id
// -> call), so a proof or word for a hold kept before a rest finds it.
func (l *tendLine) restore(waiting map[string]contracts.Call) int {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.holds == nil {
		l.holds = map[string]string{}
	}
	for hold, call := range waiting {
		l.holds[call.ID] = hold
	}
	return len(waiting)
}

func (l *tendLine) holdOf(call string) string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.holds[call]
}

func (l *tendLine) asked(id string) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.pending == nil {
		l.pending = map[string]bool{}
	}
	l.pending[id] = true
	l.answered.Add(1)
}

func (l *tendLine) Write(b []byte) (int, error) {
	l.mu.Lock()
	n, err := l.conn.Write(b)
	var m struct {
		Receipt *struct {
			Call struct {
				ID string `json:"id"`
			} `json:"call"`
		} `json:"receipt"`
	}
	if json.Unmarshal(b, &m) == nil && m.Receipt != nil && l.pending[m.Receipt.Call.ID] {
		delete(l.pending, m.Receipt.Call.ID)
		l.answered.Done()
	}
	l.mu.Unlock()
	return n, err
}

// held says a held act up her line, for tend to carry to the keeper as
// keeper.held: {"held": {"call", "flight", "hold", "why", "act", "args",
// "declaration", "challenge", "declared"}}. On a fingerprint hold, challenge
// is the spine's (hex) and declared its exact declared bytes: the digest is
// their sha256, and the signature is over FingerMessage(kind, digest,
// challenge).
func (l *tendLine) held(r keeper.Receipt, flight string) {
	l.mu.Lock()
	if l.holds == nil {
		l.holds = map[string]string{}
	}
	l.holds[r.Call.ID] = r.HeldAs
	l.mu.Unlock()
	h := map[string]any{"call": r.Call.ID, "flight": flight, "hold": r.HeldAs, "why": r.HeldWhy,
		"act": r.Call.Act, "args": r.Call.Args}
	if d := r.Declaration; d != nil {
		h["declaration"] = d
	}
	if r.Challenge != "" { // a fingerprint hold: what the phone signs over
		h["challenge"], h["declared"] = r.Challenge, r.Declared
	}
	b, _ := json.Marshal(map[string]any{"held": h})
	l.Write(append(b, '\n'))
}

// sealSock is her memory sealed by tend through the seal socket in her
// folder (tend/README.md, "Her seal socket"): one JSON line asked, one
// answered, {"op", "place", "bytes"} -> {"bytes"} or {"error"}.
type sealSock struct {
	mu    sync.Mutex
	conn  net.Conn
	in    *bufio.Reader
	place string
}

// sealSocket probes for tend's seal socket; nil when there is none (her
// memory stays plain) or it does not give back what it sealed.
func sealSocket(state, place string) mb.Seal {
	c, err := net.Dial("unix", filepath.Join(state, "seal.sock"))
	if err != nil {
		return nil
	}
	s := &sealSock{conn: c, in: bufio.NewReader(c), place: place}
	if b, err := s.Seal([]byte("probe")); err != nil {
		fmt.Fprintln(os.Stderr, "== her seal socket did not seal:", err)
		return nil
	} else if p, err := s.Unseal(b); err != nil || string(p) != "probe" {
		fmt.Fprintln(os.Stderr, "== her seal socket did not open what it sealed")
		return nil
	}
	return s
}

func (s *sealSock) ask(op string, b []byte) ([]byte, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	q, _ := json.Marshal(map[string]string{"op": op, "place": s.place, "bytes": base64.StdEncoding.EncodeToString(b)})
	if _, err := s.conn.Write(append(q, '\n')); err != nil {
		return nil, err
	}
	line, err := s.in.ReadBytes('\n')
	if err != nil {
		return nil, err
	}
	var a struct{ Bytes, Error string }
	if err := json.Unmarshal(line, &a); err != nil {
		return nil, err
	}
	if a.Error != "" {
		return nil, fmt.Errorf("tend: %s", a.Error)
	}
	return base64.StdEncoding.DecodeString(a.Bytes)
}

// A sealed line holds no newline: tend's answer is base64 already.
func (s *sealSock) Seal(line []byte) ([]byte, error) {
	b, err := s.ask("seal", line)
	return []byte(base64.RawStdEncoding.EncodeToString(b)), err
}

func (s *sealSock) Unseal(line []byte) ([]byte, error) {
	b, err := base64.RawStdEncoding.DecodeString(string(line))
	if err != nil {
		return nil, err
	}
	return s.ask("open", b)
}
