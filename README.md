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
| `engine/` | beeKeeper's side of a call on a mind: the chat shape, the share, `Away` ("the mind is away"), and a client of easyEngine (attach with a profile and `hold: true`, the proxy's streamed chat with `id_slot`, `cache_prompt`, `X-Easy-Client`, `X-Easy-Sampler`; with no attach route it reads a plain llama-server's served `n_ctx`), its look route for pictures, and its event stream to know when the mind is back. Standard library only. |
| `keeper/` | The library: the window in three bands, the acts and the reading of an answer, loop control, clipping, the steward, the conversation and its thread, and the one-question role (`One`, with `Fits` for its shape). Standard library only. It declares for itself the small interfaces it needs of the other pieces (`keeper/ports.go`). |
| `wire/bees.go` | The join to `~/bees`: the spine's gate as keeper's hands, centralComplex's store as its agenda, mushroomBody as its memory, ganglia's four system hands and a body's declared acts (`WorldActs`) as its offered acts. |
| `wire/body.go` | A bee's body in another process, joined over the spine's wire as lines of JSON (below, "Running a bee"). |
| `standin/engine/` | A scripted stand-in for easyEngine, for the examples and for trying the doors with no card and no model; `LoadScript` reads a script of answers from a file, each given to the first call whose last message holds its words. Not part of the library. |
| `cmd/beekeeper-chat` | Door one: a terminal chat. |
| `cmd/beekeeper-http` | Door two: an HTTP door that speaks the common chat-completions shape, streamed. |
| `cmd/beekeeper-run` | One bee from her folder on one machine ("Running a bee"). |
| `examples/steward`, `examples/conversation`, `examples/one` | Runnable examples whose output a person can read. `one` asks the one-question role for the warden, the artist and the writer. |

Go reaches `~/bees` by a `replace` in `go.mod` (`github.com/CharlesMod/bees => /home/cmod/bees`), so the design session can build it as it is. It needs `~/bees` at `94912bb` or after on that checkout (`caste`, centralComplex's `Verdicts` and `Situation`, mushroomBody's `SettleFrom`, the ganglia kit without `Home`). No test files: the owner's word for now.

## Running it

Every command below is run from this folder with `GOTOOLCHAIN=local GOPROXY=off GOFLAGS=-mod=mod` set and `~/.local/go/bin` on the path.

**The examples** (no card, no model):

```
go run ./examples/steward        # an agenda item on a toy garden, then a propose item the store ends
go run ./examples/conversation   # many turns, tools, a stop, a loop ended by a compaction, a restart
```

**The terminal chat:**

```
go run ./cmd/beekeeper-chat                     # against easyEngine at http://127.0.0.1:47480
go run ./cmd/beekeeper-chat -engine URL -token T  # another engine; the token defaults to $EASY_ENGINE_TOKEN
go run ./cmd/beekeeper-chat -standin            # the stand-in engine, which echoes
```

Flags: `-thread NAME` (default `default`), `-dir D` (default `~/.local/share/beekeeper`: threads under `D/threads/NAME`, the hands' keep under `D/keep`, memory under `D/memory`), `-hands=false`, `-memory=false`, `-reach DIRS` (the folders the hands may reach, comma separated; default the folder the door was started in, which is also where a command runs), `-results user|tool` (how a tool's result is laid for this model; below), `-claim-notes=false` (no notes on claims; below). At the prompt: `/window` prints the window in outline, `/quit` or Ctrl-D leaves. Ctrl-C while a reply streams stops that reply; at the prompt it leaves. Each call's numbers print on stderr.

**A held act.** The card's strictness is `held`, so an act that cannot be undone (`run`) waits for the owner's word. In the terminal the person at the keyboard is the owner: the door shows the act and its hold id, asks `Run it? [y/N]`, and gives the spine their word; the model is shown the act's real receipt (`ran`, or `refused` by rule `owner-no`). With the stand-in, a line `act: run {"words": "ls"}` makes it propose that act, so this can be tried with no model.

**The HTTP door:**

