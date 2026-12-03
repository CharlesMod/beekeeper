package keeper

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	mb "github.com/CharlesMod/bees/anatomy/mushroomBody"
)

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
// a bee's mind for a structured DreamPass on a day boundary without sharing the
// conversation or steward slot.
func DreamOneAsk(one *One) DreamAskFn {
	if one == nil {
		return nil
	}
	return func(ctx context.Context, d mb.Dreaming) (mb.DreamPass, error) {
		if ctx.Err() != nil {
			return mb.DreamPass{}, ctx.Err()
		}
		raw, _, err := one.Ask(ctx, Question{
			Role:   "dreamer",
			Item:   fmt.Sprintf("dream-%d-%d", d.From, d.To),
			System: "You are the Dreamer pass reviewing one bee's record since her last dream. Propose concise notes that cite exact words from a non-model event, retire any checked notes the record contradicts, and write one plain line summarizing the day.",
			Data: []Datum{
				{From: "record since last dream", Text: Plain(d)},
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
		pass.To = d.To
		pass.Day = strings.TrimSpace(pass.Day)
		return pass, nil
	}
}
