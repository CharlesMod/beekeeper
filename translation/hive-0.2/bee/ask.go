package bee

// ask.go — how a mind is held to its bee card's acts, and reading what it
// decided. Each act a flight is offered is one of the engine's tools: its
// verb, what choosing it means, and its hand's own arguments. The engine's
// grammar holds a call to a tool that exists and to arguments of its
// schema, and the model's own template lays the tools in its prompt, so no
// act is said anywhere else.
//
// Reading D2 (docs/lists/reading-D2.md) chose this over an answer held to
// a schema of decisions: the two chose the right hand as often, and by
// tools the first word of a reply came in under half the time and thinking
// still worked.
//
// A call is still never trusted for that: it is read again here against
// the same acts, and one that does not fit is not run.

import (
	"encoding/json"
	"strconv"
	"strings"
)

// Nothing is the act that does nothing. It is offered to a flight that
// must decide an act each time it is asked, so that it can decide none.
const Nothing = "nothing"

// actsMost is the most acts one answer may make. 0.1 saw eight in a pass.
const actsMost = 4

// Tool is one act as the engine takes it.
type Tool struct {
	Type     string   `json:"type"` // "function"
	Function ToolSpec `json:"function"`
}

// ToolSpec is a tool's name, what it does, and its arguments' schema.
type ToolSpec struct {
	Name        string         `json:"name"`
	Description string         `json:"description"`
	Parameters  map[string]any `json:"parameters"`
}

// Decision is one thing a forebrain decided: one of its bee card's acts
// with its arguments, as one call of a tool.
type Decision struct {
	ID   string         `json:"id"` // the call's own, which its result answers
	Act  string         `json:"act"`
	Args map[string]any `json:"args,omitempty"`
}

// offered is the acts a flight holding an item of this kind may choose.
// Two of the prototype's are not every flight's: a duty is never closed by
// its own bee, so an act that closes is not offered for a standing item;
// and a flight a person reads speaks for itself, so it does not tell.
//
// recall stays hers, though what she hears is searched before her mind is
// asked: taken from her, she reached for a wrong hand (again, remember,
// timer_set) on asks about things she cannot see, where she had looked
// with recall, and teeth read her worse (docs/grafts/teeth.md).
func (c Card) offered(kind string) []Act {
	standing, sealed, person := false, false, c.person(kind)
	for _, k := range c.Items {
		standing = standing || k.Name == kind && k.Standing
		sealed = sealed || k.Name == kind && k.Sealed
	}
	var acts []Act
	for _, a := range c.Acts {
		switch {
		case a.Item != "" && a.Item != kind:
		case a.Closes && standing:
		case a.Hand == "tell" && (person || sealed):
			// her own words are her answer; and a sealed item's words never
			// go on the hum, where tell says them: its landing tells its hatcher
		default:
			acts = append(acts, a)
		}
	}
	return acts
}

// Tools is the acts a flight holding an item of this kind is offered, as
// the engine's tools, in the bee card's order. A flight nobody reads must
// call one each time it is asked, so it is offered nothing as well.
func (c Card) Tools(kind string) []Tool {
	tool := func(name, says string, args map[string]any, required []string) Tool {
		if args == nil {
			args = map[string]any{}
		}
		params := map[string]any{"type": "object", "properties": args, "additionalProperties": false}
		if len(required) > 0 {
			params["required"] = required
		}
		return Tool{Type: "function", Function: ToolSpec{Name: name, Description: says, Parameters: params}}
	}
	var tools []Tool
	for _, a := range c.offered(kind) {
		tools = append(tools, tool(a.Verb, a.Says, a.Args, a.Required))
	}
	if !c.person(kind) {
		tools = append(tools, tool(Nothing, "nothing needs doing now", nil, nil))
	}
	return tools
}

// BadAnswer is an answer that cannot be used at all: cut before its own
// end. It is an error the flight sees, never a short answer taken as whole.
type BadAnswer struct{ Why string }

func (b BadAnswer) Error() string { return "the answer was not used: " + b.Why }

// Turned is a decision that was not run, and why.
type Turned struct {
	Decision
	Reason string
}