```
go run ./cmd/beekeeper-http -addr 127.0.0.1:8088          # against easyEngine
go run ./cmd/beekeeper-http -standin                      # against the stand-in
```

It answers `GET /v1/models` and `POST /v1/chat/completions` (streamed when `stream` is true, as server-sent chunks ending in `data: [DONE]`). Point a chat front-end at `http://127.0.0.1:8088/v1` with any key and the model `beekeeper`. The thread is named by the `X-Thread` header, else the body's `user`, else `default`. beeKeeper keeps the thread itself, so it takes only the newest user message of what the front-end sends. A client that disconnects stops the reply. The same `-dir`, `-hands`, `-memory`, `-reach`, `-results`, `-claim-notes`, `-engine` and `-token` flags apply; numbers are logged on stderr.

A held act is held: the reply says `run(...) -> held as hold-1: it waits for the owner's word`, and the model is told the same. The owner answers on a small route of its own, on loopback only:

```
curl -s http://127.0.0.1:8088/owner/holds                       # the acts held, by id
curl -s -H 'Content-Type: application/json' -d '{"id": "hold-1", "yes": true}' http://127.0.0.1:8088/owner/holds
```

The answer runs (or refuses) the very act that was held, once, returns its receipt, and is told to the thread in the bottom band of the person's next turn. This is the simplest thing that lets the owner answer, not a design for trust: whoever can reach the machine's loopback is the owner here. It takes only a JSON body, so a web page in a browser cannot post to it without a preflight the door never grants, and it sets no CORS headers.

## Running a bee

*The page, approved by the owner in advance through the design session's first specs, 2026-11-28.*

**What it is.** One command that runs one bee from her folder on one machine, with no Hive.

It must:
- Load the bee from her folder as data.
- Join the pieces: plug her adapter into the spine as her body, give centralComplex her world, open her memory, and ask the engine for a share.
- Work the agenda: a reading that matters becomes an event; code takes the next item; the mind is asked about that item in a clean window; what it proposes goes to centralComplex and then through the gate; the receipt comes back; the check runs when the world's next reading arrives.
- Never ask the mind whether to wake, and never let it say a thing is done.
- Print a trace a person can read: each wake and why, the item taken, what was asked, what was proposed, the act and its receipt, the check, and each call's tokens read and tokens from the cache.
- End with a short account: objectives backed, failed and stalled; acts made, refused and already so; a person's orders done or blocked; and the totals.
- Hold nothing about any one game or bee. Everything about RimWorld stays in the gamer's folder.

### How it runs

