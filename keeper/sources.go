package keeper

import (
	"encoding/json"
	"strings"
)

// Sources is where the text in a window came from, kept as the window is
// laid, so that each argument of a call can say where its text came from
// (the spine's Call.Sources, which the warden reads). It is the one place
// this is worked out: the conversation and the steward keep one each, and a
// host that makes calls of its own (the runner) asks the steward's.
//
// An argument's source is:
//   - what a hand read, as "<act> <what it named>" ("read /home/k/notes.txt",
//     "fetch https://..."), when the text is found in a result laid as data;
//   - "board", when it is found in the board, which code computed from what
//     the senses said; "summary", in the summary of what left the window;
//   - "keeper" (or the speaker named), when it is found in a person's words;
//   - "model" otherwise: the model wrote it.
//
// Found means the whole value is in that text, or any run of Run characters
// of it is: a planted order copied in part still comes from the page.
type Sources struct {
	Run    int // the run of characters that counts as found (Settings.SourceRun); 0 is 32
	pieces []sourced
}

type sourced struct {
	from, text string
	person     bool
}

// Read notes text that came from the world (what a hand read, the board,
// a summary of what left the window), by where it came from.
func (s *Sources) Read(from, text string) {
	if strings.TrimSpace(text) != "" {
		s.pieces = append(s.pieces, sourced{from: from, text: text})
	}
}

// Said notes a person's words, by who said them ("keeper").
func (s *Sources) Said(by, words string) {
	if strings.TrimSpace(words) != "" {
		s.pieces = append(s.pieces, sourced{from: by, text: words, person: true})
	}
}

// Reset forgets what was laid: a new window.
func (s *Sources) Reset() { s.pieces = nil }

// Of says where each argument's text came from. Arguments that are not
// text (numbers, yes or no) are left out.
func (s *Sources) Of(args map[string]any) map[string]string {
	if len(args) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range args {
		t := textOf(v)
		if t == "" {
			continue
		}
		out[k] = s.of(t)
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case []any, []string, map[string]any:
		b, _ := json.Marshal(x)
		return string(b)
	}
	return ""
}

// of finds the newest piece that holds t, or a run of it. Read text wins
// over a person's words: a page that quotes the keeper is still the page.
func (s *Sources) of(t string) string {
	run := s.Run
	if run <= 0 {
		run = 32
	}
	t = strings.TrimSpace(t)
	found := func(p sourced) bool {
		if strings.Contains(p.text, t) {
			return true
		}
		if len(t) <= run {
			return false
		}
		for i := 0; i+run <= len(t); i += run / 2 {
			if strings.Contains(p.text, t[i:i+run]) {
				return true
			}
		}
		return false
	}
	person := ""
	for i := len(s.pieces) - 1; i >= 0; i-- {
		p := s.pieces[i]
		if !found(p) {
			continue
		}
		if !p.person { // what a hand read, the board, a summary
			return p.from
		}
		if person == "" {
			person = p.from
		}
	}
	if person != "" {
		return person
	}
	return "model"
}

// readFrom names what a hand read, from its call: the act and the first
// path, folder or address it named.
func readFrom(c Call) string {
	for _, k := range []string{"path", "url", "file", "folder", "words"} {
		if v := textOf(c.Args[k]); v != "" {
			return c.Act + " " + v
		}
	}
	return c.Act + " (its result)"
}

// windowSources is where the text in a conversation's window came from: the
// middle band (the summary of what left the window, and the record), each
// person's turn (by speaker) with its bottom band (recall), and each result
// a hand gave, named by the call that asked for it.
func windowSources(w Window, speaker string, run int) *Sources {
	s := &Sources{Run: run}
	s.Read("summary", w.Middle)
	calls := map[string]Call{}
	for _, t := range w.Turns {
		switch t.Role {
		case "user":
			s.Read("recall", t.Extra)
			s.Said(speaker, t.Text)
		case "assistant":
			for _, c := range t.Calls {
				var args map[string]any
				_ = json.Unmarshal([]byte(c.Function.Arguments), &args)
				calls[c.ID] = Call{Act: c.Function.Name, Args: args}
			}
		case "tool":
			c, ok := calls[t.CallID]
			if !ok {
				c = Call{Act: t.Act}
			}
			text := t.Text
			if t.Cleared {
				text = t.Stub
			}
			s.Read(readFrom(c), text)
		}
	}
	return s
}
