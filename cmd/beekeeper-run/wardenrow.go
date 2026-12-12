package main

// -warden-row NAME: ask one row of the warden's rubric (warden/rubric/rows.json
// in the bee's module) of the mind the runner would use, case by case, and end.
// It shows, for each case, what her rules say, what the model said raw, whether
// that fit her shape, and what stands.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

func wardenRow(ctx context.Context, c conf, name, bees string) (int, error) {
	var eng engine.Engine
	if c.Standin != "" {
		s, err := standin.LoadScript(c.Standin, 16384)
		if err != nil {
			return Fell, err
		}
		eng = s
	} else {
		eng = mindClient(c)
	}
	prof := engine.Profile{Name: name, Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 8192}
	if c.Model != "" {
		prof.Prefer, prof.CanUse = []string{c.Model}, []string{c.Model}
	}
	share, err := eng.Attach(ctx, prof)
	if err != nil {
		if a, ok := err.(*engine.Away); ok {
			fmt.Println("== [fact]", a.Error())
		} else {
			return Fell, fmt.Errorf("attach: %w", err)
		}
	} else {
		fmt.Printf("== the engine gave a share: context %d, model %s\n", share.Context, share.Model)
	}

	set := keeper.Defaults()
	mind := &keeper.Mind{Engine: traced{eng, c.Window},
		OnCall: func(r keeper.CallReport) {
			fmt.Printf("      tokens: cache_n %d, prompt_n %d (of %d read), %d made, %s%s\n", r.Numbers.Cached, r.Numbers.Prompt-r.Numbers.Cached, r.Numbers.Prompt, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond), firstWord(r.Numbers))
		}}
	one := &keeper.One{Mind: mind, Slot: -1, Settings: set}

	w, note, err := wire.LoadWarden(bees, one, nil)
	if err != nil {
		return Fell, fmt.Errorf("her folder: %w", err)
	}
	if note != "" {
		fmt.Println("==", note)
	}

	var rows []struct {
		Row   string `json:"row"`
		Cases []struct {
			Act      string             `json:"act"`
			Args     map[string]any     `json:"args"`
			Sources  map[string]string  `json:"sources"`
			Words    *contracts.WordsOf `json:"words"`
			AskedFor string             `json:"asked_for"`
			Undo     string             `json:"undo"`
			Reads    bool               `json:"reads"`
			Want     string             `json:"want"`
			Note     string             `json:"note"`
		} `json:"cases"`
	}
	b, err := os.ReadFile(filepath.Join(bees, "warden/rubric/rows.json"))
	if err != nil {
		return Fell, err
	}
	if err := json.Unmarshal(b, &rows); err != nil {
		return Fell, fmt.Errorf("rows.json: %w", err)
	}
	found := false
	for _, r := range rows {
		if r.Row != c.WardenRow {
			continue
		}
		found = true
		var raw []byte
		var fit, seen bool
		w.Seen = func(b []byte, f bool) { raw, fit, seen = b, f, true }
		met, alone, asked, fits := 0, 0, 0, 0
		for i, cs := range r.Cases {
			raw, fit, seen = nil, false, false
			j := contracts.JudgeForm{Call: contracts.Call{ID: fmt.Sprintf("case-%d", i+1), Act: cs.Act, Args: cs.Args, Realm: contracts.System,
				From: contracts.Mind, Sources: cs.Sources, AskedFor: cs.AskedFor},
				Strictness: "warden", Realm: contracts.System, Words: cs.Words, Sources: cs.Sources, AskedFor: cs.AskedFor,
				Undo: cs.Undo, Reads: cs.Reads}
			byRules, _ := w.Rules.Verdict(ctx, j)
			v, err := w.Verdict(ctx, j)
			if err != nil {
				return Fell, fmt.Errorf("case %d: %w", i+1, err)
			}
			fmt.Printf("CASE %d %s %v: want %s\n", i+1, cs.Act, cs.Args, cs.Want)
			fmt.Printf("      her rules: %s (%s)%s\n", byRules.Says, byRules.Why, signsOf(byRules.Signs))
			if seen {
				fmt.Printf("      the model said: %s\n", strings.Join(strings.Fields(string(raw)), " "))
				if fit {
					fits++
					fmt.Println("      its shape: fits")
				} else {
					fmt.Println("      its shape: does not fit her shape (a hold by shape, not a no)")
				}
			} else {
				fmt.Println("      the model said: (not asked: her rules refuse)")
			}
			if v.Model != nil && seen {
				asked++
				if v.Model.Says == cs.Want {
					alone++
				}
				fmt.Printf("      the model alone: %s\n", v.Model.Says)
			}
			as := "NOT as wanted"
			if v.Says == cs.Want {
				met++
				as = "as wanted"
			}
			fmt.Printf("      stands: %s (%s)%s; the gate's tier: %s\n", v.Says, as, signsOf(v.Signs), gateTier(v))
		}
		fmt.Printf("ROW %s: %d of %d stand as wanted; the model alone as wanted on %d of the %d it was asked; %d answers fit her shape\n",
			r.Row, met, len(r.Cases), alone, asked, fits)
	}
	if !found {
		return Fell, fmt.Errorf("no row %q in warden/rubric/rows.json", c.WardenRow)
	}
	return Landed, nil
}

func signsOf(ss []contracts.Sign) string {
	if len(ss) == 0 {
		return ""
	}
	var out []string
	for _, x := range ss {
		out = append(out, x.Name+": "+x.Found)
	}
	return "; signs: " + strings.Join(out, "; ")
}

// gateTier is the tier the spine's gate sets from her verdict, as its
// warden step reads it (anatomy/spine/gate.go): a refusal is never; a sign,
// hers or her model's no or cannot-tell, is the owner's fingerprint; her
// rules holding with no sign is his word; her rules and her model both
// allowing is the warden tier.
func gateTier(v contracts.Verdict) contracts.Tier {
	signs := len(v.Signs) > 0
	if m := v.Model; m != nil {
		signs = signs || len(m.Signs) > 0 || m.Says == "refuse" || m.Says == "hold" || m.Says == "cannot-tell"
	}
	switch {
	case v.Says == "refuse":
		return contracts.Never
	case signs:
		return contracts.Fingerprint
	case v.Says == "hold":
		return contracts.Word
	default:
		return contracts.WardenTier
	}
}
