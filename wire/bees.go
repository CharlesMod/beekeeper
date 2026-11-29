// Package wire joins beeKeeper to the bees' own pieces. It is the one file
// that imports ~/bees: the spine's gate as keeper's Hands, centralComplex's
// store as keeper's Agenda, and mushroomBody's memory as keeper's Memory.
// While those pieces are still moving, only this file has to move with them.
package wire

import (
	"context"


	cc "github.com/CharlesMod/bees/anatomy/centralComplex"
	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/ganglia"
	"github.com/CharlesMod/bees/anatomy/ganglia/kit"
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
	out := contracts.Call{ID: c.ID, Item: c.Item, Act: c.Act, Realm: contracts.Realm(c.Realm), Args: c.Args,
		Why: c.Why, From: contracts.Mind}
	if c.Expect != nil {
		out.Expect = &contracts.Check{Kind: c.Expect.Kind, Args: c.Expect.Args}
	}
	return out
}

// FromReceipt is the spine's receipt in keeper's terms.
func FromReceipt(r contracts.Receipt) keeper.Receipt {
	out := keeper.Receipt{Call: keeper.Call{ID: r.Call.ID, Item: r.Call.Item, Act: r.Call.Act, Realm: string(r.Call.Realm),
		Args: r.Call.Args, Why: r.Call.Why},
		Outcome: string(r.Outcome), Exit: r.Exit, HeldAs: r.HeldAs, Said: r.Said, Facts: r.Facts, At: r.At}
	if r.Call.Expect != nil {
		out.Call.Expect = &keeper.Check{Kind: r.Call.Expect.Kind, Args: r.Call.Expect.Args}
	}
	if r.Settled != 0 {
		out.Settled = r.Settled.String()
	}
	if f := r.Refusal; f != nil {
		out.Refusal = &keeper.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}
	}
	// The spine does not yet keep a hand's refusal (ganglia's README): the
	// hand copies it into facts.refusal and the outcome reads failed. It is
	// read back here as the refusal it is.
	if f, ok := r.Facts["refusal"].(*contracts.Refusal); ok && f != nil && out.Refusal == nil {
		out.Refusal = &keeper.Refusal{Rule: f.Rule, Why: f.Why, Lifts: f.Lifts, Count: f.Count, Valid: f.Valid, Owed: f.Owed}
		out.Outcome = "refused"
		facts := map[string]any{}
		for k, v := range r.Facts {
			if k != "refusal" {
				facts[k] = v
			}
		}
		out.Facts = facts
	}
	return out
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
	return keeper.Item{ID: it.ID, Tier: it.Tier, Kind: it.Kind, Goal: it.Goal, Says: it.Says}, err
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

func (a Agenda) Propose(p keeper.Proposal) (string, *keeper.Refusal, error) {
	pr := cc.Proposal{Kind: p.Kind, Says: p.Says, Order: p.Order, Parent: p.Parent}
	if p.Check != "" {
		pr.Check = &cc.Check{Kind: p.Check, Args: p.Args}
	}
	g, ref, err := a.Store.Propose(pr)
	if err != nil {
		return "", nil, err
	}
	if ref != nil {
		return "", &keeper.Refusal{Rule: ref.Rule, Why: ref.Why, Lifts: ref.Lifts, Count: ref.Count, Valid: ref.Valid, Owed: ref.Owed}, nil
	}
	return g.ID, nil, nil
}

func (a Agenda) Pass() error { return a.Store.Pass() }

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
		out = append(out, keeper.Recalled{Kind: string(it.Kind), Text: it.Text, Check: string(it.Check),
			Result: string(it.Result), Source: it.Source, Unchecked: it.Unchecked})
	}
	return out
}

func (m Memory) Note(text string, f []keeper.Field) (string, error) { return m.Mem.Note(text, situation(f)) }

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

// SystemActs offers the starter kit's hands as keeper's acts, from their
// own declarations. Arguments are held to a shape; their aliases are taken
// by the hands themselves.
func SystemActs() []keeper.Act {
	var out []keeper.Act
	for _, d := range ganglia.Docs {
		a := keeper.Act{Name: d.Verb, Says: d.What, Realm: string(d.Realm), Claims: claims[d.Verb]}
		for _, x := range d.Args {
			kind := "text"
			if ints[x.Name] {
				kind = "int"
			}
			a.Params = append(a.Params, keeper.Param{Name: x.Name, Kind: kind, Says: x.Means, Required: x.Need, Aliases: x.Aliases})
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
	if home != "" {
		k.Home = home
	}
	return ganglia.Plug(sp, k)
}
