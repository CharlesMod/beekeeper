// Command conversation shows beeKeeper's conversation role against the
// scripted stand-in engine: several turns, a tool call through the spine's
// gate to a real starter-kit hand, a claim held for its receipt, a false
// claim marked, a reply stopped part-way, enough turns to force a
// compaction (the window printed in outline before and after), then a
// restart, and the thread carries on. Run it and read it:
//
//	go run ./examples/conversation
//	go run ./examples/conversation -queen DIR   # the queen's card from another folder
//
// Last, a character card: the queen's own (persona.json, Rocky) laid in
// the window, answering a greeting in his manner; the same card in a tight
// window, to show what is cut first; and a plain v2 card, as a game's
// character would bring one.
//
// It asserts nothing.
package main

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"flag"
	"fmt"
	"hash/crc32"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"time"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/spine"

	"github.com/CharlesMod/beekeeper/engine"
	"github.com/CharlesMod/beekeeper/keeper"
	standin "github.com/CharlesMod/beekeeper/standin/engine"
	"github.com/CharlesMod/beekeeper/wire"
)

func must(err error) {
	if err != nil {
		fmt.Println("error:", err)
		os.Exit(1)
	}
}

var (
	dir, work string
	calls     []keeper.CallReport
	reports   []string // this turn's call numbers, printed after it
)

func j(v any) string { b, _ := json.Marshal(v); return string(b) }

// summary answers a compaction request, on the same prefix, with the shape.
func summary(q engine.Request) (standin.Step, bool) {
	last := q.Messages[len(q.Messages)-1].Content
	if !strings.HasPrefix(last, "[beeKeeper: compaction]") {
		return standin.Step{}, false
	}
	return standin.Step{Say: j(keeper.Summary{
		Intent:    "Ada keeps garden notes in notes.txt and wants them kept up to date.",
		Decisions: "Herbs are watered on Fridays (Ada's word); the line was added to notes.txt.",
		Tried:     "A long story about the garden was started and stopped by Ada: she did not want it.",
		Open:      "Whether the build passes: the log was read, and nobody has run the tests.",
		Person:    "Short answers."})}, true
}

func open(eng engine.Engine, mem *mb.Memory) *keeper.Conversation {
	// The card lists the one folder the hands may reach: the garden.
	card, err := wire.Card("chat", "held", []string{work})
	must(err)
	sp := spine.New(card, nil, nil)
	must(wire.PlugHands(sp, filepath.Join(dir, "keep"), work))
	mind := &keeper.Mind{Engine: eng,
		OnCall: func(r keeper.CallReport) { calls = append(calls, r); reports = append(reports, r.String()) },
		OnAway: func(a *engine.Away) { fmt.Println("       [fact]", a.Error()) }}
	s := keeper.Defaults()
	s.ReplyTokens, s.ClipBytes, s.PreviewBytes, s.Low, s.TailShare = 512, 1500, 700, 0.5, 0.25
	c := &keeper.Conversation{Mind: mind, Hands: wire.Gate{Spine: sp}, Memory: wire.Memory{Mem: mem},
		Acts: wire.SystemActs(), Settings: s, Name: "ada",
		Situation: []keeper.Field{{Name: "world", Value: "chat"}, {Name: "person", Value: "ada"}}}
	// What stands now, as a host would keep it: a tea timer set before the
	// second turn and rung before the fourth. It is laid only when it
	// changes.
	c.Standing = func() []string { return standing }
	must(c.Open(filepath.Join(dir, "thread")))
	return c
}

var standing, standingLaid []string

// turn is one person's turn; stopAfter > 0 stops the reply on the
// person's word once that many sentences of it have been seen (an event,
// not a clock). If the turn compacts the window, the window is printed in
// outline before and after.
func turn(c *keeper.Conversation, words string, stopAfter int) {
	fmt.Printf("\nperson> %s\n", words)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	seen := 0
	before := c.Outline()
	compacted := false
	reports = nil
	open := false
	_, err := c.Say(ctx, words, func(kind, text string) {
		if kind == "thinking" {
			return // her mind is asked: a reflex's edge, nothing to print
		}
		if kind == "text" {
			if !open {
				fmt.Print("   bee> ")
				open = true
			}
			fmt.Print(text)
			if seen++; stopAfter > 0 && seen == stopAfter {
				fmt.Print(" <the person says stop>")
				cancel()
			}
			return
		}
		if strings.Contains(text, "compaction:") {
			compacted = true
		}
		if open {
			fmt.Println()
			open = false
		}
		fmt.Printf("   %s\n", text)
	})
	if open {
		fmt.Println()
	}
	must(err)
	for _, r := range reports {
		fmt.Println("      ", r)
	}
	if compacted {
		fmt.Println("\n=== this turn compacted the window. Before, in outline ===")
		fmt.Print(before)
		fmt.Println("=== after, in outline ===")
		fmt.Print(c.Outline())
	}
}

