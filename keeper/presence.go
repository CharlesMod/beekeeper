package keeper

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
	"github.com/CharlesMod/bees/anatomy/presence"
)

// FollowUpExecFn optionally executes a deterministically resolved follow-up
// without invoking a language model.
type FollowUpExecFn func(ctx context.Context, res presence.FollowResolution) (reply string, act *presence.Act, err error)

// TurnGateConfig configures a TurnGate combining zero-model presence gates,
// scene follow-up resolution, instant verbs, instant keeper self-fact capture,
// portrait compilation, hybrid recall, and event-triggered intentions.
type TurnGateConfig struct {
	AssistantName string
	Wake          []string
	Gate          *presence.AddressGate
	Scene         *presence.Scene
	Instant       *presence.InstantTable
	House         presence.HouseControl
	Volume        presence.VolumeControl
	Mem           *mb.Memory
	FollowUpExec  FollowUpExecFn
}

const maxCachedEntityPortraits = 128

// TurnGate executes the strict AIcore turn order before any language model is asked.
type TurnGate struct {
	mu                   sync.Mutex
	assistantName        string
	nameLower            string
	wake                 []string
	wakePhrases          []string
	trailingSeps         []string
	gate                 *presence.AddressGate
	scene                *presence.Scene
	instant              *presence.InstantTable
	house                presence.HouseControl
	volume               presence.VolumeControl
	mem                  *mb.Memory
	followExec           FollowUpExecFn
	lastTurnAt           time.Time
	portraitGen          uint64
	keeperPortraitCached bool
	keeperPortrait       string
	entityPortraits      map[string]string
}

// NewTurnGate constructs a TurnGate from cfg.
func NewTurnGate(cfg TurnGateConfig) *TurnGate {
	gate := cfg.Gate
	if gate == nil {
		gate = presence.NewAddressGate()
	}
	scene := cfg.Scene
	if scene == nil {
		scene = presence.NewMemoryScene()
	}
	assistantName := strings.TrimSpace(cfg.AssistantName)
	wake := append([]string(nil), cfg.Wake...)
	wakePhrases := append([]string(nil), wake...)
	var nameLower string
	var trailingSeps []string
	if assistantName != "" {
		wakePhrases = append(wakePhrases,
			"hey "+assistantName,
			"hi "+assistantName,
			"ok "+assistantName,
			"okay "+assistantName,
			assistantName,
		)
		nameLower = strings.ToLower(assistantName)
		trailingSeps = []string{", " + nameLower, " " + nameLower}
	}
	return &TurnGate{
		assistantName: assistantName,
		nameLower:     nameLower,
		wake:          wake,
		wakePhrases:   wakePhrases,
		trailingSeps:  trailingSeps,
		gate:          gate,
		scene:         scene,
		instant:       cfg.Instant,
		house:         cfg.House,
		volume:        cfg.Volume,
		mem:           cfg.Mem,
		followExec:    cfg.FollowUpExec,
	}
}

// InvalidatePortraits clears cached keeper and entity portraits so subsequent
// turns rebuild them from memory.
func (g *TurnGate) InvalidatePortraits() {
	g.mu.Lock()
	g.portraitGen++
	g.keeperPortraitCached = false
	g.keeperPortrait = ""
	g.entityPortraits = nil
	g.mu.Unlock()
}

func (g *TurnGate) cachedKeeperPortrait() string {
	g.mu.Lock()
	if g.keeperPortraitCached {
		p := g.keeperPortrait
		g.mu.Unlock()
		return p
	}
	gen := g.portraitGen
	g.mu.Unlock()

	kp := g.mem.BuildPortrait(mb.SourceKeeper)
	var formatted string
	if len(kp.Lines) > 0 {
		formatted = mb.FormatPortrait(kp)
	}

	g.mu.Lock()
	if g.portraitGen == gen {
		g.keeperPortrait = formatted
		g.keeperPortraitCached = true
	}
	g.mu.Unlock()
	return formatted
}

