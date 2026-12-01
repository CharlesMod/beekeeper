package keeper

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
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
//   - for the board, the agenda, recall, the record and a summary, which
//     are not sources (the spec's refinement 14): the label with the
//     source the store carried for the words they were made from
//     (Through: "board keeper"), or the label alone, which the gate reads
//     by the order the task serves; "card", in her card and her acts'
//     declarations;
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

// Words is everything by said so far, each turn in order, and nothing
// anyone else said or a hand read: what goes on a call as Call.AskedFor
// when by's door is the owner's. Past max bytes (0 is no bound) the first
// turn and the newest are kept, and the turns between are dropped, oldest
// first, with a line saying how many were left out. If the first and the
// newest alone are too long, the first is cut to half of max and the newest
// to what is left, each keeping its beginning.
func (s *Sources) Words(by string, max int) string {
	var turns []string
	for _, p := range s.pieces {
		if p.person && p.from == by {
			turns = append(turns, strings.TrimSpace(p.text))
		}
	}
	all := strings.Join(turns, "\n\n")
	if max <= 0 || len(all) <= max || len(turns) == 0 {
		return all
	}
	first, rest := turns[0], turns[1:]
	gap := func(n int) string {
		return fmt.Sprintf("\n\n[beeKeeper] %d of the keeper's turns between are left out.\n\n", n)
	}
	dropped := 0
	for len(rest) > 1 && len(first)+len(gap(dropped+1))+len(strings.Join(rest, "\n\n")) > max {
		rest, dropped = rest[1:], dropped+1
	}
	tail := strings.Join(rest, "\n\n")
	sep := "\n\n"
	if dropped > 0 {
		sep = gap(dropped)
	}
	if len(rest) == 0 {
		sep = ""
	}
	if room := max - len(first) - len(sep); room < len(tail) {
		// the newest turn alone does not fit beside the first: the first is
		// cut to make room, but never below half of max
		if keep := max / 2; len(first) > keep {
			first = clipRunes(first, keep)
		}
		if dropped > 0 {
			sep = "\n\n[...]\n\n" // the count's line does not fit
		}
		room = max - len(first) - len(sep)
		if room < 0 {
			room = 0
		}
		tail = clipRunes(tail, room)
	}
	return first + sep + tail
}

// clipRunes is t cut to at most n bytes, on a rune's edge.
func clipRunes(t string, n int) string {
	if len(t) <= n {
		return t
	}
	for n > 0 && !utf8.RuneStart(t[n]) {
		n--
	}
	return t[:n]
}

// Reset forgets what was laid: a new window. A person's words are kept:
// what the keeper said in the task is still hers when the window is laid
// again (a host's Said survives the steward's every lay).
func (s *Sources) Reset() {
	var kept []sourced
	for _, p := range s.pieces {
		if p.person {
			kept = append(kept, p)
		}
	}
	s.pieces = kept
}

// Through is a source for text laid from her own store (the board, the
// agenda, an order, recall, the record, a summary), which is not a source
// (the spec's refinement 14): the label, then the source the store
// carried for the words it was made from ("board keeper", "recall fetch
// https://..."). With none carried it is the label alone, and the gate
// reads it by the order the task serves (the call's asked).
func Through(label, carried string) string {
	if carried == "" {
		return label
	}
	return label + " " + carried
}

// RecallFrom is the source a recall row carries: a told fact or a
// person's words, who said them ("keeper" for her, "person <name>" for
// another); her own reply, a pad note or a checked note, the model's; a
// case, none (code's record of what she did, read by the task's order).
func RecallFrom(r Recalled) string {
	if r.Origin != "" {
		return FromOrigin(r.Origin)
	}
	switch r.Kind {
	case "said", "note", "checked note":
		return "model"
	case "fact", "words":
		switch {
		case r.By == "keeper":
			return "keeper"
		case r.By != "":
			return "person " + r.By
		case r.Source != "" && r.Source != "person":
			return r.Source
		}
	}
	return ""
}

// KeeperIDs are the ids by which memory names the keeper among people
// ("person:keeper"); her words read as "keeper". Kept as data, so a
// household with its own ids can add to it.
var KeeperIDs = []string{"keeper"}

