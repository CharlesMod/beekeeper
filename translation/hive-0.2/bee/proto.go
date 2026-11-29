package bee

// proto.go — laying the prototype under a bee card. The prototype is one
// more bee card, and it holds what every bee shares, written once: the laws
// in its never, the standard parts, the bounds a bee has unless its own
// card says otherwise.
//
// A bee card can add to what the prototype lists and can take nothing of it
// away. The result is the same bytes for the same two files, since it
// becomes part of a prompt and a prompt that moves loses its cache.

import (
	"slices"
	"strconv"
)

// Lay is the bee card as it runs: the prototype with the bee card over it.
//
// What the prototype lists (never, senses, reflexes, hands, acts, kinds of
// item) is first in every bee, and the bee card's own come after it. What
// the prototype sets singly (the bounds, the measure) a bee card replaces
// field by field. Everything else is the bee card's own.
func Lay(proto, card Card) (Card, error) {
	out := card
	out.Never = both(proto.Never, card.Never)
	out.Senses = both(proto.Senses, card.Senses)
	out.Hands = both(proto.Hands, card.Hands)
	out.Reflexes = append(append([]Reflex{}, proto.Reflexes...), card.Reflexes...)

	// a standard act or kind of item is the prototype's: a bee card that
	// names one again would be replacing it
	verbs := map[string]bool{}
	for _, a := range proto.Acts {
		verbs[a.Verb] = true
	}
	for i, a := range card.Acts {
		if verbs[a.Verb] {
			return out, BadCard{card.Name, "acts[" + strconv.Itoa(i) + "].verb", strconv.Quote(a.Verb) + " is the prototype's and cannot be made again"}
		}
	}
	out.Acts = append(append([]Act{}, proto.Acts...), card.Acts...)
	kinds := map[string]bool{}
	for _, k := range proto.Items {
		kinds[k.Name] = true
	}
	for i, k := range card.Items {
		if kinds[k.Name] {
			return out, BadCard{card.Name, "items[" + strconv.Itoa(i) + "].name", strconv.Quote(k.Name) + " is the prototype's and cannot be made again"}
		}
	}
	out.Items = append(append([]ItemKind{}, proto.Items...), card.Items...)

	out.Budget = Budget{
		AnswerTokens: or(card.Budget.AnswerTokens, proto.Budget.AnswerTokens),
		Passes:       or(card.Budget.Passes, proto.Budget.Passes),
		DayTokens:    or(card.Budget.DayTokens, proto.Budget.DayTokens),
		AgainMaxS:    or(card.Budget.AgainMaxS, proto.Budget.AgainMaxS),
		RecallBytes:  or(card.Budget.RecallBytes, proto.Budget.RecallBytes),
	}
	if out.Runs == "" {
		out.Runs = proto.Runs
	}
	// the prototype's hands and acts are tools for a mind and for reflexes
	// that act: a bee card with neither (a builder's job) takes none of them, so it
	// can neither speak to the keeper through her nor reach a memory
	acting := slices.ContainsFunc(card.Reflexes, func(x Reflex) bool { return x.Act != "" })
	if card.Question == "" && len(card.Calls) == 0 && len(card.Acts) == 0 && !acting {
		out.Hands, out.Acts = card.Hands, nil
	}
	return out, nil
}

// both is the prototype's list and then the bee card's, each entry once.
func both(proto, card []string) []string {
	out := make([]string, 0, len(proto)+len(card))
	seen := map[string]bool{}
	for _, list := range [][]string{proto, card} {
		for _, s := range list {
			if !seen[s] {
				seen[s] = true
				out = append(out, s)
			}
		}
	}
	return out
}

// or is the bee card's number when it set one, else the prototype's.
func or(card, proto int) int {
	if card != 0 {
		return card
	}
	return proto
}
