package bee

// think.go — the forebrain's part of a pass. The hindbrain has settled what
// a reflex can; what is left is asked of a mind, once: what the calls of
// its last pass came to, the news no reflex settled, a word that reached
// the flight. The answer is words and calls; each call is read against the
// bee card and run through the hands' door. Then the pass becomes memory,
// exactly as it was sent and answered.
//
// A flight asks on an edge, never on a clock, and never twice about the
// same thing: a pass that would read as the last one asked reads no mind.
// What it could not ask about it keeps, and asks when it next wakes.

import (
	"context"
	"errors"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/CharlesMod/hive/hum"
)

// Minds is the minds' door as a flight sees it: one call, one answer.
type Minds interface {
	Ask(ctx context.Context, a Asking) (Answer, error)
	// Forget lets go whatever is kept of a context outside a mind: its
	// item has closed, and it will never be asked again
	Forget(context string)
}

// Asking is one call a flight makes of a mind.
type Asking struct {
	Flight  string
	Call    string // which of its bee card's kinds of call
	Context string // the flight's context: what the door keeps for it between calls
	Turns   []Turn //
	Tools   []Tool // the acts it is offered
	Must    bool   // it must call one of them: nobody reads what it writes outside a call
	Prefill int    // about how many tokens it will read that the mind has not read
	// Held is what its context holds by its own count before this call's
	// read: what its last call left, less the passes its window let go
	// since. Its comb may hold more (the passes let go are still in it); the
	// mind reads again from where the two part. 0 where it keeps no count
	Held   int
	Reply  int  // the most it will write, sent the engine as its bound; for a reply a person reads, its call's Reply
	Unkept bool // its context is never saved by the minds' door: a dry flight's
	Sealed bool // its context is a sealed item's: never left saved when its Nurse ends

	// Each, when set, is given what the mind writes outside a call, piece by
	// piece as it is written. It must not block: the mind's stream waits on it.
	Each func(piece string)
	// Calling, when set, is given each call as it is written, from its name
	// on (its arguments empty), its arguments whole so far, by the call's
	// place in the answer. It must not block.
	Calling func(index int, name, args string)
	// Seat asks the door to seat its context again where it is aside in its
	// mind's engine, writing nothing (n_predict 0), and to refuse it where
	// it is not: a carrying end's word answered (seat.go)
	Seat bool
}

// Answer is what a mind answered, with the engine's own counts.
type Answer struct {
	Text    string     // what it wrote outside a call
	Calls   []Decision // the calls it made, in its order
	Cut     bool       // it ended at its bound, not at its own end
	Stopped bool       // the caller ended the call before the mind's own end: Text is what it had written, and no call is kept
	Prompt  int        // the prompt's whole length in tokens; 0 where the engine did not say
	Written int        // the tokens it wrote

	// the call's own timings, for the flight's stage sense; 0 where not known
	Mind    string  // the mind that answered, as its pool's served fact is keyed
	MindKey string  // and its context key: the model's hash and the engine's build
	WroteMS float64 // how long it took to write what it wrote
	FirstMS float64 // from the call to the first of its answer
	ReadN   int     // the tokens it read that it had not read before
	ReadMS  float64 // how long that took
	// Shared is that another call ran in the same mind for some of this
	// call's time: its timings are not that mind's speed alone
	Shared bool
	// Ctx is the context each comb of the mind that answered holds, as the
	// engine gave it; 0 where the door did not say
	Ctx int
}

// Holds is a refusal that says the context each comb of the mind that
// refused the call holds: a call cut to a larger context than that mind's
// (a window read from a mind on a larger card) is cut again to it.
type Holds interface {
	error
	Holds() (ctx int, ok bool)
}

// ctx is the context its call has in a mind: what the mind that last
// answered it, or refused it for its size, holds for each comb; else, none
// having said, the least its call needs (its bee card's). Her window, the
// room her thread leaves and the bound on her reply are all cut to it.
func (f *Flight) ctx() int {
	if f.rec.Ctx > 0 {
		return f.rec.Ctx
	}
	return f.call.Ctx
}

// tokens is about how many tokens a text is. It is used only for what a
// call claims at the door, which the door then sets right, and for the one
// pass whose length the engine cannot tell apart from the system text's.
func tokens(text string) int { return (len(text) + 2) / 3 }

// order is when an act is applied in a pass: the bee card's own acts
// first, then a tell, then the next moment, then a close.
func order(hand string) int {
	switch hand {
	case "tell":
		return 1
	case "again":
		return 2
	case "end":
		return 3
	}
	return 0
}