func main() {
	home, _ := os.UserHomeDir()
	queen := flag.String("queen", filepath.Join(home, "bees", "queen"), "the queen's folder, with her persona.json")
	flag.Parse()
	var err error
	dir, err = os.MkdirTemp("", "beekeeper-conversation-")
	must(err)
	work = filepath.Join(dir, "garden")
	must(os.MkdirAll(work, 0o755))
	notes := filepath.Join(work, "notes.txt")
	must(os.WriteFile(notes, []byte("tomatoes: water daily\nroses: water twice a week\n"), 0o644))
	var log strings.Builder
	for i := 1; i <= 120; i++ {
		fmt.Fprintf(&log, "step %03d: compiling module garden/bed%02d ... ok\n", i, i%9)
		if i == 77 {
			log.WriteString("garden/bed05/water.go:41: error: undefined: rainfall\n")
		}
	}
	log.WriteString("build: 1 error\n")
	buildLog := filepath.Join(work, "build.log")
	must(os.WriteFile(buildLog, []byte(log.String()), 0o644))

	// Memory, with one fact the person told on an earlier day.
	mem, err := mb.Open(filepath.Join(dir, "memory"), mb.Options{})
	must(err)
	ev, err := mem.Record(mb.ByPerson, "said", "I'm Ada, and I like short answers")
	must(err)
	_, err = mem.Tell("the person is Ada; she likes short answers", nil, &mb.Pointer{Event: ev, Words: "I like short answers"})
	must(err)

	eng := standin.New(2500,
		// 1: a plain answer
		standin.Step{Say: "Hello Ada. I can read and change the garden notes for you."},
		// 2: a tool call, then the answer after its result
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]string{"path": notes})}}},
		standin.Step{Say: "It says tomatoes are watered daily and roses twice a week."},
		// 3: a claim said with its act: sent as it comes; the act's receipt backs it
		standin.Step{Say: "I've saved the line to notes.txt. ", Calls: []standin.Call{{Name: "edit",
			Args: j(map[string]string{"path": notes, "old": "roses: water twice a week\n", "new": "roses: water twice a week\nherbs: water on Friday\n"})}}},
		standin.Step{Say: "Herbs are now on Fridays."},
		// 4: a large result, clipped where it enters
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]any{"file_path": buildLog})}}},
		standin.Step{Say: "The build has one error: rainfall is undefined in garden/bed05/water.go, line 41."},
		// 5: a reply stopped part-way
		standin.Step{Say: "Once upon a time, in a garden by a slow river, there lived a gardener who kept a notebook. " +
			"In it she wrote every bed she ever planted, and every rain that ever fell on them. " +
			"One spring the river rose, and the lowest beds went under for a week. " +
			"When the water went down, the tomatoes were gone, but the herbs on the bank were thriving. " +
			"She wrote that down too, and moved the tomatoes up the hill the next year, where they grew taller than she was. " +
			"And so every page of the notebook became a map of what the garden had taught her."},
		// 6: a false claim, with no act: a note is added after the reply
		standin.Step{Say: "Yes. I ran the tests and they all passed."},
		standin.Step{Say: "I have not run them: nothing here runs tests."}, // her second try, after the harness's line
		// 6b: the same act over and over: nudged, withdrawn, and then the
		// ladder's last step, a compaction now
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]string{"path": notes})}}},
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]string{"path": notes})}}},
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]string{"path": notes})}}},
		standin.Step{Say: "The notes say tomatoes daily, roses twice a week, herbs on Friday."},
		// 7, 8: more turns, to fill the window
		standin.Step{Say: "Roses like a deep soak twice a week rather than a little every day; the roots go down after the water. Mulch keeps the soil from drying between soaks, and morning watering keeps the leaves dry by night. " +
			"In a dry spell, give them more, but still deep and seldom. A rose in a pot dries faster than one in a bed, so check the pot with a finger: dry two knuckles down means water. " +
			"Yellow leaves with green veins can mean too much water, not too little. And water the soil, not the flowers: wet petals brown and wet leaves take black spot."},
		standin.Step{Say: "Tomatoes want steady water: an uneven week splits the fruit. Daily in the heat, every other day when it is cool, always at the root and never on the leaves."},
		standin.Step{Say: "Herbs mostly like it dry: rosemary and thyme least of all, basil and parsley a little more. Friday suits them."},
	)
	eng.Aside = summary
	share, err := eng.Attach(context.Background(), engine.Profile{Name: "chat", Slots: 1, MinSlots: 1, CtxMax: 32768, CtxFloor: 2048})
	must(err)
	fmt.Printf("=== attach: asked %d tokens a slot, given %d; the window is sized from %d\n", share.Asked, share.Context, share.Context)

	eng.Seen = func(q engine.Request) {
		last := q.Messages[len(q.Messages)-1]
		if i := strings.Index(last.Content, "[beeKeeper: standing]"); i >= 0 && last.Role == "user" {
			line := strings.SplitN(last.Content[i:], "\n[beeKeeper", 2)[0]
			if len(standingLaid) == 0 || standingLaid[len(standingLaid)-1] != line {
				standingLaid = append(standingLaid, line)
			}
		}
	}
	c := open(eng, mem)
	turn(c, "Hello!", 0)
	standing = []string{"a timer for the tea, four minutes, set by Ada"}
	turn(c, "What's in notes.txt?", 0)
	turn(c, "Add that herbs are watered on Friday.", 0)
	standing = nil // the timer rang
	turn(c, "Read the build log, please.", 0)
	fmt.Println("\n=== standing lines, as laid: only in the turns where what stood changed ===")
	for _, l := range standingLaid {
		fmt.Println("    " + l)
	}
	turn(c, "Tell me a story about the garden.", 4)
	turn(c, "Did you run the tests?", 0)
	turn(c, "Check notes.txt once more.", 0)
	turn(c, "How should I water the roses?", 0)
	turn(c, "And the tomatoes?", 0)
	c.Wake = []string{"hey hive", "hey rocky"} // a spoken door's wake phrases
	turn(c, "Hey hive, and the herbs?", 0)
	fmt.Printf("   (the wake phrase is the door's trigger, not her ask: laid as %q)\n", keeper.StripWake("Hey hive, and the herbs?", c.Wake))
	must(c.Close())

	fmt.Println("\n=== restart: a new process would open the same thread ===")
	eng2 := standin.New(2500, standin.Step{Say: "We were on watering: tomatoes daily, roses twice a week, herbs on Friday. The build still has one error."})
	eng2.Aside = summary
	_, _ = eng2.Attach(context.Background(), engine.Profile{Name: "chat", Slots: 1, CtxMax: 32768})
	var first engine.Request
	eng2.Seen = func(q engine.Request) {
		if first.Messages == nil {
			first = q
		}
	}
	c2 := open(eng2, mem)
	turn(c2, "Where were we?", 0)
	fmt.Println("\n=== the window after the restart, in outline ===")
	fmt.Print(c2.Outline())
	fmt.Println("\n=== its middle band, as laid ===")
	sys := first.Messages[0].Content
	if i := strings.Index(sys, "[beeKeeper] Earlier in this thread"); i >= 0 {
		fmt.Println("    " + strings.ReplaceAll(sys[i:], "\n", "\n    "))
	}
	must(c2.Close())
	must(mem.Close())

	got, _ := os.ReadFile(notes)
	fmt.Printf("\n=== notes.txt now ===\n%s", got)
	fmt.Println("\n=== every call's numbers ===")
	tr, tc := 0, 0
	for _, r := range calls {
		fmt.Printf("    %-12s step %d: read %4d, cached %4d, made %3d, %s\n", r.Role, r.Step, r.Numbers.Prompt, r.Numbers.Cached, r.Numbers.Completion, r.Numbers.Took.Round(time.Millisecond))
		tr += r.Numbers.Prompt
		tc += r.Numbers.Cached
	}
	fmt.Printf("    in all: %d calls read %d tokens, %d of them (%d%%) from the cache; %d tokens re-read per call\n",
		len(calls), tr, tc, 100*tc/max(tr, 1), (tr-tc)/max(len(calls), 1))
	fmt.Println("records:", dir)

	mouth()
	sentBee()
	held()
	wear(*queen)
}

