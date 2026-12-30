package keeper

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"time"
)

// LineSeal seals and unseals individual persisted JSONL lines at rest
// (satisfied directly by *leash.Sealer and mushroomBody.Seal).
type LineSeal interface {
	Seal(plain []byte) ([]byte, error)
	Unseal(sealed []byte) ([]byte, error)
}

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
	seal    LineSeal
	Turns   []Turn // every turn ever, in order
	Start   int    // the seq of the first turn in the window
	Summary Summary
	Record  []string
	seq     int
	byseq   map[int]int
}

const (
	threadPlainFile  = "thread.jsonl"
	threadSealedFile = "thread.lines.sealed"
)

// OpenThread opens or starts a thread in dir and replays its record.
func OpenThread(dir string) (*Thread, error) {
	return OpenThreadWithSeal(dir, nil)
}

// OpenThreadWithSeal opens or starts a thread in dir. When seal is non-nil,
// lines are stored sealed in thread.lines.sealed and any existing plaintext
// thread.jsonl is migrated once into sealed form and removed.
func OpenThreadWithSeal(dir string, seal LineSeal) (*Thread, error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	p := filepath.Join(dir, threadPlainFile)
	if seal != nil {
		if err := migratePlainLines(dir, threadPlainFile, threadSealedFile, seal); err != nil {
			return nil, err
		}
		p = filepath.Join(dir, threadSealedFile)
	}
	t := &Thread{Dir: dir, seal: seal, byseq: map[int]int{}}
	if f, err := os.Open(p); err == nil {
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 64<<10), 64<<20)
		for sc.Scan() {
			raw := bytes.TrimSpace(sc.Bytes())
			if len(raw) == 0 {
				continue
			}
			if seal != nil {
				var err error
				raw, err = seal.Unseal(raw)
				if err != nil {
					continue
				}
			}
			var e entry
			if json.Unmarshal(raw, &e) != nil {
				continue
			}
			t.apply(e)
		}
		f.Close()
	}
	f, err := os.OpenFile(p, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return nil, err
	}
	t.f = f
	return t, nil
}

// migratePlainLines seals any legacy plaintext JSONL file line-by-line into
// sealedName (preserving any already-sealed lines) and removes plainName once
// the sealed file is durably written.
func migratePlainLines(dir, plainName, sealedName string, seal LineSeal) error {
	plainPath := filepath.Join(dir, plainName)
	sealedPath := filepath.Join(dir, sealedName)
	pf, err := os.Open(plainPath)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	defer pf.Close()

	sf, err := os.OpenFile(sealedPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	sc := bufio.NewScanner(pf)
	sc.Buffer(make([]byte, 64<<10), 64<<20)
	for sc.Scan() {
		line := bytes.TrimSpace(sc.Bytes())
		if len(line) == 0 {
			continue
		}
		enc, serr := seal.Seal(line)
		if serr != nil {
			sf.Close()
			return serr
		}
		if _, werr := sf.Write(append(enc, '\n')); werr != nil {
			sf.Close()
			return werr
		}
	}
	if err := sc.Err(); err != nil {
		sf.Close()
		return err
	}
	if err := sf.Sync(); err != nil {
		sf.Close()
		return err
	}
	if err := sf.Close(); err != nil {
		return err
	}
	pf.Close()
	return os.Remove(plainPath)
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
	if t.seal != nil {
		b, err = t.seal.Seal(b)
		if err != nil {
			return fmt.Errorf("seal thread record: %w", err)
		}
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