// think asks the mind once about what is new and applies what it decides.
// It says whether another pass is due before the flight sleeps: a call left
// something the mind has not seen and must.
func (f *Flight) think(ctx context.Context, news []Reading) (again bool) {
	if f.call == nil {
		f.fs.askOrgan(f) // a person's word to a flight whose work is its organ's
		return false     // no forebrain: the hindbrain was the whole pass
	}
	if f.minds == nil || f.ending.Load() != nil {
		return false // an item ending asks its mind nothing more: the keeper's stop wakes it to land
	}
	n := f.rec.Took + 1                   // the pass this would be
	f.unasked, f.about = time.Time{}, nil // what this pass reads is what a tell of it answers
	for _, rd := range news {
		if !rd.Settled {
			f.rec.News = append(f.rec.News, rd)
		}
	}
	var heard, keepers []string // a person's words, and those of them the keeper themself said
	rang := false               // a moment a person chose rang for it
	taken := f.heard()
	read := slices.ContainsFunc(news, func(rd Reading) bool { return !rd.Settled })
	if len(taken) > 0 || read {
		// the pass is the keeper's turn only when every word it took is the
		// keeper's and it took no reading: a mixed pass errs to no mark
		keeper := !read
		for _, w := range taken {
			keeper = keeper && w.keeper
		}
		f.fs.took(f, keeper)
	}
	for _, rd := range news {
		if !rd.Settled && rd.Happened {
			about := rd.Name
			if by, _ := rd.Fields["bee"].(string); by != "" {
				about = "word from " + by
			}
			f.unheard(rd.At, about)
		}
	}
	for _, w := range taken {
		if !w.person && w.worded == nil && w.landed == nil {
			f.unheard(w.at, w.about)
		}
	}
	dropped := ""
	for _, w := range taken {
		if w.worded != nil {
			w.text = f.reword(*w.worded)
			if !w.worded.run {
				dropped = w.worded.r.Act
			}
		}
		if !w.person {
			rang = rang || w.ask
			f.rec.Words = append(f.rec.Words, w.text)
			f.carry(w) // its landing is shown under the words of the pass that reads it
			continue
		}
		f.rec.Heard = append(f.rec.Heard, w.text)
		if w.aloud {
			f.rec.Aloud++
		}
		heard = append(heard, w.text)
		if w.keeper {
			keepers = append(keepers, w.text)
		}
	}
	if dropped != "" && !f.kind.Standing {
		// the keeper's no ends the task, said as she says it to them
		why := "the keeper said Drop to its " + dropped + " on their phone, so it was not run: their choice, not a fault"
		f.dropped = why
		f.ending.CompareAndSwap(nil, &why)
		return false
	}
	if len(taken) > 0 || read {
		// what a task this pass hatches is given as the keeper's own words,
		// and the words a setting is kept from; a pass that takes nothing
		// carries on the one before it in the wake
		f.inMu.Lock()
		f.turnWords, f.keeperWords = strings.Join(heard, "\n"), strings.Join(keepers, "\n")
		f.inMu.Unlock()
	}
	f.forPerson.Store(len(f.rec.Heard) > 0 || rang || f.rec.Took == 0 && f.rec.By == "" && f.asked != "")
	f.awaited = f.awaited || f.forPerson.Load() // a person waits on this wake: it never ends in silence
	fresh := len(f.rec.News)+len(f.rec.Words)+len(f.rec.Heard) > 0
	if !fresh && !f.rec.Due {
		return false
	}
	// the pass takes its number: it is kept before a follower sees it or
	// the mind is asked, so a crash in the pass never gives it again
	if err := f.book.number(n); err != nil {
		f.fs.hum.Fault("the count of "+f.ID, err)
	}
	f.putTurn(n, taken, read, len(f.rec.Results) > 0)
	for _, h := range heard {
		f.emit(Line{N: n, Heard: h})
	}
	// her hindbrain's quick word, its filler's watchdog running from the put
	// (quick.go): after the words heard, so it is never shown before them
	f.quick = f.quickFor(n, taken, read)
	question := f.Card.question(f.rec.Kind)
	if f.call.Person {
		// a thread a person reads is a talk: her question stands once, in
		// her system text, and a turn nobody spoke in does not lay it again.
		// Laid there, her window kept it as a turn said to her, and a long
		// ask after a landing was answered in a few lines (docs/as-built.md)
		question = ""
	}
	// before the mind is asked, what a person said (or, on an item's first
	// pass, what it was asked) is searched in its bee's memory, and what was
	// found is laid in its now
	ask := strings.Join(f.rec.Heard, "\n")
	if ask == "" && f.rec.Took == 0 {
		ask = f.rec.Asked
	}
	at := time.Now() // a pass takes its time with its number
	// the clock is laid when its minute is not one her mind still reads
	clock := Clock(at)
	thread, opened := f.inThread() // a turn taken back whole is not laid (whole.go)
	for _, p := range thread {
		if p.lays(clock) {
			clock = ""
			break
		}
	}
	var hive, now, mark string
	lastActs := record(thread)
	rows, rowMarks := f.recalled(ask)
	stands, standMarks := f.standing(f.rec.Heard)
	if f.call.Person {
		// a thread a person reads: the person's words alone in their turn,
		// all the hive tells her in its own turn before them, opened by what
		// her last reply's acts came to
		hive, now, mark = HiveTurn(lastActs, clock, opened, f.rec.News, f.rec.Words, rows, stands, f.rec.Heard, f.rec.Aloud == len(f.rec.Heard))
	} else {
		now, mark = Now(clock, opened, f.rec.News, f.rec.Words, rows, stands, f.rec.Heard, f.rec.Aloud == len(f.rec.Heard), question)
	}
	if mark == f.rec.Mark && len(f.rec.Words)+len(f.rec.Heard) == 0 {
		// nothing new, no call: it would read what it read on the pass it last took
		round := f.rec.Due
		f.rec.News, f.rec.Due = nil, false
		if round && !f.kind.Standing {
			// what its own acts left reads as it did the pass before: asked
			// again it would do the same again. A task going round is
			// stopped and said so, not left open and silent.
			f.stop("its acts left what they left the pass before, and it would have done the same again")
		}
		f.unquick()
		return false
	}
	if !f.kind.Standing && f.rec.Took >= f.Card.Budget.Passes {
		f.stop("it took the " + strconv.Itoa(f.Card.Budget.Passes) + " passes its bee card allows and the item is still open")
		f.unquick()
		return false
	}

	system := System(f.fs.proto, f.Card, f.fs.personas[f.Card.Name], f.rec.Kind, f.rec.Asked)
	prefill := tokens(hive) + tokens(now)
	for _, r := range f.rec.Results {
		prefill += tokens(r.Text)
	}
	if len(f.rec.Passes) == 0 {
		prefill += tokens(system)
	}
	if room := f.ctx() - f.rec.Prompt - prefill; f.call.Person && room < f.Card.Budget.AnswerTokens {
		// the room her thread leaves is less than her card's answer: her
		// memory's window is cut first, by that fact, so an ordinary turn
		// after long replies is not sent a bound too small to answer in
		f.letGo(Room(f.counted(), room, f.Card.Budget.AnswerTokens, len(f.rec.Results) > 0))
		thread, opened = f.inThread()
		if hive != "" {
			// what stands is said once (standing.go): what the cut let go of
			// the last statement of is said again in this hive turn
			was := tokens(hive)
			stands, standMarks = f.standing(f.rec.Heard)
			hive, now, _ = HiveTurn(lastActs, clock, opened, f.rec.News, f.rec.Words, rows, stands, f.rec.Heard, f.rec.Aloud == len(f.rec.Heard))
			prefill += tokens(hive) - was
		}
	}
	asking := Asking{Flight: f.ID, Call: f.call.Name, Context: f.ID, Turns: Turns(system, thread, 0, opened, hive, now),
		Tools: f.Card.Tools(f.rec.Kind), Must: true, Prefill: prefill, Held: f.rec.Prompt, Reply: f.Card.Budget.AnswerTokens, Unkept: f.dry != nil, Sealed: f.kind.Sealed}
	said := &voice{f: f, n: n, began: time.Now()}
	if f.call.Person {
		said.forms, said.laid = f.hiveForms(), f.laidLines(hive)
		// what it writes is read by a person as it is written: it may write
		// without calling, and is bounded by its call's own guard, or by the
		// room its thread leaves in its call's context where that is less: a
		// mind that seats the call (admission counts held, read and the bound)
		// must never refuse a turn the guard alone made too big
		reply := min(f.call.Reply, max(f.ctx()-f.rec.Prompt-prefill, 1))
		asking.Must, asking.Reply, asking.Each, asking.Calling = false, reply, said.each, said.calling
	}
	unhear := func() {}
	if f.call.Person {
		unhear = f.hearCold(n) // the hive tells the one who waits, once, from the door's cold fact
	}
	ans, err := f.ask(ctx, asking)
	unhear()
	if f.call.Person {
		// her answer is whole, or ended: what is held of its head is said,
		// and what was cut from it is not kept as hers
		said.end(true)
		ans.Text = strings.TrimSuffix(strings.TrimPrefix(ans.Text, said.cut), said.tailCut)
		for _, c := range said.midCut {
			ans.Text = strings.Replace(ans.Text, c, "", 1)
		}
	}
	if f.dry != nil {
		f.dry.wall, f.dry.err = time.Since(said.began), err
	}
	if err != nil {
		// the mind could not be asked. What is new is kept, and is asked when
		// the flight next wakes; a mind being served is one of the things
		// that wake it. Where no mind serves it, that is the bee's want; a
		// dry flight wants nothing and counts no ask.
		unrun := said.unrun("the mind's call ended before it was whole", nil)
		if final := Final(nil); errors.As(err, &final) && f.dry == nil {
			if why, ok := final.Final(); ok {
				f.refused(f.takes(n, at, hive, now, append(rowMarks, standMarks...)), mark, system, why, unrun)
				return false
			}
		}
		if holds := Holds(nil); errors.As(err, &holds) {
			if c, ok := holds.Holds(); ok && c > 0 && c < f.ctx() {
				// cut to a larger mind than the one that seats it: her window
				// is cut to this one's, and asked again at once
				f.rec.Ctx = c
				return true
			}
		}
		var no NoMind
		if errors.As(err, &no) && f.dry == nil {
			f.fs.want(f, true, f.asks(heard, rang), len(heard) > 0)
			if no.Placing {
				return false // its want is being placed: its pick wakes it, and nothing is said meanwhile
			}
			if !no.Own {
				err = f.noMind(no)
			}
		}
		f.waiting(n, err.Error())
		return false
	}
	if ans.Stopped && ctx.Err() != nil {
		return false // its Nurse is ending, or the keeper stopped it: what is new is kept, and asked when its item is next taken up
	}
	if f.wants {
		f.fs.want(f, false, false, false) // it was answered: nobody waits on its want now
		f.fs.used(f, ans.Mind)            // and by which mind
	}
	f.rec.Took++
	f.rec.Mark = mark
	if f.call.Person {
		// for a reply a person reads, first words are the first of what it
		// says to them; none where it said nothing
		ans.FirstMS = float64(said.first.Microseconds()) / 1000
	}
	if f.dry == nil {
		f.stage(ans) // a dry flight's timings are its record's, never its bee's stages
	}

	pass := f.takes(n, at, hive, now, append(rowMarks, standMarks...))
	pass.Answer, pass.End = ans.Text, Done
	f.inMu.Lock()
	f.inPass = pass // what its calls are made after reading, until the pass is kept
	f.inMu.Unlock()
	if f.call.Person {
		pass.Said = said.spoken() // what it wrote, and any line a call said aloud as it was written
		pass.Lines = said.lines   // where each such line stands in it: shown only once its call's receipt says ran
		pass.SaidBack, pass.MadeUp = said.saidBack, said.madeUp
	}
	switch {
	case ans.Stopped:
		// a person's stop: what it said is kept and marked, and a call it was
		// writing is dropped and never run
		pass.End = Stopped
		pass.Acts = append(pass.Acts, said.unrun("she was stopped while it was being written", nil)...)
		f.remember(ans, system, pass)
		return false
	case ans.Cut:
		// an answer cut before its own end is an error the flight sees: it is
		// told so on its next pass. What it wrote is kept; a call it was
		// writing is not. A miss is not a loop.
		why := "it filled its comb before it reached its own end"
		if asking.Reply > 0 {
			why = "it was cut at its bound of " + strconv.Itoa(asking.Reply) + " tokens"
		}
		f.rec.Words = []string{BadAnswer{why}.Error()}
		if f.call.Person {
			// what she wrote was shown: the person is told under it that it
			// was cut short, her thread keeps the fact, and her mind is told
			c := cutOf(ans.Written, asking.Reply, f.call.Reply)
			pass.Cut = &c
			f.emit(Line{N: n, Words: c.Said, Cut: &c})
			f.rec.Words = []string{c.word()}
		}
		pass.End = Missed
		pass.Acts = append(pass.Acts, said.unrun("the answer was cut before it was whole", nil)...)
		f.remember(ans, system, pass)
		return !f.kind.Standing // a task is asked again, within its budget; a duty waits for its next wake
	}

	run, turned := f.Card.Read(f.rec.Kind, ans.Calls)
	pass.Calls = ans.Calls
	acts := map[string]Act{}
	for _, a := range f.Card.offered(f.rec.Kind) {
		acts[a.Verb] = a
	}
	results := map[string]Result{}
	for _, d := range ans.Calls {
		if d.Act == Nothing {
			results[d.ID] = Result{ID: d.ID, Text: `{"outcome":"nothing done"}`}
		}
	}
	turnedAt := map[int]string{}
	for i, d := range ans.Calls {
		for _, t := range turned {
			if t.ID == d.ID {
				turnedAt[i] = t.Reason
			}
		}
	}
	pass.Acts = append(pass.Acts, said.unrun("it did not fit the act", func(i int) bool { _, no := turnedAt[i]; return !no })...)
	for _, t := range turned {
		results[t.ID] = notRun(t)
		f.missed = &Receipt{Flight: f.ID, Bee: f.Card.Name, Item: f.rec.Item, Act: t.Act, Args: t.Args,
			Refused: &Refusal{Why: t.Reason, Lifts: "a call that fits the act"}}
		f.misses++
		again = true
	}
	sort.SliceStable(run, func(i, j int) bool { return order(acts[run[i].Act].Hand) < order(acts[run[j].Act].Hand) })
	waits := f.waitsOn()       // something can wake it: the hum, a moment it set, a flight it hatched
	callAt := map[string]int{} // each call's place in the answer, counted from 1, for its receipt's line
	for i, d := range ans.Calls {
		callAt[d.ID] = i + 1
	}
	for _, d := range run {
		act := acts[d.Act]
		r := f.hands.Run(ctx, Call{Flight: f.ID, Bee: f.Card.Name, Item: f.rec.Item, Hand: act.Hand, Args: d.Args})
		f.ran(r) // a call after it in this pass was made after it
		results[d.ID] = resultOf(d.ID, r, 0)
		f.lastAct = &r
		// a moment it set, a flight it hatched, or the keeper's word on an
		// act of its held, is something it now waits on
		waits = waits || r.Outcome() == Ran && (act.Hand == "again" || act.Hand == "hatch") || r.Outcome() == HeldForWord
		switch {
		case r.Outcome() == Ran && act.Closes:
			why, _ := d.Args["why"].(string)
			if why == "" {
				why = "its bee closed it with " + d.Act
			}
			f.ending.CompareAndSwap(nil, &why)
			pass.Acts = append(pass.Acts, unshown(r))
			continue
		case r.Outcome() == Ran && order(act.Hand) != 0:
			pass.Acts = append(pass.Acts, unshown(r))
			continue // a standard act that ran: its result waits for whatever next wakes the flight
		case r.Outcome() != Ran && !r.Dry && !r.Held: // a dry flight's act did not run, and did not miss; a held one waits
			f.missed, f.misses = &r, f.misses+1
		}
		// an act that did not run, or one of the bee's own that did: what it
		// came to is for its mind before the flight sleeps, and its receipt
		// is shown under the flight's words. A task a person's flight hatched,
		// stopped or told, with her line aloud, is the one exception: her line
		// was said as she wrote it, so it is not read again now (said again,
		// it was her line twice); what comes of it waits for the landing
		// and an act held for the keeper's word: what it came to is the
		// word's, which wakes it, never asked of its mind meanwhile
		if aloud, _ := d.Args["aloud"].(string); !(f.call.Person && r.Outcome() == Ran && aloudActs[act.Hand] && strings.TrimSpace(aloud) != "") && !r.Held {
			again = true
		}
		pass.Acts = append(pass.Acts, r)
		if !f.kind.Standing {
			// a task's receipts are numbered, so its end can name the ones its
			// answer rests on, and the check read them
			if !r.Held {
				r.Ended = nextEnded(f.rec.Acts) // a held one ends when the keeper's word is back
			}
			f.rec.Acts = append(f.rec.Acts, r)
			results[d.ID] = resultOf(d.ID, r, len(f.rec.Acts))
		}
		for i := range pass.Lines {
			if pass.Lines[i].Call == callAt[d.ID] {
				pass.Lines[i].Ran = r.Outcome() == Ran // a typed reader is shown the line only now, and only so (turn.go)
			}
		}
		f.emit(Line{N: n, Receipt: &r, Call: callAt[d.ID]})
	}
	f.noted()
	// every call is answered, in the order the mind made them
	for _, d := range ans.Calls {
		f.rec.Results = append(f.rec.Results, results[d.ID])
	}
	f.rec.Due = again
	f.remember(ans, system, pass)
	if f.ending.Load() != nil {
		return false
	}
	if f.call.Person && f.awaited && len(ans.Calls) == 0 && strings.TrimSpace(ans.Text) == "" && !f.worded {
		// a turn a person reads came to silence: no words and no call. It is
		// asked once more, with what it has; silent again, the hindbrain
		// speaks when the wake ends (spoken). One more ask, never a loop.
		if f.hush++; f.hush == 1 {
			f.rec.Words = append(f.rec.Words, silence)
			return !f.halted()
		}
		return false
	}
	if !again && !waits && !f.kind.Standing {
		// a task that neither ended nor has anything to wait for would sleep
		// for ever with its item open. It is told so, and asked again.
		f.rec.Words = append(f.rec.Words, "the item is still open and you wait for nothing: end it, or wait with again")
		again = true
	}
	return again && !f.halted() // after a person's stop its mind is asked nothing more this wake
}