func (g *TurnGate) cachedEntityPortrait(ent string) string {
	key := strings.ToLower(strings.TrimSpace(ent))
	g.mu.Lock()
	if g.entityPortraits != nil {
		if p, ok := g.entityPortraits[key]; ok {
			g.mu.Unlock()
			return p
		}
	}
	gen := g.portraitGen
	g.mu.Unlock()

	ep := g.mem.BuildPortrait(ent)
	var formatted string
	if len(ep.Lines) > 0 {
		formatted = mb.FormatPortrait(ep)
	}

	g.mu.Lock()
	if g.portraitGen == gen {
		if g.entityPortraits == nil || len(g.entityPortraits) >= maxCachedEntityPortraits {
			g.entityPortraits = map[string]string{}
		}
		g.entityPortraits[key] = formatted
	}
	g.mu.Unlock()
	return formatted
}

// Gate returns the underlying AddressGate.
func (g *TurnGate) Gate() *presence.AddressGate { return g.gate }

// Scene returns the underlying follow-up Scene.
func (g *TurnGate) Scene() *presence.Scene { return g.scene }

// Instant returns the underlying InstantTable.
func (g *TurnGate) Instant() *presence.InstantTable { return g.instant }

// TurnInput carries all signals for one incoming turn.
type TurnInput struct {
	Words          string
	Speaker        string
	Grade          string // keeper, household, known, unknown
	Known          bool
	Wake           bool
	Room           string
	SinceLast      time.Duration
	ContinueWindow time.Duration
	TVCadence      bool
	At             time.Time
	EventSeq       int
	NamedEntities  []string
	Event          *mb.IntentionEvent
	HybridOpts     mb.HybridOptions
}

// PresenceTurn is the complete result of TurnGate.HandleTurn.
// When Handled is true, the caller does not invoke any language model.
type PresenceTurn struct {
	Address         presence.AddressDecision
	Handled         bool
	Silent          bool
	Cue             string
	Reply           string
	Scope           string
	Words           string
	FollowUp        *presence.FollowResolution
	Instant         *presence.InstantResult
	SelfFacts       []mb.TemporalWriteResult
	KeeperPortrait  string
	EntityPortraits map[string]string
	HybridRecall    mb.HybridResult
	FiredIntentions []mb.FiredIntention
	MindContext     string
	Err             error
}