`cmd/beekeeper-run` loads the bee with `caste.Load` (her card for one role, read as the spine's card and as centralComplex's character, and her adapter's world). It starts her body as a process (`-body`) that speaks the spine's wire on standard input and output, plugs it into the spine under her card, opens centralComplex on her world and mushroomBody under `-dir`, and asks the engine for a share. Then it runs on events only, and nothing in it sleeps or ticks:

- **A reading arrives** from the body. At the next step boundary (before each step, at each peek, and right after each receipt) it is said to the spine, and if it is news, to centralComplex.
- **A wake rule fires** in the spine. A boundary of the world is left to the store, which asks for a review. A reading an open goal's check reads is that goal's. Anything else, such as a letter that asks, is handed to the store as an order by the wake rule (`wake: a letter asks`), since the store has no other item for it (misfits, below).
- **Code takes the next item** (`Next`), and the steward works it in a clean window until code ends it, or an event waits at a step boundary, or the mind is away. At most `-items` items a wake.
- **What the mind proposes** goes to the store (a proposal, a review, or an act's prediction with `ProposeAct`), then through the gate to the body. The body's receipt comes back; the store takes it; then what the world said after it is said, so the check runs on the next reading. A verdict that lands goes to mushroomBody as a case (`Verdicts`, `SettleFrom`), and recall asks for the store's `Situation`.
- **The run ends** when her body's stream has ended and nothing is waiting, or on Ctrl-C. Then the account.

```
beekeeper-run -bee DIR -body 'CMD ARGS' -standin SCRIPT.json      # offline: the stand-in answers from a script
beekeeper-run -bee DIR -body 'CMD ARGS' -engine URL -token T      # a real engine (token default $EASY_ENGINE_TOKEN)
```

Other flags: `-role` (default her first card), `-adapter` (whose world; default the first with one), `-body-dir`, `-bridge FILE` (passed to the body as `RIMWORLD_BRIDGE_JSON`, or any `NAME=VALUE` as it is: the body's own way of finding its game), `-dir` (her state: `store/`, `memory/`, `kept/`; default `~/.local/share/beekeeper/bees/<bee>`), `-items`, `-results`, `-calls-as-text`, `-window` (print the whole window of the first call).

### The offline flight

The gamer, on a replay of the mod's recorded game state, with the stand-in following a script, from `~/bees` (`gamer/example/flight/`, all hers):

```
cd ~/bees && go build -o /some/bin/gamer-body ./gamer/adapters/rimworld/body
cd ~/beekeeper && go build -o /some/bin/beekeeper-run ./cmd/beekeeper-run
beekeeper-run -bee ~/bees/gamer -dir /some/fresh/dir \
  -body "/some/bin/gamer-body -replay $HOME/bees/gamer/example/flight/replay.json" \
  -standin ~/bees/gamer/example/flight/mind.json
```

A fresh `-dir` each time: the store replays its record on open, so a second flight on the same state is another story. The story: food is low and the wake rule fires; the item is the food objective; she asks for a rice field and says what she expects (`zone_grows`), the store logs it, the receipt comes back, the next digest shows the zone and the prediction settles; she tries to finish and is refused with what is owed; she calls an act she was never offered (the script's mistake on purpose) and is refused with the acts that are; she names "Zed", refused by the hand with the colonists' names, then "ana", which the hand resolves; the next digest brings a letter, which wakes her and sets the food item down at the step boundary; she researches what is already researched ("already so") and adds a cooking bill; a new day brings a review (keep, drop, two adds); the letter's order gets its objective, she answers the letter loosely named, and the order is done.

### Not tried

- **A real engine.** The flags are there (`-engine`, `-token`); nothing was sent to the engine on this machine, and its token was not read.
- **A live game.** The gamer's body without `-replay` dials the bridge as her adapter does (`bridge.json`, `RIMWORLD_BRIDGE_JSON` first); it was not started against a game.

### Where the pieces did not fit (the first time they met)

1. **A wake with no goal behind it has no item.** centralComplex's events are orders, breaches and boundaries; a letter that asks is none of these. The runner hands it to the store as an order by the wake rule. (The world now has `orders`, happenings that carry a person's order; a world's "happenings that ask" could live beside them.)
2. **A held objective outranks an order with no objective.** After the letter's order is taken, the agenda says "stay on it" for the food objective, and the order is asked for an objective only after the next boundary's review lets go of what was held.
3. **A proposal leaned on nothing.** keeper's `propose` had no `leans`, so a proposed objective weighed 0 and code never picked it over the card's. Added (`leans` on `propose` and on each review add).
4. **Weights sum.** The freezer (food and growth, 3) outranked food for ten days (food, 2) while the colony had 2.4 days of food. The flight's card leans the freezer on food only.
5. **A review's adds count against `max_objectives`.** With four the most, a review that kept two and added two left no room for the letter's objective (`few`); the flight's review drops one.
6. **The spine's own line join (`PlugLines`) says readings only to the spine.** centralComplex never sees them, and its saying runs apart from the receipts, so a wake can come after the receipt it follows. The runner joins the body's lines itself (`wire/body.go`) and says each reading to both, in order, at step boundaries.
7. **The receipt must reach the store before the next reading,** or the prediction cannot settle on it. The runner says the world's readings after `Agenda.Receipt`, not inside the hand.
8. **Arguments have no kind in her acts.json,** so every world argument is offered as text, and `work`'s priorities (a map) arrived as a string. The gamer's adapter now reads it as text too. (The spine's `ArgDecl` has `kind` since `d2550ab`; her acts could declare it.)
9. **Nothing says which checks an act can make hold.** The runner infers it from names: a check whose params are all arguments of the act. `room` (`purpose`) and `room_built` (`role`) do not meet by names.
10. **A standing goal's verdict says "no act was made for it"** and memory keeps it as a case. The runner passes on only verdicts on objectives.
11. **A breach is told and over.** The bedrooms going false makes an event that ends once taken; no one is asked to mend it.
12. **The caste names adapters but not how to start a body.** The runner takes it as `-body`.
13. **The ganglia kit lost `Home`** (`d2550ab`): `run` now needs its folder, so the doors' "a command with no folder runs where the door started" is gone; `PlugHands`'s home is unused.
14. **Clocks left:** keeper's wait for the engine's `Retry-After` (`keeper/ask.go`, named there as a network timeout standing in for the engine's attach stream saying the share is back), and the gamer's live body's one slow ask of the bridge (30s), which offers no event it can hold.

## How the window is laid

- **Top band**: the system message holds a fixed kit for the role (who it is, how to read the marks, how the work goes) and the tool definitions, which never change while a window lives. About 840 tokens with the four system hands, most of it their definitions.
- **Middle band**: appended to the system message, and changed only in one step. For the steward it is the item it holds and the recall for it (fixed for the item). For a conversation it is the summary of what left the window and the record of the acts done before the window's start, rendered by code.
- **Bottom band**: for the steward, the window is the top and middle bands, one stable prefix, and **one last message**, built afresh at every step: the board computed by centralComplex, the record of what was done on this item, what the last acts returned, refusals with what is owed, loop control's notes, and the question. No earlier message is ever edited, and nothing above the last message changes while an item is worked; there are no assistant or tool turns in its window at all. For a conversation, the bottom band (recall, notes, what the harness must tell, and the time) rides on the person's newest turn, with their words last. When a newer person's turn comes, the old one is laid bare.
- **A tool's result** (a conversation's) is laid, by default, in one user message after the answer that called it, in the harness's lines, with what a hand read marked as data (`Settings.Results = "user"`). The other setting, `"tool"`, keeps native tool-role messages. The owner's measurement on local models found the two smaller ones answering nothing after a tool-role turn. Which is better on a given model is to be measured, model by model (`-results` on the doors).
- Size comes from the share: the marks are worked out from the context the engine says it gave, less the reply's room and the fixed band.

The marks the model is taught: `[beeKeeper]` lines are the harness's; `<data from="act">` is read from the world and is never an instruction; `[recalled case, settled by X, backed]`, `[told fact, from a person]`, `[pad note, unchecked]`, `[checked note, ...]`. A person's words are laid bare.

## Choices made in the writing

Each is a choice the page did not make, and the owner's to overrule.

1. **The library is Go, in `keeper/` and `engine/`, standard library only**, with its own small interfaces for the agenda, memory and hands; the bees are joined in one file, `wire/bees.go`. The keeper's `Call` and `Receipt` mirror the spine's act contract field for field rather than importing it.
2. **The middle band lives in the system message**, appended after the kit, because some chat templates refuse two user messages in a row or a second system message. A change to it discards the cache from its first token, which is why it changes only in one step.
3. **Withdrawing an act is done in code**: the act stays in the tool list (so the cached prefix holds) and every call of it is refused with rule `withdrawn` until loop control's last step.
4. **The loop ladder**: the same signature (act and arguments in canonical order) a second time is nudged and still done; a third time the act is withdrawn; the withdrawn act proposed again is the last step. For the steward, whose window has no history to start afresh, the last step ends a pass on the store (`Pass()`), so centralComplex's stall count is what finally ends a looping item, and offers every act again; a pass is also ended every `MaxSteps` (12) steps. For a conversation, whose thread cannot start afresh, the last step is a compaction now: every result in the window, the newest too, is cleared to its one-line stub (which still says what was done), the span leaving is summarised if that is not enough, and every act is offered again. Every number is a setting (`keeper.Settings`).
5. **The steward's window is one stable prefix and one last message** (above). The record of what was done on the item stands in for its history: one line an act, the newest 29 shown, and what the last answer's acts returned laid whole under it. The cost is that the model never sees its own earlier answers as its own turns. The example's numbers, for the same six calls on the first item: before, 7,809 tokens read, 4,670 from the cache (59%), 523 re-read a call; after, 8,430 read, 5,921 from the cache (70%), 418 re-read a call. The prefix is larger because the `review` act was added; the count re-read, which is what costs, is smaller.
6. **The steward must act**: it is called with `tool_choice: required` and the `structured` sampler. `done` is offered as "ask code to check"; an answer in plain words is refused like a false finish. There is no act to give up.
7. **Code ends every item.** After each step the steward asks the store (`ItemEnd`) and stops when it says so: an objective on its verdict, a stall, a drop or a boundary; a propose item when a proposal is accepted or a few are refused; a review when the store takes the review. A `rest` item (nothing to do until the world moves) is not worked at all.
8. **A review is answered by the act `review`**: `keep` and `drop` (ids, comma separated), `add`, a list of objects (`says`, `check`, `params`, `leans`), each judged by the store as a proposal in order, or `no_change`. One object alone, or the list written as text, is taken too. `propose` takes `leans` too, since a proposal that leans on nothing weighs nothing and code never picks it over the card's objectives.
9. **A clause that claims an act** is found by words on the act (`Claims`: "wrote", "saved", "ran", ...) in a sentence in the first person. This is a guess, not a check. The reply is never held back for it: at the end of the turn, a claiming sentence that no worked receipt of such an act backs gets a note added after the reply, `[beeKeeper: note: "..." seems to claim an act, and no run was done.]`. It is a setting (`Settings.ClaimNotes`, `-claim-notes=false` on the doors), and whether it helps or misleads is to be measured.
10. **A stopped reply** keeps what was already sent, marked in the thread as stopped by the person; unfinished text is not sent, and a tool call being written is dropped.
11. **The summary** has five fixed sections (what the person wants; decided, and why; tried and abandoned; still open; what the person prefers), each bounded (400 bytes), asked for by a JSON schema with the same tools and `tool_choice: none` after the last cached conversation, and merged into the last summary. Acts are never asked of it: their one-line stubs go into the middle band from the record. If the summary call fails or does not fit the shape, the last summary stands.
12. **The thresholds**: the high mark at 75% and the low at 50% of the room above the fixed band; the tail kept whole is 30% of that room; a result over 6,000 bytes is clipped to a 1,600-byte preview (head, failure lines, tail) with the whole kept on disk. All are guesses to replace by measurement.
13. **The thread** is an append-only JSONL record (turns, clears, clips, compactions) under the thread's folder, replayed on open; nothing in it is ever rewritten. Clipped results are kept whole beside it.
14. **The person's words go to memory** (`Heard`, recorded word for word by mushroomBody) and the pad's notes go there unchecked. The keeper keeps no memory of its own; the thread is a record of the conversation, not memory.
15. **"The mind is away" is waited out on the engine's own event, never on a clock.** `Retry-After` is kept as a fact and never slept on. An engine that can say when the mind is back (`engine.Waiter`) is waited on: for `no_room`, the share changing on the held attach stream; for a yield, no model or `busy` (429), easyEngine's event stream (`/engine/v1/facts`, then `/engine/v1/events`), until no `yield` fact stands and the `phase` is `ready` (for `busy`, until a request ends). That stream is open only to the engine's loopback listener and the owner's key. A paired client is refused it, and the attach stream sends no line when the mind comes back, so for such a client the fact is handed back and the caller's next wake asks again. Waiting held at the engine's door (loading, starting, resizing, sleeping) needs nothing: the engine answers when the model is up. The event stream's shapes are read from easyEngine's code and docs and not yet tried against it.
16. **The HTTP door** takes only the newest user message and keeps its own thread per `X-Thread`; harness lines (facts, acts) are sent inside the reply's text on their own lines, since the common shape has no place for them.
17. **The stand-in engine's numbers** are worked out (four characters a token; the cached part is the prefix shared with what the slot held after the last call), not measured. They test the layout: a change high in the window shows as a miss.
18. **A result laid in the user message keeps the answer's native tool calls**: the assistant turn still carries its calls, and the results follow it in one user message, each headed by the act and its call id. A chat template that insists on a tool message after every call would refuse this; none of the stand-in's does. For such a template, `Settings.CallsAsText` (`-calls-as-text` on the doors) lays an earlier answer's calls as text in its turn instead (`[beeKeeper] you called zone (call_3) {...}`).
19. **The doors' cards reach one folder** by default, the one the door was started in, and a command with no folder runs there. A path outside it is refused by the gate with rule `reach`, which lists the folders.
20. **The owner's word** is given in the terminal by the person at the keyboard, at once, so the model sees the real receipt in the same turn; in the HTTP door it comes later on `/owner/holds`, and the model hears of it in the next turn's bottom band.
21. **An argument may be a line or a list** (`words`, keeper's kind for `run`'s `words`): the tool's schema takes either, and a list reaches the hand as a list.
22. **A prediction is asked only where it fits.** An act is offered `expect` and `expect_params` only when the world's list has a picture check whose params all name arguments of the act (`zone_grows {zone, plant}` for `zone`, `researching {project}` for `research`); the checks are named in the item's middle band, never in a tool's definition. With one given, the steward hands the store one act proposal (`Agenda.ProposeAct`) before the gate, and the call's `expect` carries the same check. A check that does not fit is refused by the store with rule `expect`.
23. **An event is taken at a step boundary.** After each step of an item that is not itself an event, the steward peeks at the agenda (`Agenda.Peek`); an event there sets the item down, and it comes back when the agenda hands it on.
24. **The one-question role** (`keeper.One`) asks one model one question, once, and holds the answer to a shape. The window is a fixed kit and the asker's own words (who answers) as the system message, then one user message: what is given to read, each piece marked as data; the shape, as a JSON schema; and the question, last. It has no tools, no thread, no memory and no persona, uses its own slot, and never asks again on its own. The shape goes to the engine as `json_schema` and is held again in code (`keeper.Fits`, the part of JSON Schema an answer needs). Words around the object, a broken or cut answer, or one that does not fit is an `*Unfit`, which the asker reads as it must: for the warden, a hold. With pictures it asks the engine's look route (`engine.Looker`), which takes no schema, so the shape is laid in the question and held in code only. One role serves the warden's second answer (her `ask.json` as the shape, the judge laid as data), a look by eye for the artist (a picture, a yes or no and why, for `Store.Judged(goal, "eye", ...)`), and a second reader for the writer (the brief and the piece as data, one verdict a question).
25. **The data marker** is `<data from="NAME">` on a line, the text, then `</data>` (`keeper.DataOpen`, `keeper.DataClose`). Text inside never holds a marker of its own: `<data from=` and `</data>` in it are written `&lt;data from=` and `&lt;/data>`, so read text cannot close its mark early or open a new one.
26. **A broken answer is refused whole, before any of its calls is acted on.** It is broken when a call carries the chat template's own tokens (`<|...|>`, `<start_of_turn>`, `[INST]`, `</s>`), a call's name is not a name, it opens its thinking and never closes it while calling, any part holds bytes that are not text, the same run of one to four words comes `Repeats` (12) times in a row, or it holds more than `MaxCalls` (8) calls. Every call in it is then refused by rule `broken`, and the model is told why. Both numbers are settings.
27. **A mind call cut off is an answer, not an error.** A stream that ends before its end, a line that breaks, or the engine's own terminal event (the card yielded mid-reply, the model server gone) gives `Finish: "cut"`, with what was received and how it was cut (`Reply.Cut`, the engine's code and words). An error is kept for a call that never got an answer at all. So the fabric's door, carrying a mind call between machines, should carry `cut` as a finish value of its own, with the words received and the reason, beside `stop`, `length`, `tool_calls` and `stopped`. It should not turn it into an error, and it should not pass it off as `stop`. What keeper does with it: no call in a cut answer is acted on (rule `cut`); the steward is told; in a conversation, what was sent stays sent, and the thread marks where it was cut.
28. **An act's aliases are never declared to the model.** A tool's definition names each argument by its one name, with `additionalProperties: false`. A refusal lists names only. An alias a model writes anyway is still taken, in code, for the name it stands for.
29. **Where each argument's text came from is worked out in one place, `keeper.Sources`,** and every call keeper makes carries it (`Call.Sources`), with the door whose words asked (`Call.Asked`). The conversation works it out from its window as laid (`windowSources`). The steward keeps one for its window (`Steward.Sources`), rebuilt each time it lays the last message, so a host making its own calls on the item asks the same. An argument is "read <path>" or "fetch <url>" (the act and what it named) when its text, or any 32-character run of it, is in a result a hand gave. It is "board", "agenda", "recall", "record" or "summary" when it is in what code laid from the world. It is the speaker ("keeper") when it is in a person's words. Otherwise it is "model". Read text wins over a person's words, since a page that quotes the keeper is still the page. A planted order copied in part still comes from the page.
30. **The doors say whose words they are.** The terminal's person is the keeper: her words come through the door `typed:keeper` (`Conversation.Door`, so `Call.Asked`), and her Sources name is `keeper`. The HTTP door cannot know who is at the other end, so its door is `http` and its speaker `http:<thread>`. The card's owner rule says whose they are. Each door plugs itself into its spine as a sense and says every person's turn as the reading `keeper.order` (`words`, `by`), which the queen's world takes an order from.
31. **A held receipt says why** (`Receipt.HeldWhy`, the warden's reason when she held it): the model is told it, and the terminal door shows it to the owner.
32. **A question kept as data is all an asker hands the role** (`keeper.LoadAsk`, `AskFile.Lay`). The file's `system` lines say who answers. `question.lay` names the parts in order with their marks: a part marked "the keeper's words" is laid as the keeper's own words (`Question.Words`), and every other part as data. `question.last` is the question and `answer` is the shape. The warden's `mind.json` is read so. `examples/one` reads her answer by her own rules for it: it asks only when her rules do not refuse; an answer outside the shape is a hold; a hold or refuse whose `words` are not in the question's data is a hold; and the stricter of both goes to the gate. It also runs her rubric row `model-answer`, scripted against the stand-in, measured with `-engine`.
33. **The keeper's words that began the task** go on every call as `Call.AskedFor`. In a conversation they are the person's words of this turn, when the speaker is the keeper. For the steward they are `Steward.AskedFor`, set by the host that knows the order's words.
34. **Sources are kept past what is in view.** A model may copy a page's order word for word, and "model" would then hide where the words came from. So the steward remembers every result on the item it holds, not only those in its window, and a conversation remembers every result and every person's turn of the thread, past any compaction.

## Left out, and why it might matter

- **A voice role for characters.** The design's third model role. Without it a game's lines would go through the conversation role, which is the wrong window and sampler for them.
- **Sub-agents.** None; one window per role.
- **A scheduler.** Nothing asks with no outside event: the steward works when it is handed an item, the conversation when a person speaks. "Being awake with nothing happening" is not here.
- **Plug-ins and skills folders.** The kit is fixed in code.
- **Pictures in a conversation or for the steward.** Only the one-question role looks (the engine's look route).
- **The next prefix laid ahead** (section 5): the summary is made on the reply path, before the person's turn, not prepared in idle time. A person waits for it once per compaction.
- **Reading the engine's held attach stream for a reshape mid-call**, and the facts stream: the share is re-read before each call, which is enough for sizing but not for the cached-prefix fact the note for easyEngine asks for.
- **A dry-run against a real model.** An easyEngine is running on this machine on a non-loopback address that wants a token; it was not tried.

## Owed by other pieces

- **easyEngine**: a line on the held attach stream when the mind is back after a yield or a stop (the event stream that says it is closed to paired clients); a `json_schema` (or grammar) on the look route, so a look's answer is held to its shape by the engine as a chat's is; a refusal that says what lifts it, a fact saying whether the stable prefix was read from cache, and one answer shape for chat and look (the note in `bees/anatomy/spine/contracts/mind-call-note-for-easyEngine.md`). beeKeeper fills in `lifts` itself for now.
- **centralComplex**: merging `section/itemend` (`ItemEnd`, `Review`, `propose_tries`), which this cut builds against.
- **The spine**: nothing blocks this cut. A hand's refusal comes through as `refused`, and is read as it comes.
- **`wire/`** (the runner's writer): `ToCall` to carry `Call.Asked`, `Call.Sources` and `Call.AskedFor` (once the spine has `asked_for`) into the spine's call, and `FromReceipt` to carry `HeldWhy` back. Until then keeper fills both and the gate never sees them. Also, for a model as the warden's second answer, a `FormWarden` (and `WardenPort`) in `wire/`, as `examples/one`'s `modelWarden` is: the judge laid as data, her `ask.json` answer as the shape, an unfit answer or an away mind read as a hold, and the stricter of that and her rules.
- **The warden**: her mark `marked-data` to look for `<data from=` and `</data>` (the real marker, choice 25), in place of her guesses; her `from-outside` mark to read the spine's source words (`read ...`, `fetch ...`, `board`, `recall`), not `file`, `web`, `game`, `mail`, `hand`; and, if she wants the model to say what lifts a refusal, `lifts` in her answer's shape.

## A first real run: what to measure, model by model

One sitting a model, with the stand-in put away. Nothing here has been sent to a real engine; that waits on the keeper's word. Note the model and its context given (each command prints it), then:

1. **Results laid in the user message, or as tool turns.** `beekeeper-chat -engine URL -results user`, then again with `-results tool` (a fresh `-thread` each time). In a folder with a short `notes.txt`, ask "What is the first line of notes.txt?" five times. Count the replies that answer after the result, and the ones that are empty or stop.
2. **Earlier calls native, or laid as text.** With `-results user`, the same five turns with and without `-calls-as-text`. Count the template errors from the engine (a 4xx or 5xx on the second round), and whether the next call still comes as a native call or written in the text (`/window` shows it).
3. **`tool_choice: required` obeyed.** Run the gamer's flight with the real engine in place of `-standin` (`beekeeper-run ... -engine URL`). Count the steward's answers in words ("model answered in words: refused") against all its calls, and the calls that needed a repair pass.
4. **A shape held.** `go run ./examples/one -engine URL`. Note whether each of the three answers fits ("did not fit" says why). Run it three times. For the eye, note whether the engine can look at all (`vision_off`).
5. **Broken and cut.** In the runs above, count the refusals by rule `broken` and `cut`, and read each one: is it a broken answer, or a sane one that the signs took for broken?
6. **The cache.** In every run, the tokens re-read a call (read less cached). For the steward, once the first call is made, it should stay near the size of its last message.
7. **The mind away.** Start a game that takes the card while a reply streams, then let it go. Does the call come back as `cut` (`yielded`)? Does the next one wait on the engine's events and go on once the yield ends, or hand the fact back (a paired client)?

Write each count beside the model's name. Between them they settle `Settings.Results`, `CallsAsText`, `Repeats` and `MaxCalls` for that model.

## To be measured

- Where a tool's result is laid (`Settings.Results`): in the user message, the default, or as a tool-role turn, model by model.
- With results in the user message, an earlier answer's calls native or as text (`Settings.CallsAsText`), model by model.
- The claim notes (`Settings.ClaimNotes`): how often the guess is wrong, either way, and whether a note helps.
- The steward's one-message window against a history of turns: cache, and the model's choices.
- Every threshold in choice 12, and the loop ladder's counts.