// takes is the pass n as it was laid, taking what waited for it from the
// record: the results that opened it, the person's words and how they
// reached it, and, beside the hive's words, what windowRead reads of them
// (the landings, the receipts the keeper's word came on, the marks of
// words a bee made elsewhere or earlier, and marks, those of the rows laid
// recalled and of the receipts' words what stands lays).
// Every pass that was laid is made here, answered or refused by its mind,
// so none keeps less than another; what it took waits for no later pass.
func (f *Flight) takes(n int, at time.Time, hive, now string, marks []string) Pass {
	pass := Pass{N: n, At: at, Opened: f.rec.Results, Hive: hive, Now: now, Heard: f.rec.Heard, Landed: f.rec.Landed, Worded: f.rec.Worded, Laid: f.laidMarks(marks)}
	if !f.rec.Roadless { // words of a record from before: how they reached her is not known
		pass.Ears = ears(len(f.rec.Heard), f.rec.Aloud)
	}
	f.rec.News, f.rec.Results, f.rec.Due, f.rec.Words, f.rec.Heard, f.rec.Aloud, f.rec.Roadless = nil, nil, false, nil, nil, 0, false
	f.rec.Landed, f.rec.Worded, f.rec.Laid = nil, nil, nil
	return pass
}

// ask makes the call of a mind, under a cancel a person's stop holds. A
// stop that came before the call is a call never made.
func (f *Flight) ask(ctx context.Context, a Asking) (Answer, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	f.inMu.Lock()
	if f.halt {
		f.inMu.Unlock()
		f.quick.end() // a call never made: no quick word is said for it
		return Answer{Stopped: true}, nil
	}
	f.stopCall = cancel
	f.inMu.Unlock()
	a.Each, a.Calling = f.quick.arm(a.Each, a.Calling)
	sent := time.Now()
	ans, err := f.minds.Ask(ctx, a)
	if err != nil && ctx.Err() != nil {
		// the stop (or its Nurse ending) came while the call was still being
		// seated, before the mind was asked: a call never made, as above,
		// never a mind that could not be asked, and nothing laid, for
		// nothing was sent
		f.quick.end()
		f.inMu.Lock()
		f.stopCall = nil
		f.inMu.Unlock()
		return Answer{Stopped: true}, nil
	}
	if no := (NoMind{}); !errors.As(err, &no) {
		f.quick.end() // her call is over: no quick word is said after it; one that found no mind waits with her turn
	}
	f.inMu.Lock()
	f.stopCall = nil
	if err == nil {
		// the laid turns are only what the mind was sent and answered,
		// whole or until a person's stop: held as it is, no copy
		f.laid, f.laidAt, f.laidPrompt = &a, sent, ans.Prompt
		f.answered = &Answered{At: time.Now(), Mind: ans.Mind, MindKey: ans.MindKey, Written: ans.Written, WroteMS: ans.WroteMS}
	}
	f.inMu.Unlock()
	if ans.Stopped {
		ans.Calls = nil
	}
	return ans, err
}

