// A stand-in pair of ears and a mouth for "she plans while you talk": a body
// on the spine's wire, under the dorsal lobe's names, with no organ. For each
// line of -script it says a person's words as they come, a word at a time
// (heard.partial, the words so far), that the turn is likely over at a pause
// where the words close a thought (heard.likely), then the final words
// (heard.words); its mouth holds a line's sound and releases or drops it
// (speak args.hold, args.release; hush args.held), as the dorsal lobe's; it
// "says" each line it is asked to speak by writing it to its standard error,
// which the runner puts in the flight's log. The next line is spoken once
// her answer's last line is said (args.last): on events.
//
// A line of the script:
//
//	words                  the guess holds: the final words are the words so far
//	words => more words    the person goes on after a closed thought: the final words add "more words" (changed)
//	! words                no partials, only the final words: a fresh answer, for comparison
//
// The pace of a person's speech is the one clock here, a stand-in for a
// person (a moment chosen: -word between words, -end from their last word
// to the ears' final, as the ears' silence before a final).
package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	dorsallobe "github.com/CharlesMod/bees/anatomy/dorsalLobe"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

// likely is the ears' word that a turn is likely over here (dorsalLobe's
// heard.likely, said where the words close a thought).
const likely = "heard.likely"

type mouth struct {
	last chan struct{}
	cut  chan struct{} // her line was cut off by the person (-cut)
	n    int           // her lines said so far (not held)
	at   int           // -cut: the line of hers the person cuts off (0: none)
	mu   sync.Mutex
	held map[string]string // a held line's call id: its words
}

func (m *mouth) Do(_ context.Context, call contracts.Call) contracts.Receipt {
	now := time.Now().Format("15:04:05.000")
	switch call.Act {
	case dorsallobe.Speak:
		w := fmt.Sprint(call.Args["words"])
		last := call.Args["last"] == true
		if call.Args["hold"] == true {
			m.mu.Lock()
			m.held[call.ID] = w
			m.mu.Unlock()
			fmt.Fprintf(os.Stderr, "MOUTH %s made and held %q as %s\n", now, w, call.ID)
			return contracts.Receipt{Said: fmt.Sprintf("held: 1 sentences made, not played; a speak with args.release %q plays it", call.ID)}
		}
		if rel, _ := call.Args["release"].(string); rel != "" {
			m.mu.Lock()
			hw, ok := m.held[rel]
			delete(m.held, rel)
			m.mu.Unlock()
			if !ok {
				return contracts.Receipt{Outcome: contracts.Refused, Refusal: &contracts.Refusal{Rule: "not-held", Why: rel + " is not held"}}
			}
			w = hw
		}
		m.mu.Lock()
		m.n++
		n := m.n
		m.mu.Unlock()
		if m.at > 0 && n == m.at && call.Reflex == "" {
			fmt.Fprintf(os.Stderr, "MOUTH %s cut off %q: the person speaks over her\n", now, w)
			select {
			case m.cut <- struct{}{}:
			default:
			}
			return contracts.Receipt{Outcome: contracts.Failed, Exit: 2, Said: "cut off by the spine after 0.40 s of sound: said 0 of 1 sentences, and part of " + strconv.Quote(w)}
		}
		fmt.Fprintf(os.Stderr, "MOUTH %s said %q%s\n", now, w, map[bool]string{true: " (her last line)"}[last])
		if last {
			select {
			case m.last <- struct{}{}:
			default:
			}
		}
		return contracts.Receipt{Said: "said " + w}
	case dorsallobe.Hush:
		if id, _ := call.Args["held"].(string); id != "" {
			m.mu.Lock()
			w := m.held[id]
			delete(m.held, id)
			m.mu.Unlock()
			fmt.Fprintf(os.Stderr, "MOUTH %s dropped held %q (%s), never played\n", now, w, id)
			return contracts.Receipt{Said: "dropped " + id}
		}
		return contracts.Receipt{Outcome: contracts.AlreadySo, Said: "nothing was being said"}
	}
	return contracts.Receipt{Outcome: contracts.Refused, Refusal: &contracts.Refusal{Rule: "not-mine", Why: call.Act + " is not the ears'"}}
}

