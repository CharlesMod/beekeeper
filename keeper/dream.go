package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
)

const (
	maxDreamPayloadBytes = 24 << 10 // 24 KiB safe byte budget per Dreamer pass
	// DreamDeepModel is the default cognitive tier targeted by background
	// Dreamer sleep consolidation passes.
	DreamDeepModel = "deep"
	// DreamPriority is sent as X-Easy-Priority for circadian Dreamer passes so
	// waking traffic always preempts sleep replay.
	DreamPriority = "background"
)

// NewDreamerOne constructs a keeper.One configured for circadian background
// sleep consolidation targeting the deep cortex tier at background priority
// with an isolated context key and NoCache=true.
func NewDreamerOne(mind *Mind, slot int, settings Settings, deepModel string) *One {
	if strings.TrimSpace(deepModel) == "" {
		deepModel = DreamDeepModel
	}
	return &One{
		Mind:       mind,
		Slot:       slot,
		Settings:   settings,
		Model:      deepModel,
		Priority:   DreamPriority,
		ContextKey: "dreamer:deep",
		NoCache:    true,
	}
}

// DreamAskFn asks a dreaming mind to read the record since the last pass and
// propose checked notes, retired notes, and a day line. When ctx is cancelled
// (for example, when the keeper starts speaking), DreamAskFn should return
// ctx.Err() promptly so nothing is half-written.
type DreamAskFn func(ctx context.Context, d mb.Dreaming) (mb.DreamPass, error)

// DreamPassResult summarizes one call to RunDreamPass.
type DreamPassResult struct {
	Ran     bool
	Yielded bool
	Report  mb.DreamReport
}

// RunDreamPass runs one Dreamer pass against mem when mem.DreamOwed() is true.
// It checks ctx before asking and again before folding so that a mid-dream
// cancellation (such as keeper speech arriving) yields immediately and leaves
// nothing half-written in memory.
func RunDreamPass(ctx context.Context, mem *mb.Memory, askFn DreamAskFn) (DreamPassResult, error) {
	if mem == nil || askFn == nil {
		return DreamPassResult{}, nil
	}
	if ctx.Err() != nil {
		return DreamPassResult{Yielded: true}, nil
	}
	if !mem.DreamOwed() {
		return DreamPassResult{}, nil
	}
	d := mem.ForDreaming()
	pass, err := askFn(ctx, d)
	if err != nil {
		if ctx.Err() != nil || errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			return DreamPassResult{Yielded: true}, nil
		}
		return DreamPassResult{}, err
	}
	if ctx.Err() != nil {
		return DreamPassResult{Yielded: true}, nil
	}
	if pass.To == 0 {
		pass.To = d.To
	}
	rep, err := mem.Fold(pass)
	if err != nil {
		return DreamPassResult{}, err
	}
	return DreamPassResult{Ran: true, Report: rep}, nil
}

var dreamPassShape = json.RawMessage(`{
  "type": "object",
  "properties": {
    "notes": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "text": {"type": "string"},
          "about": {"type": "array", "items": {"type": "string"}},
          "pointer": {
            "type": "object",
            "properties": {
              "event": {"type": "integer"},
              "words": {"type": "string"}
            },
            "required": ["event", "words"],
            "additionalProperties": false
          }
        },
        "required": ["text", "pointer"],
        "additionalProperties": false
      }
    },
    "gone": {
      "type": "array",
      "items": {
        "type": "object",
        "properties": {
          "note": {"type": "string"},
          "pointer": {
            "type": "object",
            "properties": {
              "event": {"type": "integer"},
              "words": {"type": "string"}
            },
            "required": ["event", "words"],
            "additionalProperties": false
          }
        },
        "required": ["note", "pointer"],
        "additionalProperties": false
      }
    },
    "day": {"type": "string"}
  },
  "required": ["day"],
  "additionalProperties": false
}`)