// HandleTurn runs one turn in strict AIcore order:
//  1. AddressGate.Judge: NotMe/AboutMe -> silent; Unsure -> "hm?" cue only; Unknown -> guest scope.
//  2. Scene.ResolveFollowUp: deterministic follow-up resolution without a model.
//  3. InstantTable.Match: zero-model instant verb (works even with nil mind/engine) + record act in Scene.
//  4. mem.CaptureSelfFact: verbatim same-turn keeper self-fact capture.
//  5. Portrait line (keeper + named entity mini-portraits) + mem.HybridRecall context for the mind.
//  6. mem.Intentions().OnEvent: surface any fired event-triggered intentions.
func (g *TurnGate) HandleTurn(ctx context.Context, in TurnInput) PresenceTurn {
	at := in.At
	if at.IsZero() {
		at = time.Now().UTC()
	}

	g.mu.Lock()
	since := in.SinceLast
	if since == 0 && !g.lastTurnAt.IsZero() {
		if d := at.Sub(g.lastTurnAt); d > 0 {
			since = d
		}
	}
	g.mu.Unlock()

	// 1. Address gate
	dec := g.gate.Judge(presence.AddressInput{
		Wake:           in.Wake,
		Speaker:        in.Speaker,
		Grade:          in.Grade,
		Known:          in.Known,
		SinceLast:      since,
		ContinueWindow: in.ContinueWindow,
		Text:           in.Words,
		AssistantName:  g.assistantName,
		TVCadence:      in.TVCadence,
	})

	out := PresenceTurn{
		Address: dec,
		Scope:   dec.AllowedScope,
		Words:   strings.TrimSpace(in.Words),
	}

	if dec.Addressed == presence.NotMe || dec.Addressed == presence.AboutMe {
		out.Handled = true
		out.Silent = true
		return out
	}
	if dec.Addressed == presence.Unsure {
		out.Handled = true
		out.Cue = dec.Cue
		out.Reply = dec.Cue
		return out
	}

	g.mu.Lock()
	g.lastTurnAt = at
	g.mu.Unlock()

	cleanWords := g.stripAddress(in.Words)
	out.Words = cleanWords

	speaker := strings.TrimSpace(in.Speaker)
	if speaker == "" {
		if dec.Addressed == presence.Keeper {
			speaker = mb.SourceKeeper
		} else {
			speaker = string(dec.Addressed)
		}
	}

	// 2. Follow-up scene resolution (deterministic, zero model)
	if g.scene != nil {
		if fu, ok := g.scene.ResolveFollowUp(cleanWords, in.Room); ok {
			reply, newAct, err := g.executeFollowUp(ctx, fu, speaker, at)
			if newAct != nil {
				if newAct.Room == "" {
					newAct.Room = fu.Room
				}
				if newAct.Speaker == "" {
					newAct.Speaker = speaker
				}
				_ = g.scene.RecordAct(*newAct)
			}
			_ = g.scene.RecordExchange(presence.Exchange{
				At:      at,
				Speaker: speaker,
				Room:    firstNonEmptyStr(fu.Room, in.Room),
				Heard:   cleanWords,
				Reply:   reply,
				ActVerb: fu.Verb,
			})
			out.Handled = true
			out.FollowUp = &fu
			out.Reply = reply
			out.Err = err
			if in.Event != nil {
				out.FiredIntentions = g.fireIntentions(*in.Event)
			}
			return out
		}
	}

	// 3. Zero-model instant verbs (works even with no mind/engine)
	if g.instant != nil {
		res := g.instant.Match(cleanWords)
		if res.Matched {
			if res.ActRecord != nil && g.scene != nil {
				act := *res.ActRecord
				if act.Room == "" {
					act.Room = in.Room
				}
				if act.Speaker == "" {
					act.Speaker = speaker
				}
				if act.At.IsZero() {
					act.At = at
				}
				_ = g.scene.RecordAct(act)
			}
			if g.scene != nil {
				_ = g.scene.RecordExchange(presence.Exchange{
					At:      at,
					Speaker: speaker,
					Room:    in.Room,
					Heard:   cleanWords,
					Reply:   res.Answer,
					ActVerb: res.Verb,
				})
			}
			out.Handled = true
			out.Instant = &res
			out.Reply = res.Answer
			out.Err = res.Err
			if in.Event != nil {
				out.FiredIntentions = g.fireIntentions(*in.Event)
			}
			return out
		}
	}

	// 4. Verbatim same-turn keeper self-fact capture
	if g.mem != nil && (dec.Addressed == presence.Keeper || dec.AllowedScope == presence.ScopeOwner) {
		captured, err := g.mem.CaptureSelfFact(in.EventSeq, mb.SourceKeeper, cleanWords, at)
		if err != nil {
			out.Err = err
		}
		out.SelfFacts = captured
		if len(captured) > 0 {
			g.InvalidatePortraits()
		}
	}

	// 5. Portrait line (keeper + named entity mini-portraits) + HybridRecall
	if g.mem != nil {
		if dec.AllowedScope == presence.ScopeOwner {
			out.KeeperPortrait = g.cachedKeeperPortrait()
		}

		entities := collectEntities(in.NamedEntities, speaker)
		if len(entities) > 0 {
			for _, ent := range entities {
				if formatted := g.cachedEntityPortrait(ent); formatted != "" {
					if out.EntityPortraits == nil {
						out.EntityPortraits = map[string]string{}
					}
					out.EntityPortraits[ent] = formatted
				}
			}
		}

		hopts := in.HybridOpts
		if hopts.Scope == "" {
			hopts.Scope = dec.AllowedScope
		}
		out.HybridRecall = g.mem.HybridRecall(cleanWords, hopts)
	}

	// 6. Event-triggered intentions
	if g.mem != nil {
		var ev mb.IntentionEvent
		if in.Event != nil {
			ev = *in.Event
		} else {
			ev = mb.IntentionEvent{
				Name:    "heard.turn",
				At:      at,
				Summary: cleanWords,
				Fields: map[string]string{
					"speaker": speaker,
					"room":    in.Room,
					"words":   cleanWords,
				},
			}
		}
		out.FiredIntentions = g.fireIntentions(ev)
	}

	out.MindContext = formatPresenceContext(out)
	return out
}

// FireEvent evaluates stored intentions against an external house, room, or
// flight event without requiring a spoken turn.
func (g *TurnGate) FireEvent(ev mb.IntentionEvent) []mb.FiredIntention {
	return g.fireIntentions(ev)
}

func (g *TurnGate) fireIntentions(ev mb.IntentionEvent) []mb.FiredIntention {
	if g.mem == nil {
		return nil
	}
	st, err := g.mem.Intentions()
	if err != nil || st == nil {
		return nil
	}
	return st.OnEvent(ev)
}

