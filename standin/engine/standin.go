// Package standin is a scripted stand-in for easyEngine, for the examples
// and for trying the doors with no card and no model. It answers chat calls
// from a script, streams the answer, stops when told, can say "the mind is
// away", and reports token and cache numbers.
//
// The numbers are worked out, not measured: a call's prompt is rendered to
// text the way a chat template lays it (tool definitions first, then the
// messages in order), counted at four characters a token, and the cached
// part is the prefix it shares with what the same slot held after the last
// call (that prompt and its answer). So the cache numbers do test beeKeeper's
// layout: a change high in the window shows as a cache miss. Time is
// simulated at 1 ms per 5 tokens read cold and 15 ms per token made.
package standin

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/beekeeper/engine"
)

// Call is one tool call in a scripted answer.
type Call struct {
	Name string
	Args string // raw, as a model would write it (it may be malformed)
}

// Step is one scripted answer.
type Step struct {
	// Cut, if set, cuts the answer off after Say, as a line that broke
	// would: Finish "cut", with these words, and its calls half written.
	Cut   string
	Say   string
	Calls []Call
	Away  *engine.Away // answer this call with "the mind is away" instead
	// Fn, if set, makes the answer from the request (e.g. a summary).
	Fn func(q engine.Request) Step
}

// Engine is the stand-in.
type Engine struct {
	Given  engine.Share
	Script []Step
	// Piece is the size in bytes of each streamed piece. Nothing waits
	// between pieces: a caller that stops an answer does it on an event
	// (a piece seen), never on a clock.
	Piece int
	// Spent answers once the script is spent; nil answers with an echo.
	Spent func(q engine.Request) Step
	// Seen, if set, is told each request as it arrives.
	Seen func(q engine.Request)
	// Aside, if set, may answer a request out of the script's order (a
	// summary call, say) without using a step.
	Aside func(q engine.Request) (Step, bool)

	mu   sync.Mutex
	i    int
	slot map[int]string
	n    int
}

// New makes a stand-in that gives a share of ctx tokens per slot.
func New(ctx int, steps ...Step) *Engine {
	return &Engine{Given: engine.Share{Slots: 1, Context: ctx, Model: "stand-in (scripted)", Usable: true},
		Script: steps, Piece: 12, slot: map[int]string{}}
}

// Attach gives what it was set to give, whatever was asked.
func (e *Engine) Attach(_ context.Context, p engine.Profile) (engine.Share, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	e.Given.Asked = p.CtxMax
	e.Given.Why = fmt.Sprintf("asked %d tokens a slot, the stand-in gives %d", p.CtxMax, e.Given.Context)
	return e.Given, nil
}

func (e *Engine) Share() engine.Share {
	e.mu.Lock()
	defer e.mu.Unlock()
	return e.Given
}

// Push adds steps to the script.
func (e *Engine) Push(s ...Step) {
	e.mu.Lock()
	e.Script = append(e.Script, s...)
	e.mu.Unlock()
}

// Render lays a request as a template would, for counting.
func Render(q engine.Request) string {
	var b strings.Builder
	for _, t := range q.Tools {
		j, _ := json.Marshal(t)
		b.Write(j)
		b.WriteByte('\n')
	}
	for _, m := range q.Messages {
		b.WriteString(renderMsg(m))
	}
	return b.String()
}

func renderMsg(m engine.Message) string {
	var b strings.Builder
	b.WriteString("<|" + m.Role + "|>" + m.Content)
	for _, c := range m.ToolCalls {
		b.WriteString("<call " + c.Function.Name + ">" + c.Function.Arguments)
	}
	b.WriteString("<|end|>\n")
	return b.String()
}

func common(a, b string) int {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return i
}

