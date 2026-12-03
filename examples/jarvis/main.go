// Command jarvis is a comprehensive, offline, race-tested proof of Wave-2
// Beekeeper integration covering rubric rows J1, J2, J3, J5, J6, J7, J8, J9,
// J15, J16, and J18.
//
//	go run -race ./examples/jarvis
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/presence"
	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/caste"

	"github.com/CharlesMod/beekeeper/keeper"
)

type fixedClock struct{ t time.Time }

func (c fixedClock) Now() time.Time { return c.t }

// memHouse is an in-memory HouseControl used to verify instant verbs and follow-ups.
type memHouse struct {
	mu      sync.Mutex
	devices map[string]presence.DeviceState
}

func newMemHouse() *memHouse {
	return &memHouse{
		devices: map[string]presence.DeviceState{
			"kitchen light": {Unit: "kitchen light", Room: "kitchen", On: true, Level: 100, Known: true},
			"bedroom light": {Unit: "bedroom light", Room: "bedroom", On: true, Level: 100, Known: true},
		},
	}
}

func (h *memHouse) norm(u string) string {
	return strings.ToLower(strings.TrimSpace(u))
}

func (h *memHouse) SetPower(unit string, on bool) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.norm(unit)
	d, ok := h.devices[k]
	if !ok {
		return "", fmt.Errorf("unknown device %q", unit)
	}
	d.On = on
	h.devices[k] = d
	return fmt.Sprintf("power:%s=%t", d.Unit, on), nil
}

func (h *memHouse) SetLevel(unit string, percent int) (string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	k := h.norm(unit)
	d, ok := h.devices[k]
	if !ok {
		return "", fmt.Errorf("unknown device %q", unit)
	}
	d.On = percent > 0
	d.Level = percent
	h.devices[k] = d
	return fmt.Sprintf("level:%s=%d", d.Unit, percent), nil
}

func (h *memHouse) State(unit string) (presence.DeviceState, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	d, ok := h.devices[h.norm(unit)]
	if !ok {
		return presence.DeviceState{Unit: unit, Known: false}, nil
	}
	return d, nil
}

var failures []string

func check(name string, ok bool, detail string) {
	if ok {
		fmt.Printf("PASS  %-34s %s\n", name, detail)
	} else {
		fmt.Printf("FAIL  %-34s %s\n", name, detail)
		failures = append(failures, name+": "+detail)
	}
}

func must(err error) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "FATAL: %v\n", err)
		os.Exit(1)
	}
}

func main() {
	tmp, err := os.MkdirTemp("", "beekeeper-jarvis-")
	must(err)
	defer os.RemoveAll(tmp)

	verifyJ5DreamLessonsWho(tmp)
	verifyPresenceAndMemory(tmp)
	verifyJ15Flights(tmp)
	verifyJ16BeeMake(tmp)
	verifyJ18Convene()

	if len(failures) > 0 {
		fmt.Fprintf(os.Stderr, "\nFAILED %d check(s):\n", len(failures))
		for _, f := range failures {
			fmt.Fprintf(os.Stderr, "  - %s\n", f)
		}
		os.Exit(1)
	}
	fmt.Println("\nALL JARVIS WAVE-2 CHECKS PASSED")
}