func (g *TurnGate) stripAddress(raw string) string {
	s := StripWake(strings.TrimSpace(raw), g.wakePhrases)
	if len(g.trailingSeps) > 0 {
		s = trimTrailingRuneSuffixFold(s, g.trailingSeps)
	}
	return strings.TrimSpace(s)
}

// trimTrailingRuneSuffixFold removes a trailing case-insensitive suffix after
// trimming trailing punctuation, slicing strictly on UTF-8 rune boundaries of s
// so characters whose lowercase form changes byte length cannot slice mid-rune.
func trimTrailingRuneSuffixFold(s string, suffixes []string) string {
	base := strings.TrimRight(s, ".!?")
	if base == "" {
		return s
	}
	for _, sep := range suffixes {
		need := utf8.RuneCountInString(sep)
		if need == 0 {
			continue
		}
		idx := len(base)
		count := 0
		for idx > 0 && count < need {
			_, size := utf8.DecodeLastRuneInString(base[:idx])
			idx -= size
			count++
		}
		if count == need && idx > 0 && strings.EqualFold(base[idx:], sep) {
			return strings.TrimSpace(base[:idx])
		}
	}
	return s
}

func (g *TurnGate) executeFollowUp(ctx context.Context, fu presence.FollowResolution, speaker string, at time.Time) (string, *presence.Act, error) {
	if g.followExec != nil {
		return g.followExec(ctx, fu)
	}

	// Built-in deterministic execution for Undo, HouseControl, and VolumeControl.
	if fu.Kind == "undo" && fu.Undo != nil {
		if fu.Undo.Run != nil {
			msg, err := fu.Undo.Run()
			if err != nil {
				return fmt.Sprintf("I couldn't undo that: %v", err), nil, err
			}
			if strings.TrimSpace(msg) == "" {
				msg = "Undone: " + fu.Undo.Description + "."
			}
			return msg, nil, nil
		}
		if g.house != nil {
			switch fu.Undo.Verb {
			case "house.dim":
				if pct, err := strconv.Atoi(fu.Undo.Args["percent"]); err == nil {
					if _, err := g.house.SetLevel(fu.Target, pct); err != nil {
						return fmt.Sprintf("I couldn't restore %s.", fu.Target), nil, err
					}
					return fmt.Sprintf("Restored %s to %d percent.", fu.Target, pct), nil, nil
				}
			case "house.on", "house.off":
				on := fu.Undo.Verb == "house.on"
				if _, err := g.house.SetPower(fu.Target, on); err != nil {
					return fmt.Sprintf("I couldn't restore %s.", fu.Target), nil, err
				}
				return fmt.Sprintf("Restored %s.", fu.Target), nil, nil
			}
		}
	}

	if g.house != nil && strings.HasPrefix(fu.Verb, "house.") {
		switch fu.Verb {
		case "house.dim":
			pct := int(math.Round(fu.Amount))
			prev, _ := g.house.State(fu.Target)
			if _, err := g.house.SetLevel(fu.Target, pct); err != nil {
				return fmt.Sprintf("I couldn't set %s to %d percent.", fu.Target, pct), nil, err
			}
			prevLevel := prev.Level
			undo := &presence.UndoAction{
				Verb:        "house.dim",
				Target:      fu.Target,
				Room:        fu.Room,
				Args:        map[string]string{"percent": strconv.Itoa(prevLevel)},
				Description: fmt.Sprintf("restore %s to %d%%", fu.Target, prevLevel),
				Run: func() (string, error) {
					return g.house.SetLevel(fu.Target, prevLevel)
				},
			}
			ans := fmt.Sprintf("Set %s to %d percent.", fu.Target, pct)
			act := &presence.Act{
				Verb:    "house.dim",
				Target:  fu.Target,
				Room:    fu.Room,
				Amount:  float64(pct),
				Step:    fu.Step,
				Unit:    "percent",
				Result:  ans,
				Undo:    undo,
				At:      at,
				Speaker: speaker,
			}
			return ans, act, nil

		case "house.on", "house.off":
			on := fu.Verb == "house.on"
			prev, _ := g.house.State(fu.Target)
			if _, err := g.house.SetPower(fu.Target, on); err != nil {
				return fmt.Sprintf("I couldn't change %s.", fu.Target), nil, err
			}
			prevOn := prev.On
			undoVerb := "house.off"
			if prevOn {
				undoVerb = "house.on"
			}
			undo := &presence.UndoAction{
				Verb:        undoVerb,
				Target:      fu.Target,
				Room:        fu.Room,
				Description: fmt.Sprintf("restore %s power to %t", fu.Target, prevOn),
				Run: func() (string, error) {
					return g.house.SetPower(fu.Target, prevOn)
				},
			}
			stateWord := "off"
			if on {
				stateWord = "on"
			}
			ans := fmt.Sprintf("Turned %s %s.", fu.Target, stateWord)
			act := &presence.Act{
				Verb:    fu.Verb,
				Target:  fu.Target,
				Room:    fu.Room,
				Result:  ans,
				Undo:    undo,
				At:      at,
				Speaker: speaker,
			}
			return ans, act, nil
		}
	}

	if g.volume != nil && strings.HasPrefix(fu.Verb, "volume.") {
		pct := int(math.Round(fu.Amount))
		prev, _ := g.volume.GetVolume()
		next, err := g.volume.SetVolume(pct)
		if err != nil {
			return "I couldn't change the volume.", nil, err
		}
		undo := &presence.UndoAction{
			Verb:        "volume.set",
			Target:      "volume",
			Args:        map[string]string{"percent": strconv.Itoa(prev)},
			Description: fmt.Sprintf("restore volume to %d%%", prev),
			Run: func() (string, error) {
				v, err := g.volume.SetVolume(prev)
				return fmt.Sprintf("Volume restored to %d percent.", v), err
			},
		}
		ans := fmt.Sprintf("Volume set to %d percent.", next)
		act := &presence.Act{
			Verb:    "volume.set",
			Target:  "volume",
			Amount:  float64(next),
			Step:    fu.Step,
			Unit:    "percent",
			Result:  ans,
			Undo:    undo,
			At:      at,
			Speaker: speaker,
		}
		return ans, act, nil
	}

	return fu.Description, nil, nil
}