// Read reads an answer's calls against the acts offered for this kind of
// item. A call naming an act the bee card does not offer, an argument the
// act does not take, one of the wrong sort, or lacking one it requires, is
// turned away: it is not run, and its reason is its result. So is every
// call past the fourth. Nothing is neither run nor turned away.
func (c Card) Read(kind string, calls []Decision) (run []Decision, turned []Turned) {
	acts := map[string]Act{}
	for _, act := range c.offered(kind) {
		acts[act.Verb] = act
	}
	for i, d := range calls {
		act, ok := acts[d.Act]
		switch why := ""; {
		case i >= actsMost:
			turned = append(turned, Turned{d, "an answer makes " + strconv.Itoa(actsMost) + " calls at most, and this was one more"})
		case d.Act == Nothing:
		case !ok:
			turned = append(turned, Turned{d, "the bee card offers no act " + strconv.Quote(d.Act) + " here"})
		default:
			if why = misfit(act, d.Args); why != "" {
				turned = append(turned, Turned{d, why})
			} else {
				run = append(run, d)
			}
		}
	}
	return run, turned
}

// misfit says why arguments do not fit an act, or "".
func misfit(act Act, args map[string]any) string {
	for name, v := range args {
		shape, ok := act.Args[name].(map[string]any)
		if _, known := act.Args[name]; !known {
			return strconv.Quote(act.Verb) + " takes no argument " + strconv.Quote(name)
		}
		if ok && !sorted(shape, v) {
			return "the argument " + strconv.Quote(name) + " of " + strconv.Quote(act.Verb) + " is not of the sort it takes"
		}
	}
	for _, name := range act.Required {
		if _, ok := args[name]; !ok {
			return strconv.Quote(act.Verb) + " requires " + strconv.Quote(name)
		}
	}
	return ""
}

// sorted says whether a value is of the sort its schema names: its type,
// and one of its enum where it has one. A schema that names neither takes
// anything.
func sorted(shape map[string]any, v any) bool {
	if enum, ok := shape["enum"].([]any); ok {
		for _, e := range enum {
			if same(e, v) {
				return true
			}
		}
		return false
	}
	switch shape["type"] {
	case "string":
		_, ok := v.(string)
		return ok
	case "boolean":
		_, ok := v.(bool)
		return ok
	case "number":
		_, ok := number(v)
		return ok
	case "integer":
		n, ok := number(v)
		return ok && n == float64(int64(n))
	case "array":
		_, ok := v.([]any)
		return ok
	case "object":
		_, ok := v.(map[string]any)
		return ok
	}
	return true
}

// Result is what one call of a tool came to, as the mind is told it: the
// call it answers, and a line of JSON.
type Result struct {
	ID   string `json:"id"`
	Text string `json:"text"`
	// a task's receipt's number, laid first in what the mind reads; never
	// part of what a pass is compared by, so a task doing the same again
	// still reads as going round
	Receipt int `json:"receipt,omitempty"`
}

// laid is the result as the mind reads it: its receipt's number first,
// where it has one.
func (r Result) laid() string {
	if r.Receipt == 0 || !strings.HasPrefix(r.Text, "{") {
		return r.Text
	}
	return `{"receipt":` + strconv.Itoa(r.Receipt) + "," + r.Text[1:]
}

// resultOf is a receipt as its call's result: its outcome, and what a mind
// needs of it to say what happened or to choose what is next. A task's
// receipt carries its number (n), by which its end names it.
func resultOf(id string, r Receipt, n int) Result {
	out := map[string]any{"outcome": r.Outcome()}
	switch {
	case r.Refused != nil:
		out["why"], out["lifts"] = r.Refused.Why, r.Refused.Lifts
		if r.Refused.Setting != "" {
			out["setting"] = r.Refused.Setting
		}
	case r.Said != "":
		out["said"] = r.Said
	}
	if r.Outcome() == Failed {
		out["exit"] = r.Exit
	}
	if len(r.Facts) > 0 {
		out["facts"] = r.Facts
	}
	raw, _ := json.Marshal(out)
	return Result{ID: id, Text: string(raw), Receipt: n}
}

// notRun is the result of a call that was turned away.
func notRun(t Turned) Result {
	raw, _ := json.Marshal(map[string]any{"outcome": "not run", "why": t.Reason})
	return Result{ID: t.ID, Text: string(raw)}
}
