// Command askstandin is a stand-in for tend's ask, as a body on the spine's
// wire: it declares the act `ask` exactly as tend does (the same words, the
// bees she may send with what each one's wake card says, `bee` then `asked`),
// so her mind's kit holds the hand it would hold on a frame, and it answers a
// call at once without making a flight ("stand-in: no flight made"). It is for
// the long-think experiment (examples/ahead, ahead-act): which hand her draft
// reaches for first on the keeper's words so far, with no bee's time spent.
//
//	-body "askstandin -bees thinker,websearch,reviewer,clerk,music,undertaker -wakes BEES/queen/wakes"
package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"

	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

func main() {
	bees := flag.String("bees", "thinker,websearch,reviewer,clerk,music,undertaker", "the bees she may send")
	wakes := flag.String("wakes", "", "the queen's wakes folder (each bee's wake card says what she does)")
	flag.Parse()
	var names, says []string
	later := map[string]bool{}
	for _, b := range strings.Split(*bees, ",") {
		var card struct {
			Says    string `json:"says"`
			Answers string `json:"answers"`
		}
		raw, err := os.ReadFile(filepath.Join(*wakes, b+".json"))
		if err == nil {
			json.Unmarshal(raw, &card)
		}
		names = append(names, b)
		line := b + ": " + card.Says
		if card.Answers == "later" { // tend's own words for a bee that answers later (hive tend/ask.go)
			line += " (she answers later: her flight is sent at once and you are told when she is done)"
			later[b] = true
		}
		says = append(says, line)
	}
	decl := contracts.ActDecl{Verb: "ask", Realm: contracts.System, Reads: true, Effects: []string{"sends"},
		What: "send a bee that only reads on a short flight with one question, and hear her answer back now. The bees: " + strings.Join(says, "; "),
		Args: []contracts.ArgDecl{
			{Name: "bee", Means: "which bee", Need: true, Valid: names},
			{Name: "asked", Means: "the one question, in plain words, with the place or name it is about", Need: true},
		}}
	var n atomic.Int64
	hand := spine.HandFunc(func(ctx context.Context, c contracts.Call) contracts.Receipt {
		bee, _ := c.Args["bee"].(string)
		id := fmt.Sprintf("standin-%d", n.Add(1))
		fmt.Fprintf(os.Stderr, "ASKSTANDIN ask bee=%s asked=%q\n", bee, c.Args["asked"])
		if later[bee] { // as tend: the receipt "sent" the moment her flight is made, which ends his turn
			return contracts.Receipt{Outcome: contracts.Ran, Settled: contracts.ByReceipt,
				Said:  bee + " is sent (a stand-in: no flight was made)",
				Facts: map[string]any{"sent": true, "flight": id, "bee": bee, "room": "", "standin": true}}
		}
		return contracts.Receipt{Outcome: contracts.Ran, Settled: contracts.ByReceipt,
			Said:  bee + " answered (a stand-in: no flight was made, and her answer is not part of this test)",
			Facts: map[string]any{"flight": id, "bee": bee, "standin": true}}
	})
	p := contracts.Plug{Name: "tend-standin", Kind: "body", Does: []contracts.ActDecl{decl}}
	lb := spine.ServeLines(context.Background(), p, hand, os.Stdin, os.Stdout, os.Stderr)
	<-lb.Done
}
