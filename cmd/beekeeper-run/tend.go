package main

import (
	"bufio"
	"encoding/base64"
	"encoding/json"
	"fmt"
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
// keeper.held: {"held": {"call", "flight", "declaration", "digest",
// "challenge"}}. The declaration's digest and challenge are the spine's
// when its form lands; until then the call and why it is held go.
func (l *tendLine) held(r keeper.Receipt, flight string) {
	h := map[string]any{"call": r.Call.ID, "flight": flight, "hold": r.HeldAs, "why": r.HeldWhy,
		"act": r.Call.Act, "args": r.Call.Args}
	if d := r.Declaration; d != nil {
		h["declaration"] = d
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
