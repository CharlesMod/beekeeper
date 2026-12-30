// Package wire joins beeKeeper to the bees' own pieces. It is the one file
// that imports ~/bees: the spine's gate as keeper's Hands, centralComplex's
// store as keeper's Agenda, and mushroomBody's memory as keeper's Memory.
// While those pieces are still moving, only this file has to move with them.
package wire

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	"github.com/CharlesMod/bees/anatomy/ganglia"
	"github.com/CharlesMod/bees/anatomy/ganglia/kit"
	"github.com/CharlesMod/bees/anatomy/ganglia/named"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"

	"github.com/CharlesMod/beekeeper/keeper"
)

// --- the spine's gate: every act passes it ---

// Gate is the spine's gate, as keeper's Hands.
type Gate struct{ Spine *spine.Spine }

func (g Gate) Act(ctx context.Context, c keeper.Call) keeper.Receipt {
	return FromReceipt(g.Spine.Act(ctx, ToCall(c)))
}

// ToCall is keeper's call in the spine's contract.
func ToCall(c keeper.Call) contracts.Call {
	args := c.Args
	if c.Act == "wake" && args != nil {
		if rawObj, ok := args["objectives"]; ok && rawObj != nil {
			if norm, changed := coerceObjectivesList(rawObj); changed {
				cp := make(map[string]any, len(args))
				for k, v := range args {
					cp[k] = v
				}
				if norm == nil {
					delete(cp, "objectives")
				} else {
					cp["objectives"] = norm
				}
				args = cp
			}
		}
	}
	out := contracts.Call{ID: c.ID, Item: c.Item, Order: c.Order, Act: c.Act, Realm: contracts.Realm(c.Realm), Args: args,
		Why: c.Why, From: contracts.Mind, Asked: c.Asked, Sources: c.Sources, AskedFor: c.AskedFor}
	if c.Expect != nil {
		out.Expect = &contracts.Check{Kind: c.Expect.Kind, Args: c.Expect.Args}
	}
	return out
}

func coerceObjectivesList(v any) (any, bool) {
	switch x := v.(type) {
	case []any:
		return x, false
	case []string:
		out := make([]any, 0, len(x))
		for _, s := range x {
			if t := strings.TrimSpace(s); t != "" {
				out = append(out, t)
			}
		}
		return out, true
	case string:
		t := strings.TrimSpace(x)
		if t == "" {
			return nil, true
		}
		if strings.HasPrefix(t, "[") {
			var parsed []any
			if json.Unmarshal([]byte(t), &parsed) == nil {
				return parsed, true
			}
		}
		if strings.HasPrefix(t, "{") {
			var parsed map[string]any
			if json.Unmarshal([]byte(t), &parsed) == nil {
				return []any{parsed}, true
			}
		}
		return []any{t}, true
	case map[string]any:
		return []any{x}, true
	}
	return v, false
}

// FromReceipt is the spine's receipt in keeper's terms.
func FromReceipt(r contracts.Receipt) keeper.Receipt {
	out := keeper.Receipt{Call: keeper.Call{ID: r.Call.ID, Item: r.Call.Item, Act: r.Call.Act, Realm: string(r.Call.Realm),
		Args: r.Call.Args, Why: r.Call.Why, Asked: r.Call.Asked, Sources: r.Call.Sources, AskedFor: r.Call.AskedFor},
		Outcome: string(r.Outcome), Exit: r.Exit, HeldAs: r.HeldAs, HeldWhy: r.HeldWhy, Said: r.Said, Facts: r.Facts, At: r.At,
		Challenge: r.Challenge, Declared: r.Declared}
	if r.Call.Expect != nil {
		out.Call.Expect = &keeper.Check{Kind: r.Call.Expect.Kind, Args: r.Call.Expect.Args}
	}
	if r.Settled != 0 {
		out.Settled = r.Settled.String()
	}
	out.Declaration = Declaration(r.Declaration, r.Call.Why)
	if f := r.Refusal; f != nil { // a gate's refusal, or a hand's own, which the spine keeps as refused
		out.Refusal = &keeper.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}
	}
	return out
}

// Word gives the owner's word on a held act, by its hold id: yes runs the
// very act that was held, once; no refuses it. The caller is the owner: the
// host says so (here, the person at the terminal, or a loopback route).
func (g Gate) Word(ctx context.Context, hold string, yes bool) (keeper.Receipt, error) {
	r, err := g.Spine.Word(ctx, hold, spine.Principal{Name: "owner", Owner: true}, yes)
	if err != nil {
		return keeper.Receipt{}, err
	}
	return FromReceipt(r), nil
}

