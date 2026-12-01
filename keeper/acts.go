package keeper

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/CharlesMod/beekeeper/engine"
)

// Param is one argument of an act, held to a shape.
type Param struct {
	Name     string
	Kind     string // text, int, bool; words (one line, or a list of words); objects (a list of objects, each of Items)
	Says     string
	Required bool
	MaxLen   int      // for text; 0 is no bound
	Aliases  []string // other names taken for it, where there is one clear meaning
	// Valid lists the values accepted, where the argument is a choice. It is
	// asked in code when a call is read and never laid in the tool's
	// definition, so a world's names never sit in a definition and a
	// changed name never moves the cached prefix.
	Valid func() []string
	// Items are the fields of each object, for Kind "objects".
	Items []Param
}

// Act is one act offered to the model. A few are offered; their
// definitions do not change while a window lives.
type Act struct {
	Name   string
	Says   string
	Realm  string // world or system, for an act the hands do
	Reads  bool   // it only reads: it changes nothing in the world
	Params []Param
	// Claims are words that, in a reply to a person, claim this act was
	// done ("wrote", "saved"). A clause that says one is held until the
	// act's receipt.
	Claims []string
	// Own marks keeper's own acts (the pad, the finish claim, a proposal),
	// which never go to the hands.
	Own bool
	// Expects are the checks on the world's list that fit this act: what
	// the model may say it expects the act to make hold. Only an act with
	// one is offered "expect"; code fills nothing in for it.
	Expects []Expect
	// Answers names the param that holds her words when this act is her
	// answer to the person (a mouth's speak: "words"). Once such an act has
	// worked in a turn, the turn is answered: her mind is not asked again
	// to reply to its result, and those words are her reply.
	Answers string
	// Sends marks an act that may send a bee on a flight of her own (tend's
	// ask, wake). A worked receipt of it whose facts say sent: true (the
	// hand's own fact, which the model cannot write) ends the turn as a
	// worked Answers act does: the bee's answer comes later as a reading,
	// and her mind is not asked to reply to the receipt.
	Sends bool
}

// Expect is a check on the world's list that fits an act, and its params.
type Expect struct {
	Check  string
	Params []string
	Says   string // the check in words, with {param} holes
}

// Tool is the act's native definition, with its arguments held to a JSON
// schema the engine can turn into a grammar.
func (a Act) Tool() engine.Tool {
	b, _ := json.Marshal(objectSchema(a.Params))
	var t engine.Tool
	t.Type = "function"
	t.Function.Name = a.Name
	t.Function.Description = a.Says
	t.Function.Parameters = b
	return t
}

// Proposed is one act the model proposed, read from its raw answer. Raw
// text goes no further than this.
type Proposed struct {
	CallID   string
	Act      string
	Args     map[string]any
	Repaired string   // what the repair pass did, if anything
	Refused  *Refusal // the call was malformed or did not fit; the act is not done
}

