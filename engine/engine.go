// Package engine is beeKeeper's side of a call on a mind: the chat shape it
// sends, the answer it reads back, the share it is given, and the one kind of
// refusal that is not a failure, "the mind is away".
//
// beeKeeper is a client of the engine and nothing more. It never sizes a
// model, never starts one, and never assumes a window: the window it lays is
// sized from Share.Context, which is what the engine says it gave.
package engine

import (
	"context"
	"encoding/json"
	"fmt"
	"time"
)

// Message is one message of the common chat-completions shape.
type Message struct {
	Role             string     `json:"role"` // system, user, assistant, tool
	Content          string     `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	Name             string     `json:"name,omitempty"`
	// Parts, when set, are sent as the content array in place of Content:
	// text and picture parts in one message.
	Parts []Part `json:"-"`
}

// Part is one part of a message's content array: type "text" (Text) or
// "image_url" (ImageURL, a URL or a data: URL).
type Part struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

// ImageURL is the url of an image part.
type ImageURL struct {
	URL string `json:"url"`
}

// MarshalJSON writes Parts as the content array when set, else Content as
// the string it always was.
func (m Message) MarshalJSON() ([]byte, error) {
	type plain Message
	if len(m.Parts) == 0 {
		return json.Marshal(plain(m))
	}
	return json.Marshal(struct {
		plain
		Content []Part `json:"content"`
	}{plain(m), m.Parts})
}

// ToolCall is one native tool call in an assistant message.
type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"` // "function"
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"` // raw text, as the model wrote it
	} `json:"function"`
}

// Tool is one native tool definition.
type Tool struct {
	Type     string `json:"type"` // "function"
	Function struct {
		Name        string          `json:"name"`
		Description string          `json:"description"`
		Parameters  json.RawMessage `json:"parameters"`
	} `json:"function"`
}

// Request is one chat call.
type Request struct {
	Messages []Message
	Tools    []Tool
	// ToolChoice is "auto", "required" or "none"; "" leaves it out.
	ToolChoice string
	// JSONSchema holds the whole answer to a shape, where the engine allows
	// (used for the summary call).
	JSONSchema json.RawMessage
	MaxTokens  int
	// Sampler names the engine's sampler profile: "structured", "rp",
	// "official", or one the profile added. The engine replaces the sampler
	// fields; it never touches grammar, json_schema, max_tokens or the slot.
	Sampler string
	// Slot is an optional positive slot number (> 0). Leaving Slot unset (0)
	// or negative (-1) sends id_slot=-1 so multi-slot backends pick any idle
	// slot with the best KV prefix match instead of serializing on slot 0.
	// To explicitly pin slot 0, set PinSlot: SlotRef(0).
	Slot    int
	PinSlot *int
	// NoCache disables prompt KV caching (cache_prompt=false) for ephemeral,
	// incognito, one-shot vision, or compaction calls so they never pollute
	// or evict a resident conversation's KV cache.
	NoCache bool
	// ContextKey names a logical working context (e.g. a bee's executive thread
	// or a Calyx focus trace) for sticky KV-cache affinity and RAM KV parking
	// (sent as X-Context-Key and X-Hive-Session).
	ContextKey string
	// Model optionally overrides the engine client's default model/mind id for
	// this single call (e.g. recruiting "molerat" / "deep" over a shared local
	// llm.Gateway without mutating the fast client).
	Model string
	// Priority optionally overrides X-Easy-Priority for this single call
	// (e.g. "background" for circadian Dreamer sleep consolidation).
	Priority string
	// Think turns the mind's reasoning on or off for this call alone: "off"
	// for a voice turn, so her first words come first (the chat template's
	// enable_thinking, which the engine passes through to the model server);
	// "on"; "" leaves the mind's own setting.
	Think string
	// ReasoningEffort sets OpenAI/llama.cpp reasoning_effort ("off", "low",
	// "medium", "high") for this call when non-empty.
	ReasoningEffort string
	// ThinkingBudget, when > 0 and thinking is enabled, enforces a hard cap on
	// streamed reasoning tokens before cancelling Phase 1 and seamlessly
	// handing off to a think=off Phase 2 with the clipped thought so small
	// models cannot spiral into token-cap exhaustion. 0 means unlimited.
	ThinkingBudget int
	// PreserveThinking, when non-nil, explicitly sets chat_template_kwargs.preserve_thinking
	// so multi-turn thinking traces do not invalidate the KV prefix across turns.
	PreserveThinking *bool
	// StrictFrame, when true, sends X-Hive-Frame-Strict: 1 so a frame-pinned
	// satellite call never silently falls back onto the primary/flagship frame.
	StrictFrame bool
	// OnReasoning, when set, receives each streamed reasoning/thinking delta.
	OnReasoning func(delta string) `json:"-"`
	// OnTool, when set, is told each piece of a call the model makes as it
	// streams: the call's index in the answer, a piece of its name, a piece
	// of its arguments' JSON. (So an act that carries her words, such as
	// speak, can be passed on as it comes.)
	OnTool func(index int, name, args string) `json:"-"` // a func: never on the wire (a door between frames marshals Request)
	// again is the client's own: asked once more after attaching again.
	again bool
}

