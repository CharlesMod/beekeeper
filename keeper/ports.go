// Package keeper is beeKeeper: the translation layer between a language
// model and a bee. It is the only piece that lays text in a model's window
// or reads a model's raw answer.
//
// It holds no goals, remembers nothing, senses nothing, does no act, says
// nothing about whether an act is allowed, and never sizes or starts a model.
// Those belong to the pieces behind the small interfaces in this file, which
// keeper declares for itself so that it builds and runs without them. The
// wiring to the bees' own pieces is in package wire, in one file.
package keeper

import (
	"context"
	"time"
)

// Call is one act carried down to the hands, in the spine's act contract
// (bees anatomy/spine/contracts/act.md). The JSON names are the contract's.
type Call struct {
	ID    string         `json:"id"`
	Item  string         `json:"item,omitempty"`
	Order string         `json:"order,omitempty"` // the order it serves, from its first act to its last (counts per order)
	Act   string         `json:"act"`
	Realm string         `json:"realm"` // "world" or "system"
	Args  map[string]any `json:"args,omitempty"`
	Why   string         `json:"why,omitempty"`
	// Expect is the change predicted, as a check from the world's list,
	// logged before the act and run after it by the goal store.
	Expect *Check `json:"expect,omitempty"`
	// Asked is the door whose words asked for the act ("typed:keeper"),
	// for the spine's owner rule and the warden.
	Asked string `json:"asked,omitempty"`
	// Sources says, for each text argument, where its text came from:
	// "keeper" (a person's words), "model", "board", "recall", "summary",
	// or what a hand read ("read <path>"). keeper works it out (Sources).
	Sources map[string]string `json:"sources,omitempty"`
	// AskedFor is the keeper's own words that began the task, laid for the
	// warden as the keeper's (and nothing else is).
	AskedFor string `json:"asked_for,omitempty"`
}

// Check is a check picked from a world's closed list, filled in.
type Check struct {
	Kind string            `json:"kind"`
	Args map[string]string `json:"args,omitempty"`
}

// Refusal is why an act or a proposal did not go through: the real rule,
// what lifts it, what would have been valid, and what is still owed.
type Refusal struct {
	Rule  string   `json:"rule"`
	Why   string   `json:"why"`
	Lifts string   `json:"lifts"`
	Count int      `json:"count"`
	Valid []string `json:"valid,omitempty"`
	Owed  []string `json:"owed,omitempty"`
}

// Receipt is the one answer to one call.
type Receipt struct {
	Call    Call           `json:"call"`
	Outcome string         `json:"outcome"` // ran, already so, failed, refused, held, not known
	Exit    int            `json:"exit"`
	Refusal *Refusal       `json:"refusal,omitempty"`
	HeldAs  string         `json:"held_as,omitempty"`
	HeldWhy string         `json:"held_why,omitempty"` // why it was held, in the warden's words when she held it
	Said    string         `json:"said,omitempty"`
	Facts   map[string]any `json:"facts,omitempty"`
	Settled string         `json:"settled,omitempty"` // the rung that checked it
	At      time.Time      `json:"at"`
	// Declaration is the gate's security declaration for a held act, when
	// the spine writes one (the doors show it, and take no typed yes when
	// its tier is fingerprint).
	Declaration *Declaration `json:"declaration,omitempty"`
	// Challenge (32 bytes, hex) and Declared (the exact declared bytes) are
	// the spine's, on a hold that takes the owner's fingerprint: the
	// signature is over FingerMessage(kind, sha256(Declared), Challenge).
	Challenge string `json:"challenge,omitempty"`
	Declared  string `json:"declared,omitempty"`
}

// Worked says whether the act is in the state it asked for.
func (r Receipt) Worked() bool { return r.Outcome == "ran" || r.Outcome == "already so" }

// Hands do acts. Every act passes the spine's gate: Act is the gate's door,
// and keeper never calls a hand any other way.
type Hands interface {
	Act(ctx context.Context, c Call) Receipt
}

// Item is what the agenda hands the steward to work.
type Item struct {
	ID    string // the agenda's id for it
	Tier  string // event, owed, idle
	Kind  string // objective, idle, propose, review, rest, order, breach
	Goal  string // the goal it is for, if any
	Order string // the person's order it answers, if any
	Says  string // what it is, in words
	// Subject is who or what the item is about, from its wake rule's subject
	// field: a character in a cast. Empty: about no one.
	Subject string
	// From is where the item's words came from, as the store carries it:
	// "keeper" for an order of her typed words, an outside source for one
	// made from a game's letter or a page, "model" for an objective the
	// model proposed. Empty: the store says nothing, and the gate reads
	// the item's words by the order the task serves.
	From string
}