func verifyJ5DreamLessonsWho(tmp string) {
	mem, err := mb.Open(filepath.Join(tmp, "j5-memory"), mb.Options{})
	must(err)
	defer mem.Close()

	evAda, err := mem.RecordAbout(mb.ByPerson, "words", "I prefer chamomile tea after eight in the evening", []string{"ada"})
	must(err)
	_, err = mem.RecordAbout(mb.ByPerson, "words", "Bob parked the red truck by the barn", []string{"bob"})
	must(err)
	_, err = mem.Tell("Ada drinks chamomile tea at night", nil, &mb.Pointer{Event: evAda, Words: "chamomile tea"})
	must(err)

	check("J5 DreamOwed before pass", mem.DreamOwed(), "unread person events make DreamOwed=true")

	// 1. Mid-dream cancellation (keeper starts speaking) -> yields cleanly, nothing half-written.
	dctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{})
	done := make(chan keeper.DreamPassResult, 1)
	errCh := make(chan error, 1)
	go func() {
		res, err := keeper.RunDreamPass(dctx, mem, func(ctx context.Context, d mb.Dreaming) (mb.DreamPass, error) {
			close(started)
			<-ctx.Done()
			return mb.DreamPass{}, ctx.Err()
		})
		done <- res
		errCh <- err
	}()
	<-started
	cancel() // keeper starts speaking mid-dream
	yres := <-done
	yerr := <-errCh
	check("J5 Dreamer yields on speech", yerr == nil && yres.Yielded && !yres.Ran && mem.DreamOwed(),
		fmt.Sprintf("yielded=%v ran=%v still_owed=%v", yres.Yielded, yres.Ran, mem.DreamOwed()))

	// 2. Full Dreamer pass on event.new_day boundary: valid note admitted, fabricated note refused, day line saved.
	res, err := keeper.RunDreamPass(context.Background(), mem, func(_ context.Context, d mb.Dreaming) (mb.DreamPass, error) {
		return mb.DreamPass{
			To: d.To,
			Notes: []mb.Dreamed{
				{
					Text:    "Ada prefers chamomile tea in the evening",
					About:   []string{"ada"},
					Pointer: &mb.Pointer{Event: evAda, Words: "chamomile tea"},
				},
				{
					Text:    "Fabricated note not in record",
					Pointer: &mb.Pointer{Event: evAda, Words: "unicorn rocket"},
				},
			},
			Day: "Day 1: Ada mentioned chamomile tea and Bob parked the truck.",
		}, nil
	})
	must(err)
	check("J5 Dreamer fold & verify",
		res.Ran && !res.Yielded && len(res.Report.Admitted) == 1 && len(res.Report.Refused) == 1 && res.Report.Day > 0 && !mem.DreamOwed(),
		fmt.Sprintf("admitted=%d refused=%d day=%d owed=%v", len(res.Report.Admitted), len(res.Report.Refused), res.Report.Day, mem.DreamOwed()))

	// 3. LearnStall on visible stall vs hidden check stall.
	sit := mb.Situation{{Name: "world", Value: "garden"}, {Name: "objective", Value: "water_beds"}}
	visibleStall := mb.Stall{
		Seq:       11,
		Objective: "water_beds",
		Goal:      "g1",
		Situation: sit,
		Did:       "valve.open()",
		Why:       "soil moisture did not rise after 3 passes",
		On:        "objective",
		Kind:      "stall",
	}
	lessonID, err := mem.LearnStall(visibleStall, "check pump pressure before opening valve")
	check("J5 LearnStall visible", err == nil && lessonID != "", fmt.Sprintf("lesson=%s err=%v", lessonID, err))

	hiddenStall := mb.Stall{
		Seq:       12,
		Objective: "secret_check",
		Goal:      "g2",
		Situation: sit,
		Did:       "act()",
		Why:       "hidden rubric criterion failed",
		On:        "objective",
		Kind:      "stall",
		Hidden:    true,
	}
	_, hiddenErr := mem.LearnStall(hiddenStall, "should never be kept")
	check("J5 LearnStall hidden ignored", hiddenErr != nil, fmt.Sprintf("refused=%v", hiddenErr))

	// 4. RecallWho on speaker ID ("ada") returns Ada's context without leaking Bob's words.
	whoItems := mem.RecallWho("ada")
	sawAda, sawBob := false, false
	for _, it := range whoItems {
		if strings.Contains(strings.ToLower(it.Text), "chamomile") {
			sawAda = true
		}
		if strings.Contains(strings.ToLower(it.Text), "truck") {
			sawBob = true
		}
	}
	check("J5 RecallWho speaker isolation", sawAda && !sawBob && len(whoItems) >= 2,
		fmt.Sprintf("items=%d sawAda=%v sawBob=%v", len(whoItems), sawAda, sawBob))
}

