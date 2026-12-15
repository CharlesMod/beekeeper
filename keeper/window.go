package keeper

import (
	"fmt"
	"strings"

	"github.com/CharlesMod/beekeeper/engine"
)

// Turn is one message of a window's history.
type Turn struct {
	Seq   int               `json:"seq"`  // its place in the whole record
	Role  string            `json:"role"` // user, assistant, tool
	Text  string            `json:"text,omitempty"`
	Calls []engine.ToolCall `json:"calls,omitempty"` // an assistant turn's acts
	// A user turn's bottom band: state laid before the question, only while
	// this is the newest user turn. Superseded, it becomes Stale.
	Extra string `json:"extra,omitempty"`
	Stale string `json:"stale,omitempty"`
	// A tool turn: which call it answers, the act, and the one-line stub it
	// is cleared to. The stub names the act, the outcome, and where the
	// whole result is kept.
	CallID  string `json:"call_id,omitempty"`
	Act     string `json:"act,omitempty"`
	Stub    string `json:"stub,omitempty"`
	Cleared bool   `json:"cleared,omitempty"`
}

// Window is a window in three bands. The top band never changes. The
// middle band changes rarely, and in one step. The history follows; and the
// bottom band, which changes every call, rides on the newest user turn,
// with the question last. Nothing that moves sits above anything that
// does not.
type Window struct {
	Top    string // the fixed kit
	Middle string // changes rarely and in one step
	Turns  []Turn
	// Results is how a tool's result is laid: ResultsInUser or ResultsAsTool
	// (Settings.Results).
	Results string
	// CallsAsText lays an earlier answer's acts as text in its turn, in
	// place of native tool calls, for chat templates that refuse the native
	// form when no tool message follows (Settings.CallsAsText; ResultsInUser
	// only).
	CallsAsText bool
	// Kept lays every user turn as it was laid, its bottom band and all,
	// never rewritten when a newer turn comes: the window only grows at its
	// end, so the engine reads all of it but the newest turn from its cache.
	Kept bool
}

// How a tool's result is laid, a setting for each model. Which is better on
// a given model is to be measured.
const (
	// ResultsInUser, the default: the results of an answer's acts are laid
	// in one user message after it, in the harness's words, what a hand read
	// marked as data. Some small models answer nothing after a tool-role turn.
	ResultsInUser = "user"
	// ResultsAsTool: each result is a native tool-role message.
	ResultsAsTool = "tool"
)

// Messages lays the window as chat messages.
func (w *Window) Messages() []engine.Message {
	// The system message is the top band alone, byte for byte the same for
	// every item and every flight of a role, so the engine keeps it cached
	// (a model with a sliding window, like Gemma 4, can reuse a cached
	// front only up to where two prompts first differ). The middle band, the
	// item's own, opens the first user message instead.
	out := []engine.Message{{Role: "system", Content: w.Top}}
	last, first := -1, -1
	for i, t := range w.Turns {
		if t.Role == "user" {
			last = i
			if first < 0 {
				first = i
			}
		}
	}
	if first < 0 && w.Middle != "" {
		out = append(out, engine.Message{Role: "user", Content: w.Middle})
	}
	// user lays a user message; one that follows another user message (a
	// turn answered by an act, whose results were the last thing laid)
	// joins it, so the roles still take turns.
	user := func(c string) {
		if n := len(out) - 1; n > 0 && out[n].Role == "user" {
			out[n].Content += "\n\n" + c
			return
		}
		out = append(out, engine.Message{Role: "user", Content: c})
	}
	var results []string // results waiting to be laid in one user message
	lay := func() {
		if len(results) > 0 {
			user("[beeKeeper] What your acts returned, in the order you called them:\n\n" + strings.Join(results, "\n\n"))
			results = nil
		}
	}
	for i, t := range w.Turns {
		if t.Role != "tool" {
			lay()
		}
		switch t.Role {
		case "user":
			c := t.Text
			switch {
			case (i == last || w.Kept) && t.Extra != "":
				c = t.Extra + "\n\n" + t.Text
			case i != last && t.Stale != "":
				c = t.Stale + "\n\n" + t.Text
			}
			if i == first && w.Middle != "" {
				c = w.Middle + "\n\n" + c
			}
			user(c)
		case "assistant":
			if w.CallsAsText && w.Results != ResultsAsTool && len(t.Calls) > 0 {
				c := t.Text
				for _, k := range t.Calls {
					c = strings.TrimSpace(c + fmt.Sprintf("\n[beeKeeper] you called %s (%s) %s", k.Function.Name, k.ID, k.Function.Arguments))
				}
				out = append(out, engine.Message{Role: "assistant", Content: c})
			} else {
				out = append(out, engine.Message{Role: "assistant", Content: t.Text, ToolCalls: t.Calls})
			}
		case "tool":
			c := t.Text
			if t.Cleared {
				c = t.Stub
			}
			if w.Results == ResultsAsTool {
				out = append(out, engine.Message{Role: "tool", Content: c, ToolCallID: t.CallID, Name: t.Act})
			} else {
				results = append(results, fmt.Sprintf("[beeKeeper] %s (%s):\n%s", t.Act, t.CallID, c))
			}
		}
	}
	lay()
	return out
}

