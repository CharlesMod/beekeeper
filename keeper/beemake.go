package keeper

import (
	"context"
	"fmt"
	"strings"
	"sync"
	"time"

	"github.com/CharlesMod/bees/anatomy/spine"
	"github.com/CharlesMod/bees/anatomy/spine/contracts"
	"github.com/CharlesMod/bees/caste"
)

const (
	pendingDraftTTL  = 30 * time.Minute
	maxPendingDrafts = 32
)

type pendingEntry struct {
	draft caste.BeeDraft
	at    time.Time
}

// BeeMaker wraps caste.DraftFromSentence and caste.CommitDraft as a live
// keeper.Hands implementation ("bee_make"). Nothing is written to disk until
// called with approve: true.
type BeeMaker struct {
	baseDir string
	mu      sync.Mutex
	pending map[string]pendingEntry
}

// BeeMakeHand creates a conversational bee maker hand rooted at baseDir.
func BeeMakeHand(baseDir string) *BeeMaker {
	return &BeeMaker{
		baseDir: baseDir,
		pending: map[string]pendingEntry{},
	}
}

func (b *BeeMaker) prunePendingLocked(now time.Time) {
	cutoff := now.Add(-pendingDraftTTL)
	for k, e := range b.pending {
		if e.at.Before(cutoff) {
			delete(b.pending, k)
		}
	}
	for len(b.pending) > maxPendingDrafts {
		var oldestKey string
		var oldestAt time.Time
		first := true
		for k, e := range b.pending {
			if first || e.at.Before(oldestAt) {
				oldestKey = k
				oldestAt = e.at
				first = false
			}
		}
		if oldestKey == "" {
			break
		}
		delete(b.pending, oldestKey)
	}
}

// Acts returns the keeper.Act definition for bee_make.
func (b *BeeMaker) Acts() []Act {
	return []Act{
		{
			Name:   "bee_make",
			Says:   "Draft a narrow-grant bee caste folder from one plain-English sentence, returning its declaration for keeper approval; commit and validate it only when approve is true.",
			Realm:  "system",
			Claims: []string{"created the bee", "made the bee", "built the bee"},
			Params: []Param{
				{Name: "sentence", Kind: "text", Says: "plain-English request describing the bee", Required: true},
				{Name: "approve", Kind: "bool", Says: "true only after the keeper explicitly approved the declaration"},
			},
		},
	}
}

// Act runs bee_make:
//   - approve=false (default): drafts a narrow-grant caste folder in memory and
//     returns Outcome "held" with the plain-language Declaration in Said.
//   - approve=true: commits the draft via caste.CommitDraft and validates the
//     written folder via caste.Load, returning Outcome "ran".
func (b *BeeMaker) Act(ctx context.Context, c Call) Receipt {
	now := time.Now().UTC()
	if err := ctx.Err(); err != nil {
		return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
	}
	if c.Act != "bee_make" {
		return Receipt{Call: c, Outcome: "not known", Said: "unknown act: " + c.Act, At: now}
	}
	sentence := stringArg(c.Args, "sentence")
	if sentence == "" {
		return Receipt{
			Call:    c,
			Outcome: "refused",
			Refusal: &Refusal{Rule: "args", Why: "bee_make requires sentence", Lifts: "provide a plain-English sentence", Count: 1},
			At:      now,
		}
	}
	approved := boolArg(c.Args, "approve")
	key := strings.ToLower(strings.TrimSpace(sentence))

	if !approved {
		draft, err := caste.DraftFromSentence(sentence, b.baseDir)
		if err != nil {
			return Receipt{
				Call:    c,
				Outcome: "refused",
				Refusal: &Refusal{Rule: "draft", Why: err.Error(), Lifts: "rephrase the bee request", Count: 1},
				Said:    err.Error(),
				At:      now,
			}
		}
		b.mu.Lock()
		b.pending[key] = pendingEntry{draft: draft, at: now}
		b.prunePendingLocked(now)
		b.mu.Unlock()
		return Receipt{
			Call:    c,
			Outcome: "held",
			HeldAs:  "bee_make:" + draft.Name,
			HeldWhy: "creating a new bee caste waits for the keeper's approval",
			Said:    draft.Declaration,
			Facts: map[string]any{
				"name":        draft.Name,
				"dir":         draft.Dir,
				"strictness":  draft.Strictness,
				"acts":        append([]string(nil), draft.Acts...),
				"withheld":    append([]string(nil), draft.Withheld...),
				"declaration": draft.Declaration,
				"approved":    false,
			},
			Settled: "receipt",
			At:      now,
		}
	}

	b.mu.Lock()
	b.prunePendingLocked(now)
	entry, ok := b.pending[key]
	if ok {
		delete(b.pending, key)
	}
	b.mu.Unlock()

	var draft caste.BeeDraft
	if ok {
		draft = entry.draft
	} else {
		var err error
		draft, err = caste.DraftFromSentence(sentence, b.baseDir)
		if err != nil {
			return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
		}
	}

	loaded, err := caste.CommitDraft(draft, true)
	if err != nil {
		return Receipt{Call: c, Outcome: "failed", Said: err.Error(), At: now}
	}

	return Receipt{
		Call:    c,
		Outcome: "ran",
		Said:    fmt.Sprintf("Created and validated bee caste %q at %s (strictness: %s, acts: %s).", loaded.Name, loaded.Dir, draft.Strictness, strings.Join(draft.Acts, ", ")),
		Facts: map[string]any{
			"name":       loaded.Name,
			"dir":        loaded.Dir,
			"strictness": draft.Strictness,
			"acts":       append([]string(nil), draft.Acts...),
			"withheld":   append([]string(nil), draft.Withheld...),
			"roles":      len(loaded.Roles),
			"approved":   true,
		},
		Settled: "receipt",
		At:      now,
	}
}

// Plug registers bee_make on a spine.Spine.
func (b *BeeMaker) Plug(sp *spine.Spine) error {
	return sp.Plug(contracts.Plug{
		Name: "bee_make",
		Kind: "hand",
		Does: []contracts.ActDecl{
			{
				Verb:  "bee_make",
				Realm: contracts.System,
				What:  "draft and, once approved, create a narrow-grant bee caste folder",
				Undo:  "remove the created caste folder",
				Args: []contracts.ArgDecl{
					{Name: "sentence", Need: true, Means: "plain-English description of the bee"},
					{Name: "approve", Kind: "bool", Means: "true after keeper approval"},
				},
			},
		},
	}, spine.HandFunc(func(ctx context.Context, c contracts.Call) contracts.Receipt {
		r := b.Act(ctx, Call{ID: c.ID, Act: c.Act, Realm: string(c.Realm), Args: c.Args, Why: c.Why, Asked: c.Asked})
		out := contracts.Receipt{Call: c, Outcome: contracts.Outcome(r.Outcome), HeldAs: r.HeldAs, HeldWhy: r.HeldWhy, Said: r.Said, Facts: r.Facts, At: r.At}
		if r.Refusal != nil {
			out.Refusal = &contracts.Refusal{Rule: r.Refusal.Rule, Why: r.Refusal.Why, Lifts: r.Refusal.Lifts, Count: r.Refusal.Count}
		}
		return out
	}))
}

func boolArg(args map[string]any, key string) bool {
	v, ok := args[key]
	if !ok || v == nil {
		return false
	}
	switch x := v.(type) {
	case bool:
		return x
	case string:
		return strings.EqualFold(strings.TrimSpace(x), "true") || strings.EqualFold(strings.TrimSpace(x), "yes")
	default:
		return false
	}
}
