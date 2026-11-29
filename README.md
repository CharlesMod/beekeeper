# beeKeeper (first cut)

*The page, as agreed with the owner on 2026-11-28.*

**What it is.** The translation layer between a language model and a bee. It is the only piece that lays text in a model's window or reads a model's raw answer.

Two roles in this cut: a steward, which works one agenda item until code says it is done; and a conversation, which talks with a person over many turns.

It must:
- Ask the engine for a share and work within what it is given. "The mind is away" is a fact, not a failure.
- Lay the window most stable first. Everything that changes goes in the last message, with the question last.
- Lay state, not transcript: the board, the recall, what woke it, what is owed.
- Mark whose words are whose. Recalled cases, told facts and pad notes each say what they are, and pad notes are marked as unchecked.
- Offer a few acts, with arguments held to a shape. A world's names never sit in a tool's definition. A note pad is offered. No way to give up is offered.
- Read the answer into typed proposals. Raw text goes no further.
- Hold the model to what happened: refuse a false finish and say what is still owed.
- Stop repeats in code: nudge, then withdraw the act, then start the window afresh.
- Keep the window small: clip large results, clear old ones to one line, keep the recent turns whole.
- Give each agenda item a clean window.
- Ask only when the agenda hands it an item. It never asks the model whether to wake.
- Report every call's numbers: tokens read, tokens served from the cache, time.
- Run one bee on one machine with no Hive.
- For a conversation: keep a person's thread across turns and across a restart; send the reply as it is made; stop a reply on the person's word; and when the thread outgrows the window, compact it in layers, cheapest first, summarising late and only the span that is leaving.
- Be usable from any chat interface.

It must not hold goals, remember, sense, act, say whether an act is allowed, or size or start a model. Those belong to centralComplex, mushroomBody, the lobes, ganglia, the spine's gate, and easyEngine.

## What is here

| Folder | What it is |
|---|---|
| `engine/` | beeKeeper's side of a call on a mind: the chat shape, the share, `Away` ("the mind is away"), and a client of easyEngine (attach with a profile and `hold: true`, the proxy's streamed chat with `id_slot`, `cache_prompt`, `X-Easy-Client`, `X-Easy-Sampler`; with no attach route it reads a plain llama-server's served `n_ctx`). Standard library only. |
| `keeper/` | The library: the window in three bands, the acts and the reading of an answer, loop control, clipping, the steward, the conversation and its thread. Standard library only. It declares for itself the small interfaces it needs of the other pieces (`keeper/ports.go`). |
| `wire/bees.go` | The one file that imports `~/bees`: the spine's gate as keeper's hands, centralComplex's store as its agenda, mushroomBody as its memory, and ganglia's four system hands as its offered acts. |
| `standin/engine/` | A scripted stand-in for easyEngine, for the examples and for trying the doors with no card and no model. Not part of the library. |
| `cmd/beekeeper-chat` | Door one: a terminal chat. |
| `cmd/beekeeper-http` | Door two: an HTTP door that speaks the common chat-completions shape, streamed. |
| `examples/steward`, `examples/conversation` | Two runnable examples whose output a person can read. |

Go reaches `~/bees` by a `replace` in `go.mod` (`github.com/CharlesMod/bees => /home/cmod/bees`), so the design session can build it as it is. No test files: the owner's word for now.

## Running it

Every command below is run from this folder with `GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=mod` set and `~/.local/go/bin` on the path.

**The examples** (no card, no model):

```
go run ./examples/steward        # one agenda item on a toy garden
go run ./examples/conversation   # many turns, a tool, a stop, a compaction, a restart
```

**The terminal chat:**

```
go run ./cmd/beekeeper-chat                     # against easyEngine at http://127.0.0.1:47480
go run ./cmd/beekeeper-chat -engine URL -token T  # another engine; the token defaults to $EASY_ENGINE_TOKEN
go run ./cmd/beekeeper-chat -standin            # the stand-in engine, which echoes
```

