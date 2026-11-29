package keeper

import (
	"encoding/json"
	"fmt"
	"os"
	"strings"
)

// AskFile is a question kept as data by the bee who asks it, such as the
// warden's mind.json: who answers (system), the parts laid and how each is
// marked, the question last, and the shape of the answer. It is all she
// hands the one-question role; what she gives with it is the parts, by name.
type AskFile struct {
	System   []string `json:"system"`
	Question struct {
		Lay []struct {
			Name string `json:"name"`
			From string `json:"from"`
			Mark string `json:"mark"`
		} `json:"lay"`
		Last string `json:"last"`
	} `json:"question"`
	Answer json.RawMessage `json:"answer"`
}

// LoadAsk reads an ask file and checks that it has a question and a shape.
func LoadAsk(path string) (*AskFile, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var f AskFile
	if err := json.Unmarshal(b, &f); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if strings.TrimSpace(f.Question.Last) == "" || len(f.Answer) == 0 {
		return nil, fmt.Errorf("%s: an ask needs its question (question.last) and its shape (answer)", path)
	}
	if why := Fits(f.Answer, map[string]any{}); strings.HasPrefix(why, "the shape is not") {
		return nil, fmt.Errorf("%s: %s", path, why)
	}
	return &f, nil
}

// Lay lays the parts given, by name, in the file's order: a part
// marked "the keeper's words" as the keeper's own words; every other part
// as data, with beeKeeper's marker. A part not given is left out, and a
// part given that the file does not name is not laid.
func (f *AskFile) Lay(role, item string, parts map[string]string) Question {
	q := Question{Role: role, Item: item, System: strings.Join(f.System, "\n"), Ask: f.Question.Last, Shape: f.Answer}
	for _, l := range f.Question.Lay {
		v, ok := parts[l.Name]
		if !ok || strings.TrimSpace(v) == "" {
			continue
		}
		if l.Mark == "the keeper's words" {
			q.Words = v
			continue
		}
		q.Data = append(q.Data, Datum{From: l.Name, Text: v})
	}
	return q
}