// Chat answers from the script.
func (e *Engine) Chat(ctx context.Context, q engine.Request, onDelta func(string)) (engine.Reply, error) {
	if e.Seen != nil {
		e.Seen(q)
	}
	e.mu.Lock()
	var st Step
	if a, ok := e.aside(q); ok {
		st = a
	} else if e.i < len(e.Script) {
		st = e.Script[e.i]
		e.i++
	} else if e.Spent != nil {
		st = e.Spent(q)
	} else {
		st = echo(q)
	}
	if st.Fn != nil {
		st = st.Fn(q)
	}
	if st.Away != nil {
		e.mu.Unlock()
		return engine.Reply{}, st.Away
	}
	prompt := Render(q)
	cachedChars := common(e.slot[q.Slot], prompt)
	e.mu.Unlock()

	rep := engine.Reply{Finish: "stop"}
	read, cached := len(prompt)/4, cachedChars/4
	rep.Numbers = engine.Numbers{Prompt: read, Cached: cached}
	piece := e.Piece
	if piece <= 0 {
		piece = 12
	}
	var made strings.Builder
	for i := 0; i < len(st.Say); i += piece {
		j := i + piece
		if j > len(st.Say) {
			j = len(st.Say)
		}
		if ctx.Err() != nil {
			rep.Finish = "stopped"
			break
		}
		made.WriteString(st.Say[i:j])
		if onDelta != nil {
			onDelta(st.Say[i:j])
		}
	}
	rep.Content = made.String()
	if st.Cut != "" && rep.Finish != "stopped" { // cut off after what was said: no calls, no end
		rep.Finish, rep.Cut = "cut", st.Cut
		for _, c := range st.Calls { // a call half written when the line went
			var tc engine.ToolCall
			tc.ID, tc.Type = "call_cut", "function"
			tc.Function.Name, tc.Function.Arguments = c.Name, c.Args
			rep.ToolCalls = append(rep.ToolCalls, tc)
		}
		st.Calls = nil
	}
	if rep.Finish != "stopped" && rep.Finish != "cut" {
		for _, c := range st.Calls {
			e.mu.Lock()
			e.n++
			id := fmt.Sprintf("call_%d", e.n)
			e.mu.Unlock()
			var tc engine.ToolCall
			tc.ID, tc.Type = id, "function"
			tc.Function.Name, tc.Function.Arguments = c.Name, c.Args
			rep.ToolCalls = append(rep.ToolCalls, tc)
		}
		if len(rep.ToolCalls) > 0 {
			rep.Finish = "tool_calls"
		}
	}
	answer := engine.Message{Role: "assistant", Content: rep.Content, ToolCalls: rep.ToolCalls}
	gen := renderMsg(answer)
	rep.Numbers.Completion = len(gen) / 4
	rep.Numbers.Took = time.Duration(read-cached)*time.Millisecond/5 + time.Duration(rep.Numbers.Completion)*15*time.Millisecond
	e.mu.Lock()
	e.slot[q.Slot] = prompt + gen
	e.mu.Unlock()
	return rep, nil
}

func (e *Engine) aside(q engine.Request) (Step, bool) {
	if e.Aside == nil {
		return Step{}, false
	}
	return e.Aside(q)
}

// echo is the answer once nothing is scripted: it says back the person's
// last words, so a door can be tried with no model.
func echo(q engine.Request) Step {
	last := ""
	for i := len(q.Messages) - 1; i >= 0; i-- {
		if q.Messages[i].Role == "user" {
			last = q.Messages[i].Content
			if k := strings.LastIndex(last, "The person says:\n\n"); k >= 0 {
				last = last[k+len("The person says:\n\n"):]
			}
			break
		}
	}
	// "act: NAME {json}" asks the stand-in to propose that act, so a door's
	// hands, and a hold, can be tried with no model.
	if rest, ok := strings.CutPrefix(strings.TrimSpace(last), "act: "); ok {
		name, args, _ := strings.Cut(rest, " ")
		if strings.TrimSpace(args) == "" {
			args = "{}"
		}
		return Step{Calls: []Call{{Name: name, Args: args}}}
	}
	return Step{Say: "(stand-in engine, no model) You said: " + last}
}

// WaitBack says the scripted mind is back as soon as it is waited for: the
// script's next answer is the event. A spent script has nothing coming.
func (e *Engine) WaitBack(_ context.Context, a *engine.Away) error {
	if a.Code == "script-spent" {
		return engine.ErrNothingToWaitOn
	}
	return nil
}

// Look answers a look from the script as a chat with one user message: the
// question, after one line for each picture saying its label and size.
func (e *Engine) Look(ctx context.Context, q engine.Look) (engine.Reply, error) {
	var b strings.Builder
	for i, p := range q.Pictures {
		fmt.Fprintf(&b, "[picture %d: %s, %d bytes]\n", i+1, p.Label, len(p.Data))
	}
	b.WriteString(q.Question)
	return e.Chat(ctx, engine.Request{Messages: []engine.Message{{Role: "user", Content: b.String()}}, MaxTokens: q.MaxTokens, Slot: q.Slot}, nil)
}