// Signature is the act with its arguments in canonical order: the identity
// that loop control counts.
func (p Proposed) Signature() string {
	keys := make([]string, 0, len(p.Args))
	for k := range p.Args {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString(p.Act + "(")
	for i, k := range keys {
		if i > 0 {
			b.WriteString(", ")
		}
		v, _ := json.Marshal(p.Args[k])
		b.WriteString(k + "=" + string(v))
	}
	b.WriteString(")")
	return b.String()
}

// Answer is the model's answer read into typed proposals.
type Answer struct {
	Text      string     // words for a person (conversation) or a plain finish claim (steward)
	Proposals []Proposed // acts, in the order proposed
	Cut       bool       // the answer hit its token cap, or was cut off before its end
	CutWhy    string     // how it was cut, when it was
	Stopped   bool       // the caller stopped it
	// Broken says why the answer as a whole is not a sane answer (leaked
	// template tokens, a runaway repeat, unreadable bytes, too many calls).
	// Then every call in it is refused, and none is acted on.
	Broken string
}

var (
	tagCall   = regexp.MustCompile(`(?s)<tool_call>\s*(\{.*?\})\s*</tool_call>`)
	fenceJSON = regexp.MustCompile("(?s)```(?:json)?\\s*(\\{.*?\\})\\s*```")
	trailing  = regexp.MustCompile(`,\s*([}\]])`)
	leaked    = regexp.MustCompile(`(?s)<think>.*?</think>|<\|[a-z_]+\|>`)
)

// Read reads a raw reply into an Answer against the acts offered. Native
// tool calls are read first; with none, a call written into the text in a
// known form is salvaged, for an offered name only.
//
// Before any call is acted on, the answer as a whole is judged (broken):
// if it is broken, or cut off, every call in it is refused, so no part of a
// broken answer reaches a hand.
func Read(rep engine.Reply, acts []Act, s Settings) Answer {
	ans := Answer{Cut: rep.Finish == "length" || rep.Finish == "cut", Stopped: rep.Finish == "stopped"}
	switch rep.Finish {
	case "length":
		ans.CutWhy = "it reached its token cap"
	case "cut":
		ans.CutWhy = "it was cut off before its end (" + rep.Cut + ")"
	}
	ans.Broken = broken(rep, s)
	text := leaked.ReplaceAllString(rep.Content, "")
	calls := rep.ToolCalls
	if len(calls) == 0 {
		var salvaged []engine.ToolCall
		text, salvaged = salvage(text, acts)
		calls = salvaged
	}
	ans.Text = strings.TrimSpace(text)
	for i, c := range calls {
		id := c.ID
		if id == "" {
			id = fmt.Sprintf("call_%d", i)
		}
		p := Proposed{CallID: id, Act: strings.TrimSpace(c.Function.Name)}
		if ans.Broken != "" {
			p.Refused = &Refusal{Rule: "broken", Why: "the answer it came in is broken: " + ans.Broken + "; no call in it is done",
				Lifts: "answer again, plainly, with one act", Count: 1}
			ans.Proposals = append(ans.Proposals, p)
			continue
		}
		if ans.Cut || ans.Stopped {
			why := "the answer was stopped before this call was complete"
			if ans.Cut {
				why = "the answer " + ans.CutWhy + ", so this call may be incomplete"
			}
			p.Refused = &Refusal{Rule: "cut", Why: why + "; no call in it is done",
				Lifts: "propose the call again, whole", Count: 1}
			ans.Proposals = append(ans.Proposals, p)
			continue
		}
		act, ok := find(acts, p.Act)
		if !ok {
			p.Refused = &Refusal{Rule: "act", Why: fmt.Sprintf("%q is not an act offered here", p.Act),
				Lifts: "use one of the acts offered", Valid: names(acts), Count: 1}
			ans.Proposals = append(ans.Proposals, p)
			continue
		}
		args, how, err := repairArgs(c.Function.Arguments)
		p.Repaired = how
		if err != nil {
			p.Refused = &Refusal{Rule: "shape", Why: "the arguments are not a JSON object: " + err.Error(),
				Lifts: "write the arguments as one JSON object", Valid: paramNames(act), Count: 1}
			ans.Proposals = append(ans.Proposals, p)
			continue
		}
		p.Args, p.Refused = fit(act, args)
		ans.Proposals = append(ans.Proposals, p)
	}
	return ans
}

func find(acts []Act, name string) (Act, bool) {
	for _, a := range acts {
		if a.Name == name {
			return a, true
		}
	}
	for _, a := range acts { // forgiving: case and separators
		if norm(a.Name) == norm(name) {
			return a, true
		}
	}
	return Act{}, false
}

func norm(s string) string {
	return strings.NewReplacer("-", "_", " ", "_").Replace(strings.ToLower(strings.TrimSpace(s)))
}

func names(acts []Act) []string {
	out := make([]string, len(acts))
	for i, a := range acts {
		out[i] = a.Name
	}
	return out
}

func paramNames(a Act) []string {
	out := []string{}
	for _, p := range a.Params {
		out = append(out, p.Name)
	}
	return out
}

// salvage finds calls written into the text: <tool_call>{...}</tool_call>,
// a fenced JSON block, or a bare {"name": ..., "arguments": ...}. It keeps
// only those naming an offered act, and takes them out of the text.
func salvage(text string, acts []Act) (string, []engine.ToolCall) {
	var out []engine.ToolCall
	try := func(js string) bool {
		var c struct {
			Name      string          `json:"name"`
			Arguments json.RawMessage `json:"arguments"`
			Params    json.RawMessage `json:"parameters"`
		}
		if json.Unmarshal([]byte(js), &c) != nil || c.Name == "" {
			return false
		}
		if _, ok := find(acts, c.Name); !ok {
			return false
		}
		args := c.Arguments
		if len(args) == 0 {
			args = c.Params
		}
		var tc engine.ToolCall
		tc.Type = "function"
		tc.ID = fmt.Sprintf("salvaged_%d", len(out))
		tc.Function.Name = c.Name
		tc.Function.Arguments = string(args)
		out = append(out, tc)
		return true
	}
	for _, re := range []*regexp.Regexp{tagCall, fenceJSON} {
		text = re.ReplaceAllStringFunc(text, func(m string) string {
			if try(re.FindStringSubmatch(m)[1]) {
				return ""
			}
			return m
		})
	}
	if len(out) == 0 {
		if i := strings.Index(text, `{"name"`); i >= 0 {
			if js, end := balanced(text[i:]); end > 0 && try(js) {
				text = text[:i] + text[i+end:]
			}
		}
	}
	return text, out
}

// balanced returns the first balanced JSON object at the start of s, aware
// of strings and escapes.
func balanced(s string) (string, int) {
	depth, in, esc := 0, false, false
	for i, r := range s {
		switch {
		case esc:
			esc = false
		case r == '\\' && in:
			esc = true
		case r == '"':
			in = !in
		case in:
		case r == '{':
			depth++
		case r == '}':
			depth--
			if depth == 0 {
				return s[:i+1], i + 1
			}
		}
	}
	return "", 0
}

// repairArgs reads arguments as a JSON object, repairing the common faults
// of small models: fences, prose around the object, trailing commas, single
// quotes, and an object encoded twice. It says what it repaired.
func repairArgs(raw string) (map[string]any, string, error) {
	s := strings.TrimSpace(raw)
	if s == "" || s == "null" {
		return map[string]any{}, "", nil
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) == nil {
		return m, "", nil
	}
	var fixes []string
	var inner string
	if json.Unmarshal([]byte(s), &inner) == nil { // encoded twice
		s = inner
		fixes = append(fixes, "decoded a string holding the object")
		if json.Unmarshal([]byte(s), &m) == nil {
			return m, strings.Join(fixes, "; "), nil
		}
	}
	if i := strings.Index(s, "{"); i >= 0 {
		if js, end := balanced(s[i:]); end > 0 {
			if js != s {
				fixes = append(fixes, "took the object out of the text around it")
			}
			s = js
		} else {
			s = s[i:] + strings.Repeat("}", strings.Count(s[i:], "{")-strings.Count(s[i:], "}"))
			fixes = append(fixes, "closed an unclosed object")
		}
	}
	if t := trailing.ReplaceAllString(s, "$1"); t != s {
		s = t
		fixes = append(fixes, "dropped trailing commas")
	}
	if json.Unmarshal([]byte(s), &m) == nil {
		return m, strings.Join(fixes, "; "), nil
	}
	if !strings.Contains(s, `"`) {
		s = strings.ReplaceAll(s, "'", `"`)
		fixes = append(fixes, "turned single quotes double")
		if json.Unmarshal([]byte(s), &m) == nil {
			return m, strings.Join(fixes, "; "), nil
		}
	}
	err := json.Unmarshal([]byte(s), &m)
	return nil, "", err
}

// objectSchema is the JSON schema of an object with these params.
func objectSchema(params []Param) map[string]any {
	props := map[string]any{}
	req := []string{}
	for _, p := range params {
		s := map[string]any{"description": p.Says}
		switch p.Kind {
		case "int":
			s["type"] = "integer"
		case "bool":
			s["type"] = "boolean"
		case "words":
			s["anyOf"] = []any{map[string]any{"type": "string"}, map[string]any{"type": "array", "items": map[string]any{"type": "string"}}}
		case "objects":
			s["type"] = "array"
			s["items"] = objectSchema(p.Items)
		default:
			s["type"] = "string"
			if p.MaxLen > 0 {
				s["maxLength"] = p.MaxLen
			}
			// a choice is offered as one: the sampler can pick only a valid value
			if p.Valid != nil {
				if v := p.Valid(); len(v) > 0 {
					s["enum"] = v
				}
			}
		}
		props[p.Name] = s
		if p.Required {
			req = append(req, p.Name)
		}
	}
	return map[string]any{"type": "object", "properties": props, "required": req, "additionalProperties": false}
}

// fit holds arguments to the act's shape, forgivingly: a number written as
// text is read as a number, a choice is matched without case or spaces. A
// misfit is refused with what is valid.
func fit(a Act, args map[string]any) (map[string]any, *Refusal) {
	out := map[string]any{}
	named := map[string]any{}
	for k, v := range args {
		known := false
		for _, p := range a.Params {
			if p.Name == k || norm(p.Name) == norm(k) {
				known = true
			}
			for _, al := range p.Aliases {
				if norm(al) == norm(k) {
					known, k = true, p.Name
				}
			}
		}
		named[k] = v
		if !known {
			return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%s takes no argument %q", a.Name, k),
				Lifts: "use only the arguments the act takes", Valid: paramNames(a), Count: 1}
		}
	}
	args = named
	for _, p := range a.Params {
		v, ok := args[p.Name]
		if !ok {
			for k, x := range args {
				if norm(k) == norm(p.Name) {
					v, ok = x, true
				}
			}
		}
		if !ok || v == nil {
			if p.Required {
				return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%s needs %q: %s", a.Name, p.Name, p.Says),
					Lifts: "give every argument the act needs", Valid: paramNames(a), Count: 1}
			}
			continue
		}
		switch p.Kind {
		case "int":
			switch x := v.(type) {
			case float64:
				v = int(x)
			case string:
				n, err := strconv.Atoi(strings.TrimSpace(x))
				if err != nil {
					return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q must be a whole number, not %q", p.Name, x),
						Lifts: "give a whole number", Count: 1}
				}
				v = n
			}
		case "bool":
			if s, isS := v.(string); isS {
				v = strings.EqualFold(strings.TrimSpace(s), "true")
			}
		case "words":
			// One line is passed as it is; a list stays a list of text.
			if l, isL := v.([]any); isL {
				var w []string
				for _, x := range l {
					xs, ok := x.(string)
					if !ok {
						return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is a line or a list of text; an item is %v", p.Name, x),
							Lifts: "give the words as text", Count: 1}
					}
					w = append(w, xs)
				}
				v = w
			} else if _, isS := v.(string); !isS {
				return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is a line or a list of text", p.Name), Lifts: "give the words as text", Count: 1}
			}
		case "objects":
			// A list of objects; one object alone, or the list written as
			// text, is taken too.
			if x, isS := v.(string); isS {
				var any_ any
				if json.Unmarshal([]byte(x), &any_) != nil {
					return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is a list of objects, not text", p.Name), Lifts: "give a list of objects", Count: 1}
				}
				v = any_
			}
			if m, isM := v.(map[string]any); isM {
				v = []any{m}
			}
			l, isL := v.([]any)
			if !isL {
				return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is a list of objects", p.Name), Lifts: "give a list of objects", Count: 1}
			}
			var objs []map[string]any
			for _, x := range l {
				m, ok := x.(map[string]any)
				if !ok {
					return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("each of %q is an object", p.Name), Lifts: "give a list of objects", Count: 1}
				}
				f, ref := fit(Act{Name: a.Name + "." + p.Name, Params: p.Items}, m)
				if ref != nil {
					return nil, ref
				}
				objs = append(objs, f)
			}
			v = objs
		default:
			if _, isS := v.(string); !isS {
				b, _ := json.Marshal(v)
				v = string(b)
			}
			if p.MaxLen > 0 && len(v.(string)) > p.MaxLen {
				return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is %d bytes; at most %d", p.Name, len(v.(string)), p.MaxLen),
					Lifts: "say it shorter", Count: 1}
			}
		}
		if p.Valid != nil && len(p.Valid()) > 0 {
			valid := p.Valid()
			s := fmt.Sprint(v)
			match := ""
			for _, x := range valid {
				if x == s || norm(x) == norm(s) {
					match = x
				}
			}
			if match == "" {
				return nil, &Refusal{Rule: "args", Why: fmt.Sprintf("%q is not a valid %s for %s", s, p.Name, a.Name),
					Lifts: "pick one of the valid values", Valid: valid, Count: 1}
			}
			v = match
		}
		out[p.Name] = v
	}
	return out, nil
}