// FromOrigin is memory's origin ("person:<id>", "read:<what>", "fetch:<url>",
// "model", "code", "unknown") in the spine's words for a source: "keeper"
// for one of KeeperIDs, "person <id>" for anyone else, "read <what>" and
// "fetch <url>" for text a hand read or fetched, "model" for her own. A
// case's "code" carries none, so the gate reads it by the task's order;
// "unknown" is Unknown.
func FromOrigin(o string) string {
	kind, rest, _ := strings.Cut(o, ":")
	switch kind {
	case "person":
		if rest == "" {
			return "person"
		}
		if slices.Contains(KeeperIDs, rest) {
			return "keeper"
		}
		return "person " + rest
	case "read", "fetch":
		if rest == "" {
			return kind
		}
		return kind + " " + rest
	case "model":
		return "model"
	case "code":
		return ""
	}
	return Unknown
}

// Unknown is the source of an argument whose source cannot be told. It is
// never clean: it reads as outside (its first word is no kind the warden
// knows, so she counts it as someone else's).
const Unknown = "outside (not known)"

// Of says where each argument's text came from: every argument has one,
// whatever its kind (a number or a yes is found by its text like any
// other). With no record of what was laid (a nil or empty Sources),
// every argument is Unknown, never the model's or the keeper's.
func (s *Sources) Of(args map[string]any) map[string]string {
	if len(args) == 0 {
		return nil
	}
	out := map[string]string{}
	for k, v := range args {
		if s == nil || len(s.pieces) == 0 {
			out[k] = Unknown
			continue
		}
		t := textOf(v)
		if strings.TrimSpace(t) == "" {
			out[k] = "model" // no words to have come from anywhere
			continue
		}
		out[k] = s.of(t)
	}
	return out
}

// textOf is an argument's value as the text it would be found by.
func textOf(v any) string {
	switch x := v.(type) {
	case string:
		return x
	case nil:
		return ""
	}
	b, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}
	return string(b)
}

// of finds the newest piece that holds t, or a run of it. Read text wins
// over a person's words: a page that quotes the keeper is still the page.
// OwnerWords is the name the keeper's own words are said under (Said):
// among the people a text is found with, theirs wins, so a woken bee's
// argument the keeper said is the keeper's, though the waker repeated it.
const OwnerWords = "keeper"

func (s *Sources) of(t string) string {
	run := s.Run
	if run <= 0 {
		run = 32
	}
	t = strings.TrimSpace(t)
	found := func(p sourced) bool {
		if len(t) <= run {
			// A short text is found as whole words, so "me" is not in "retirement".
			return wordsIn(p.text, t)
		}
		if strings.Contains(p.text, t) {
			return true
		}
		for i := 0; i+run <= len(t); i += run / 2 {
			if strings.Contains(p.text, t[i:i+run]) {
				return true
			}
		}
		return strings.Contains(p.text, t[len(t)-run:]) // the last run, which the steps may pass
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
		if p.from == OwnerWords { // what the keeper said is theirs, whoever repeated it after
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

// Result notes what a hand gave for c, named by c (readFrom), less c's own
// arguments where the result repeats them: a receipt that names the path
// it read did not read the path from the world, so the keeper's own path
// stays hers.
func (s *Sources) Result(c Call, body string) { s.Read(readFrom(c), resultText(c, body)) }

// resultText is a hand's result less the call's own arguments it repeats.
func resultText(c Call, body string) string {
	for _, v := range c.Args {
		if t := textOf(v); len(strings.TrimSpace(t)) >= 4 {
			body = strings.ReplaceAll(body, t, "")
			// a folder asked with a trailing slash comes back named without it
			if u := strings.TrimRight(t, "/"); u != t && len(u) >= 4 {
				body = strings.ReplaceAll(body, u, "")
			}
		}
	}
	return body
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
			s.Read("recall", t.Extra) // the bottom band; its recall rows are named as they are laid (Conversation.bottom)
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
			s.Result(c, text)
		}
	}
	return s
}

// wordsIn says t stands in text with no letter or digit against either end.
func wordsIn(text, t string) bool {
	if t == "" {
		return false
	}
	word := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	for i := 0; ; {
		j := strings.Index(text[i:], t)
		if j < 0 {
			return false
		}
		at := i + j
		before, _ := utf8.DecodeLastRuneInString(text[:at])
		after, _ := utf8.DecodeRuneInString(text[at+len(t):])
		if (at == 0 || !word(before)) && (at+len(t) == len(text) || !word(after)) {
			return true
		}
		i = at + 1
	}
}