// DreamOneAsk returns a DreamAskFn backed by keeper.One so the runner can ask
// the deep cortex tier for a structured DreamPass on a day boundary at
// background priority without touching waking conversation KV caches.
func DreamOneAsk(one *One) DreamAskFn {
	if one == nil {
		return nil
	}
	dreamOne := *one
	if strings.TrimSpace(dreamOne.Model) == "" {
		dreamOne.Model = DreamDeepModel
	}
	if strings.TrimSpace(dreamOne.Priority) == "" {
		dreamOne.Priority = DreamPriority
	}
	if strings.TrimSpace(dreamOne.ContextKey) == "" {
		dreamOne.ContextKey = "dreamer:deep"
	}
	dreamOne.NoCache = true
	return func(ctx context.Context, d mb.Dreaming) (mb.DreamPass, error) {
		if ctx.Err() != nil {
			return mb.DreamPass{}, ctx.Err()
		}
		chunk, payload, err := chunkDreaming(d, maxDreamPayloadBytes)
		if err != nil {
			return mb.DreamPass{}, fmt.Errorf("marshal dreaming payload: %w", err)
		}
		raw, _, err := dreamOne.Ask(ctx, Question{
			Role:   "dreamer",
			Item:   fmt.Sprintf("dream-%d-%d", chunk.From, chunk.To),
			System: "You are the Dreamer pass reviewing one bee's record since her last dream. Propose concise notes that cite exact words from a non-model event, retire any checked notes the record contradicts, and write one plain line summarizing the day.",
			Data: []Datum{
				{From: "record since last dream", Text: string(payload)},
			},
			Ask:   "Distill any durable notes (each citing exact event number and words), list any gone checked notes, and give one plain day line.",
			Shape: dreamPassShape,
		})
		if err != nil {
			return mb.DreamPass{}, err
		}
		var pass mb.DreamPass
		if err := json.Unmarshal(raw, &pass); err != nil {
			return mb.DreamPass{}, fmt.Errorf("dream pass json: %w", err)
		}
		pass.To = chunk.To
		pass.Day = strings.TrimSpace(pass.Day)
		return pass, nil
	}
}

func chunkDreaming(d mb.Dreaming, budget int) (mb.Dreaming, []byte, error) {
	if budget <= 0 {
		budget = maxDreamPayloadBytes
	}
	full, err := json.Marshal(d)
	if err != nil {
		return mb.Dreaming{}, nil, err
	}
	if len(full) <= budget {
		return d, full, nil
	}

	chunk := mb.Dreaming{
		From:  d.From,
		To:    d.To,
		Cases: d.Cases,
		Facts: d.Facts,
		Pad:   d.Pad,
	}
	maxMeta := budget / 2
	baseBytes, err := json.Marshal(chunk)
	if err != nil {
		return mb.Dreaming{}, nil, err
	}
	if len(baseBytes) > maxMeta {
		chunk.Cases = nil
		baseBytes, _ = json.Marshal(chunk)
	}
	if len(baseBytes) > maxMeta {
		chunk.Pad = nil
		baseBytes, _ = json.Marshal(chunk)
	}
	if len(baseBytes) > maxMeta && len(chunk.Facts) > 0 {
		// Keep as many recent facts as fit within maxMeta.
		var kept []mb.Fact
		usedFacts := 0
		for i := len(chunk.Facts) - 1; i >= 0; i-- {
			fb, _ := json.Marshal(chunk.Facts[i])
			if usedFacts+len(fb)+1 > maxMeta-128 {
				break
			}
			kept = append(kept, chunk.Facts[i])
			usedFacts += len(fb) + 1
		}
		for i, j := 0, len(kept)-1; i < j; i, j = i+1, j-1 {
			kept[i], kept[j] = kept[j], kept[i]
		}
		chunk.Facts = kept
		baseBytes, _ = json.Marshal(chunk)
	}

	evBudget := budget - len(baseBytes)
	if evBudget < 1024 {
		evBudget = 1024
	}

	used := 0
	for i, ev := range d.Events {
		eb, err := json.Marshal(ev)
		if err != nil {
			continue
		}
		if i == 0 && len(eb) > evBudget {
			maxWords := evBudget - 512
			if maxWords < 256 {
				maxWords = 256
			}
			ev.Words = truncateUTF8Bytes(ev.Words, maxWords)
			eb, err = json.Marshal(ev)
			if err != nil {
				continue
			}
		} else if i > 0 && used+len(eb)+1 > evBudget {
			break
		}
		chunk.Events = append(chunk.Events, ev)
		used += len(eb) + 1
	}

	if len(chunk.Events) > 0 && len(chunk.Events) < len(d.Events) {
		if seq := chunk.Events[len(chunk.Events)-1].Seq; seq > 0 {
			chunk.To = seq
		}
	}

	data, err := json.Marshal(chunk)
	if err != nil {
		return mb.Dreaming{}, nil, err
	}
	return chunk, data, nil
}

func truncateUTF8Bytes(s string, maxBytes int) string {
	if maxBytes <= 0 || len(s) <= maxBytes {
		return s
	}
	n := maxBytes
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n]
}