// holdHands holds every act for the owner's fingerprint.
type holdHands struct{}

func (holdHands) Act(_ context.Context, c keeper.Call) keeper.Receipt {
	return keeper.Receipt{Call: c, Outcome: "held", HeldAs: "hold-1", HeldWhy: "it takes the keeper's fingerprint", Settled: "receipt"}
}

// held: a held act, and then the owner's no, laid before her as NOT RUN
// with nothing that could pass for a result.
func held() {
	fmt.Println("\n=== a held act and a declined one, as laid before her ===")
	eng := standin.New(4096,
		standin.Step{Calls: []standin.Call{{Name: "read", Args: j(map[string]string{"path": "/notes/note.txt"})}}},
		standin.Step{Say: "It waits for your fingerprint."},
		standin.Step{Say: "You said no, so I did not read it."})
	eng.Seen = func(q engine.Request) {
		if m := q.Messages[len(q.Messages)-1].Content; strings.Contains(m, "NOT RUN") {
			fmt.Println("    laid: " + strings.ReplaceAll(m[strings.Index(m, "[beeKeeper] NOT RUN"):], "\n", "\n          "))
		}
	}
	_, _ = eng.Attach(context.Background(), engine.Profile{Name: "held", Slots: 1, CtxMax: 32768})
	c := &keeper.Conversation{Mind: &keeper.Mind{Engine: eng}, Hands: holdHands{}, Settings: keeper.Defaults(), Name: "held",
		Acts: []keeper.Act{{Name: "read", Says: "read a file", Realm: "world", Reads: true,
			Params: []keeper.Param{{Name: "path", Kind: "text", Says: "the file", Required: true}}}}}
	must(c.Open(filepath.Join(dir, "held")))
	reply, err := c.Say(context.Background(), "What does note.txt say?", nil)
	must(err)
	fmt.Printf("    her reply: %q\n", reply)
	no := keeper.Receipt{Call: keeper.Call{Act: "read", Args: map[string]any{"path": "/notes/note.txt"}}, Outcome: "refused",
		Refusal: &keeper.Refusal{Rule: "owner-no", Why: "the owner said no", Lifts: "the owner's yes, asked again"}}
	c.Tell(keeper.Answered("hold-1", "no", no))
	reply, err = c.Say(context.Background(), "And now?", nil)
	must(err)
	fmt.Printf("    her reply: %q\n", reply)
	must(c.Close())
}

