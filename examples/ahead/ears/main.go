// A stand-in pair of ears and a mouth for "she plans while you talk": a body
// on the spine's wire, under the dorsal lobe's names, with no organ. For each
// line of -script it says a person's words as they come, a word at a time
// (heard.partial, the words so far), then the final words (heard.words); it
// "says" each line it is asked to speak by writing it to its standard error,
// which the runner puts in the flight's log. The next line is spoken once
// her answer's last line is said (args.last): on events.
//
// A line of the script:
//
//	words                  the guess holds: the final words are the words so far
//	words => more words    the final words add "more words", which the partials never heard (changed)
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
	"strings"
	"time"

	dorsallobe "github.com/CharlesMod/bees/anatomy/dorsalLobe"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
)

type mouth struct{ last chan struct{} }

func (m mouth) Do(_ context.Context, call contracts.Call) contracts.Receipt {
	switch call.Act {
	case dorsallobe.Speak:
		w := fmt.Sprint(call.Args["words"])
		last := call.Args["last"] == true
		fmt.Fprintf(os.Stderr, "MOUTH %s said %q%s\n", time.Now().Format("15:04:05.000"), w, map[bool]string{true: " (her last line)"}[last])
		if last {
			select {
			case m.last <- struct{}{}:
			default:
			}
		}
		return contracts.Receipt{Said: "said " + w}
	case dorsallobe.Hush:
		return contracts.Receipt{Outcome: contracts.AlreadySo, Said: "nothing was being said"}
	}
	return contracts.Receipt{Outcome: contracts.Refused, Refusal: &contracts.Refusal{Rule: "not-mine", Why: call.Act + " is not the ears'"}}
}

func main() {
	script := flag.String("script", "", "a file of lines a person says, one a turn")
	word := flag.Duration("word", 300*time.Millisecond, "a person's pace: from one word to the next")
	end := flag.Duration("end", 250*time.Millisecond, "from the person's last word to the ears' final words")
	flag.Parse()
	lobe := dorsallobe.New(dorsallobe.Config{Where: "kitchen"}, nil).Plug()
	p := contracts.Plug{Name: lobe.Name, Kind: "body", Where: "kitchen", Does: lobe.Does}
	for _, s := range lobe.Senses {
		if s.Name == dorsallobe.Words || s.Name == dorsallobe.Partial {
			p.Senses = append(p.Senses, s)
		}
	}
	m := mouth{last: make(chan struct{}, 1)}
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
			for range strings.Fields(more) {
				time.Sleep(*word) // words the partials never heard
			}
			time.Sleep(*end) // the ears' silence before a final
			fmt.Fprintf(os.Stderr, "EARS  %s final %q\n", time.Now().Format("15:04:05.000"), final)
			say(dorsallobe.Words, map[string]any{"words": final})
			<-m.last // her answer is said
		}
		fmt.Fprintln(os.Stderr, "EARS  the person has ended: no one else speaks")
	}()
	select {
	case <-lb.Done:
	case <-ended:
	}
}