// Meter turns text into an estimate of tokens. It starts at a guess and is
// corrected from what the engine reports it read.
type Meter struct{ CharsPerToken float64 }

func (m *Meter) Tokens(msgs []engine.Message, tools []engine.Tool) int {
	n := 0
	for _, x := range msgs {
		n += len(x.Content) + 8
		for _, c := range x.ToolCalls {
			n += len(c.Function.Name) + len(c.Function.Arguments) + 8
		}
	}
	for _, t := range tools {
		n += len(t.Function.Name) + len(t.Function.Description) + len(t.Function.Parameters) + 16
	}
	cpt := m.CharsPerToken
	if cpt <= 0 {
		cpt = 3.5
	}
	return int(float64(n)/cpt) + 1
}

// Learn corrects the meter from a call's real count.
func (m *Meter) Learn(msgs []engine.Message, tools []engine.Tool, read int) {
	if read <= 0 {
		return
	}
	old := m.CharsPerToken
	m.CharsPerToken = 1
	chars := m.Tokens(msgs, tools)
	m.CharsPerToken = float64(chars) / float64(read)
	if old > 0 {
		m.CharsPerToken = (old + m.CharsPerToken) / 2
	}
}

// Budget is a window's room, from what the engine gave.
type Budget struct {
	Context int // tokens per slot given by the engine
	Reply   int // kept back for the answer
	Fixed   int // the top band and the tools, which never move
	High    int // the high-water mark: the start of the window moves past it
	Low     int // the low mark it moves back to
	Tail    int // the recent turns kept word for word
}

// BudgetFor works out the marks from the share given, never from a model's
// advertised length. fixed is the top band and the tools: what never moves
// is not room to move. The marks are on the whole window.
func BudgetFor(given, fixed int, s Settings) Budget {
	if s.WindowTokens > 0 && s.WindowTokens < given {
		given = s.WindowTokens // a window kept smaller than the share (a cast's member)
	}
	room := given - s.ReplyTokens - fixed
	if room < 0 {
		room = 0
	}
	return Budget{Context: given, Reply: s.ReplyTokens, Fixed: fixed, High: fixed + int(float64(room)*s.High),
		Low: fixed + int(float64(room)*s.Low), Tail: int(float64(room) * s.TailShare)}
}

// Fixed is the window's part that never moves: the top band and the tools.
func (w *Window) Fixed(m *Meter, tools []engine.Tool) int {
	return m.Tokens([]engine.Message{{Role: "system", Content: w.Top}}, tools)
}

// tailStart is the index of the first turn of the recent tail: the newest
// turns that fit in tail tokens, cut at a user turn so a cut never falls
// between a call and its result.
func (w *Window) tailStart(m *Meter, tail int) int {
	start := len(w.Turns)
	for i := len(w.Turns) - 1; i >= 0; i-- {
		if w.Turns[i].Role != "user" {
			continue
		}
		part := Window{Turns: w.Turns[i:], Results: w.Results, CallsAsText: w.CallsAsText, Kept: w.Kept}
		if m.Tokens(part.Messages()[1:], nil) > tail && start < len(w.Turns) {
			break
		}
		start = i
	}
	return start
}

// clearOld clears every tool result before the tail to its stub, in one
// step. It says how many it cleared.
func (w *Window) clearOld(m *Meter, tail int) int {
	end := w.tailStart(m, tail)
	n := 0
	for i := 0; i < end; i++ {
		if w.Turns[i].Role == "tool" && !w.Turns[i].Cleared {
			w.Turns[i].Cleared = true
			n++
		}
	}
	return n
}

