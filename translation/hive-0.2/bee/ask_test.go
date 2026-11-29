package bee

import (
	"strings"
	"testing"
)

func askCard() Card {
	return Card{Name: "b", Acts: []Act{
		{Verb: "tell", Hand: "tell", Bound: "words", Args: map[string]any{"words": map[string]any{"type": "string"},
			"loud": map[string]any{"type": "boolean"}}, Required: []string{"words"}},
		{Verb: "mend", Hand: "mend", Bound: "one thing", Item: "repair"},
	}}
}

// The tools offer the acts for this kind of item and nothing else, each
// with its own arguments and no others; a flight nobody reads is offered
// nothing as well.
func TestTheToolsOfferOnlyTheBeeCardsActs(t *testing.T) {
	var names []string
	for _, tool := range askCard().Tools("watch") {
		names = append(names, tool.Function.Name)
		if p := tool.Function.Parameters; tool.Function.Name == "tell" {
			props, _ := p["properties"].(map[string]any)
			if len(props) != 2 || p["additionalProperties"] != false {
				t.Errorf("tell's arguments are not its own and only its own: %+v", p)
			}
		}
	}
	if strings.Join(names, ",") != "tell,nothing" {
		t.Errorf("the tools for a watch are %v, want tell and nothing", names)
	}
	// a sealed item's words never go on the hum, where tell says them: a
	// flight holding one is not offered it (its landing tells its hatcher)
	sealed := askCard()
	sealed.Items = []ItemKind{{Name: "ask", Sealed: true}}
	for _, tool := range sealed.Tools("ask") {
		if tool.Function.Name == "tell" {
			t.Error("tell is offered to a flight holding a sealed item")
		}
	}
}

// A call that does not fit is turned away with its reason, and the others
// still run; nothing is neither run nor turned away; a fifth call is not run.
func TestCallsAreReadAgainstTheActs(t *testing.T) {
	run, turned := askCard().Read("watch", []Decision{
		{ID: "1", Act: "burn"},
		{ID: "2", Act: "tell", Args: map[string]any{"words": "hi", "colour": "red"}},
		{ID: "3", Act: "tell", Args: map[string]any{"words": 3.0}},
		{ID: "4", Act: "tell", Args: map[string]any{"loud": true}},
	})
	if len(run) != 0 || len(turned) != 4 {
		t.Fatalf("four bad calls: run %v, turned %v", run, turned)
	}
	for i, want := range []string{"offers no act", "takes no argument", "not of the sort", "requires"} {
		if !strings.Contains(turned[i].Reason, want) {
			t.Errorf("call %d was turned away for %q, want %q", i, turned[i].Reason, want)
		}
	}
	tell := Decision{Act: "tell", Args: map[string]any{"words": "hi"}}
	run, turned = askCard().Read("watch", []Decision{{Act: Nothing}, tell, tell, tell, tell})
	if len(run) != 3 || len(turned) != 1 || !strings.Contains(turned[0].Reason, "at most") {
		t.Errorf("nothing and three tells, then a fifth call: run %v, turned %v", run, turned)
	}
}