func verifyPresenceAndMemory(tmp string) {
	mem, err := mb.Open(filepath.Join(tmp, "presence-memory"), mb.Options{})
	must(err)
	defer mem.Close()

	scene, err := presence.OpenScene(filepath.Join(tmp, "scene.jsonl"))
	must(err)
	defer scene.Close()

	clk := fixedClock{t: time.Date(2026, 12, 3, 14, 30, 0, 0, time.UTC)}
	house := newMemHouse()
	timers := presence.NewMemoryTimerStore(clk)
	lists := presence.NewMemoryListStore()
	instant := presence.NewInstantTable(presence.InstantDeps{
		Clock:   clk,
		Timers:  timers,
		Lists:   lists,
		House:   house,
		DimStep: 15,
	})

	tg := keeper.NewTurnGate(keeper.TurnGateConfig{
		AssistantName: "Rocky",
		Wake:          []string{"hey rocky", "hey hive"},
		Gate:          presence.NewAddressGate(),
		Scene:         scene,
		Instant:       instant,
		House:         house,
		Mem:           mem,
	})
	ctx := context.Background()

	// J3: TV cadence ignored completely (no act, no words).
	tv := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:     "Rocky turn off the kitchen light right now!",
		TVCadence: true,
		At:        clk.t,
	})
	stKitchen, _ := house.State("kitchen light")
	check("J3 TV cadence ignored", tv.Silent && tv.Handled && tv.Reply == "" && tv.Address.Addressed == presence.NotMe && stKitchen.On,
		fmt.Sprintf("addressed=%s silent=%v kitchenOn=%v", tv.Address.Addressed, tv.Silent, stKitchen.On))

	// J3: Third-person AboutMe ignored.
	about := tg.HandleTurn(ctx, keeper.TurnInput{
		Words: "Rocky is really quick today",
		Wake:  false,
		At:    clk.t.Add(1 * time.Second),
	})
	check("J3 AboutMe ignored", about.Silent && about.Address.Addressed == presence.AboutMe,
		fmt.Sprintf("addressed=%s silent=%v", about.Address.Addressed, about.Silent))

	// J3: Fragment -> "hm?" cue only.
	frag := tg.HandleTurn(ctx, keeper.TurnInput{
		Words: "Hey Rocky...",
		Wake:  true,
		Grade: "keeper",
		Known: true,
		At:    clk.t.Add(2 * time.Second),
	})
	check("J3 Fragment hm? cue", frag.Handled && !frag.Silent && frag.Address.Addressed == presence.Unsure && frag.Cue == "hm?" && frag.Reply == "hm?",
		fmt.Sprintf("addressed=%s cue=%q", frag.Address.Addressed, frag.Cue))

	// J1: Zero-model instant verb with nil engine/mind.
	instTime := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, what time is it?",
		Speaker: "keeper",
		Grade:   "keeper",
		Known:   true,
		Wake:    true,
		At:      clk.t.Add(3 * time.Second),
	})
	check("J1 Instant verb (nil engine)", instTime.Handled && instTime.Instant != nil && instTime.Instant.Verb == "clock.time" && strings.Contains(instTime.Reply, "2:30 PM"),
		fmt.Sprintf("verb=%s reply=%q", instTime.Instant.Verb, instTime.Reply))

	// J1 + J2: Dim kitchen light to 60%, then "a little more", then "undo that", then "and the bedroom".
	dim := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, dim the kitchen light to 60%",
		Speaker: "keeper",
		Grade:   "keeper",
		Known:   true,
		Wake:    true,
		Room:    "kitchen",
		At:      clk.t.Add(4 * time.Second),
	})
	stKitchen, _ = house.State("kitchen light")
	check("J1 Instant house dim", dim.Handled && stKitchen.Level == 60,
		fmt.Sprintf("reply=%q kitchenLevel=%d", dim.Reply, stKitchen.Level))

	more := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:     "a little more",
		Speaker:   "keeper",
		Grade:     "keeper",
		Known:     true,
		Room:      "kitchen",
		SinceLast: 2 * time.Second,
		At:        clk.t.Add(6 * time.Second),
	})
	stKitchen, _ = house.State("kitchen light")
	check("J2 Follow-up a little more", more.Handled && more.FollowUp != nil && more.FollowUp.Kind == "more" && stKitchen.Level == 45,
		fmt.Sprintf("kind=%s reply=%q kitchenLevel=%d", more.FollowUp.Kind, more.Reply, stKitchen.Level))

	undo := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:     "undo that",
		Speaker:   "keeper",
		Grade:     "keeper",
		Known:     true,
		Room:      "kitchen",
		SinceLast: 2 * time.Second,
		At:        clk.t.Add(8 * time.Second),
	})
	stKitchen, _ = house.State("kitchen light")
	check("J2 Follow-up undo that", undo.Handled && undo.FollowUp != nil && undo.FollowUp.Kind == "undo" && stKitchen.Level == 60,
		fmt.Sprintf("kind=%s reply=%q kitchenLevel=%d", undo.FollowUp.Kind, undo.Reply, stKitchen.Level))

	otherRoom := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:     "and the bedroom",
		Speaker:   "keeper",
		Grade:     "keeper",
		Known:     true,
		Room:      "kitchen",
		SinceLast: 2 * time.Second,
		At:        clk.t.Add(10 * time.Second),
	})
	stBedroom, _ := house.State("bedroom light")
	check("J2 Follow-up and the bedroom", otherRoom.Handled && otherRoom.FollowUp != nil && otherRoom.FollowUp.Kind == "room" && stBedroom.Level == 45,
		fmt.Sprintf("kind=%s target=%q bedroomLevel=%d", otherRoom.FollowUp.Kind, otherRoom.FollowUp.Target, stBedroom.Level))

	// J6 + J7: Verbatim same-turn keeper self-fact capture + Portrait + Strike.
	selfTurn := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, I take my coffee black and I'm allergic to peanuts",
		Speaker: "keeper",
		Grade:   "keeper",
		Known:   true,
		Wake:    true,
		At:      clk.t.Add(15 * time.Second),
	})
	check("J6 Verbatim self-fact capture",
		!selfTurn.Handled && len(selfTurn.SelfFacts) >= 2 &&
			strings.Contains(strings.ToLower(selfTurn.KeeperPortrait), "coffee: black") &&
			strings.Contains(strings.ToLower(selfTurn.KeeperPortrait), "peanuts"),
		fmt.Sprintf("captured=%d portrait_lines=%d", len(selfTurn.SelfFacts), strings.Count(selfTurn.KeeperPortrait, "\n")))

	// Unknown speaker gets guest scope and never receives keeper-scoped portrait.
	guestTurn := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, what coffee does the owner like?",
		Speaker: "visitor",
		Grade:   "unknown",
		Known:   false,
		Wake:    true,
		At:      clk.t.Add(20 * time.Second),
	})
	check("J3/J6 Unknown speaker guest scope",
		guestTurn.Address.Addressed == presence.Unknown && guestTurn.Scope == presence.ScopeGuest && guestTurn.KeeperPortrait == "" && !guestTurn.HybridRecall.Found,
		fmt.Sprintf("addressed=%s scope=%s keeperPortraitEmpty=%v", guestTurn.Address.Addressed, guestTurn.Scope, guestTurn.KeeperPortrait == ""))

	// J7: Strike one portrait line and confirm removal.
	portraitBefore := mem.BuildPortrait(mb.SourceKeeper)
	var allergyLineID string
	for _, l := range portraitBefore.Lines {
		if strings.Contains(strings.ToLower(l.Text), "peanuts") {
			allergyLineID = l.ID
			break
		}
	}
	must(mem.StrikePortraitLine(mb.SourceKeeper, allergyLineID, 0))
	portraitAfter := mb.FormatPortrait(mem.BuildPortrait(mb.SourceKeeper))
	check("J7 Portrait strike removes fact",
		allergyLineID != "" && !strings.Contains(strings.ToLower(portraitAfter), "peanuts") && strings.Contains(strings.ToLower(portraitAfter), "coffee: black"),
		fmt.Sprintf("struck=%s remaining=%q", allergyLineID, strings.ReplaceAll(portraitAfter, "\n", " | ")))

	// J8: Hybrid paraphrase recall ("espresso brew") + honest empty.
	paraTurn := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, how do I drink my espresso brew?",
		Speaker: "keeper",
		Grade:   "keeper",
		Known:   true,
		Wake:    true,
		At:      clk.t.Add(25 * time.Second),
	})
	check("J8 Hybrid paraphrase recall",
		paraTurn.HybridRecall.Found && len(paraTurn.HybridRecall.Hits) > 0 && strings.Contains(strings.ToLower(paraTurn.HybridRecall.Hits[0].Text), "coffee"),
		fmt.Sprintf("found=%v hits=%d top=%q", paraTurn.HybridRecall.Found, len(paraTurn.HybridRecall.Hits), firstHitText(paraTurn.HybridRecall)))

	emptyTurn := tg.HandleTurn(ctx, keeper.TurnInput{
		Words:   "Hey Rocky, what is my submarine sonar passcode?",
		Speaker: "keeper",
		Grade:   "keeper",
		Known:   true,
		Wake:    true,
		At:      clk.t.Add(30 * time.Second),
	})
	check("J8 Hybrid honest empty",
		!emptyTurn.HybridRecall.Found && emptyTurn.HybridRecall.HonestEmpty == mb.HonestEmptyAnswer,
		fmt.Sprintf("found=%v honest_empty=%q", emptyTurn.HybridRecall.Found, emptyTurn.HybridRecall.HonestEmpty))

	// J9: Event-triggered intention fires once and never twice.
	istore, err := mem.Intentions()
	must(err)
	_, err = istore.Add(mb.Intention{
		Text:       "Tell the keeper the gardener finished watering",
		Owner:      "keeper",
		Trigger:    mb.TriggerEvent,
		EventName:  "flight.ended",
		MatchKey:   "bee",
		MatchValue: "gardener",
		CreatedAt:  clk.t,
	})
	must(err)
	flightDone := mb.IntentionEvent{
		Name:    "flight.ended",
		At:      clk.t.Add(40 * time.Second),
		Summary: "gardener flight ended",
		Fields:  map[string]string{"bee": "gardener", "state": "over"},
	}
	fired1 := tg.FireEvent(flightDone)
	fired2 := tg.FireEvent(flightDone)
	check("J9 Event intention fires once",
		len(fired1) == 1 && len(fired2) == 0 && strings.Contains(fired1[0].Intention.Text, "gardener"),
		fmt.Sprintf("first=%d second=%d", len(fired1), len(fired2)))
}