// Waiting lists the acts held for the owner's word, by hold id, each as
// its act and arguments.
func (g Gate) Waiting() map[string]string {
	out := map[string]string{}
	for id, c := range g.Spine.Waiting() {
		args, _ := json.Marshal(c.Args)
		out[id] = fmt.Sprintf("%s %s", c.Act, args)
	}
	return out
}

// Card is a door's card for the starter kit's four hands, at the given
// strictness, reaching the folders given (with none, she reaches none).
func Card(bee, strictness string, reach []string) (*spine.Card, error) {
	c := map[string]any{"bee": bee, "strictness": strictness, "reach": reach,
		"acts": []map[string]string{{"verb": "read"}, {"verb": "write"}, {"verb": "edit"}, {"verb": "run"}}}
	b, _ := json.Marshal(c)
	return spine.ParseCard(b)
}

// ToReceipt is keeper's receipt back in the spine's contract.
func ToReceipt(r keeper.Receipt, bee string) contracts.Receipt {
	c := ToCall(r.Call)
	c.Bee = bee
	out := contracts.Receipt{Call: c, Outcome: contracts.Outcome(r.Outcome), Exit: r.Exit, HeldAs: r.HeldAs,
		Said: r.Said, Facts: r.Facts, At: r.At}
	var rung contracts.Rung
	if rung.UnmarshalText([]byte(r.Settled)) == nil {
		out.Settled = rung
	}
	if f := r.Refusal; f != nil {
		out.Refusal = &contracts.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}
	}
	return out
}

// --- centralComplex: the goal store, the agenda and the board ---

// Agenda is centralComplex's store, as keeper's Agenda.
type Agenda struct {
	Store *cc.Store
	Bee   string
}

func (a Agenda) Next() (keeper.Item, error) {
	it, err := a.Store.Next()
	return keeper.Item{ID: it.ID, Tier: it.Tier, Kind: it.Kind, Goal: it.Goal, Order: it.Order, Says: it.Says, Subject: it.Subject, From: GateSource(it.Source)}, err
}

func (a Agenda) Wake() (keeper.Board, error) {
	b, err := a.Store.Wake()
	return keeper.Board{Text: b.Text(), Owed: b.Owed, Moved: b.Moved}, err
}

func (a Agenda) Status(goal string) string {
	for _, g := range a.Store.Board().Goals {
		if g.ID == goal {
			if g.Stalled {
				return keeper.StatusStalled
			}
			return string(g.Status)
		}
	}
	return ""
}

func (a Agenda) Owed(item string) []string { return a.Store.Owed(item) }

func (a Agenda) Receipt(r keeper.Receipt) (*keeper.Refusal, error) {
	c := ToReceipt(r, a.Bee)
	if c.Outcome == contracts.Refused && c.Refusal != nil {
		f, err := a.Store.Refused(c)
		if err != nil || f == nil {
			return nil, err
		}
		return &keeper.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}, nil
	}
	return nil, a.Store.Receipt(c)
}

func proposal(p keeper.Proposal) cc.Proposal {
	pr := cc.Proposal{Kind: p.Kind, Says: p.Says, Order: p.Order, Parent: p.Parent, Leans: p.Leans, Last: p.Last}
	if p.Check != "" {
		pr.Check = &cc.Check{Kind: p.Check, Args: p.Args}
	}
	return pr
}

func refusal(f *contracts.Refusal) *keeper.Refusal {
	return &keeper.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}
}

func (a Agenda) Review(r keeper.Review) ([]string, *keeper.Refusal, error) {
	cr := cc.Review{Keep: r.Keep, Drop: r.Drop, NoChange: r.NoChange}
	for _, p := range r.Add {
		cr.Add = append(cr.Add, proposal(p))
	}
	added, ref, err := a.Store.Review(cr)
	if err != nil || ref != nil {
		if ref != nil {
			return nil, refusal(ref), err
		}
		return nil, nil, err
	}
	var out []string
	for _, x := range added {
		if x.Refusal != nil {
			out = append(out, fmt.Sprintf("%q refused by rule %s: %s; lifts: %s", x.Says, x.Refusal.Rule, x.Refusal.Why, x.Refusal.Lifts))
		} else {
			out = append(out, fmt.Sprintf("%q accepted as %s", x.Says, x.Goal))
		}
	}
	return out, nil, nil
}

func (a Agenda) ItemEnd(item string) (bool, string) { return a.Store.ItemEnd(item) }

