package main

import (
	"github.com/CharlesMod/beekeeper/wire"
	"time"

	"bufio"
	"context"
	"fmt"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	"io"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/presence"

	"github.com/CharlesMod/beekeeper/keeper"
)

// converse runs her conversation role: a thread with a person, kept under
// her flight's folder. Each line of words (the -order words, or standard
// input, a line a turn) is one turn: memory records it as a person's words,
// recall finds what was said before by those words (RecallWords), and her
// reply is recorded as hers, said and unchecked. The thread is never closed,
// so the run ends resting (75) when the words end.
//
// A body that hears (its plug senses her persona arc's reading, heard.words)
// gives turns too: each such reading it says is a turn in the same thread,
// taken in the order it came beside the typed lines. Its reflexes have
// already had their chance on the spine as the body said it. The run ends
// once standard input and every body that hears have ended.
func converse(ctx context.Context, cv *keeper.Conversation, sp *spine.Spine, card *spine.Card, dir string, mem *mb.Memory, first string, in io.Reader, hq *hearing, look func() []string, onIdle func(), setOnDreamed func(func())) (int, error) {
	// Typed words are said through her spine first, as the reading her
	// card's arcs listen on (or typed.words, when she has none), so her
	// reflexes have their chance; only what no arc answers goes to her mind.
	heard, field := "typed.words", "words"
	if a := card.PersonaArcs; a != nil && a.On != "" {
		heard, field = a.On, a.Field
	}
	claimed, mouth, sayer := false, false, "keyboard"
	holds := false // her mouth makes a line's sound and keeps it (speak args.hold, args.release; hush args.held)
	for _, p := range sp.Plugged() {
		for _, x := range p.Senses {
			if x.Name == heard && !claimed {
				claimed, sayer = true, p.Name // said as the plug that hears it
			}
		}
		for _, d := range p.Does {
			mouth = mouth || d.Verb == "speak"
			if d.Verb == "speak" {
				for _, a := range d.Args {
					holds = holds || a.Name == "hold"
				}
			}
		}
	}
	// The keyboard says the typed words when nothing else hears them, and
	// keeper.acting, when her turn's first answer is an act, so a reflex
	// may say something while the act runs.
	senses := []contracts.SenseDecl{{Name: "keeper.acting", Kind: contracts.Happening}, {Name: "keeper.thinking", Kind: contracts.Happening}}
	if !claimed {
		senses = append(senses, contracts.SenseDecl{Name: heard, Kind: contracts.Happening})
	}
	if err := sp.Plug(contracts.Plug{Name: "keyboard", Kind: "lobe", Senses: senses}, nil); err != nil {
		return Fell, err
	}
	if !mouth {
		// No mouth plugged in: her speak is printed, and the run says so.
		fmt.Println("== no mouth is plugged in: what she speaks is printed")
		// It takes what dorsalLobe's mouth takes: a turn's last line
		// (args.last), a line held and released (args.hold, args.release),
		// and a held line dropped (hush args.held).
		var pmu sync.Mutex
		printedHeld := map[string]string{}
		if err := sp.Plug(contracts.Plug{Name: "printed mouth", Kind: "body", Does: []contracts.ActDecl{{Verb: "speak", Realm: contracts.World,
			What: "say words aloud (printed: no mouth plugged in)", Undo: "nothing to undo: words printed",
			Args: []contracts.ArgDecl{{Name: "words", Need: true},
				{Name: "last", Means: "true: the turn's last line"},
				{Name: "hold", Means: "true: make the line and keep it, saying nothing, until a speak names this call in args.release"},
				{Name: "release", Means: "a held call's id: say the line it made"}}},
			{Verb: "hush", Realm: contracts.World, What: "stop speaking (printed: nothing to stop), or drop a held line", Undo: "nothing to undo",
				Args: []contracts.ArgDecl{{Name: "held", Means: "a held call's id: drop its line, never said"}}}}},
			spine.HandFunc(func(_ context.Context, c contracts.Call) contracts.Receipt {
				if c.Act == "hush" {
					id, _ := c.Args["held"].(string)
					pmu.Lock()
					w, ok := printedHeld[id]
					delete(printedHeld, id)
					pmu.Unlock()
					if !ok {
						return contracts.Receipt{Outcome: contracts.AlreadySo, Said: "nothing was being said"}
					}
					fmt.Printf("DROPPED %q, held as %s, never said (printed)\n", w, id)
					return contracts.Receipt{Said: "dropped " + id}
				}
				by := "her mind"
				if c.From == contracts.Spine {
					by = "the reflex " + c.Reflex + ", with no mind"
				}
				w := fmt.Sprint(c.Args["words"])
				if c.Args["hold"] == true {
					pmu.Lock()
					printedHeld[c.ID] = w
					pmu.Unlock()
					fmt.Printf("HELD %q as %s, said when released (printed)\n", w, c.ID)
					return contracts.Receipt{Said: fmt.Sprintf("held: a speak with args.release %q says it", c.ID)}
				}
				if rel, _ := c.Args["release"].(string); rel != "" {
					pmu.Lock()
					hw, ok := printedHeld[rel]
					delete(printedHeld, rel)
					pmu.Unlock()
					if !ok {
						return contracts.Receipt{Outcome: contracts.Refused, Refusal: &contracts.Refusal{Rule: "not-held", Why: rel + " is not held"}}
					}
					w = hw
				}
				last := ""
				if c.Args["last"] == true {
					last = " (her last line)"
				}
				fmt.Printf("SPOKE %q, by %s%s (printed: no mouth plugged in)\n", w, by, last)
				return contracts.Receipt{Said: "printed"}
			})); err != nil {
			return Fell, err
		}
		holds = true
	}
	answeredByArc := func(words string) bool {
		sp.Told() // what the spine did before this turn is not this turn's
		r := contracts.Reading{Name: heard, Kind: contracts.Happening, At: time.Now(), Says: map[string]any{field: words},
			Known: contracts.Known{By: sayer, How: contracts.Told, Route: "typed:keeper"}}
		if _, err := sp.Say(ctx, r); err != nil {
			fmt.Println("      the spine did not take her words:", err)
			return false
		}
		answered := false
		told := sp.Told()
		for _, rc := range told {
			if rc.Call.From == contracts.Spine && rc.Call.Reflex != "" {
				fmt.Printf("ARC   %s, by code (%s)\n", rc.Call.Reflex, rc.Outcome)
				// An arc whose cue is the whole of the words (words_are) has
				// answered the turn; any other is a quick line said while her
				// mind answers.
				answered = answered || rc.Outcome == contracts.Ran && whole(card, rc.Call.Reflex)
			}
		}
		return answered
	}
	// A body's reading has been said to the spine already, so its arcs are
	// not asked again: an arc whose cue is the whole of the words and holds
	// for this reading has answered the turn.
	answeredOnSpine := func(r contracts.Reading) bool {
		for _, x := range card.Reflexes {
			if x.On != r.Name || (x.Key != "" && x.Key != r.Key) || !whole(card, x.Name) {
				continue
			}
			holds := true
			for _, c := range x.When {
				h, k := contracts.Holds(r, c.Field, c.Op, c.Value)
				holds = holds && h && k
			}
			if holds {
				fmt.Printf("ARC   %s, by code (on the spine as the body said it)\n", x.Name)
				return true
			}
		}
		return false
	}
	// speak says one line of her reply; last marks a turn's last line
	// (args.last: true), so the room knows her answer is whole.
	// micAt and micPos tie the room's microphone to the clock: a heard
	// reading's time and where the microphone stream stood (sound_s), so a
	// speak receipt's first_sound_at (the speaker's own clock) is said as a
	// place on the microphone, beside the person's speech.
	var micMu sync.Mutex
	var micAt time.Time
	var micPos float64
	speakWith := func(id, reply, asked string, last bool, more map[string]any) (rc contracts.Receipt) {
		defer func() {
			at, _ := rc.Facts["first_sound_at"].(string)
			t, err := time.Parse(time.RFC3339Nano, at)
			if err != nil {
				return
			}
			micMu.Lock()
			a, p := micAt, micPos
			micMu.Unlock()
			if !a.IsZero() {
				fmt.Printf("      SOUND %q first played at %.3f s on the microphone (first_sound_at; words to played %v ms)\n", reply, p+t.Sub(a).Seconds(), rc.Facts["words_to_played_ms"])
			}
		}()
		args := map[string]any{"words": reply}
		if last {
			args["last"] = true
		}
		src := map[string]string{"words": "model"}
		for k, v := range more {
			args[k] = v
			src[k] = "code" // a held line's id, a hold: the runner's own
		}
		if id == "" {
			id = fmt.Sprintf("say-%d", time.Now().UnixNano())
		}
		rc = sp.Act(ctx, contracts.Call{ID: id, Act: "speak", Realm: contracts.World,
			From: contracts.Mind, Asked: asked, Why: "her reply", Args: args, Sources: src})
		if rc.Outcome != contracts.Ran {
			fmt.Printf("      her reply did not pass her gate: %s %s\n", rc.Outcome, rc.Said)
		}
		return rc
	}
	// Her answer begun ahead, on the person's words so far (a body's
	// heard.partial): what it has made ready, said once her answer stands.
	// Her mouth today takes only whole lines to say at once, so what is
	// ready is the words, not yet their sound (dorsalLobe's to make ready).
	//
	// Where her mouth holds (dorsalLobe's speak args.hold), her first clause
	// is made into sound at once and kept unplayed: on "confirmed" it is
	// played by a speak with args.release (its hold's call id), and on
	// "replaced", "changed" or "dropped" it is dropped by a hush with
	// args.held. The hold is asked off the stream (its sound takes a while
	// to make), and the release or hush waits for its receipt.
	var rmu sync.Mutex
	var ready []string
	var hold *heldLine  // the first clause's sound, held by her mouth
	var whole bool      // the answer begun ahead has ended
	var begun time.Time // when the answer now ahead was begun
	sounded := true     // its first clause is to be made into sound and held
	nholds := 0
	// startHold makes her first clause into sound, held (rmu held).
	startHold := func(t string) {
		if !holds || hold != nil {
			return
		}
		nholds++
		h := &heldLine{id: fmt.Sprintf("ahead-%d-%d", time.Now().UnixNano(), nholds), words: t, done: make(chan struct{})}
		hold = h
		go func() {
			defer close(h.done)
			rc := speakWith(h.id, t, "", false, map[string]any{"hold": true})
			h.ok = rc.Outcome == contracts.Ran
			fmt.Printf("      HELD by her mouth (%s): %s\n", h.id, rc.Said)
		}()
	}
	aheadOut := func(kind, text string) {
		rmu.Lock()
		defer rmu.Unlock()
		since := time.Since(begun).Round(time.Millisecond)
		switch kind {
		case "ahead":
			if t := strings.TrimSpace(text); t != "" {
				if len(ready) == 0 {
					fmt.Printf("      AHEAD her first clause is ready, %s after it was begun: %q\n", since, t)
					if sounded {
						startHold(t)
					}
				} else {
					fmt.Printf("      AHEAD and next, at %s: %q\n", since, t)
				}
				ready = append(ready, t)
			}
		case "ahead-act":
			fmt.Printf("      AHEAD-ACT %s at %s (on the words so far; binding once confirmed)\n", text, since)
		case "ahead-end":
			whole = true
			fmt.Printf("      AHEAD whole at %s: %s\n", since, text)
		case "replaced", "changed", "dropped":
			fmt.Printf("      %s: the answer begun on %q (%d ready pieces void)\n", strings.ToUpper(kind), text, len(ready))
			ready, whole = nil, false
			if h := hold; h != nil {
				hold = nil
				go func() {
					<-h.done
					if h.ok {
						rc := sp.Act(ctx, contracts.Call{ID: fmt.Sprintf("hush-%s", h.id), Act: "hush", Realm: contracts.World,
							From: contracts.Mind, Why: "the words her held line answered have changed", Args: map[string]any{"held": h.id},
							Sources: map[string]string{"held": "code"}})
						fmt.Printf("      HUSHED her held line %s: %s %s\n", h.id, rc.Outcome, rc.Said)
					}
				}()
			}
		}
	}
	m := &talkMemory{mem: mem, speaker: cv.Speaker}
	if m.speaker == "" {
		m.speaker = "keeper"
	}
	base := cv.Memory
	m.base = base
	cv.Memory = m
	if err := cv.Open(filepath.Join(dir, "thread")); err != nil {
		return Fell, fmt.Errorf("her thread: %w", err)
	}
	defer cv.Close()

	// Presence turn gate: address gating, deterministic follow-up threading,
	// zero-model instant verbs, verbatim keeper self-facts, portraits, hybrid
	// recall, and event-triggered intentions.
	scene, err := presence.OpenScene(filepath.Join(dir, "scene.jsonl"))
	if err != nil {
		scene = presence.NewMemoryScene()
	} else {
		defer scene.Close()
	}
	assistantName := strings.SplitN(cv.Name, "/", 2)[0]
	if cv.Card != nil && strings.TrimSpace(cv.Card.Name) != "" {
		assistantName = cv.Card.Name
	}
	instantTable := presence.NewInstantTable(presence.InstantDeps{
		Timers: presence.NewMemoryTimerStore(nil),
		Lists:  presence.NewMemoryListStore(),
	})
	turnGate := keeper.NewTurnGate(keeper.TurnGateConfig{
		AssistantName: assistantName,
		Wake:          cv.Wake,
		Gate:          presence.NewAddressGate(),
		Scene:         scene,
		Instant:       instantTable,
		Mem:           mem,
	})
	if setOnDreamed != nil {
		setOnDreamed(turnGate.InvalidatePortraits)
	}
	const maxTrackedEntityPortraits = 64
	lastWho := ""
	speakerGrade := "keeper"
	speakerKnown := true
	lastKeeperPortrait := ""
	lastEntityPortraits := map[string]string{}
	var entityPortraitOrder []string
	staleAhead := false
	tellEntityPortrait := func(name, portrait string) bool {
		if portrait == "" {
			return false
		}
		key := strings.ToLower(strings.TrimSpace(name))
		if key == "" {
			return false
		}
		if prev, ok := lastEntityPortraits[key]; ok && prev == portrait {
			return false
		}
		if _, existed := lastEntityPortraits[key]; !existed {
			if len(lastEntityPortraits) >= maxTrackedEntityPortraits && len(entityPortraitOrder) > 0 {
				evict := entityPortraitOrder[0]
				entityPortraitOrder = entityPortraitOrder[1:]
				delete(lastEntityPortraits, evict)
			}
			entityPortraitOrder = append(entityPortraitOrder, key)
		}
		lastEntityPortraits[key] = portrait
		cv.Tell("[beeKeeper: portrait " + name + "]\n" + portrait)
		return true
	}
	noteWho := func(who, grade, room, words string, at time.Time) {
		who = strings.TrimSpace(who)
		if who == "" {
			return
		}
		m.speaker = who
		if grade != "" {
			speakerGrade = grade
		} else if !strings.EqualFold(who, "keeper") {
			speakerGrade = "known"
		}
		speakerKnown = !strings.EqualFold(speakerGrade, "unknown")
		if who != lastWho {
			lastWho = who
			items := mem.RecallWho(who)
			var lines []string
			for _, it := range items {
				lines = append(lines, fmt.Sprintf("- [%s] %s", it.Kind, it.Text))
			}
			told := false
			if len(lines) > 0 {
				cv.Tell(fmt.Sprintf("[beeKeeper: who %s]\n%s", who, strings.Join(lines, "\n")))
				told = true
			}
			if !strings.EqualFold(who, mb.SourceKeeper) {
				if ep := mem.BuildPortrait(who); len(ep.Lines) > 0 {
					if tellEntityPortrait(who, mb.FormatPortrait(ep)) {
						told = true
					}
				}
			}
			fmt.Printf("WHO   identified %s (%d recalled)\n", who, len(items))
			if fired := turnGate.FireEvent(mb.IntentionEvent{
				Name:    "seen.who",
				At:      at,
				Summary: who,
				Fields:  map[string]string{"who": who, "room": room},
			}); len(fired) > 0 {
				var fl []string
				for _, f := range fired {
					fl = append(fl, fmt.Sprintf("- [intention %s] %s", f.Intention.ID, f.Intention.Text))
				}
				cv.Tell("[beeKeeper: intentions]\n" + strings.Join(fl, "\n"))
				told = true
			}
			if told {
				if _, on := cv.Aheading(); on {
					staleAhead = true
				}
			}
		}
		if strings.TrimSpace(words) != "" {
			_, _ = mem.RecordAbout(mb.ByPerson, "words", words, []string{who})
		}
	}

	seen := "" // the picture last laid
	// turn is one turn: the words, whether an arc has answered them, and the
	// door her reply names: typed:keeper for typed words; none for words a
	// body heard, as her reply is her own words to whoever is in the room
	// (a door that is not the owner's would hold every reply for his
	// fingerprint). What she does on the world for them still meets her gate.
	turn := func(words string, answered bool, asked string, voice bool, meta turnMeta) error {
		if answered {
			cv.Drop() // a reflex answered: nothing begun ahead is said
			// A reflex answered; her mind is not asked. The words are still
			// the person's, kept as such.
			mem.RecordAbout(mb.ByPerson, "words", words, []string{m.speaker})
			return nil
		}
		// Run strict AIcore presence gate before invoking the mind.
		pt := turnGate.HandleTurn(ctx, keeper.TurnInput{
			Words:     words,
			Speaker:   m.speaker,
			Grade:     meta.grade,
			Known:     meta.known,
			Wake:      meta.wake,
			Room:      meta.room,
			TVCadence: meta.tvCadence,
			At:        time.Now(),
		})
		if pt.Silent {
			cv.Drop()
			fmt.Printf("GATE  silent (%s: %s)\n", pt.Address.Addressed, pt.Address.Reason)
			return nil
		}
		if pt.Handled {
			cv.Drop()
			_, _ = mem.RecordAbout(mb.ByPerson, "words", words, []string{m.speaker})
			if pt.Reply != "" {
				speakWith("", pt.Reply, asked, true, nil)
				_, _ = mem.Record(mb.ByMind, "said", pt.Reply)
			}
			for _, f := range pt.FiredIntentions {
				cv.Tell(fmt.Sprintf("[beeKeeper: intentions] %s", f.Intention.Text))
			}
			return nil
		}
		toldCtx := staleAhead
		staleAhead = false
		if pt.KeeperPortrait != "" && pt.KeeperPortrait != lastKeeperPortrait {
			lastKeeperPortrait = pt.KeeperPortrait
			cv.Tell("[beeKeeper: portrait]\n" + pt.KeeperPortrait)
			toldCtx = true
		}
		if len(pt.EntityPortraits) > 0 {
			names := make([]string, 0, len(pt.EntityPortraits))
			for k := range pt.EntityPortraits {
				names = append(names, k)
			}
			sort.Strings(names)
			for _, name := range names {
				if tellEntityPortrait(name, pt.EntityPortraits[name]) {
					toldCtx = true
				}
			}
		}
		if pt.HybridRecall.Found && len(pt.HybridRecall.Hits) > 0 {
			var lines []string
			for _, h := range pt.HybridRecall.Hits {
				lines = append(lines, fmt.Sprintf("- [%s %s, source: %s] %s", h.Kind, h.ID, h.Source, h.Text))
			}
			cv.Tell("[beeKeeper: recall]\n" + strings.Join(lines, "\n"))
			toldCtx = true
		}
		if len(pt.FiredIntentions) > 0 {
			var lines []string
			for _, f := range pt.FiredIntentions {
				lines = append(lines, fmt.Sprintf("- [intention %s, triggered by %s] %s", f.Intention.ID, f.Event.Name, f.Intention.Text))
			}
			cv.Tell("[beeKeeper: intentions]\n" + strings.Join(lines, "\n"))
			toldCtx = true
		}
		// What her senses show now: the board's picture, laid when it has
		// changed since her last turn (her window keeps what was laid).
		if pic := strings.Join(look(), "\n- "); pic != seen {
			seen = pic
			if pic == "" {
				cv.Tell("[beeKeeper] What her senses show now: nothing.")
			} else {
				cv.Tell("[beeKeeper] What your eyes and ears tell you now, read just now from the house (answer from these when asked about it):\n- " + pic)
			}
			toldCtx = true
			for _, l := range strings.Split(pic, "\n- ") {
				fmt.Printf("      SEES  %s\n", nonEmptyLine(l, "nothing"))
			}
		}
		// If speculative Ahead ran before new turn context (portraits, recall,
		// intentions, or SEES) was queued, drop the stale Ahead so context is
		// included on this turn rather than lagging by one turn.
		if voice && toldCtx {
			if _, on := cv.Aheading(); on {
				cv.Drop()
			}
		}
		windowOnce = true // -window: the window of each turn's first call
		held := ""        // her newest sentence, spoken when the next comes or the turn ends
		// A person who cuts in ends her answer: once her mouth says a line
		// was cut off, the rest of it is not said (nor any line held for
		// it), her mind's answer is stopped, and the person's words are
		// the next turn.
		tctx, tcancel := context.WithCancel(ctx)
		defer tcancel()
		cutOff := false
		var cutMu sync.Mutex
		cutBy := func(rc contracts.Receipt) {
			if rc.Outcome != contracts.Failed || !(strings.Contains(rc.Said, "cut off") || rc.Facts["cut_by"] != nil) {
				return
			}
			cutMu.Lock()
			cutOff = true
			cutMu.Unlock()
			fmt.Printf("      CUT OFF: %s; the rest of her answer is dropped, and the person's words come next\n", rc.Said)
			tcancel()
			rmu.Lock()
			h := hold
			hold, ready = nil, nil
			rmu.Unlock()
			if h != nil {
				<-h.done
				if h.ok {
					sp.Act(ctx, contracts.Call{ID: "hush-" + h.id, Act: "hush", Realm: contracts.World, From: contracts.Mind,
						Why: "she was cut off", Args: map[string]any{"held": h.id}, Sources: map[string]string{"held": "code"}})
				}
			}
		}
		isCut := func() bool { cutMu.Lock(); defer cutMu.Unlock(); return cutOff }
		line := func(t string, last bool) {
			if isCut() {
				fmt.Printf("      NOT SAID (she was cut off): %q\n", t)
				return
			}
			cutBy(speakWith("", t, asked, last, nil))
		}
		ended, first := time.Now(), true
		said := func(how string) {
			if first {
				first = false
				fmt.Printf("      FIRST WORDS %s after the ears' final words (%s)\n", time.Since(ended).Round(time.Millisecond), how)
			}
		}
		var out keeper.Out
		out = func(kind, text string) {
			if kind == "confirmed" {
				// Her answer begun ahead stands: what it made ready is said
				// now, as her first lines, and the rest follows as it comes.
				rmu.Lock()
				r, h, w := ready, hold, whole
				ready, hold, whole = nil, nil, false
				rmu.Unlock()
				fmt.Printf("      CONFIRMED: the answer begun ahead stands (%d pieces ready)\n", len(r))
				if h != nil && len(r) > 0 {
					<-h.done // its sound is made (most often long since)
					if h.ok {
						// Played at once: her first line, its sound made while
						// the person talked. Her last line when it is all her
						// answer and the answer has ended.
						said("its sound made ahead, released")
						rc := speakWith("", h.words, asked, w && len(r) == 1, map[string]any{"release": h.id})
						cutBy(rc)
						fmt.Printf("      RELEASED her held line %s: %s %s\n", h.id, rc.Outcome, strings.SplitN(rc.Said, "\n", 2)[0])
						if rc.Outcome != contracts.Ran && !isCut() {
							r[0] = h.words // not played: her words are said as any line
						} else {
							r = r[1:]
						}
					}
				}
				for _, t := range r {
					said("made ready ahead")
					out("text", t)
				}
				return
			}
			if kind == "changed" {
				aheadOut(kind, text)
				return
			}
			if kind == "text" && strings.TrimSpace(text) != "" {
				said("came after the last word")
			}
			if kind == "thinking" {
				// her mind is first asked this turn: a filler reflex may answer it
				sp.Say(ctx, contracts.Reading{Name: "keeper.thinking", Kind: contracts.Happening, At: time.Now(),
					Says: map[string]any{"thread": text}, Known: contracts.Known{By: "keyboard", How: contracts.Told}})
				fmt.Printf("      keeper.thinking: %s\n", text)
				return
			}
			if kind == "acting" {
				sp.Say(ctx, contracts.Reading{Name: "keeper.acting", Kind: contracts.Happening, At: time.Now(),
					Says: map[string]any{"act": text}, Known: contracts.Known{By: "keyboard", How: contracts.Told}})
				fmt.Printf("      keeper.acting: her first answer is the act %s\n", text)
				return
			}
			if kind == "text" {
				// Her words are spoken a sentence at a time as her mind
				// makes them (a voice cannot take half a word), each
				// through her gate and her mouth like any act (keeper tells
				// memory the whole reply was said).
				// One sentence is held back until the next comes, so the
				// turn's last line is known when it is spoken.
				if t := strings.TrimSpace(text); t != "" {
					if held != "" {
						line(held, false)
					}
					held = t
				}
				return
			}
			fmt.Printf("      [%s] %s\n", kind, text)
		}
		var reply string
		var err error
		if voice {
			reply, _, err = cv.Final(tctx, words, out)
		} else {
			reply, err = cv.Say(tctx, words, out)
		}
		if held != "" {
			// The turn's last line, unless her own speak call answered the
			// turn after it (then that call was her last line).
			line(held, strings.HasSuffix(strings.TrimSpace(reply), held))
		}
		return err
	}
	typed := func(words string) error {
		hq.notifySpeech()
		fmt.Printf("\nHEARD %s: %s\n", m.speaker, words)
		return turn(words, answeredByArc(words), "typed:keeper", false, turnMeta{
			grade: "keeper",
			known: true,
			wake:  true,
		})
	}
	if first != "" {
		if err := typed(first); err != nil {
			return Fell, err
		}
		fmt.Printf("\n== RESTS (%d): the words have ended; her thread is never closed, and the next words rouse her\n", Rests)
		return Rests, nil
	}
	lines := make(chan string)
	go func() {
		sc := bufio.NewScanner(in)
		for sc.Scan() {
			lines <- sc.Text()
		}
		close(lines)
	}()
	sawLikely := false // her ears say when a turn is likely over (heard.likely)
	for ctx.Err() == nil {
		got, open := hq.take()
		for _, r := range got {
			if r.Name == "seen.who" || r.Name == "heard.who" || r.Name == "heard.voice" {
				who := readingString(r, "who", "person", "name")
				if who == "" {
					who = r.Key
				}
				noteWho(who, readingString(r, "grade"), readingString(r, "room"), readingString(r, "words"), r.At)
				continue
			}
			if p, ok := r.Says["sound_s"].(float64); ok {
				micMu.Lock()
				micAt, micPos = r.At, p
				micMu.Unlock()
			}
			words := strings.TrimSpace(fmt.Sprint(r.Says[field]))
			if words == "" {
				continue
			}
			if r.Name != heard && !aheadOn {
				continue // -ahead=false: her answer waits for the final words
			}
			if r.Name != heard {
				if turnGate.Gate().IsClosed() {
					continue
				}
				if tv, _ := r.Says["tv_cadence"].(bool); tv {
					continue
				}
				// The person's words so far. Each partial begins her answer
				// ahead, or begins it again when the words have grown (cheap:
				// the old call cancelled, the slot's cache kept). Where the
				// ears say a turn is likely over (heard.likely: a pause where
				// the words close a thought), that begins it too, and only an
				// answer begun there has its first clause made into sound;
				// with no such word from the ears, every one does.
				likely := strings.HasSuffix(r.Name, ".likely")
				if likely && !sawLikely {
					sawLikely = true
					fmt.Println("      (her ears say when a turn is likely over: only an answer begun there has its first clause made into sound)")
				}
				if likely {
					fmt.Printf("\nLIKELY the turn ends (in %v ms, the ears say): %s\n", r.Says["end_in_ms"], words)
				}
				if prev, on := cv.Aheading(); on && keeper.SameWords(prev, words) || answeredOnSpine(r) {
					if likely && on {
						// begun already on these very words: its first clause
						// is made into sound now, if it has come
						rmu.Lock()
						sounded = true
						if len(ready) > 0 {
							startHold(ready[0])
						}
						rmu.Unlock()
					}
					continue
				}
				if !likely && sawLikely {
					// A partial still begins her answer (or begins it again
					// once the person has gone on past its words), which keeps
					// her slot's cache on the words so far, so the likely end
					// reads only what is new; but no sound is made for it.
					if prev, on := cv.Aheading(); on && keeper.Within(words, prev) {
						continue // a partial behind the words her answer was begun on
					}
				}
				_, again := cv.Aheading()
				t := time.Now()
				rmu.Lock()
				begun = t
				sounded = likely || !sawLikely // its first clause made into sound: begun where the turn is likely over
				rmu.Unlock()
				cv.Ahead(ctx, words, aheadOut)
				how := "begun"
				if again {
					how = "begun again (the old call cancelled, its slot's cache kept)"
				}
				fmt.Printf("\nHEARING %s so far: %s (%s, by %s): her answer %s in %s\n", m.speaker, words, r.Name, r.Known.By, how, time.Since(t).Round(time.Microsecond))
				continue
			}
			if who := readingString(r, "who", "person"); who != "" {
				noteWho(who, readingString(r, "grade"), readingString(r, "room"), "", r.At)
			}
			fmt.Printf("\nHEARD %s: %s (%s, by %s)\n", m.speaker, words, r.Name, r.Known.By)
			if err := turn(words, answeredOnSpine(r), "", true, readingTurnMeta(r, speakerGrade, speakerKnown)); err != nil {
				return Fell, err
			}
		}
		if len(got) > 0 {
			continue
		}
		if lines == nil && !open {
			break // standard input and every body that hears have ended
		}
		if onIdle != nil {
			onIdle()
		}
		select {
		case w, ok := <-lines:
			if !ok {
				lines = nil
				if open {
					fmt.Println("\n== her standard input has ended; a body still hears")
				}
				continue
			}
			if w = strings.TrimSpace(w); w != "" {
				if err := typed(w); err != nil {
					return Fell, err
				}
			}
		case <-hq.wake:
		case <-ctx.Done():
		}
	}
	cv.Drop() // words begun and never finished: nothing of them is said
	fmt.Printf("\n== RESTS (%d): the words have ended; her thread is never closed, and the next words rouse her\n", Rests)
	return Rests, nil
}