// Goal status words keeper reads. Done is never the model's word: an item
// ends only when the agenda says its goal is one of Ended.
const (
	StatusOwed      = "owed"
	StatusBacked    = "backed"
	StatusFailed    = "failed"
	StatusNoAttempt = "no attempt"
	StatusStalled   = "stalled" // stalled past the world's limit: the store sets it aside for the next review
)

// Board is the state computed by the goal store, laid before the steward.
type Board struct {
	Text  string   // the board, as the store renders it
	From  string   // where its words came from, when the store says (else the item's)
	Owed  []string // what is still owed, one line each
	Moved []string // what changed since the last wake
}

// Proposal is the steward's proposal of a goal, in the store's terms.
type Proposal struct {
	Kind   string            `json:"kind"` // objective or idle
	Says   string            `json:"says"`
	Check  string            `json:"check,omitempty"`
	Args   map[string]string `json:"args,omitempty"`
	Order  string            `json:"order,omitempty"`
	Parent string            `json:"parent,omitempty"`
	Leans  []string          `json:"leans,omitempty"` // the world's values it leans on; the card weighs them
	// Judge, in place of a check, names the judge role that settles it by
	// one question to a model (her look by eye, the writer's reader): a goal
	// only a judge can see is unchecked in the store until judged.
	Judge string `json:"judge,omitempty"`
	// Last says whether it is the last part of its order (true), or more
	// parts follow and the ask stays hers (false); nil ends the ask as before.
	Last *bool `json:"last,omitempty"`
}

// Review is the steward's answer to a boundary review, in the store's
// terms: the current objectives kept and dropped, and new ones added, each
// judged by the store as a proposal; or no change.
type Review struct {
	Keep     []string   `json:"keep,omitempty"`
	Drop     []string   `json:"drop,omitempty"`
	Add      []Proposal `json:"add,omitempty"`
	NoChange bool       `json:"no_change,omitempty"`
}

// Agenda is what the steward needs of the goal store (centralComplex).
type Agenda interface {
	// Next is the next item, taken at a step boundary.
	Next() (Item, error)
	// Wake computes the board and marks "moved since" for the next one.
	Wake() (Board, error)
	// Status is a goal's status as the store has it.
	Status(goal string) string
	// Owed lists what is still owed on an item.
	Owed(item string) []string
	// Receipt hands the store an act's receipt. For a refused one the store
	// hands the refusal back filled: how many times this very act met the
	// rule, and what is still owed.
	Receipt(r Receipt) (*Refusal, error)
	// Propose hands the store a proposal; it accepts it as a goal id or
	// refuses it.
	Propose(p Proposal) (goal string, refused *Refusal, err error)
	// Review hands the store a boundary review. Refused whole, the review
	// stays open; taken, it ends, and added says what became of each add.
	Review(r Review) (added []string, refused *Refusal, err error)
	// ItemEnd says whether an item is over, and why. Code decides it; the
	// steward never does.
	ItemEnd(item string) (over bool, why string)
	// Pass says the mind ended one pass on the item it holds.
	Pass() error
	// Peek is the item that would be next, without taking it.
	Peek() Item
	// ProposeAct logs an act's prediction before the act goes to the gate:
	// the call, carrying in Expect a check from the world's list. A check
	// that does not fit is refused.
	ProposeAct(c Call) (*Refusal, error)
}

// Field is one field of a situation, most general first.
type Field struct{ Name, Value string }

// Recalled is one row of recall: a case, a told fact, a checked note, a
// person's words or her own earlier reply from the record, or a pad note.
type Recalled struct {
	Kind      string // case, fact, checked note, words, said, note
	Text      string
	Check     string // for a case: the rung that settled it
	Result    string // for a case: backed or failed
	Source    string // for a fact: person, dream, pad
	Unchecked bool   // for a note or said: always true
	// By and At are, for words and said, who said them (a person's name,
	// when memory knows it) and when.
	By string
	At time.Time
	// Origin is the source of the words the row was made from, as memory
	// carries it (mushroomBody's Item.Origin): "code", "model",
	// "person:<id>" or "person", "read:<what said it>", "fetch:<url>",
	// "unknown". RecallFrom reads it first.
	Origin string
	ID     string // memory's id for the item
}

// Memory is what keeper needs of memory (mushroomBody). keeper passes words
// on; memory decides what is kept.
type Memory interface {
	// Recall asks for the rows that fit a situation; objective, if not "",
	// is the goal store's id for what the rows are for, so a later verdict
	// can score the cases offered.
	Recall(situation []Field, objective string) []Recalled
	// Note puts a pad note, unchecked.
	Note(text string, situation []Field) (string, error)
	// Heard passes on a person's words, word for word, as an event.
	Heard(words string) error
}