func main() {
	script := flag.String("script", "", "a file of lines a person says, one a turn")
	word := flag.Duration("word", 300*time.Millisecond, "a person's pace: from one word to the next")
	end := flag.Duration("end", 250*time.Millisecond, "from the person's last word to the ears' final words")
	cutAt := flag.Int("cut", 0, "the line of hers (counted over the flight) the person cuts off by speaking the next script line over it (0: none)")
	likelyAt := flag.Duration("likely", 60*time.Millisecond, "from the last word of a closed thought to heard.likely (0: none)")
	flag.Parse()
	lobe := dorsallobe.New(dorsallobe.Config{Where: "kitchen"}, nil).Plug()
	p := contracts.Plug{Name: lobe.Name, Kind: "body", Where: "kitchen"}
	has := func(args []contracts.ArgDecl, name string) bool {
		for _, a := range args {
			if a.Name == name {
				return true
			}
		}
		return false
	}
	for _, d := range lobe.Does {
		// the lobe's hold and release, declared here if its build has them not yet
		switch d.Verb {
		case dorsallobe.Speak:
			for _, a := range []string{"hold", "release"} {
				if !has(d.Args, a) {
					d.Args = append(append([]contracts.ArgDecl(nil), d.Args...), contracts.ArgDecl{Name: a, Means: "stand-in: " + a + " a line's sound"})
				}
			}
		case dorsallobe.Hush:
			if !has(d.Args, "held") {
				d.Args = append(append([]contracts.ArgDecl(nil), d.Args...), contracts.ArgDecl{Name: "held", Means: "stand-in: a held call's id: drop its sound"})
			}
		}
		p.Does = append(p.Does, d)
	}
	sawLikely := false
	for _, s := range lobe.Senses {
		if s.Name == dorsallobe.Words || s.Name == dorsallobe.Partial || s.Name == likely {
			p.Senses = append(p.Senses, s)
			sawLikely = sawLikely || s.Name == likely
		}
	}
	if !sawLikely {
		p.Senses = append(p.Senses, contracts.SenseDecl{Name: likely, Kind: contracts.Happening})
	}
	m := &mouth{last: make(chan struct{}, 1), cut: make(chan struct{}, 1), held: map[string]string{}, at: *cutAt}
	ctx := context.Background()
	lb := spine.ServeLines(ctx, p, m, os.Stdin, os.Stdout, os.Stderr)
	ended := make(chan struct{})
	go func() {
		defer close(ended)
		f, err := os.Open(*script)
		if err != nil {
			fmt.Fprintln(os.Stderr, "ears: no script:", err)
			return
		}
		defer f.Close()
		say := func(name string, says map[string]any) {
			lb.Say(contracts.Reading{Name: name, Kind: contracts.Happening, Says: says, At: time.Now(),
				Known: contracts.Known{By: p.Name, How: contracts.Sensed}})
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			fresh := strings.HasPrefix(line, "!")
			line = strings.TrimSpace(strings.TrimPrefix(line, "!"))
			heard, more, _ := strings.Cut(line, "=>")
			heard, more = strings.TrimSpace(heard), strings.TrimSpace(more)
			final := strings.TrimSpace(heard + " " + more)
			ws := strings.Fields(heard)
			for i := range ws {
				time.Sleep(*word) // the person's pace (a stand-in's chosen moment)
				if !fresh {
					so := strings.Join(ws[:i+1], " ")
					fmt.Fprintf(os.Stderr, "EARS  %s so far %q\n", time.Now().Format("15:04:05.000"), so)
					say(dorsallobe.Partial, map[string]any{"words": so})
				}
			}
			if *likelyAt > 0 && !fresh {
				// a pause where the words close a thought: the ears say the turn is likely over
				time.Sleep(*likelyAt)
				fmt.Fprintf(os.Stderr, "EARS  %s likely over at %q\n", time.Now().Format("15:04:05.000"), heard)
				say(likely, map[string]any{"words": heard, "end_in_ms": (*end - *likelyAt).Milliseconds()})
			}
			so := heard
			for _, w := range strings.Fields(more) {
				time.Sleep(*word) // the person goes on
				so += " " + w
				if !fresh {
					fmt.Fprintf(os.Stderr, "EARS  %s so far %q\n", time.Now().Format("15:04:05.000"), so)
					say(dorsallobe.Partial, map[string]any{"words": so})
				}
			}
			time.Sleep(*end - *likelyAt) // the rest of the ears' silence before a final
			fmt.Fprintf(os.Stderr, "EARS  %s final %q\n", time.Now().Format("15:04:05.000"), final)
			say(dorsallobe.Words, map[string]any{"words": final})
			select {
			case <-m.last: // her answer is said
			case <-m.cut: // the person speaks over her: the next line is theirs, at once
			}
		}
		fmt.Fprintln(os.Stderr, "EARS  the person has ended: no one else speaks")
	}()
	select {
	case <-lb.Done:
	case <-ended:
	}
}