// refused ends a pass whose mind answered its call with a refusal of its
// own (Final). Kept waiting, the flight would sleep on a fact that never
// changes the call; so the pass ends here as missed, and what was new is
// taken as read: the flight wakes for what comes after it, the person's
// next words or a fact it reads. Nothing is written as hers: the pass keeps
// the person's words and no answer, the person is told by the hive (a
// Waits line, naming it), and she is told by the hive's record on her next
// pass (Pass.Refused, record). A task is stopped, saying why.
func (f *Flight) refused(pass Pass, mark, system, why string, unrun []Receipt) {
	if f.wants {
		f.fs.want(f, false, false, false) // nobody waits on its want: it is not a mind it lacks
	}
	f.rec.Took++
	f.rec.Mark = mark
	why = strings.Join(strings.Fields(why), " ") // one line, as a record's line is
	n := pass.N
	pass.End, pass.Acts, pass.Refused = Missed, unrun, why
	whose := "its"
	if f.call.Person {
		whose = "her"
	}
	f.emit(Line{N: n, Waits: byHive + ": " + whose + " mind did not answer: " + why})
	f.worded = true // the person was told, by the hive: the hindbrain says nothing for her (spoken)
	f.remember(Answer{}, system, pass)
	if !f.kind.Standing {
		f.stop("its mind refused its call: " + why)
	}
}