func (a Agenda) Propose(p keeper.Proposal) (string, *keeper.Refusal, error) {
	g, ref, err := a.Store.Propose(proposal(p))
	if err != nil {
		return "", nil, err
	}
	if ref != nil {
		return "", refusal(ref), nil
	}
	return g.ID, nil, nil
}

func (a Agenda) Pass() error { return a.Store.Pass() }

func (a Agenda) Peek() keeper.Item {
	it := a.Store.Board().Next
	return keeper.Item{ID: it.ID, Tier: it.Tier, Kind: it.Kind, Goal: it.Goal, Order: it.Order, Says: it.Says, From: GateSource(it.Source)}
}

// ProposeAct hands the store one act proposal carrying what it expects, a
// check from the world's list; the store logs it before the act goes to the
// gate, and the call's expect carries the same check.
func (a Agenda) ProposeAct(c keeper.Call) (*keeper.Refusal, error) {
	call := ToCall(c)
	call.Bee = a.Bee
	var ex *cc.Check
	if c.Expect != nil {
		ex = &cc.Check{Kind: c.Expect.Kind, Args: c.Expect.Args}
	}
	ref, err := a.Store.ProposeAct(cc.ActProposal{Call: call, Expect: ex})
	if ref != nil {
		return refusal(ref), err
	}
	return nil, err
}

// WorldActs are the declared acts as keeper's acts, each with the checks on
// the world's list that it can make hold: a picture check whose made_by
// names the act (world data, centralComplex's MadeBy). Only those acts are
// offered "expect".
func WorldActs(does []contracts.ActDecl, w *cc.World) []keeper.Act {
	var out []keeper.Act
	for _, d := range does {
		a := keeper.Act{Name: d.Verb, Says: d.What, Realm: string(d.Realm), Reads: d.Reads}
		for _, e := range d.Effects {
			a.Sends = a.Sends || e == "sends" // tend's ask and wake: a bee sent on a flight of her own
		}
		takes := map[string]bool{}
		for _, x := range d.Args {
			takes[x.Name] = true
			kind := "text"
			if (ints[x.Name] && x.Kind == "") || x.Kind == "number" { // a kind the hand declares wins over the name
				kind = "int"
			}
			if lists[x.Name] || x.Kind == "list" {
				kind = "words"
			}
			if x.Kind == "bool" {
				kind = "bool"
			}
			// A map is offered as text, "name=value, ...": keeper has no
			// map kind; the runner makes it the map the hand takes.
			prm := keeper.Param{Name: x.Name, Kind: kind, Says: x.Means, Required: x.Need, Aliases: x.Aliases}
			if kind == "text" && len(x.Valid) > 0 { // a closed set the body declares: offered as an enum, checked on the call
				valid := append([]string(nil), x.Valid...)
				prm.Valid = func() []string { return valid }
			}
			a.Params = append(a.Params, prm)
		}
		if w != nil && !d.Reads {
			for _, k := range w.Checks {
				for _, m := range k.MadeBy {
					if k.On == "picture" && m.Act == d.Verb {
						a.Expects = append(a.Expects, keeper.Expect{Check: k.Name, Params: k.Params, Says: k.Says})
					}
				}
			}
		}
		_ = takes
		out = append(out, a)
	}
	return out
}

// --- mushroomBody: memory ---

// Memory is mushroomBody's memory, as keeper's Memory.
type Memory struct{ Mem *mb.Memory }

func situation(f []keeper.Field) mb.Situation {
	s := make(mb.Situation, 0, len(f))
	for _, x := range f {
		s = append(s, mb.Field{Name: x.Name, Value: x.Value})
	}
	return s
}

func (m Memory) Recall(f []keeper.Field, objective string) []keeper.Recalled {
	var out []keeper.Recalled
	items := m.Mem.Recall(situation(f))
	if objective != "" {
		items = m.Mem.RecallFor(objective, situation(f))
	}
	for _, it := range items {
		out = append(out, recalled(it))
	}
	return out
}

func (m Memory) Note(text string, f []keeper.Field) (string, error) {
	return m.Mem.Note(text, situation(f))
}

func (m Memory) Heard(words string) error {
	_, err := m.Mem.Record(mb.ByPerson, "said", words)
	return err
}

// --- ganglia: the starter kit of four system hands ---

// claims are the words that, said to a person, claim a hand's act was done.
var claims = map[string][]string{
	"write": {"wrote", "written", "saved", "created the file"},
	"edit":  {"edited", "saved", "changed the file", "replaced", "updated the file", "added"},
	"run":   {"ran", "executed"},
}