// Signs of a broken answer. A small model that has come apart leaks its
// chat template, repeats itself without end, or writes bytes that are not
// text; such an answer is refused whole, before any of its calls is acted
// on, since a call in it cannot be trusted to say what was meant.
var (
	templateMark = regexp.MustCompile(`<\|[a-zA-Z_]+\|>|<start_of_turn>|<end_of_turn>|\[/?INST\]|</s>|<s>|<\|im_(start|end)\|>`)
)

// broken says why an answer is broken, or "".
func broken(rep engine.Reply, s Settings) string {
	if s.MaxCalls > 0 && len(rep.ToolCalls) > s.MaxCalls {
		return fmt.Sprintf("%d calls in one answer, more than the %d taken", len(rep.ToolCalls), s.MaxCalls)
	}
	texts := []string{rep.Content}
	for _, c := range rep.ToolCalls {
		if templateMark.MatchString(c.Function.Name) || templateMark.MatchString(c.Function.Arguments) {
			return "a call carries the chat template's own tokens"
		}
		if strings.ContainsAny(c.Function.Name, " \n\t{}\"") && strings.TrimSpace(c.Function.Name) != "" {
			return fmt.Sprintf("a call's name is not a name (%q)", firstLine(c.Function.Name))
		}
		texts = append(texts, c.Function.Name, c.Function.Arguments)
	}
	if strings.LastIndex(rep.Content, "<think>") > strings.LastIndex(rep.Content, "</think>") && len(rep.ToolCalls) > 0 {
		return "it opens its thinking and never closes it"
	}
	for _, t := range texts {
		if bad := unreadable(t); bad != "" {
			return bad
		}
		if s.Repeats > 0 {
			if r := runaway(t, s.Repeats); r != "" {
				return r
			}
		}
	}
	return ""
}