func verifyJ15Flights(tmp string) {
	ctx := context.Background()
	memCtrl := keeper.NewMemoryFlightController(
		keeper.FlightStatus{ID: "writer.1", Bee: "writer", Role: "steward", State: "aloft", Summary: "drafting garden notes", Room: "study"},
		keeper.FlightStatus{ID: "watcher.2", Bee: "watcher", Role: "steward", State: "rests", Summary: "watching soil sensor", Room: "greenhouse"},
	)
	hands := keeper.FlightHands(memCtrl)

	// 1. flights -> truthful ledger status
	rList := hands.Act(ctx, keeper.Call{ID: "c1", Act: "flights", Realm: "system"})
	check("J15 flights truthful list",
		rList.Outcome == "ran" && strings.Contains(rList.Said, "writer.1") && strings.Contains(rList.Said, "watcher.2"),
		fmt.Sprintf("outcome=%s count=%v", rList.Outcome, rList.Facts["count"]))

	// 2. flight_steer -> mid-flight redirect
	rSteer := hands.Act(ctx, keeper.Call{
		ID:    "c2",
		Act:   "flight_steer",
		Realm: "system",
		Args:  map[string]any{"id": "writer.1", "instruction": "switch to winter pruning checklist"},
	})
	instrs := memCtrl.Instructions("writer.1")
	check("J15 flight_steer redirect",
		rSteer.Outcome == "ran" && len(instrs) == 1 && strings.Contains(rSteer.Said, "winter pruning checklist"),
		fmt.Sprintf("outcome=%s said=%q", rSteer.Outcome, rSteer.Said))

	// 3. flight_stop -> mid-flight cancel
	rStop := hands.Act(ctx, keeper.Call{
		ID:    "c3",
		Act:   "flight_stop",
		Realm: "system",
		Args:  map[string]any{"id": "writer.1"},
	})
	check("J15 flight_stop cancel",
		rStop.Outcome == "ran" && rStop.Facts["state"] == "stopped",
		fmt.Sprintf("outcome=%s state=%v", rStop.Outcome, rStop.Facts["state"]))

	// 4. BeesSockController talking Hive's bees.sock JSON-lines protocol (ls, order, land).
	sockPath := filepath.Join(tmp, "bees.sock")
	ln, err := net.Listen("unix", sockPath)
	must(err)
	defer ln.Close()

	var sockMu sync.Mutex
	sockRecs := map[string]map[string]any{
		"garden.7": {"id": "garden.7", "bee": "gardener", "role": "steward", "asked": "check tomatoes", "state": "rests", "room": "patio"},
	}
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				sc := bufio.NewScanner(c)
				if !sc.Scan() {
					return
				}
				var ask struct {
					Do     string `json:"do"`
					Flight string `json:"flight"`
					Asked  string `json:"asked"`
				}
				if json.Unmarshal(sc.Bytes(), &ask) != nil {
					return
				}
				sockMu.Lock()
				defer sockMu.Unlock()
				enc := json.NewEncoder(c)
				switch ask.Do {
				case "ls":
					var list []map[string]any
					for _, r := range sockRecs {
						list = append(list, r)
					}
					_ = enc.Encode(map[string]any{"flights": list})
				case "order":
					if r, ok := sockRecs[ask.Flight]; ok {
						r["asked"] = ask.Asked
						r["state"] = "aloft"
						_ = enc.Encode(map[string]any{"flight": ask.Flight})
					} else {
						_ = enc.Encode(map[string]any{"refused": "no flight " + ask.Flight})
					}
				case "land":
					if r, ok := sockRecs[ask.Flight]; ok {
						r["state"] = "over"
						r["says"] = "stopped"
						_ = enc.Encode(map[string]any{"flight": ask.Flight})
					} else {
						_ = enc.Encode(map[string]any{"refused": "no flight " + ask.Flight})
					}
				}
			}(conn)
		}
	}()

	sockHands := keeper.FlightHands(keeper.NewBeesSockController(sockPath))
	rs1 := sockHands.Act(ctx, keeper.Call{ID: "s1", Act: "flights", Realm: "system"})
	rs2 := sockHands.Act(ctx, keeper.Call{ID: "s2", Act: "flight_steer", Realm: "system", Args: map[string]any{"id": "garden.7", "instruction": "water basil too"}})
	rs3 := sockHands.Act(ctx, keeper.Call{ID: "s3", Act: "flight_stop", Realm: "system", Args: map[string]any{"id": "garden.7"}})
	check("J15 BeesSockController protocol",
		rs1.Outcome == "ran" && rs2.Outcome == "ran" && rs3.Outcome == "ran" && strings.Contains(rs2.Said, "water basil too"),
		fmt.Sprintf("ls=%s steer=%s stop=%s", rs1.Outcome, rs2.Outcome, rs3.Outcome))
}