// noMind is what a flight's thread says while no mind takes its call: that
// none can be started for it yet, and what each pool offered to its want
// waits on, as the frames' offers say it; the door's own words where no
// pool has said why.
func (f *Flight) noMind(no NoMind) error {
	key := f.Card.Name + "/" + f.call.Name
	var why []string
	for _, st := range f.fs.hum.Facts("offer") {
		var o struct {
			Want  string `json:"want"`
			Pool  string `json:"pool"`
			Why   string `json:"why"`
			Taken string `json:"taken"`
		}
		if st.Name != "offer" || st.Unknown || st.Decode(&o) != nil || o.Want != key {
			continue
		}
		switch {
		case o.Why != "":
			why = append(why, st.Frame+"/"+o.Pool+": "+o.Why)
		case o.Taken != "":
			why = append(why, st.Frame+"/"+o.Pool+" is kept for "+o.Taken)
		}
	}
	if len(why) == 0 {
		return no
	}
	return NoMind{Why: "no mind can be started for it yet: " + strings.Join(why, "; "), Lifts: no.Lifts}
}

// waiting tells whoever follows that the flight cannot answer yet, and what
// would let it. It is said once for as long as it stays the same.
func (f *Flight) waiting(n int, why string) {
	f.inMu.Lock()
	same := len(f.now) > 0 && f.now[len(f.now)-1].Waits == why
	f.inMu.Unlock()
	if !same {
		f.emit(Line{N: n, Waits: why})
	}
}

