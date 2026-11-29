package keeper

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Origin is where one argument of an act came from, as the owner should
// see it before her word on a hold: her own words, the model's, or words
// from outside (a page, a file, a result, the board, another person).
type Origin struct {
	Arg   string `json:"arg"`
	From  string `json:"from"`  // the call's source for it: "keeper", "model", "fetch <url>", ...
	Whose string `json:"whose"` // "yours", "the model's" or "outside"
	Text  string `json:"text"`
}

// Origins are the call's arguments by where their text came from
// (Call.Sources), outside words first. owner is the name her own words go
// by in the sources ("keeper"). An argument with no source is outside.
func Origins(c Call, owner string) []Origin {
	owner = strings.TrimPrefix(owner, "the ") // "the keeper" shown, "keeper" in the sources
	if owner == "" {
		owner = "keeper"
	}
	var out []Origin
	for arg, v := range c.Args {
		from := c.Sources[arg]
		if from == "" {
			from = Unknown // a source not given is never clean
		}
		whose := "outside"
		switch {
		case from == owner, throughOwn(from, owner):
			whose = "yours"
		case from == "model":
			whose = "the model's"
		}
		t, ok := v.(string)
		if !ok {
			b, _ := json.Marshal(v)
			t = string(b)
		}
		out = append(out, Origin{Arg: arg, From: from, Whose: whose, Text: t})
	}
	rank := map[string]int{"outside": 0, "the model's": 1, "yours": 2}
	sort.Slice(out, func(i, j int) bool {
		if rank[out[i].Whose] != rank[out[j].Whose] {
			return rank[out[i].Whose] < rank[out[j].Whose]
		}
		return out[i].Arg < out[j].Arg
	})
	return out
}

// OriginLines lays origins for a person to read before her word: outside
// words marked as outside, inside the data marker, so a yes is given
// knowing what is hers and what is not.
func OriginLines(os []Origin) string {
	var b strings.Builder
	for _, o := range os {
		switch o.Whose {
		case "outside":
			fmt.Fprintf(&b, "  %s: OUTSIDE WORDS, from %s, not yours:\n    %s\n", o.Arg, o.From, strings.ReplaceAll(dataText(o.From, clipLong(o.Text)), "\n", "\n    "))
		case "yours":
			fmt.Fprintf(&b, "  %s: your own words: %s\n", o.Arg, clipLine(o.Text))
		default:
			fmt.Fprintf(&b, "  %s: written by the model: %s\n", o.Arg, clipLine(o.Text))
		}
	}
	return strings.TrimRight(b.String(), "\n")
}

func clipLine(t string) string {
	t = strings.ReplaceAll(t, "\n", " ")
	if len(t) > 200 {
		return clipRunes(t, 197) + "..."
	}
	return t
}

// clipLong keeps a long outside text to its first 1,500 bytes, saying how
// much more there was.
func clipLong(t string) string {
	if len(t) <= 1500 {
		return t
	}
	return clipRunes(t, 1500) + fmt.Sprintf(" ... (%d bytes more)", len(t)-1500)
}

// throughOwn says the text is her own words laid back from her own store
// (Through: "board keeper", "agenda keeper", "order keeper"): still hers.
func throughOwn(from, owner string) bool {
	if rest, ok := strings.CutPrefix(from, owner+" (through the "); ok { // as the spine words it
		from = strings.TrimSuffix(rest, ")") + " " + owner
	}
	label, carried, ok := strings.Cut(from, " ")
	return ok && carried == owner && (label == "board" || label == "agenda" || label == "order" || label == "record")
}