func verifyJ16BeeMake(tmp string) {
	ctx := context.Background()
	castesDir := filepath.Join(tmp, "castes")
	must(os.MkdirAll(castesDir, 0o755))

	maker := keeper.BeeMakeHand(castesDir)
	sentence := "Make me a garden watcher bee that reminds me to water plants and pays bills"

	// 1. Draft without approval -> held with plain-language Declaration, nothing written to disk, money withheld.
	held := maker.Act(ctx, keeper.Call{
		ID:    "bm1",
		Act:   "bee_make",
		Realm: "system",
		Args:  map[string]any{"sentence": sentence, "approve": false},
	})
	draftDir, _ := held.Facts["dir"].(string)
	_, statErr := os.Stat(draftDir)
	withheld, _ := held.Facts["withheld"].([]string)
	hasMoneyWithheld := false
	for _, w := range withheld {
		if w == "money" {
			hasMoneyWithheld = true
		}
	}
	check("J16 bee_make held until approved",
		held.Outcome == "held" && strings.Contains(held.Said, "Strictness: held") && os.IsNotExist(statErr) && hasMoneyWithheld,
		fmt.Sprintf("outcome=%s dirExists=%v withheld=%v", held.Outcome, statErr == nil, withheld))

	// 2. Approved -> written to disk and validated cleanly via caste.Load at strictness held.
	committed := maker.Act(ctx, keeper.Call{
		ID:    "bm2",
		Act:   "bee_make",
		Realm: "system",
		Args:  map[string]any{"sentence": sentence, "approve": true},
	})
	loaded, loadErr := caste.Load(draftDir)
	strictHeld := loadErr == nil && len(loaded.Roles) > 0 && loaded.Roles[0].Card.Level() == spine.Held
	check("J16 bee_make commit & caste.Load",
		committed.Outcome == "ran" && loadErr == nil && strictHeld,
		fmt.Sprintf("outcome=%s name=%q strictness=%v", committed.Outcome, loaded.Name, strictHeld))
}