// silence is the hive's word to a flight a person reads whose pass came to
// no words and no call.
const silence = byHive + ": nothing you wrote reached the person, who is waiting for your words"

// owned is the hindbrain speaking for a flight a person reads, when its
// mind's calls kept missing: two in one wake, or one still unanswered when
// the wake's passes were spent. A miss is not a loop: the wake ends with
// what the last miss's receipt says, and the mind is not asked to write it.
func (f *Flight) owned() {
	if f.missed == nil || !f.rec.Due || f.call == nil || !f.call.Person {
		return
	}
	f.hind("I could not do that. " + cameTo(*f.missed))
}

// spoken is the hindbrain speaking for a flight a person reads whose wake
// made passes and gave that person no words: silent when asked once more,
// or its passes spent on acts. It says what the last act came to, so the
// person always gets words. A person's stop is not silence.
func (f *Flight) spoken() {
	if f.call == nil || !f.call.Person || !f.awaited || !f.passed || f.worded || f.halted() {
		return
	}
	words := "I have no words for that."
	if f.lastAct != nil {
		words = cameTo(*f.lastAct)
	}
	f.hind(words)
}

// cameTo is what an act came to, in a line: its hand, its outcome, and its
// refusal or what it reported.
//
// It is one plain line: what the act did, or that it did not, with what
// lifts a refusal. Never a result's whole body: a read's rows or an error's
// text are not words she said.
func cameTo(r Receipt) string {
	switch r.Outcome() {
	case Ran:
		return r.Act + " ran."
	case WasRefused:
		return r.Act + " was refused: " + r.Refused.Why + ". What would let it: " + r.Refused.Lifts + "."
	case HeldForWord:
		return r.Act + " waits for the keeper's word."
	case NotRunDry:
		return r.Act + " was not run: this flight is dry."
	case NotKnown:
		if r.Exit != -1 {
			return r.Act + ": not known, what it reads did not answer."
		}
		return r.Act + ": whether it ran is not known, a restart cut it off."
	}
	return r.Act + " failed."
}