// aheadOn is -ahead: her answer begun on the person's words so far.
var aheadOn = true

// hearing carries what her bodies hear to her conversation: each reading of
// her persona arc's name a body says (pushed by its line's tap), and how many
// bodies that hear still have their stream open. wake is poked on each.
type hearing struct {
	mu     sync.Mutex
	heard  []contracts.Reading
	open   int
	wake   chan struct{}
	onPush func()
}

func newHearing() *hearing { return &hearing{wake: make(chan struct{}, 1)} }

func (h *hearing) poke() {
	select {
	case h.wake <- struct{}{}:
	default:
	}
}

func (h *hearing) setOnPush(fn func()) {
	h.mu.Lock()
	h.onPush = fn
	h.mu.Unlock()
}

func (h *hearing) notifySpeech() {
	h.mu.Lock()
	cb := h.onPush
	h.mu.Unlock()
	if cb != nil {
		cb()
	}
}

func (h *hearing) push(r contracts.Reading, speech bool) {
	h.mu.Lock()
	h.heard = append(h.heard, r)
	var cb func()
	if speech {
		cb = h.onPush
	}
	h.mu.Unlock()
	if cb != nil {
		cb()
	}
	h.poke()
}

type turnMeta struct {
	grade     string
	known     bool
	wake      bool
	room      string
	tvCadence bool
}