// Numbers are what one call cost, as the engine reported them.
type Numbers struct {
	Prompt     int           // prompt tokens read
	Cached     int           // of those, served from the cache; -1 when not known
	Completion int           // tokens made
	Took       time.Duration // wall time of the call
	First      time.Duration // from the call to its first word (0: no word came)
	Reading      time.Duration // the model server's time reading the uncached prompt (0: not said)
	ContextState string        // optional X-Easy-Context-State ("vram_hit", "ram_restored", "park_swapped", "cold")
	Frame        string        // optional X-Hive-Frame that served this call
}

func (n Numbers) String() string {
	c := "unknown"
	if n.Cached >= 0 {
		c = fmt.Sprint(n.Cached)
	}
	return fmt.Sprintf("read %d tokens, %s from cache, made %d, in %s", n.Prompt, c, n.Completion, n.Took.Round(time.Millisecond))
}

// Reply is the model's raw answer. Only beeKeeper reads it; nothing raw goes
// further than keeper's reading of it.
type Reply struct {
	Content   string
	Reasoning string
	ToolCalls []ToolCall
	// Finish is "stop", "tool_calls", "length" (the token cap), "stopped"
	// (the caller stopped it), or "cut": the answer was cut off before its
	// end by the engine, the model server or the line, and the reply holds
	// what was received. Cut says how.
	Finish  string
	Cut     string // for Finish "cut": the engine's code and words, or what the line did
	Numbers Numbers
}

// Profile is what beeKeeper asks for at attach: a share, never a size.
type Profile struct {
	Name      string // the client's name, sent as X-Easy-Client
	Slots     int    // wanted
	MinSlots  int    // the least it can work with
	CtxMax    int    // context per slot, at most
	CtxFloor  int    // context per slot, the least it can work with
	Reasoning string // "on", "off" or "auto"; "" leaves it to the engine
	Prefer    []string
	CanUse    []string
}

// Share is what the engine says it gave. It may change while attached.
type Share struct {
	Slots   int    // given
	Context int    // context per slot given, in tokens
	Asked   int    // context per slot asked
	Model   string // the model that serves
	Usable  bool   // whether that model is one the profile can use
	Pending bool   // a reshape is coming; requests wait at the door
	Why     string // why the share is what it is, when the engine says
}

// Away is the engine's refusal that means the mind is away: no model can
// answer now, the card was handed to another program, or there is no room.
// It is a fact with a cause and what lifts it, never a failed call.
type Away struct {
	Code       string        // e.g. "no_model", "yielded", "no_room", "loading"
	Why        string        // the engine's words
	Lifts      string        // what lifts it, in words
	RetryAfter time.Duration // when to ask again; 0 when nothing is coming
}

func (a *Away) Error() string {
	return fmt.Sprintf("the mind is away (%s): %s; it lifts when %s", a.Code, a.Why, a.Lifts)
}

// Engine is a call on a mind.
type Engine interface {
	// Attach asks for a share and says what was given.
	Attach(ctx context.Context, p Profile) (Share, error)
	// Share is the newest share the engine has said.
	Share() Share
	// Chat makes one call. onDelta, if not nil, is given the answer's text
	// as it is made. Cancelling ctx stops the answer: the reply then holds
	// what was made so far, with Finish "stopped". An *Away error means the
	// mind is away.
	Chat(ctx context.Context, r Request, onDelta func(text string)) (Reply, error)
}

// Waiter is an engine that can say, by an event of its own, when what made
// the mind away has lifted. WaitBack returns nil once it has, or an error
// when the engine offers nothing to wait on; it never waits on a clock.
type Waiter interface {
	WaitBack(ctx context.Context, a *Away) error
}

// Picture is one picture to look at: PNG or JPEG bytes, and a label.
type Picture struct {
	Data  []byte
	Label string
}

// Look is one question about pictures, asked once.
type Look struct {
	Pictures  []Picture
	Question  string
	MaxTokens int
	Slot      int
	PinSlot   *int
	NoCache   bool
	Detail    string // "low", "high" (the engine's default) or "max"
	// JSONSchema, when set, is the shape the answer must fit; the look route
	// takes none, but the chat fallback does.
	JSONSchema json.RawMessage
}

// SlotRef returns a pointer to n for Request.PinSlot / Look.PinSlot when a
// caller intentionally wants to pin a specific slot (including slot 0).
func SlotRef(n int) *int { return &n }

// ResolveSlot returns the wire id_slot for a Request or Look. Unset (0) or
// negative Slot values resolve to -1 (auto-assign) so Go's zero-value int
// never accidentally serializes concurrent callers onto slot 0.
func ResolveSlot(slot int, pin *int) int {
	if pin != nil {
		return *pin
	}
	if slot > 0 {
		return slot
	}
	return -1
}

// Looker is an engine that can look at pictures. The answer is a Reply: its
// Content is the text, its Finish and Numbers as for Chat.
type Looker interface {
	Look(ctx context.Context, q Look) (Reply, error)
}