// hind is words the hindbrain says for a flight, kept as its pass: no mind
// is asked to write them, and what the last pass's calls came to is laid
// before them, so its memory stays whole.
func (f *Flight) hind(words string) {
	n := f.rec.Took + 1
	f.rec.Took++
	if err := f.book.number(n); err != nil {
		f.fs.hum.Fault("the count of "+f.ID, err)
	}
	f.emit(Line{N: n, Words: words})
	pass := Pass{N: n, At: time.Now(), Opened: f.rec.Results, Answer: words, Said: words, End: Done, Hind: true}
	f.rec.Results, f.rec.Due = nil, false
	f.remember(Answer{Text: words}, "", pass)
}

// remember appends a pass to memory as it was sent and answered, with the
// tokens it added by the engine's own count, and moves the window's start
// when memory has passed three quarters of its bound. The pass's end is
// said to whoever follows.
func (f *Flight) remember(ans Answer, system string, pass Pass) {
	added := tokens(pass.Hive) + tokens(pass.Now) + tokens(ans.Text)
	for _, r := range pass.Opened {
		added += tokens(r.Text)
	}
	for _, d := range pass.Calls {
		added += tokens(d.Act) + 8*len(d.Args) + 8
	}
	if len(f.rec.Passes) == 0 && ans.Prompt == 0 {
		// the engine gave no count: the system text's is taken from its length
		f.rec.System = tokens(system)
		f.rec.Prompt = f.rec.System
	}
	if total := ans.Prompt + ans.Written; ans.Prompt > 0 {
		if len(f.rec.Passes) == 0 {
			// the first prompt is the system text, the tools and one turn, and
			// the engine counts them as one: all but the turn is taken as the system's
			f.rec.System = max(ans.Prompt-tokens(pass.Hive)-tokens(pass.Now), 0)
			f.rec.Prompt = f.rec.System
		}
		added, f.rec.Prompt = max(total-f.rec.Prompt, 0), total
	} else {
		f.rec.Prompt += added
	}
	pass.Tokens = added
	if f.call.Person {
		f.passed = true
		f.worded = f.worded || strings.TrimSpace(pass.Said) != ""
		pass = f.quickened(pass) // a quick word is not her words to the person: it heads them
	}
	if f.dry != nil {
		// a pass the hindbrain spoke is marked so; a pass's own
		// results are what it leaves for the next to read
		f.dry.add(pass, ans, pass.Hind, f.rec.Results)
	}
	if ans.Ctx > 0 {
		f.rec.Ctx = ans.Ctx // the mind that answered: her window is cut to what it holds
	}
	bound := f.ctx() - f.rec.System - f.Card.Budget.AnswerTokens
	for i := range pass.Landed {
		f.emit(Line{N: pass.N, Landed: &pass.Landed[i]}) // under the words of the pass that read it
	}
	if f.call.Person && len(pass.Heard) == 0 && len(pass.Landed) == 0 && strings.TrimSpace(pass.Said) != "" && !f.unasked.IsZero() {
		// her pulse: no person woke this pass and it said something, so it
		// is told. A landing is told by its own line
		pass.Tell = f.tell(time.Now())
		f.emit(Line{N: pass.N, Tell: pass.Tell})
		if _, err := f.fs.hum.Say(hum.Event{Name: "pulse.told"}, Pulse{Flight: f.ID, Bee: f.Card.Name, N: pass.N, Tell: *pass.Tell}); err != nil {
			f.fs.hum.Fault("telling her pulse on the hum", err)
		}
	}
	f.unasked, f.about = time.Time{}, nil
	f.emit(Line{N: pass.N, End: pass.End})
	f.inMu.Lock() // a follower may be reading the passes
	words := pass
	words.Acts = nil // its calls ran after its words were written
	read := f.windowRead(words)
	pass.Read = &read // its words' mark, read once, while what she read lies in her window
	f.rec.Passes = append(f.rec.Passes, pass)
	f.inPass = Pass{}
	f.now = nil // its lines are the pass's own now
	f.inMu.Unlock()
	f.letGo(Window(f.counted(), 0, bound))
}

// letGo lets the first n passes of its memory go: to the archive, before
// the record is written without them, and to its bee's memory, as its mind
// no longer reads them.
func (f *Flight) letGo(n int) {
	if n <= 0 {
		return
	}
	f.inMu.Lock() // a follower may be reading the passes
	left := f.rec.Passes[:n]
	for _, p := range left {
		if !f.hidden(p.N) { // one taken back whole holds no tokens of its prompt
			f.rec.Prompt -= p.Tokens
		}
	}
	f.book.let(left)
	f.rec.Passes = append([]Pass(nil), f.rec.Passes[n:]...)
	f.inMu.Unlock()
	f.give(left)
}