var ignoredEntities = map[string]bool{
	"":              true,
	mb.SourceKeeper: true,
	"owner":         true,
	"unknown":       true,
	"known":         true,
	"household":     true,
}

func collectEntities(named []string, speaker string) []string {
	sp := strings.TrimSpace(speaker)
	spIgnored := ignoredEntities[strings.ToLower(sp)]
	if len(named) == 0 && spIgnored {
		return nil
	}
	var seen map[string]bool
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		k := strings.ToLower(s)
		if ignoredEntities[k] {
			return
		}
		if seen == nil {
			seen = map[string]bool{}
		} else if seen[k] {
			return
		}
		seen[k] = true
		out = append(out, s)
	}
	for _, n := range named {
		add(n)
	}
	if !spIgnored {
		add(sp)
	}
	if len(out) > 1 {
		sort.Strings(out)
	}
	return out
}

func formatPresenceContext(pt PresenceTurn) string {
	var parts []string
	if pt.KeeperPortrait != "" {
		parts = append(parts, "[beeKeeper: portrait]\n"+pt.KeeperPortrait)
	}
	if len(pt.EntityPortraits) > 0 {
		names := make([]string, 0, len(pt.EntityPortraits))
		for k := range pt.EntityPortraits {
			names = append(names, k)
		}
		sort.Strings(names)
		for _, name := range names {
			parts = append(parts, "[beeKeeper: portrait "+name+"]\n"+pt.EntityPortraits[name])
		}
	}
	if pt.HybridRecall.Found && len(pt.HybridRecall.Hits) > 0 {
		var lines []string
		for _, h := range pt.HybridRecall.Hits {
			lines = append(lines, fmt.Sprintf("- [%s %s, source: %s] %s", h.Kind, h.ID, h.Source, h.Text))
		}
		parts = append(parts, "[beeKeeper: recall]\n"+strings.Join(lines, "\n"))
	}
	if len(pt.FiredIntentions) > 0 {
		var lines []string
		for _, f := range pt.FiredIntentions {
			lines = append(lines, fmt.Sprintf("- [intention %s, triggered by %s] %s", f.Intention.ID, f.Event.Name, f.Intention.Text))
		}
		parts = append(parts, "[beeKeeper: intentions]\n"+strings.Join(lines, "\n"))
	}
	return strings.Join(parts, "\n")
}

func firstNonEmptyStr(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return strings.TrimSpace(v)
		}
	}
	return ""
}