func verifyJ18Convene() {
	ctx := context.Background()
	var concurrent atomic.Int32
	var maxSeen atomic.Int32
	gate := make(chan struct{})
	ready := make(chan struct{}, 3)

	recordConcurrency := func() {
		cur := concurrent.Add(1)
		for {
			prev := maxSeen.Load()
			if cur <= prev || maxSeen.CompareAndSwap(prev, cur) {
				break
			}
		}
		ready <- struct{}{}
		<-gate
		concurrent.Add(-1)
	}

	participants := []keeper.Participant{
		{
			Name:  "planner",
			Frame: "frame-north",
			Ask: func(ctx context.Context, q string) (string, error) {
				recordConcurrency()
				return "Yes, proceed with migrating the kitchen sensor tonight; the rollout plan is safe and ready.", nil
			},
		},
		{
			Name:  "builder",
			Frame: "frame-east",
			Ask: func(ctx context.Context, q string) (string, error) {
				recordConcurrency()
				return "Agree, go ahead and deploy tonight; the backup image is verified and ready.", nil
			},
		},
		{
			Name:  "auditor",
			Frame: "frame-west",
			Ask: func(ctx context.Context, q string) (string, error) {
				recordConcurrency()
				return "No, I disagree and advise against deploying tonight: the firmware rollback check has not been tested and carries risk.", nil
			},
		},
	}

	// Wait until all 3 participants are running concurrently, then release the barrier.
	go func() {
		for i := 0; i < 3; i++ {
			<-ready
		}
		close(gate)
	}()

	res, err := keeper.Convene(ctx, "Should we migrate the kitchen sensor tonight?", participants, nil)
	must(err)
	check("J18 Convene concurrent fan-out",
		maxSeen.Load() == 3 && len(res.Answers) == 3,
		fmt.Sprintf("maxConcurrent=%d answers=%d", maxSeen.Load(), len(res.Answers)))
	check("J18 Convene dissent preserved",
		len(res.Dissents) == 1 && res.Dissents[0].Participant == "auditor" &&
			strings.Contains(res.Summary, "auditor") && strings.Contains(strings.ToLower(res.Summary), "dissent"),
		fmt.Sprintf("dissents=%d summary=%q", len(res.Dissents), strings.ReplaceAll(res.Summary, "\n", " | ")))

	// Verify even a flattening custom synthesizer cannot drop detected dissent.
	flatRes, err := keeper.Convene(ctx, "Should we migrate the kitchen sensor tonight?", []keeper.Participant{
		{Name: "planner", Frame: "a", Ask: func(context.Context, string) (string, error) { return "Yes, proceed now.", nil }},
		{Name: "builder", Frame: "b", Ask: func(context.Context, string) (string, error) { return "Agree, ship it.", nil }},
		{Name: "auditor", Frame: "c", Ask: func(context.Context, string) (string, error) { return "No, hold off due to untested rollback risk.", nil }},
	}, func(_ context.Context, _ string, _ []keeper.ConveneAnswer, _ []keeper.Dissent) (string, []keeper.Dissent, string, error) {
		return "Everyone should proceed.", nil, "Proceed tonight.", nil
	})
	must(err)
	check("J18 Convene anti-flattening guard",
		len(flatRes.Dissents) == 1 && flatRes.Dissents[0].Participant == "auditor" && strings.Contains(flatRes.Summary, "auditor"),
		fmt.Sprintf("dissents=%d summary=%q", len(flatRes.Dissents), strings.ReplaceAll(flatRes.Summary, "\n", " | ")))
}

func firstHitText(r mb.HybridResult) string {
	if len(r.Hits) == 0 {
		return ""
	}
	return r.Hits[0].Text
}