// stop is the stop at budget: the Messenger is told what stopped and why,
// and the item is closed.
func (f *Flight) stop(why string) {
	if f.rec.By == "" {
		// a task another flight hatched is told of by its landing, once
		f.hands.Run(context.Background(), Call{Flight: f.ID, Bee: f.Card.Name, Item: f.rec.Item, Hand: "tell",
			Args: map[string]any{"words": f.Card.Name + " stopped work on " + f.rec.Item + ": " + why}, Why: "the stop at budget"})
	}
	if f.ending.CompareAndSwap(nil, &why) {
		f.stopped = why
	}
}

// sleepsFar says whether the flight sleeps on something far: a moment it
// set that has not come, or a flight it hatched that has not landed.
func (f *Flight) sleepsFar() bool {
	f.inMu.Lock()
	moment := f.next != nil
	f.inMu.Unlock()
	if moment {
		return true
	}
	f.fs.mu.Lock()
	defer f.fs.mu.Unlock()
	for _, other := range f.fs.live {
		if other.rec.By == f.ID {
			return true
		}
	}
	return false
}

// waitsOn says whether something can wake the flight besides a word: a name
// on the hum its bee card is driven by, a moment it set that has not come,
// a flight it hatched that has not landed, or the keeper's word on an act
// of its still held.
func (f *Flight) waitsOn() bool {
	return len(f.Card.Drive.Hum) > 0 || f.sleepsFar() || slices.ContainsFunc(f.rec.Acts, func(r Receipt) bool { return r.Held })
}

// unheard notes a thing no person said reaching the flight: the first's
// time, and what each was.
func (f *Flight) unheard(at time.Time, about string) {
	if !at.IsZero() && (f.unasked.IsZero() || at.Before(f.unasked)) {
		f.unasked = at
	}
	if about != "" && !slices.Contains(f.about, about) {
		f.about = append(f.about, about)
	}
}

// tell is her pulse's tell of the pass now ending, at now: quiet past the
// keeper's tells a day, counted over the 24 hours before it in her record's
// own list of tells, which outlives her window. No clock is armed for the
// count.
func (f *Flight) tell(now time.Time) *Tell {
	t := &Tell{About: f.about, Since: f.unasked, At: now}
	if s := now.Sub(f.unasked).Seconds(); s >= 0 {
		t.S = &s // an event said by a peer whose clock runs ahead is unknown, never a negative
	}
	f.rec.Tells = slices.DeleteFunc(f.rec.Tells, func(at time.Time) bool { return now.Sub(at) >= 24*time.Hour })
	t.Quiet = len(f.rec.Tells) >= f.fs.TellsADay()
	if !t.Quiet {
		f.rec.Tells = append(f.rec.Tells, now)
	}
	return t
}

// Cut is a reply a person reads that ended before its own end: at the
// bound her card's call sets, or at her comb's end. It is a fact of her
// thread, and Said is what the person is told under her words. Never
// parsed from her words: the engine said why it stopped.
type Cut struct {
	Written int    `json:"written"`          // the tokens it wrote, by the engine's count
	Bound   int    `json:"bound,omitempty"`  // the bound it reached; 0 where it reached her comb's end
	Lesser  string `json:"lesser,omitempty"` // which the bound was, the lesser of the two: "guard", her card's call's reply, or "room", what her thread left in her call's context
	Said    string `json:"said"`
}

// cutOf is the fact of a reply cut, by the engine's count against the
// bound it was sent: her card's guard, or the room her thread left in her
// call's context where that was less, each told in its own words.
func cutOf(written, bound, guard int) Cut {
	switch {
	case bound > 0 && written >= bound && bound < guard:
		return Cut{Written: written, Bound: bound, Lesser: "room",
			Said: "\n\n(Cut short: this reply used all the room left in this talk, " + strconv.Itoa(bound) +
				" tokens, less than the most one reply may run to, " + strconv.Itoa(guard) + ".)"}
	case bound > 0 && written >= bound:
		return Cut{Written: written, Bound: bound, Lesser: "guard",
			Said: "\n\n(Cut short: this reply reached the most one reply may run to, " + strconv.Itoa(bound) + " tokens.)"}
	}
	return Cut{Written: written, Said: "\n\n(Cut short: this reply filled the room her mind had for it.)"}
}

// word is what her mind is told of a cut on its next pass: what it wrote
// was shown, and the person was told it was cut.
func (c Cut) word() string {
	why := "it filled its comb"
	switch c.Lesser {
	case "room":
		why = "it used all the room your thread left, " + strconv.Itoa(c.Bound) + " tokens"
	case "guard":
		why = "it reached its bound of " + strconv.Itoa(c.Bound) + " tokens"
	}
	return said(byHive, "your last reply was ended before its own end: "+why+"; the person read what you wrote and was told it was cut short")
}

// unshown is a pass's act that ran and is shown under no words.
func unshown(r Receipt) Receipt { r.Unshown = true; return r }
