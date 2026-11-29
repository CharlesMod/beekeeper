package main

import (
	"context"
	"fmt"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

// tendSeal is memory's seal done by tend, who holds the frame's sealer: each
// line of her memory goes up her line as a call, "seal" or "open", with
// {"place": "memory", "line": ...}, and comes back in the receipt's
// facts.line. The two calls are to be agreed with tend's owner; tend's plug
// says it does them by declaring both verbs.
type tendSeal struct {
	ctx context.Context
	sp  *spine.Spine
	n   int
}

// tendSealer is a seal when tend's plug does both calls, else nil (plain).
func tendSealer(ctx context.Context, sp *spine.Spine, p contracts.Plug) mb.Seal {
	has := map[string]bool{}
	for _, d := range p.Does {
		has[d.Verb] = true
	}
	if !has["seal"] || !has["open"] {
		return nil
	}
	t := &tendSeal{ctx: ctx, sp: sp}
	// One line sealed and opened first: a seal that fails mid-run would lose
	// her memory's lines, so one that fails now leaves it plain, said.
	if b, err := t.Seal([]byte("probe")); err != nil {
		fmt.Println("== her memory stays plain:", err)
		return nil
	} else if p, err := t.Unseal(b); err != nil || string(p) != "probe" {
		fmt.Println("== her memory stays plain: tend's open does not give back what its seal took")
		return nil
	}
	return t
}

func (t *tendSeal) call(verb string, line []byte) ([]byte, error) {
	t.n++
	rc := t.sp.Act(t.ctx, contracts.Call{ID: fmt.Sprintf("%s-%d", verb, t.n), Act: verb, Realm: contracts.System,
		From: contracts.Mind, Why: "her memory, sealed by tend", Args: map[string]any{"place": "memory", "line": string(line)}})
	if rc.Outcome != contracts.Ran {
		why := rc.Said
		if rc.Refusal != nil {
			why = rc.Refusal.Rule + ": " + rc.Refusal.Why
		}
		return nil, fmt.Errorf("tend did not %s the line: %s %s", verb, rc.Outcome, why)
	}
	out, ok := rc.Facts["line"].(string)
	if !ok {
		return nil, fmt.Errorf("tend's %s receipt has no facts.line", verb)
	}
	return []byte(out), nil
}

func (t *tendSeal) Seal(line []byte) ([]byte, error)   { return t.call("seal", line) }
func (t *tendSeal) Unseal(line []byte) ([]byte, error) { return t.call("open", line) }