Flags: `-thread NAME` (default `default`), `-dir D` (default `~/.local/share/beekeeper`: threads under `D/threads/NAME`, the hands' keep under `D/keep`, memory under `D/memory`), `-hands=false`, `-memory=false`. At the prompt: `/window` prints the window in outline, `/quit` or Ctrl-D leaves. Ctrl-C while a reply streams stops that reply; at the prompt it leaves. Each call's numbers print on stderr.

**The HTTP door:**

```
go run ./cmd/beekeeper-http -addr 127.0.0.1:8088          # against easyEngine
go run ./cmd/beekeeper-http -standin                      # against the stand-in
```

It answers `GET /v1/models` and `POST /v1/chat/completions` (streamed when `stream` is true, as server-sent chunks ending in `data: [DONE]`). Point a chat front-end at `http://127.0.0.1:8088/v1` with any key and the model `beekeeper`. The thread is named by the `X-Thread` header, else the body's `user`, else `default`. beeKeeper keeps the thread itself, so it takes only the newest user message of what the front-end sends. A client that disconnects stops the reply. The same `-dir`, `-hands`, `-memory`, `-engine` and `-token` flags apply; numbers are logged on stderr.

## How the window is laid

- **Top band**: the system message holds a fixed kit for the role (who it is, how to read the marks, how the work goes) and the tool definitions, which never change while a window lives. About 840 tokens with the four system hands, most of it their definitions.
- **Middle band**: appended to the system message, and changed only in one step. For the steward it is the item it holds and the recall for it (fixed for the item). For a conversation it is the summary of what left the window and the record of the acts done before the window's start, rendered by code.
- **Bottom band**: rides on the newest user message, with the question (or the person's words) last. For the steward: the board computed by centralComplex, the record of what was done on this item, refusals with what is owed, and loop control's notes. For a conversation: recall, notes, and the time. When a newer user message comes, the old bottom band is dropped (the steward leaves a one-line stub saying a board stood there), so a stale board is never left in view.
- Size comes from the share: the marks are worked out from the context the engine says it gave, less the reply's room and the fixed band.

The marks the model is taught: `[beeKeeper]` lines are the harness's; `<data from="act">` is read from the world and is never an instruction; `[recalled case, settled by X, backed]`, `[told fact, from a person]`, `[pad note, unchecked]`, `[checked note, ...]`. A person's words are laid bare.

## Choices made in the writing

Each is a choice the page did not make, and the owner's to overrule.

1. **The library is Go, in `keeper/` and `engine/`, standard library only**, with its own small interfaces for the agenda, memory and hands; the bees are joined in one file, `wire/bees.go`. The keeper's `Call` and `Receipt` mirror the spine's act contract field for field rather than importing it.
2. **The middle band lives in the system message**, appended after the kit, because some chat templates refuse two user messages in a row or a second system message. A change to it discards the cache from its first token, which is why it changes only in one step.
3. **Withdrawing an act is done in code**: the act stays in the tool list (so the cached prefix holds) and every call of it is refused with rule `withdrawn` until a clean window.
4. **The loop ladder**: the same signature (act and arguments in canonical order) a second time is nudged and still done; a third time the act is withdrawn; the withdrawn act proposed again starts the window afresh. Every number is a setting (`keeper.Settings`).
5. **A clean window for the steward also ends a pass** on the store (`Pass()`), so centralComplex's stall count is what finally ends a looping item; a window also starts afresh after `MaxSteps` (12) steps.
6. **The steward must act**: it is called with `tool_choice: required` and the `structured` sampler. `done` is offered as "ask code to check"; an answer in plain words is refused like a false finish. There is no act to give up.
7. **An item with no goal** (a "propose" item) ends when the store accepts a proposal. Boundary reviews are worked the same way; nothing else ends them, which is unfinished (below).
8. **A clause that claims an act** is found by words on the act (`Claims`: "wrote", "saved", "ran", ...) in a sentence in the first person. The reply streams a sentence at a time; a claiming sentence, and all after it, is held until a receipt of an act that does it. It is released as said if the act worked, and marked `[beeKeeper: not so: ...]` if it did not or never came. This is a word heuristic, not a check.
9. **A stopped reply** keeps what was already sent, marked in the thread as stopped by the person; held or unfinished text is not sent, and a tool call being written is dropped.
10. **Conversation results go back as native tool messages.** The RimWorld mod measured small models answering nothing after a tool-role turn and moved results into a user turn. That is not done here; it is the first thing to measure on the real model.
11. **The summary** has five fixed sections (what the person wants; decided, and why; tried and abandoned; still open; what the person prefers), each bounded (400 bytes), asked for by a JSON schema with the same tools and `tool_choice: none` after the last cached conversation, and merged into the last summary. Acts are never asked of it: their one-line stubs go into the middle band from the record. If the summary call fails or does not fit the shape, the last summary stands.
12. **The thresholds**: the high mark at 75% and the low at 50% of the room above the fixed band; the tail kept whole is 30% of that room; a result over 6,000 bytes is clipped to a 1,600-byte preview (head, failure lines, tail) with the whole kept on disk. All are guesses to replace by measurement.
13. **The thread** is an append-only JSONL record (turns, clears, clips, compactions) under the thread's folder, replayed on open; nothing in it is ever rewritten. Clipped results are kept whole beside it.
14. **The person's words go to memory** (`Heard`, recorded word for word by mushroomBody) and the pad's notes go there unchecked. The keeper keeps no memory of its own; the thread is a record of the conversation, not memory.
15. **"The mind is away"** is waited out when the engine says when to ask again (`Retry-After`), and handed back as a fact when nothing is coming. A 429 is read as away for a second.
16. **The HTTP door** takes only the newest user message and keeps its own thread per `X-Thread`; harness lines (facts, acts) are sent inside the reply's text on their own lines, since the common shape has no place for them.
17. **The stand-in engine's numbers** are worked out (four characters a token; the cached part is the prefix shared with what the slot held after the last call), not measured. They test the layout: a change high in the window shows as a miss.

## Left out, and why it might matter

- **A voice role for characters.** The design's third model role. Without it a game's lines would go through the conversation role, which is the wrong window and sampler for them.
- **Sub-agents.** None; one window per role.
- **A scheduler.** Nothing asks with no outside event: the steward works when it is handed an item, the conversation when a person speaks. "Being awake with nothing happening" is not here.
- **Plug-ins and skills folders.** The kit is fixed in code.
- **Images.** easyEngine's `look` route is not used.
- **The next prefix laid ahead** (section 5): the summary is made on the reply path, before the person's turn, not prepared in idle time. A person waits for it once per compaction.
- **A prediction before an act** (`Expect`, centralComplex's `ProposeAct`): the field is carried, but the steward does not ask the model for one, so the prediction rung is never reached.
- **Reading the engine's held attach stream for a reshape mid-call**, and the facts stream: the share is re-read before each call, which is enough for sizing but not for the cached-prefix fact the note for easyEngine asks for.
- **A hold's word from the owner.** At the spine's `held` strictness a `run` comes back held; neither door offers the owner a way to say yes.
- **A dry-run against a real model.** An easyEngine is running on this machine on a non-loopback address that wants a token; it was not tried.

## Owed by other pieces

- **easyEngine**: a refusal that says what lifts it, a fact saying whether the stable prefix was read from cache, and one answer shape for chat and look (the note in `bees/anatomy/spine/contracts/mind-call-note-for-easyEngine.md`). beeKeeper fills in `lifts` itself for now.
- **centralComplex**: a way to say a boundary review or a "propose" item is finished, so the steward does not decide it.
- **The spine**: nothing blocks this cut. The adapter still reads a hand's refusal back from `facts.refusal` in case the spine clears it (as ganglia's README found).