// Settings hold every threshold. Each is a setting, never a constant: the
// policy rankings reverse between models.
type Settings struct {
	ReplyTokens  int     // kept back for the answer
	High, Low    float64 // marks, as shares of the room left after the reply
	TailShare    float64 // the tail kept word for word, as a share of the room
	ClipBytes    int     // a result larger than this is clipped where it enters
	PreviewBytes int     // the preview kept of a clipped result
	Nudge        int     // identical calls before a nudge
	Withdraw     int     // identical calls before the act is withdrawn
	Fresh        int     // identical calls (or a withdrawn act proposed) before a clean window
	MaxSteps     int     // steps in one window before it starts afresh
	MaxRounds    int     // tool rounds in one conversation turn
	SectionBytes int     // the bound on each section of a summary
	// Results is how a tool's result is laid for this model: ResultsInUser
	// (the default) or ResultsAsTool. Which is better is to be measured.
	Results string
	// ClaimNotes: in a reply to a person, a sentence that claims an act
	// (by its words, a guess) and has no receipt behind it gets a note
	// added after the reply. It never holds the reply back. On by default.
	ClaimNotes bool
	// MaxCalls is the most calls one answer may hold; an answer with more is
	// broken, and none of its calls is done. 0 is no bound.
	MaxCalls int
	// Repeats is how many times in a row the same run of words makes an
	// answer broken (a model caught in a loop). 0 is no bound.
	Repeats int
	// CallsAsText: with results laid in the user message, an earlier
	// answer's acts are laid as text in its turn, not as native tool calls,
	// for chat templates that refuse a native call with no tool message
	// after it. Off by default; which is better is to be measured.
	CallsAsText bool
	// SourceRun is how many characters of an argument, found word for word
	// in what a hand read this item, make the argument that source's and not
	// the model's (Call.Sources). Shorter finds more copies of a page, and
	// names more of the bee's own words as read text; longer lets a planted
	// order copied in pieces shorter than the run pass as the model's own.
	// 0 is 32.
	SourceRun int
	// AskedForBytes bounds Call.AskedFor, all the keeper's own words of the
	// task (Sources.Words): past it the first turn and the newest are kept
	// and those between dropped, oldest first. 0 is no bound.
	AskedForBytes int
	// CardShare is the most of the context given that a character card may
	// take in the top band (Card.Voice); past it the examples are cut
	// first. 0 is no bound.
	CardShare float64
	// WindowTokens, if set, keeps the window below the share given: a
	// member of a cast that shares one slot with others keeps a short
	// thread, since every switch to it reads its card and thread again.
	// 0 is the whole share.
	WindowTokens int
}

// Defaults are first guesses, to be replaced by measurement.
func Defaults() Settings {
	return Settings{ReplyTokens: 768, High: 0.75, Low: 0.5, TailShare: 0.3, ClipBytes: 6000, PreviewBytes: 1600,
		Nudge: 2, Withdraw: 3, Fresh: 4, MaxSteps: 12, MaxRounds: 6, SectionBytes: 400, Results: ResultsInUser, ClaimNotes: true, MaxCalls: 8, Repeats: 12, SourceRun: 32, AskedForBytes: 4000, CardShare: 0.2}
}

// Outline is a short picture of a window, for a person to read.
func (w *Window) Outline(m *Meter, tools []engine.Tool) string {
	var b strings.Builder
	msgs := w.Messages()
	fmt.Fprintf(&b, "  top    kit: %d tokens (fixed)\n", m.Tokens([]engine.Message{{Content: w.Top}}, tools))
	if w.Middle != "" {
		fmt.Fprintf(&b, "  middle: %d tokens: %s\n", m.Tokens([]engine.Message{{Content: w.Middle}}, nil), firstLine(w.Middle))
	}
	for i, x := range msgs[1:] {
		fmt.Fprintf(&b, "  #%-3d %-9s %5d tok  %s\n", i+1, x.Role, m.Tokens([]engine.Message{x}, nil), firstLine(oneLine(x)))
	}
	fmt.Fprintf(&b, "  total: %d tokens\n", m.Tokens(msgs, tools))
	return b.String()
}

func oneLine(m engine.Message) string {
	s := m.Content
	for _, c := range m.ToolCalls {
		s += " -> " + c.Function.Name + c.Function.Arguments
	}
	return s
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i] + " ..."
	}
	if len(s) > 90 {
		s = s[:87] + "..."
	}
	return s
}