func readingString(r contracts.Reading, keys ...string) string {
	for _, k := range keys {
		if v, ok := r.Says[k].(string); ok && strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}

func readingTurnMeta(r contracts.Reading, defaultGrade string, defaultKnown bool) turnMeta {
	meta := turnMeta{
		grade: defaultGrade,
		known: defaultKnown,
		wake:  true,
		room:  readingString(r, "room"),
	}
	if g := readingString(r, "grade"); g != "" {
		meta.grade = g
		meta.known = !strings.EqualFold(g, "unknown")
	}
	if tv, ok := r.Says["tv_cadence"].(bool); ok {
		meta.tvCadence = tv
		if tv {
			meta.wake = false
		}
	}
	if w, ok := r.Says["wake"].(bool); ok {
		meta.wake = w
	}
	return meta
}

// opened counts a body that hears in (1) or out (-1).
func (h *hearing) opened(n int) {
	h.mu.Lock()
	h.open += n
	h.mu.Unlock()
	h.poke()
}

// take gives what was heard since the last take, and whether a body that
// hears is still open.
func (h *hearing) take() ([]contracts.Reading, bool) {
	h.mu.Lock()
	defer h.mu.Unlock()
	out := h.heard
	h.heard = nil
	return out, h.open > 0
}

// talkMemory is memory for a conversation: a person's words are recorded
// about who said them, and recall adds what the record holds that the
// person's latest words find (RecallWords), worded for her window.
type talkMemory struct {
	mem     *mb.Memory
	base    keeper.Memory
	speaker string
	last    string
	lastAt  int // the record's line of the words just heard, never recalled to themselves
}

func (m *talkMemory) Heard(words string) error {
	m.last = words
	seq, err := m.mem.RecordAbout(mb.ByPerson, "words", words, []string{m.speaker})
	m.lastAt = seq
	return err
}

// Said keeps her reply, recalled later as said (keeper.Sayer).
func (m *talkMemory) Said(words string) error {
	_, err := m.mem.Record(mb.ByMind, "said", words)
	return err
}

func (m *talkMemory) Note(text string, s []keeper.Field) (string, error) {
	return m.base.Note(text, s)
}

func (m *talkMemory) Recall(s []keeper.Field, objective string) []keeper.Recalled {
	out := m.base.Recall(s, objective)
	if m.last == "" {
		return out
	}
	for _, it := range m.mem.RecallWords(m.last) {
		if it.Pointer != nil && it.Pointer.Event == m.lastAt {
			continue // the words just said, not something said before
		}
		r := wire.Recalled(it) // keeper words words and said as their own kinds
		out = append(out, r)
	}
	return out
}

// whole says whether a reflex's cue is the whole of what was said: every
// condition on it is words_are.
func whole(card *spine.Card, name string) bool {
	for _, x := range card.Reflexes {
		if x.Name != name || len(x.When) == 0 {
			continue
		}
		for _, w := range x.When {
			if w.Op != "words_are" {
				return false
			}
		}
		return true
	}
	return false
}

func nonEmptyLine(s, none string) string {
	if strings.TrimSpace(s) == "" {
		return none
	}
	return s
}

// heldLine is her first clause's sound, held by her mouth until her answer
// stands: its hold's call id, its words, and the hold's receipt.
type heldLine struct {
	id, words string
	done      chan struct{}
	ok        bool
}