// ints are the arguments a hand reads as numbers.
var ints = map[string]bool{"start": true, "lines": true, "wait": true}

// doorActs are the hands the doors' card allows (Card + instant read-only
// local clock/calc ganglia when named on the bee's conversation card).
var doorActs = map[string]bool{"read": true, "write": true, "edit": true, "run": true, "clock": true, "calc": true}

// lists are the arguments a hand takes as one line or as a list of words.
var lists = map[string]bool{"words": true}

// SystemActs offers the starter kit's hands as keeper's acts, from their
// own declarations. Arguments are held to a shape; their aliases are taken
// by the hands themselves.
func SystemActs() []keeper.Act {
	var out []keeper.Act
	for _, d := range ganglia.Docs {
		if !doorActs[d.Verb] {
			continue // the doors' card allows the first four hands only
		}
		a := keeper.Act{Name: d.Verb, Says: d.What, Realm: string(d.Realm), Claims: claims[d.Verb]}
		for _, x := range d.Args {
			kind := "text"
			if ints[x.Name] && x.Kind == "" { // a kind the hand declares wins over the name
				kind = "int"
			}
			if x.Kind == "number" {
				kind = "int"
			}
			if lists[x.Name] || x.Kind == "list" {
				kind = "words"
			}
			if x.Kind == "bool" {
				kind = "bool"
			}
			// A map is offered as text, "name=value, ...": keeper has no
			// map kind; the runner makes it the map the hand takes.
			prm := keeper.Param{Name: x.Name, Kind: kind, Says: x.Means, Required: x.Need, Aliases: x.Aliases}
			if kind == "text" && len(x.Valid) > 0 { // a closed set the body declares: offered as an enum, checked on the call
				valid := append([]string(nil), x.Valid...)
				prm.Valid = func() []string { return valid }
			}
			a.Params = append(a.Params, prm)
		}
		out = append(out, a)
	}
	return out
}

// PlugHands plugs the starter kit into a spine, keeping what the hands keep
// under keep; home is where a command runs with no folder.
func PlugHands(sp *spine.Spine, keep, home string) error {
	k, err := kit.New(keep)
	if err != nil {
		return err
	}
	_ = home // ganglia's kit no longer has a home: run now needs its folder (bees d2550ab)
	return ganglia.Plug(sp, k)
}

// PlugHandsWith plugs ganglia's hands with their keep under keep, and the
// narrow hands the keeper named (each a command of a named.json).
func PlugHandsWith(sp *spine.Spine, keep string, cmds ...named.Command) error {
	k, err := kit.New(keep)
	if err != nil {
		return err
	}
	return ganglia.PlugWith(sp, k, ganglia.Options{Named: cmds})
}

// recalled is one of memory's items as keeper's: for words and said, who
// said them (the person's name, from the ids memory keeps) and when.
func recalled(it mb.Item) keeper.Recalled {
	return keeper.Recalled{Kind: string(it.Kind), Text: it.Text, Check: string(it.Check),
		Result: string(it.Result), Source: it.Source, Unchecked: it.Unchecked,
		By: strings.Join(it.About, ", "), At: it.At, ID: it.ID, Origin: it.Origin}
}

// Recalled is recalled, for a host's own recall (by words).
func Recalled(it mb.Item) keeper.Recalled { return recalled(it) }

// GateSource is the store's source of an item's words in the gate's words
// (keeper.Through carries it): keeper, model; code's own (her card's or
// world's) as card; a person by id; outside text as read from its reading.
func GateSource(s string) string {
	switch {
	case s == "keeper", s == "model":
		return s
	case s == "code":
		return "card"
	case s == "person:keeper":
		return "keeper" // the keeper's own words, by his id
	case strings.HasPrefix(s, "person:"):
		return "person " + strings.TrimPrefix(s, "person:")
	case strings.HasPrefix(s, "read:"):
		return "read " + strings.TrimPrefix(s, "read:")
	case strings.HasPrefix(s, "outside:"):
		return "read " + strings.TrimPrefix(s, "outside:")
	}
	return ""
}

// Said keeps her own reply, recalled later as said, unchecked (keeper.Sayer).
func (m Memory) Said(words string) error {
	_, err := m.Mem.Record(mb.ByMind, "said", words)
	return err
}

// Checks is the world's list of checks as the steward lays it.
func Checks(w *cc.World) []keeper.CheckLine {
	var out []keeper.CheckLine
	if w == nil {
		return out
	}
	for _, k := range w.Checks {
		out = append(out, keeper.CheckLine{Name: k.Name, Params: k.Params, Says: k.Says})
	}
	return out
}