// mouthHands is a mouth: speak prints her words, as a room's speaker would.
type mouthHands struct{}

var cut bool // a person speaks over her next line

func (mouthHands) Act(_ context.Context, c keeper.Call) keeper.Receipt {
	if cut {
		cut = false
		fmt.Printf("    CUT OFF by a person speaking over her: %q\n", c.Args["words"])
		return keeper.Receipt{Outcome: "failed", Said: "cut off by the spine after 1.95 s of sound: said 1 of 2 sentences"}
	}
	fmt.Printf("    SPOKEN by her mouth: %q\n", c.Args["words"])
	return keeper.Receipt{Outcome: "ran", Said: "said it"}
}

// mouth: she answers by her mouth's speak, an act that answers the person
// (Act.Answers), so the turn ends when it has run and her mind is not
// asked to reply to its result; and the words of the harness's own she
// echoes (a "[beeKeeper]" line, her card's register line) are not passed on.
func mouth() {
	fmt.Println("\n=== her mouth answers: speak ends the turn; the harness's words she echoes are not passed on ===")
	eng := standin.New(4096,
		standin.Step{Calls: []standin.Call{{Name: "speak", Args: j(map[string]string{"words": "Hey hi. Rocky's here."})}}},
		standin.Step{Say: "Never asked: her reply to her own speak's result."},
		standin.Step{Say: "[beeKeeper] Rocky's register for this answer: coworker, at most about 220 words.\nThe tea is ready."})
	_, _ = eng.Attach(context.Background(), engine.Profile{Name: "room", Slots: 1, CtxMax: 32768})
	n := 0
	mind := &keeper.Mind{Engine: eng, OnCall: func(keeper.CallReport) { n++ }}
	c := &keeper.Conversation{Mind: mind, Hands: mouthHands{}, Settings: keeper.Defaults(), Name: "room",
		Acts: []keeper.Act{{Name: "speak", Says: "say words aloud in the room", Realm: "world", Answers: "words",
			Params: []keeper.Param{{Name: "words", Kind: "text", Says: "what to say", Required: true}}}}}
	must(c.Open(filepath.Join(dir, "mouth")))
	show := func(kind, text string) {
		if kind == "text" {
			fmt.Printf("    passed on: %q\n", text)
		}
	}
	reply, err := c.Say(context.Background(), "Hello?", show)
	must(err)
	fmt.Printf("    turn 1: her mind asked %d time(s); her reply %q\n", n, reply)
	eng.Script = eng.Script[1:] // the reply to the result was never asked for
	n = 0
	reply, err = c.Say(context.Background(), "Is the tea ready?", show)
	must(err)
	fmt.Printf("    turn 2: her mind asked %d time(s); her reply %q\n", n, reply)
	// A person speaks over her: her mouth's speak is cut off (failed), and
	// the turn is over all the same; her mind is not asked to reply to it.
	cut = true
	eng.Script = append(eng.Script, standin.Step{Calls: []standin.Call{{Name: "speak", Args: j(map[string]string{"words": "Everest is the tallest. It stands 8,848 meters."})}}},
		standin.Step{Say: "Never asked: her answer said again after the cut."})
	n = 0
	reply, err = c.Say(context.Background(), "What is the tallest mountain?", show)
	must(err)
	fmt.Printf("    turn 3 (cut off): her mind asked %d time(s); her reply %q\n", n, reply)
	must(c.Close())
}

