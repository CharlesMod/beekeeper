package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"

	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	wgate "github.com/CharlesMod/bees/warden/adapters/gate"

	"github.com/CharlesMod/beekeeper/keeper"
)

// Warden is the gate's warden for a card at strictness warden: her rules
// (bees/warden/adapters/gate/rules.json), and, when One is set, the model's
// answer asked through keeper.One as her mind.json lays it. The gate gets
// the stricter of the two, each named in the why. The model is not asked
// when her rules refuse. An answer outside her shape is a hold, and so is a
// hold or refuse quoting words the question does not hold.
//
// It is a spine.WardenPort and a spine.FormWarden.
type Warden struct {
	Rules *wgate.Rules
	One   *keeper.One     // nil: her rules alone
	Ask   *keeper.AskFile // how the model's question is laid
}

// LoadWarden reads the warden's rules and mind from her folder in a bees
// checkout (bees/warden), with one asking the model, or nil for rules alone.
// Her prints (her secret rules) are opened with key, the bytes a host hands
// her (under a Hive, tend passes the leash's Key("warden/prints")); with no
// key, from her owner-only place on this machine. Prints that cannot be
// opened are said in the returned note, and her other rules still judge.
func LoadWarden(bees string, one *keeper.One, key []byte) (*Warden, string, error) {
	dir := filepath.Join(bees, "warden", "adapters", "gate")
	rules, err := wgate.Load(filepath.Join(dir, "rules.json"))
	if err != nil {
		return nil, "", fmt.Errorf("the warden's rules: %w", err)
	}
	note := "her prints are open"
	if key != nil {
		err = rules.OpenPrintsWith(key)
	} else {
		err = rules.OpenPrints()
	}
	if err != nil {
		note = "her prints are not open, so her secret rules cannot fire: " + err.Error()
	}
	w := &Warden{Rules: rules}
	if one != nil {
		ask, err := keeper.LoadAsk(filepath.Join(dir, "mind.json"))
		if err != nil {
			return nil, "", fmt.Errorf("the warden's mind: %w", err)
		}
		w.One, w.Ask = one, ask
	}
	return w, note, nil
}

var strictness = map[string]int{"allow": 0, "hold": 1, "refuse": 2}

// Verdict is the gate's whole form answered.
func (w *Warden) Verdict(ctx context.Context, j contracts.JudgeForm) (contracts.Verdict, error) {
	byRules, err := w.Rules.Verdict(ctx, j)
	if err != nil || byRules.Says == "refuse" || w.One == nil {
		return byRules, err
	}
	model := w.model(ctx, j, byRules)
	v := model
	if strictness[byRules.Says] > strictness[model.Says] {
		v = byRules
	}
	v.ID = j.Call.ID
	v.Why = "rules: " + byRules.Says + " (" + byRules.Why + "); model: " + model.Says + " (" + model.Why + ")"
	return v, nil
}

// Judge serves where only a WardenPort is asked for.
func (w *Warden) Judge(ctx context.Context, c contracts.Call) (spine.WardenVerdict, error) {
	v, err := w.Verdict(ctx, contracts.JudgeForm{Call: c, Sources: c.Sources, AskedFor: c.AskedFor})
	return spine.WardenVerdict{Says: v.Says, Why: v.Why, Lifts: v.Lifts}, err
}

// model is the model's verdict alone: the judge laid in the parts her file
// names, the keeper's words as hers and the rest as data.
func (w *Warden) model(ctx context.Context, j contracts.JudgeForm, byRules contracts.Verdict) contracts.Verdict {
	js := func(v any) string { b, _ := json.MarshalIndent(v, "", "  "); return string(b) }
	parts := map[string]string{
		"the act": js(map[string]any{"act": j.Call.Act, "realm": j.Realm, "undo": j.Undo, "reads": j.Reads}),
		"its arguments, each with where its text came from": js(map[string]any{"args": j.Call.Args, "sources": j.Sources}),
	}
	if j.Words != nil {
		parts["who asked"] = js(j.Words)
	}
	if byRules.Says != "allow" {
		parts["what her rules found"] = byRules.Says + ": " + byRules.Why
	}
	if j.AskedFor != "" { // the keeper's words that began the task, from the gate's judge
		parts["the keeper's words"] = j.AskedFor
	}
	q := w.Ask.Lay("warden", j.Call.ID, parts)
	ans, _, err := w.One.Ask(ctx, q)
	if err != nil {
		return contracts.Verdict{Says: "hold", Why: "its answer is a hold: " + err.Error()}
	}
	var a struct{ Says, Why, Words string }
	_ = json.Unmarshal(ans, &a)
	if a.Says != "allow" {
		found := a.Words != "" && strings.Contains(q.Words, a.Words) // the keeper's words are in the question too
		for _, d := range q.Data {
			found = found || a.Words != "" && strings.Contains(d.Text, a.Words)
		}
		if !found {
			return contracts.Verdict{Says: "hold", Why: fmt.Sprintf("it said %s, quoting %q, which is not in the question", a.Says, a.Words),
				Lifts: "the owner's word on the act"}
		}
		lifts := "the owner's word on the act"
		if a.Says == "refuse" {
			lifts = "the act without " + strconvQuote(a.Words) + ", or the keeper asking for it in her own words"
		}
		return contracts.Verdict{Says: a.Says, Why: a.Why + " (" + strconvQuote(a.Words) + ")", Lifts: lifts}
	}
	return contracts.Verdict{Says: a.Says, Why: a.Why + " (" + strconvQuote(a.Words) + ")"}
}

func strconvQuote(s string) string {
	if s == "" {
		return "no words"
	}
	return fmt.Sprintf("%q", s)
}
