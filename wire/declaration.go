package wire

import (
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/keeper"
)

// Declaration is the spine's security declaration as keeper shows it.
func Declaration(d *contracts.Declaration, why string) *keeper.Declaration {
	if d == nil {
		return nil
	}
	k := &keeper.Declaration{Undo: d.Undo, Undoable: d.Undo != "", Touches: d.Touches, Sources: d.Sources, Touch: d.Touch, Effects: d.Effects, Digest: d.Digest}
	k.Call.Bee, k.Call.Task, k.Call.Act, k.Call.Args, k.Call.Why = d.Bee, d.Item, d.Act, d.Args, why
	for _, t := range d.Reach {
		k.Reach = append(k.Reach, keeper.Reach{Target: t.What, Inside: t.Inside, Why: t.Kind + " " + t.Arg})
	}
	k.Asked.Door, k.Asked.By, k.Asked.Owner, k.Asked.Words = d.Door, d.By, d.Owner, d.AskedFor
	k.SoFar.ReadOutside, k.SoFar.TouchedPrivate, k.SoFar.SentOut = d.Task.ReadOutside, d.Task.TouchedPrivate, d.Task.SentOut
	k.SoFar.Counts = map[string]int{"takes": d.Task.Takes, "paths": d.Task.Paths}
	k.SoFar.ReadFrom, k.SoFar.Private, k.SoFar.SentTo = d.Task.ReadFrom, d.Task.Private, d.Task.SentTo
	for _, s := range d.Signs {
		k.Signs = append(k.Signs, keeper.Sign{Name: s.Name, Found: s.Found})
	}
	if w := d.Warden; w != nil {
		k.Warden.Rules, k.Warden.RulesWhy, k.Warden.Model, k.Warden.ModelWhy = w.Rules, w.RulesWhy, w.Model, w.ModelWhy
	}
	k.Needs.Tier, k.Needs.Rule = string(d.Needs), d.Rule
	return k
}