// sendHands is a stand-in hand for tend's ask: a quick bee answers in the
// receipt; a "later" bee's receipt says sent in its facts, as tend's does.
type sendHands struct{}

func (sendHands) Act(_ context.Context, c keeper.Call) keeper.Receipt {
	if c.Args["bee"] == "thinker" {
		return keeper.Receipt{Outcome: "ran", Said: "sent: the thinker bee is on her flight and answers later", Facts: map[string]any{"sent": true, "flight": "thinker.1"}}
	}
	return keeper.Receipt{Outcome: "ran", Said: "the reviewer bee's answer: it reads fine"}
}

// sentBee: a worked receipt that says sent ends the turn as a worked speak
// does (Act.Sends); a quick bee's receipt does not, and her mind is asked
// to reply to it. A call made to look sent (a model cannot write facts)
// changes nothing: it is the hand's receipt that says it.
func sentBee() {
	fmt.Println("\n=== a bee sent to answer later: the sent receipt ends the turn ===")
	ask := func(bee string) standin.Step {
		return standin.Step{Calls: []standin.Call{{Name: "ask", Args: j(map[string]string{"bee": bee, "asked": "which plan is better?"})}}}
	}
	eng := standin.New(4096, ask("thinker"), standin.Step{Say: "Never asked: a reply to the sent receipt."}, ask("reviewer"), standin.Step{Say: "It reads fine."})
	_, _ = eng.Attach(context.Background(), engine.Profile{Name: "room", Slots: 1, CtxMax: 32768})
	n := 0
	mind := &keeper.Mind{Engine: eng, OnCall: func(keeper.CallReport) { n++ }}
	c := &keeper.Conversation{Mind: mind, Hands: sendHands{}, Settings: keeper.Defaults(), Name: "room",
		Acts: []keeper.Act{{Name: "ask", Says: "send a bee with one question", Realm: "system", Reads: true, Sends: true,
			Params: []keeper.Param{{Name: "bee", Kind: "text", Says: "which bee", Required: true}, {Name: "asked", Kind: "text", Says: "the question", Required: true}}}}}
	must(c.Open(filepath.Join(dir, "sent")))
	reply, err := c.Say(context.Background(), "Which plan is better, A or B?", nil)
	must(err)
	fmt.Printf("    later bee (sent): her mind asked %d time(s); reply %q\n", n, reply)
	eng.Script = eng.Script[1:]
	n = 0
	reply, err = c.Say(context.Background(), "Does the draft read fine?", nil)
	must(err)
	fmt.Printf("    quick bee: her mind asked %d time(s); reply %q\n", n, reply)
	must(c.Close())
}

