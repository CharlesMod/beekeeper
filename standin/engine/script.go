package standin

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"

	"github.com/CharlesMod/beekeeper/engine"
)

// Answer is one scripted answer, used once. It is given to the first call
// whose last message holds When (all of it, when it is a list), so a script
// follows the items it is handed rather than a count of calls.
type Answer struct {
	When  Words        `json:"when"`
	Say   string       `json:"say,omitempty"`
	Calls []ScriptCall `json:"calls,omitempty"`
	Note  string       `json:"note,omitempty"` // for a person reading the script
}

// ScriptCall is one act an answer proposes. Args is the arguments as a
// model writes them: a JSON object, or text, which may be malformed on
// purpose.
type ScriptCall struct {
	Name string          `json:"name"`
	Args json.RawMessage `json:"args"`
}

// Words is one string or a list of them.
type Words []string

func (w *Words) UnmarshalJSON(b []byte) error {
	var one string
	if json.Unmarshal(b, &one) == nil {
		*w = Words{one}
		return nil
	}
	var many []string
	err := json.Unmarshal(b, &many)
	*w = many
	return err
}

// LoadScript makes a stand-in that answers from a script file: a JSON list
// of answers. When no answer fits, the mind is away (code "script-spent"),
// with nothing coming.
func LoadScript(path string, ctx int) (*Engine, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var answers []Answer
	if err := json.Unmarshal(b, &answers); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	used := make([]bool, len(answers))
	var mu sync.Mutex
	e := New(ctx)
	e.Given.Model = "stand-in (scripted from " + path + ")"
	e.Spent = func(q engine.Request) Step {
		mu.Lock()
		defer mu.Unlock()
		last := ""
		if n := len(q.Messages); n > 0 {
			last = q.Messages[n-1].Content
		}
		for i, a := range answers {
			if used[i] || !holds(last, a.When) {
				continue
			}
			used[i] = true
			st := Step{Say: a.Say}
			for _, c := range a.Calls {
				args := string(c.Args)
				var text string
				if json.Unmarshal(c.Args, &text) == nil {
					args = text // written as text: passed as it is, malformed or not
				} else {
					var b bytes.Buffer
					if json.Compact(&b, c.Args) == nil {
						args = b.String()
					}
				}
				st.Calls = append(st.Calls, Call{Name: c.Name, Args: args})
			}
			return st
		}
		return Step{Away: &engine.Away{Code: "script-spent", Why: "the stand-in's script has no answer for this call",
			Lifts: "a script with an answer for it, or a real engine"}}
	}
	return e, nil
}

func holds(text string, when Words) bool {
	for _, w := range when {
		if !strings.Contains(text, w) {
			return false
		}
	}
	return true
}