// unreadable finds bytes that are not text: invalid UTF-8, the replacement
// character, or control characters other than tab and newline.
func unreadable(t string) string {
	if !utf8.ValidString(t) {
		return "it is not valid text (bad UTF-8)"
	}
	n := 0
	for _, r := range t {
		if r == utf8.RuneError || (r < 0x20 && r != '\n' && r != '\t' && r != '\r') {
			n++
		}
	}
	if n > 0 {
		return fmt.Sprintf("it holds %d unreadable character(s)", n)
	}
	return ""
}

// runaway finds the same run of one to four words said over and over,
// limit times or more in a row, as a model caught in a loop does.
func runaway(t string, limit int) string {
	w := strings.Fields(t)
	for n := 1; n <= 4; n++ {
		run := 1
		for i := n; i+n <= len(w); i += n {
			if strings.Join(w[i:i+n], " ") == strings.Join(w[i-n:i], " ") {
				run++
				if run >= limit {
					return fmt.Sprintf("it repeats %q %d times in a row", firstLine(strings.Join(w[i:i+n], " ")), run)
				}
			} else {
				run = 1
			}
		}
	}
	return ""
}

// OnlyVerbs is acts less any whose name is not among verbs: a bee is
// offered only the acts her card names, however many hands the kit has
// plugged. With no verbs, none.
func OnlyVerbs(acts []Act, verbs []string) []Act {
	var out []Act
	for _, a := range acts {
		for _, v := range verbs {
			if a.Name == v {
				out = append(out, a)
				break
			}
		}
	}
	return out
}