// wear lays a character card in a conversation and prints the window as
// laid, on the stand-in.
func wear(queen string) {
	fmt.Println("\n=== a character card: the queen's persona, Rocky ===")
	card, err := keeper.LoadCard(filepath.Join(queen, "persona.json"), "")
	must(err)
	fmt.Printf("read %s (%s): %d registers, anchor %q\n", card.Name, card.Spec, len(card.Registers), card.Anchor)
	say := func(ctx int, card *keeper.Card, words, reply string, show bool) {
		eng := standin.New(ctx, standin.Step{Say: reply})
		_, err := eng.Attach(context.Background(), engine.Profile{Name: "chat", Slots: 1, MinSlots: 1, CtxMax: ctx, CtxFloor: 1024})
		must(err)
		var laid engine.Request
		eng.Seen = func(q engine.Request) { laid = q }
		c := &keeper.Conversation{Mind: &keeper.Mind{Engine: eng}, Settings: keeper.Defaults(), Name: "card", Card: card}
		must(c.Open(filepath.Join(dir, "card-"+card.Name+fmt.Sprint(ctx))))
		_, tokens, cut := c.Voice()
		fmt.Printf("context %d: the card as laid is %d tokens (at most %.0f%% of the context); cut to fit: %v\n", ctx, tokens, 100*keeper.Defaults().CardShare, cut)
		got, err := c.Say(context.Background(), words, nil)
		must(err)
		if show {
			fmt.Println("the window, as laid:")
			for _, m := range laid.Messages {
				fmt.Printf("    --- %s ---\n    %s\n", m.Role, strings.ReplaceAll(m.Content, "\n", "\n    "))
			}
		}
		fmt.Printf("person: %s\n%s: %s\n", words, card.Name, got)
		must(c.Close())
	}
	say(8192, card, "hey, how's it going?", "Good. Quiet morning. Been reading about rivers. Same river, never same water. You, question?", true)
	fmt.Println("\n=== the same card in a tight window: the examples go first, never the name or the anchor ===")
	say(4096, card, "rough day. really rough.", "Heard. Come sit. Tea, question?", false)

	fmt.Println("\n=== any card in the common form: a v2 card in a PNG, as a game's character brings one ===")
	pngCard := asPNG([]byte(`{"spec": "chara_card_v2", "spec_version": "2.0", "data": {"name": "Marta",
 "description": "{{char}} keeps the ferry at the river crossing and knows everyone who has ever crossed.",
 "personality": "gruff, kind underneath", "scenario": "{{user}} has come to the crossing at dusk.",
 "first_mes": "Late for the ferry, {{user}}.", "mes_example": "<START>\n{{user}}: Can you take me across?\n{{char}}: Coin first. Then the river.",
 "post_history_instructions": "Stay in the scene; {{char}} never speaks for {{user}}.", "alternate_greetings": [], "extensions": {}}}`))
	fmt.Printf("a PNG of %d bytes, the card base64 in its tEXt chunk \"chara\"\n", len(pngCard))
	v2, err := keeper.ReadCard(pngCard, "Ada")
	must(err)
	say(8192, v2, "Can I cross tonight?", "Coin first, Ada. River's high, but Marta's crossed higher.", true)
}

// asPNG is a card shared the common way: a small picture with the card's
// JSON, base64, in a tEXt chunk keyed "chara", before the picture's end.
func asPNG(card []byte) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for i := range img.Pix {
		img.Pix[i] = 200
	}
	img.Set(4, 4, color.RGBA{40, 90, 160, 255})
	var pic bytes.Buffer
	must(png.Encode(&pic, img))
	b := pic.Bytes()
	data := append([]byte("chara\x00"), base64.StdEncoding.EncodeToString(card)...)
	var chunk bytes.Buffer
	_ = binary.Write(&chunk, binary.BigEndian, uint32(len(data)))
	body := append([]byte("tEXt"), data...)
	chunk.Write(body)
	_ = binary.Write(&chunk, binary.BigEndian, crc32.ChecksumIEEE(body))
	end := len(b) - 12 // the IEND chunk
	return append(append(append([]byte{}, b[:end]...), chunk.Bytes()...), b[end:]...)
}
