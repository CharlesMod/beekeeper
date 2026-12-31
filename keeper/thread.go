package keeper

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// Summary is the summariser's part of a compaction: only what code cannot
// know. What was done, to what, and whether it worked is rendered from the
// record instead. Each section is bounded.
type Summary struct {
	Intent    string `json:"intent"`    // what the person wants
	Decisions string `json:"decisions"` // what was decided, and why
	Tried     string `json:"tried"`     // what was tried and abandoned
	Open      string `json:"open"`      // what is still open
	Person    string `json:"person"`    // what the person said they prefer
}

// Compaction is an entry in the record: the start of the window moved.
type Compaction struct {
	Start   int      `json:"start"` // the first turn the window keeps
	Summary Summary  `json:"summary"`
	Record  []string `json:"record"` // acts done before Start, one line each, from code
	Before  int      `json:"before"` // estimated tokens before
	After   int      `json:"after"`  // and after
	Asked   bool     `json:"asked"`  // whether a summary call was made
}

type entry struct {
	At      time.Time   `json:"at"`
	Turn    *Turn       `json:"turn,omitempty"`
	Clear   []int       `json:"clear,omitempty"` // seqs of results cleared to their stubs
	Clip    *Turn       `json:"clip,omitempty"`  // a result clipped harder: its new text
	Compact *Compaction `json:"compact,omitempty"`
}

// Thread is a person's thread, kept whole on disk as an append-only record,
// so it carries on across a restart. The window is rebuilt from it.
type Thread struct {
	Dir     string
	f       *os.File
	Turns   []Turn // every turn ever, in order
	Start   int    // the seq of the first turn in the window
	Summary Summary
	Record  []string
	seq     int
	byseq   map[int]int
}

// OpenThread opens or starts a thread in dir and replays its record.
func OpenThread(dir string) (*Thread, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, "thread.jsonl")
	t := &Thread{Dir: dir, byseq: map[int]int{}}
	if f, err := os.Open(p); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 64<<20)
		for sc.Scan() {
			var e entry
			if json.Unmarshal(sc.Bytes(), &e) != nil {
				continue
			}
			t.apply(e)
		}
		f.Close()
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return nil, err
	}
	t.f = f
	return t, nil
}

func (t *Thread) apply(e entry) {
	switch {
	case e.Turn != nil:
		t.byseq[e.Turn.Seq] = len(t.Turns)
		t.Turns = append(t.Turns, *e.Turn)
		if e.Turn.Seq > t.seq {
			t.seq = e.Turn.Seq
		}
	case e.Clip != nil:
		if i, ok := t.byseq[e.Clip.Seq]; ok {
			t.Turns[i].Text = e.Clip.Text
		}
	case len(e.Clear) > 0:
		for _, s := range e.Clear {
			if i, ok := t.byseq[s]; ok {
				t.Turns[i].Cleared = true
			}
		}
	case e.Compact != nil:
		t.Start, t.Summary, t.Record = e.Compact.Start, e.Compact.Summary, e.Compact.Record
	}
}

func (t *Thread) write(e entry) error {
	e.At = time.Now().UTC()
	b, err := json.Marshal(e)
	if err != nil {
		return err
	}
	t.apply(e)
	if _, err := t.f.Write(append(b, '\n')); err != nil {
		return fmt.Errorf("the thread's record: %w", err)
	}
	return nil
}

// Next is the next turn's seq.
func (t *Thread) Next() int { t.seq++; return t.seq }

// Add appends a turn to the record.
func (t *Thread) Add(x Turn) error { return t.write(entry{Turn: &x}) }

// Window is the turns the window holds now.
func (t *Thread) Window() []Turn {
	var out []Turn
	for _, x := range t.Turns {
		if x.Seq >= t.Start {
			out = append(out, x)
		}
	}
	return out
}

func (t *Thread) Close() error { return t.f.Close() }
