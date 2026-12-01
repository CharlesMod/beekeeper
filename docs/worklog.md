# beeKeeper: the worklog

*The design page and running record kept since the first cut (2026-11-28): what was agreed, round by round, what was flown, and what is owed. The front page is `../README.md`.*

*The page, as agreed with the owner on 2026-11-28.*

**What it is.** The translation layer between a language model and a bee. It is the only piece that lays text in a model's window or reads a model's raw answer.

Two roles in this cut: a steward, which works one agenda item until code says it is done; and a conversation, which talks with a person over many turns.

It must:
- Ask the engine for a share and work within what it is given. "The mind is away" is a fact, not a failure.
- Lay the window most stable first. Everything that changes goes in the last message, with the question last.
- Lay state, not transcript: the board, the recall, what woke it, what is owed.
- Mark whose words are whose. Recalled cases, told facts, a person's earlier words, her own earlier replies and pad notes each say what they are, and her replies and pad notes are marked as unchecked.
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

## What a whole Hive needs of this piece

The old Hive's window-building, mapped (`reference/`, the hive repository's `origin/hive-0.2`: `bee/prompt.go`, `think.go`, `memory.go`, `honey/recall.go`, `quick.go`, `seat.go`), and what else the Hive asks of beeKeeper. One line each.

- done: three bands, most stable first; finished turns never rewritten, so the prefix is cached (old: `prompt.go` `lay`).
- done: the window kept under a high mark and moved back to a low one, at a person's turn (old: `Window`, trim at 3/4 to 1/2; new: compaction in layers between `High` and `Low`).
- done: the whole thread kept on disk past what leaves the window (old: the notebook archive; new: `thread.jsonl`).
- done: the reply capped to the room left, not only to its budget (old: `Room`; new: `Conversation.room`).
- done: recall rows by kind, each saying what it is, with its day (old: `memory.go`; new: `recallLines`, `words` and `said`).
- done: a recall row already in the window is not laid again (old: `recalled()`; new: `inWindow`).
- done: her own replies given to memory, to be recalled as `said` (old: `give()`; new: `Sayer`, when the memory keeps them).
- done: harness lines named for the part that speaks, `[beeKeeper: memory]`, `[beeKeeper: clock]` (old: `prompt.go`, named lines followed 20 of 20 against 16 of 20).
- done: the clock to the minute, left out when the newest turn already says that minute (old: `prompt.go`).
- done: a persona laid as untrusted text, capped, cut last field first (old: `persona.go`); new adds registers, examples as examples, PNG cards.
- done: a claim of an act no receipt backs is noted (old: `record`, `clauses.go`).
- done: the loop ladder (old: passes and misses a wake).
- done: quick words while an act runs: the edge is given (`keeper.acting`); the phrase is the spine's reflex (old: `quick.go`).
- done: a cast: a narrator and a dozen colonists, each a card made at run time, the kit shared (`Cast`).
- done: a Discord door (`doors/discord`).
- done: sources on every argument, and a declaration shown before the owner's word.
- done: a cut told apart as "out of room in the window" or "its token cap" (old: `cutOf`, room against guard).
- done: standing lines said once as they change (`Conversation.Standing`; the doors give a thread's waiting holds) (old: `standing.go`).
- done: a goal settled by a judge in place of a check (`Steward.Judges`).
- done: a shared websocket with `wss://` (`kit/ws`), for the Discord door.
- done: standing lines from the house (`Conversation.Standing`). The runner gives the tasks in the air (open orders) and the acts held for the keeper (at `1b73213`).
- later (task 5, the house's real devices): the house's timers and undo state as standing lines, once the house has them to give.
- done: a claim held for its receipt (the releaser), the filler's edge (`keeper.thinking`, said once a turn as her mind is asked, for a reflex to fill a silence), and the wake phrase taken off a spoken turn (`Conversation.Wake`, `StripWake`) (held ask K1).
- done: an act's argument kinds read from its declaration (number, list, yes or no; `wire`'s mapping to `Param.Kind`) (K2).
- done: memory's `origin` carried (`Recalled.Origin`, `FromOrigin`): the keeper's id is "keeper", "person:<id>" another person, "read:"/"fetch:" what a hand read or fetched, "model" hers, a case's "code" read by the task's order (K3).
- done: a brief through the keeper's door (`-order FILE.json`, the runner's) (K4).
- done: a goal settled by her eye or her reader in place of a check (K5).
- done: only the verbs her card names offered (`OnlyVerbs`; the doors use it, the runner asked to) (K6).
- done: `examples/one` lays her rubric cases whole (realm, undo, reads, the asking door), asks her model on every case, tallies it against `model_wants`, and says an answer off her shape as that (K7).
- later (owed by centralComplex): an objective held out of the mind's sight. The board the store renders for her mind would leave it out, so the writer's mind cannot write to the reader's test (K4, writer-5's ask).
- later (task 3 engine, owed by easyEngine): a cold call told to the person with its predicted wait, from the prompt's length (old: `seat.go`); it needs the engine's read speed as a fact.
- done (the room: he plans while you talk): her answer begun on the person's words so far, begun again cheaply as they grow, confirmed or changed on the final words, thinking off for a voice turn; her words in a speak call streamed as they come (`Conversation.Ahead`, `Final`, `Confirm`, `Drop`; see "Planning while the person talks" below; `examples/ahead`).
- done (the room, with dorsalLobe's hold): her first clause made into sound and held where the ears say a turn is likely over (`heard.likely`; speak `args.hold`), played at once on "confirmed" (`args.release`), dropped on "replaced", "changed" or "dropped" (hush `args.held`); partials keep her cache on the words so far; `-ahead=false` for a fresh baseline.
- not ours: recall scoring (rarity, age, folding duplicates) is mushroomBody's; reflexes on readings are the spine's.

## What is here

| Folder | What it is |
|---|---|
| `engine/` | beeKeeper's side of a call on a mind: the chat shape, the share, `Away` ("the mind is away"), and a client of easyEngine (attach with a profile and `hold: true`, the proxy's streamed chat with `id_slot`, `cache_prompt`, `X-Easy-Client`, `X-Easy-Sampler`; with no attach route it reads a plain llama-server's served `n_ctx`), its look route for pictures, and its event stream to know when the mind is back. Standard library only. |
| `keeper/` | The library: the window in three bands, the acts and the reading of an answer, loop control, clipping, the steward, the conversation and its thread, and the one-question role (`One`, with `Fits` for its shape). Standard library only. It declares for itself the small interfaces it needs of the other pieces (`keeper/ports.go`). |
| `wire/bees.go` | The join to `~/bees`: the spine's gate as keeper's hands, centralComplex's store as its agenda, mushroomBody as its memory, ganglia's four system hands and a body's declared acts (`WorldActs`) as its offered acts. |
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

It answers `GET /v1/models` and `POST /v1/chat/completions` (streamed when `stream` is true, as server-sent chunks ending in `data: [DONE]`). Beside the text chunks the stream sends one chunk per receipt as she acts, in the order things happened: an OpenAI chunk with no choices and a `receipt` field, `{"choices": [], "receipt": {"act": "run", "outcome": "held", "hold": "h-1"}}`, `hold` empty when the act was not held (the phone's Chat tab opens a hold by it). A client that knows only OpenAI's chunks reads nothing from it. In the stream her acts go only as their receipt chunks: the `[beeKeeper] act -> outcome` lines are kept out of the content, so her reply is her words (the door's facts, such as the mind being away or a cut, are still sent as content). The reply that is not streamed has no receipt chunks and keeps those lines. Point a chat front-end at `http://127.0.0.1:8088/v1` with any key and the model `beekeeper`. The thread is named by the `X-Thread` header, else the body's `user`, else `default`. beeKeeper keeps the thread itself, so it takes only the newest user message of what the front-end sends. A client that disconnects stops the reply. The same `-dir`, `-hands`, `-memory`, `-reach`, `-results`, `-claim-notes`, `-engine` and `-token` flags apply; numbers are logged on stderr.

A held act is held: the reply says `run(...) -> held as hold-1: it waits for the owner's word`, and the model is told the same. The owner answers on a small route of its own, on loopback only:

```
curl -s http://127.0.0.1:8088/owner/holds                       # the acts held, by id, each with its held_why and origins
curl -s -H 'Content-Type: application/json' -d '{"id": "hold-1", "yes": true, "saw": "<its held_why>"}' http://127.0.0.1:8088/owner/holds
```

The route is the owner's own door, `http:owner`, by the card's owner rule; a thread's words come through `http`, which is not hers. `saw` is the reason the owner was shown: the spine remembers a yes only for that very reason (`WordThrough`), and without `saw` the yes runs once and is not remembered. The answer runs (or refuses) the very act that was held, once, returns its receipt, and is told to the thread in the bottom band of the person's next turn. This is the simplest thing that lets the owner answer, not a design for trust: whoever can reach the machine's loopback is the owner here. It takes only a JSON body, so a web page in a browser cannot post to it without a preflight the door never grants, and it sets no CORS headers.

**A hold at the fingerprint tier.** An act asked through chat is mostly held at the fingerprint tier (the words came from outside the owner's door, into an act), and no word answers it. Start the door with `-keeper-key <file>`, the owner's public key as a bee.json's `keeper_key` (`{"kind", "key": base64 DER}`). `GET /owner/holds/<id>` gives that one hold, and at this tier it has `declared` (the declaration's very bytes) and `challenge` (hex), which the phone signs. `POST /owner/holds {"id", "sig": <base64 ASN.1 signature>, "by": <device>}` answers it: the spine checks the signature against the key and the challenge (`ProofThrough`, through `http:owner`), runs the very act once, and tells the thread; a signature that does not check leaves it held and says why. The tier is not lowered. `examples/stand-in-phone` signs as the phone would with the spine's stand-in key (a toy key; what it lets run says "by the stand-in"), for showing this with no phone.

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

`cmd/beekeeper-run` loads the bee with `caste.Load` (her steward card unless `-role` says another; a `conversation` role is a thread with a person and is not run here), narrows the card to her grant (`-grant`, a leash grant: its last link's acts and reach; a card with no reach takes the grant's), and starts her bodies from her adapters' `body.json` (or `-body`, which replaces them), each joined on the spine's lines (`PlugLinesWith`, its tap handing every reading to centralComplex in order). ganglia's hands are plugged beside them, under her card. Everything a flight keeps is under `-state`: `run.json` (any flag), `store/`, `memory/`, `keep/`, `holds.jsonl`, `inbox/`, `bin/`, `ended.json`. Then it runs on events only, and nothing in it sleeps or ticks:

- **The keeper's words** come at start (`-order WORDS`, or `-order -` for standard input) and are said as `keeper.order` through the door `typed:keeper`; her world's `orders` makes the order. A woken flight's words come from tend's `record.json` (`asked`, `by`), through tend.
- **A wake rule fires.** A boundary is the store's; a reading an open goal reads is that goal's; anything else goes to `WokenFor`, which returns the world's own order when its `orders` or `asks` name the reading, and raises one otherwise.
- **Code takes the next item**, and the steward works it until code ends it, an event waits at a step boundary, or the mind is away.
- **What the mind proposes** goes to the store, then through the gate. A held act goes to the owner's door: at a terminal she is asked, and her word goes through `WordThrough(hold, "typed:keeper")`; with nobody there the item is set down, the hold stays in `holds.jsonl`, and she rests.
- **Acts from outside** reach her gate on tend's line (`-way`: a `call` up the line is answered with one receipt), on `-state/act.sock` when there is no line, and, while she rests, from `-state/inbox/*.json`, done when she is roused.
- **The run ends** with her one task (the order she was asked, or the first a wake raised): over and done, 0 (landed); over and blocked, 1; and once nothing new woke her while she worked, with something owed or held, 75 (rests: an event rouses her). `Ended` is written to `ended.json` for tend to tell her waker.

At strictness `warden` the gate asks the warden: her rules from the bees' `warden/adapters/gate`, and with `-warden-model` the model's second answer through `keeper.One` (`wire.Warden`); the stricter wins.

```
beekeeper-run -bee DIR -state DIR -order WORDS -standin SCRIPT.json   # offline
beekeeper-run -bee DIR -state DIR -order - -engine URL -token T        # a real engine
beekeeper-run -bee DIR -role R -state DIR -grant FILE -way SOCKET      # as tend starts her
```

Other flags: `-adapter`, `-body` (repeatable), `-bridge`, `-items`, `-results`, `-calls-as-text`, `-window`, `-warden-model`.

### Round three

- **Memory.** Recall and notes both under the store's `Situation()`; a person's words recorded about who said them (`RecordAbout`, the keeper's order about "keeper", a heard reading about its `who`); her spoken replies (`speak`) and a conversation's replies as `by: mind, what: said`; receipts; her limits from her `memory.json` (`ReadOptions`); the count written to `-state/count.jsonl` at every end, and printed.
- **The conversation role** (`-role conversation`): a turn a line (`-order WORDS` or standard input), through `keeper.Conversation`, her thread under `-state/thread`; recall adds `RecallWords` of the person's latest words (never the words just said). The thread is never closed: the run rests (75) when the words end.
- **Her judge.** A `judge` item goes to her own judge ask (an ask file in her adapter's folder that `keeper.LoadAsk` takes: the writer's `reader.json`, the artist's `eye.json`) through `keeper.One`, never to her steward's mind; the answer is `JudgedAs(goal, <name>, "model", ...)`. An answer that does not fit leaves the objective unchecked.
- **The spine's doors.** `AskedFor` on the call; the card's `warden_model`; the reason shown to the owner passed to `WordThrough`; a wake's leans to `WokenFor`; `-start NAME` for a body's `starts` (the gamer's `replay`); `$STATE` in `body.json` args and env; a map argument from JSON text or `name=value, ...`; tend's line joined with `LineOptions{Calls: true}` (each call from the door, through her gate); `LetGo` for every goal of an order that is over; `Unmet` said at the start; a grant's `strictness`, never looser than her card's; `facts.args` on every receipt; the warden's prints opened.

### Round eight

- **Sources through her store:** each item's `From` is the store's `source` in the gate's words (`keeper`, `model`, `card` for code's, `person <id>`, `read <reading>`); an argument with no source is the model's. Her memory keeps her replies (`Said`), and recalled rows carry who said them.
- **Her warden's model** answers `in_substance` (yes adds nothing; no and cannot_tell hold), and her model's verdict reaches the gate as `Verdict.model`.
- **A stand-in fingerprint device** (`-standin-phone`, marked on every use) proves fingerprint holds, for a flight that scripts one on purpose; never a real phone.
- **The keeper's order as a file:** `-order FILE.json` says all its fields as `keeper.order` through `typed:keeper`.
- **Her memory across flights:** `Inherit` from `-state/bequest.json` at start, `Bequeath` there at the end; the seal socket's place is `SealPlace(bee)`.
- **Flights on Poe** (`~/hive03/share/runner/fly4.sh`, with copies of her owners' scripts that give her reach and strictness by a grant and leave her approved card untouched): the writer, artist and queen land with no fingerprint asked; the gamer rests on her letter's `answer` (below).

### Round seven

- **Serving a game** (`-serve`, or `"serve": true` in `run.json`): she stays up while her bodies are, on events only; nothing owed that can move is a wait for the next event, and a hold waits for the owner's word while the session goes on. `$BRIDGE` in `body.json` args and env is the `-bridge` she was started with. Every role of her caste in one process is the next step, below.
- **tend's fourth round:** her memory sealed through `seal.sock` in her folder (probed; none, and it stays plain, said); an outside act on her line answered before she ends; an order made with no world reading for it wakes her; a held act said up her line as `{"held": {...}}`, with `holds.jsonl` kept.
- **Declarations:** the spine's `Declaration` mapped into `keeper.Receipt.Declaration`, shown whole with `DeclarationLines` on every hold and at the owner's prompt; a typed yes never asked for the `fingerprint` tier. `keeper.acting` said when a turn's first answer is an act.

#### Every role of a game's caste, one command (to agree with the gamer's owner)

What her folder would say, and what the runner does with it:

1. **Her roles** are her cards (`card/<role>.json`), as now. With `-serve` and no `-role`, the runner starts every role: one spine per role (each role's card is its own gate), her bodies plugged into the role that has her world's acts (the steward), and every body reading said to each role's spine.
2. **A cast:** `card/character.json` is a template, with `"cast": {"reading": "colonist", "key": "name"}` saying which reading makes a character and which field names her. Each key seen is a character, her card made from the template at run time (`{name}` filled), her thread under `-state/cast/<name>/`, her persona from the reading or from `persona/<name>.json` if her folder has one.
3. **The narrator:** `card/narrator.json`, its mind an ask file (`adapters/<world>/narrator.json`, the form `keeper.LoadAsk` reads), asked once on each event its card's wake rules name, its answer said as the act its card holds.
4. **What each role's mind is:** steward, a `keeper.Steward` on the store; narrator, `keeper.One`; a character, a `keeper.Conversation` wearing her card, her words what the world says to her (a reading keyed by her name).
5. **The bridge:** one `-bridge` address, given to every body as `$BRIDGE`.

### Round five

- **Sealing is tend's plumbing**, through a socket of its own in her folder once tend's README says its protocol; no act of hers goes up her line for it. Until then her memory is plain, and the run says so.
- **For checks only:** a receipt's `printed` (everything a command printed) and `args` (the arguments as the gate took them) are taken out before the steward lays the receipt in a window, and put back for the store.

### Round four

- **Her card.** `-role conversation` for a bee whose caste has `persona.json` lays it with `keeper.LoadCard` (`Conversation.Card`): the queen's Rocky, flown on the stand-in (`~/.local/share/hive03-flight/runner-4/flights/queen-talk/fly.sh`, output kept in `queen-talk-rocky.log`).
- **The warden** reads the judge's `AskedFor`, lays with `keeper.Plain`, checks a quote with `Question.Holds`, and `Warden.Model` asks the model alone. Her steward's `AskedFor` is `Sources.Words`, all of the keeper's words in the task.
- **Under tend:** nothing is read from `inbox/`, and the grant is taken as it is: a card that reaches no folder reaches none.

### The offline flights

- **The writer** (her fly.sh, with the runner's copy of her script that answers her reader): 0, every objective backed, "it reads well" by her reader.
- **The artist** (her fly.sh, her body from `body.json`): 0.
- **The queen's steward** (`~/.local/share/hive03-flight/runner-3/flights/queen/fly.sh`): a note, 0; a held run, 75; at warden by her grant, 75.
- **The queen in conversation** (`flights/queen-talk`): two turns on the stand-in, his words from her card's examples of manner; the second turn recalls the first by its words. Her card (`persona.json`) is not laid yet: keeper's reader is owed.
- **The gamer** (`-start replay`): 75, as the landed runner with her leans line: the two orders her "work stuck" wakes raise have no answer in her script.

### Not tried

- **A real engine**, **a live game**, **tend itself** (its line is joined as its README says; tend was not run).

### Still owed by others

1. **keeper:** the persona reader and the one function that lays the card's voice; recall lines for `words` ("a person said, when") and `said` ("you said, unchecked"), which show as pad notes today; `asked_for` carrying all of the keeper's words in a task, not only the first.
2. **Sealing:** memory's `Options.Seal` takes a sealer; leash's `Sealer` has the same `Seal`/`Unseal` shape, but beeKeeper does not import leash, and nothing hands the runner one yet (tend's line, or the grant).
3. **The spine:** a receipt for a call up tend's line is not tapped, so the store and memory do not see acts from outside; `spine.Whole` for `centralcomplex.WholePath`.
4. **The caste:** one place naming a bee's judge asks; the writer's card wakes on `run`, which ganglia now says as `command`.
5. **The warden's print key under a Hive** (tend's `Key("warden/prints")`): on one machine her owner-only place is read.
6. **The gamer's script** for her stuck-work orders. Her live body's 30s bridge ask is her clock to end.
7. **The engine client (`engine/easy.go`, keeper's):** the attach answer's first line carries `"attachment": "<id>"`, and easyEngine matches `X-Easy-Client` on later calls against that id, not the name (`run/clients.go` clientDoorLocked). The client sends the name, so the first real chat gets 404 "no attachment queen … attach again" (first contact on sprinter, 2026-11-29). Smallest change: `attachView` reads `attachment`, and `Attach` sets `e.name` to it.
8. **The gamer's body:** with the mod's `outsideTakeover` on, "attached" means a held `/events` now or within 5 s; her body asks `/events` without `wait` every 30 s, so the built-in steward would take over. Hold `/events?wait=` before the load ends and reopen it at once after each answer.

### Flying a bee on a real model (Poe)

    poe.sh '~/hive03/share/runner/fly-real.sh "$PWD/queen" -role steward -order "leave a note: the bins go out tonight"'
    # any bee folder of your checkout, then the runner's usual flags (-grant, -body, -state, -window ...)
    # flies once on Poe's engine (mind "bees", http://poe:47610/minds/bees); flights take turns; state under ~/hive03/share/runner/state/<bee>

The script builds the runner from the landed hive-0.3 when its head moves, reads the engine's token in place into the runner alone, and prints the engine and mind it flies against, never the token. Its source is `~/.local/share/hive03-runner/poe/fly-real.sh` on sprinter.

**First flights on Poe's mind (2026-11-29).** Gemma 4 26B (mind `bees`): the queen's note landed 0 in 4 calls, 8 s. Every answer was one native call, and the window's laying held: results as user, the required call obeyed. Its first check name was off the world's list (`file_exists`); it took the refusal and picked `file_there`. Within an item the stable prefix is cached (about 2,000 of 2,200 tokens), but the first call of each new item reads 1 token from the cache: the middle band sits in the system message, ahead of what the template lays after it, so a new item misses the cached top band (the keeper's to weigh). A folder asked with a trailing slash made the written path look read from the list (outside-into-act, held for a fingerprint): mended in `keeper/sources.go` (1ff6b26).
Qwen 3.8 27B (as `bees` before the switch): native calls and good obedience, slower (12 to 27 s a call). It proposed `file_holds` with "the bins go out tonight" and wrote "The bins go out tonight.", so its own check never held. It answered "done" seven times against "not-done", which names no line the check reads.

**A woken bee under tend.** When tend's `record.json` carries `objectives` beside `asked` and `by`, her order comes with them (her world's order `objectives` field), and no model proposes them: the builder, woken with "bring the room's ears up" and `organ_up ears`, got goal g2-1 straight from her order. Still owed for "the queen wakes the builder, flown under tend": a `wake` verb on the queen's card naming `builder` (the queen's owner); tend writing the waker's objectives into `record.json` (tend's owner); and a wake on `room.asked` on the builder's fitter card, which today wakes on `dorsal.organ` alone (the builder's owner).

On sprinter, beside the prebuilt runner (`~/.local/share/hive03-runner/`): `start-gamer.sh` serves the gamer; `fly-real.sh <bee folder> [flags]` flies any bee once against sprinter's engine (model gemma4-rp-maxxed-q3kxl, the token read in place and never printed, one flight at a time, refused while the gamer's serve is in a turn: `-state/turn` stands while she works a wake, with her pid in it). A body never gets the engine's token in its environment.

## How the window is laid

- **Top band**: the system message holds a fixed kit for the role (who it is, how to read the marks, how the work goes) and the tool definitions, which never change while a window lives. About 840 tokens with the four system hands, most of it their definitions.
- **Middle band**: the head of the first user message (the system message is the top band alone, so it stays cached across items), and changed only in one step. For the steward it is the item it holds and the recall for it (fixed for the item). For a conversation it is the summary of what left the window and the record of the acts done before the window's start, rendered by code.
- **Bottom band**: for the steward, the window is the top and middle bands, one stable prefix, and **one last message**, built afresh at every step: the board computed by centralComplex, the record of what was done on this item, what the last acts returned, refusals with what is owed, loop control's notes, and the question. No earlier message is ever edited, and nothing above the last message changes while an item is worked; there are no assistant or tool turns in its window at all. For a conversation, the bottom band (recall, notes, what the harness must tell, and the time) rides on the person's newest turn, with their words last. When a newer person's turn comes, the old one is laid bare.
- **A tool's result** (a conversation's) is laid, by default, in one user message after the answer that called it, in the harness's lines, with what a hand read marked as data (`Settings.Results = "user"`). The other setting, `"tool"`, keeps native tool-role messages. The owner's measurement on local models found the two smaller ones answering nothing after a tool-role turn. Which is better on a given model is to be measured, model by model (`-results` on the doors).
- Size comes from the share: the marks are worked out from the context the engine says it gave, less the reply's room and the fixed band.

The marks the model is taught: `[beeKeeper]` lines are the harness's; `<data from="act">` is read from the world and is never an instruction; `[recalled case, settled by X, backed]`, `[told fact, from a person]`, `[their words, said by X on a day, kept word for word]` (recall by words, kind `words`), `[your earlier reply, on a day, unchecked]` (kind `said`), `[pad note, unchecked]`, `[checked note, ...]`. A person's words are laid bare.

## Planning while the person talks (`keeper/ahead.go`)

People begin their answer while the other is still talking. A conversation does the same, on the words so far:

- `cv.Ahead(ctx, words, out)` begins her answer on the person's words so far (a partial turn) and returns at once. Her answer streams to `out` as `"ahead"` pieces: her first clause on its own (at a comma, colon or dash after three words), then a sentence at a time, to be made ready, not said. Calling it again with grown words begins it again: the old call is cancelled at once (its stream closed; the engine cancels the model server's call), and the new one goes to the same slot on the same window, with the turn's bottom band laid once at the first partial, so only the new words are read. The same words (case, punctuation, spacing aside) change nothing. `"replaced"` tells `out` that what the old call gave is void.
- `cv.Final(ctx, words, out)` takes the final words. If they are the words the answer was begun on (`keeper.SameWords`), the answer stands: `"confirmed"` (its text is the pieces given ahead, now to be said, in order), and the rest comes as `"text"`; its acts run only now. Otherwise `"changed"`: the answer begun ahead is dropped, and she answers afresh on the final words, on the warm cache. With nothing begun ahead it is a voice turn as any.
- `cv.Confirm(ctx, words, out)`: the door judged the final words do not change it (a misheard word put right, "please" added): the answer stands whatever the words. `cv.Drop()`: no turn came (a cough, a false start); nothing is kept, and the lines the turn's band took are given back.
- A voice turn is asked with her reasoning off (`engine.Request.Think = "off"`: `chat_template_kwargs {"enable_thinking": false}`, passed through by easyEngine), so her first words come first.
- Her words in a speak call (an act that `Answers`) are pulled out of the call's arguments as they stream (`engine.Request.OnTool`, `keeper/spoken.go`) and released as her words; a call whose words came whole this way is not run again (they were said a line at a time through her gate). Before this, a voice turn's answer, a speak call, reached her mouth only at the call's end.
- How the cache is kept warm: easyEngine keeps a client's slots by its attachment (`X-Easy-Client`, the body's `id_slot` mapped to her seat, `kept.json`), and the model server reuses the longest common prefix of what the slot last read (`cache_prompt`). The window's front is byte-stable and only the newest user turn changes, so a call begun again reads the new words and the turn's tail.
- Which applies is judged by beeKeeper on the words (`Final`), unless the door judges itself (`Confirm`, `Drop`).

The runner wires it: a body's `heard.partial` (beside her persona arc's `heard.words`) calls `Ahead`, begun again as the words grow (cheap: the cache follows the words so far); `heard.likely` (the ears: a pause where the words close a thought, the turn likely over) calls it too, and only an answer begun there, or matched by it, has its first clause made into sound by her mouth and held (speak `args.hold`, the call's id kept). Each heard turn goes through `Final`: on `"confirmed"` the held sound is played at once (speak `args.release: <hold's id>`, with its words) and the rest is said as it comes; on `"replaced"`, `"changed"` or `"dropped"` the held sound is dropped (hush `args.held: <id>`). A mouth that declares no `hold` gets the words on "confirmed", as before. The hold's and release's ids go with source `code` (the gate holds an argument with no source). `-ahead=false` waits for the final words, for comparison. Flown on Poe's `bees` (Gemma 4 26B), the queen's conversation with stand-in ears (`examples/ahead`, `~/.local/share/hive03-beekeeper/scripts/ahead-fly.sh`; logs in `~/.local/share/hive03-beekeeper/real/ahead-*.log`), six turns, a partial a word (300 ms a word):

| | her first words after the ears' final words | read by the mind for it |
|---|---|---|
| guess holds, final 250 ms after the last word | 0.46 to 0.76 s (the last partial's call was still making its first clause) | 11 of 1956 to 2540 tokens |
| guess holds, final 900 ms after the last word | 0 to 1 ms: her first clause was ready (0.52 to 0.85 s after its call was begun) | 11 of 1956 to 2692 |
| changed (words the partials never heard) | 0.59 to 0.91 s | 15 of 2171 to 2255 |
| fresh, no partials | 1.60 to 1.80 s | 456 to 818 of 2540 to 3223 |

A replacement costs the runner 0.2 to 2.8 ms (cancel and the old call's return), and the next call reads only the new words (the slot's cache holds persona and history: the fresh turns read more because their band and the previous turn's stale stub are new; begun ahead, that read is done while the person talks). Her first word in a call comes 0.47 to 0.69 s after it is begun (the speak call's own opening tokens among them). No reasoning came back on any voice call.

With dorsalLobe's own ears and mouth (bees b8c5119, ears and mouth on card 1, the room of files `roombody` with its echo canceller), the queen on Poe's `bees`, one recorded turn a flight (`~/.local/share/hive03-beekeeper/scripts/lobe-fly.sh <recording> [-ahead=false]`; logs `real/lobe-2-*.log`). Her answer's first sound is the mouth's `first_sound_at` (the speaker's clock), placed on the room's microphone by the heard reading's `sound_s`; the end of speech is the recording's own `end_s`:

| recording | what happened ahead | her answer's first sound after the end of speech, ahead | fresh (`-ahead=false`) |
|---|---|---|---|
| her-q1 "What time does the pharmacy close today?" | guess held: begun at `heard.likely`, its first clause made into sound and held, released on the final words | 2.73 s | 3.97 s |
| her-c1 "I went to the shop. / But they had no bread." | guess changed: begun and held at "I went to the shop.", dropped (hush held) as the person went on; begun again on the partials, confirmed on the final words | 3.47 s | 4.63 s |
| her-c3 "The heating is on, / but it's still cold in here." | guess changed, then held: held at "The heating is on.", dropped; begun again, confirmed at the final words | 1.84 s | 3.65 s |

Most of what is left is the mouth making sound (its first line's sound takes about a second to make on card 1) and the ears' end of the turn; the mind's part, begun ahead, is about 11 tokens read. In two of the six flights her own voice was heard as a person's (`heard.over`, "on a body with no echo of her"): it cut her off, or became a turn (dorsalLobe's canceller, reported).

A cut ends her answer: once her mouth says a line was cut off (its receipt failed, "cut off" or `cut_by`), the rest of that answer is not said, a held line is dropped, her mind's answer is stopped (one begun ahead too), and the person's words are the next turn (`examples/ahead/cut.txt`, ears `-cut N`).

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
31. **A held receipt says why** (`Receipt.HeldWhy`, the warden's reason when she held it): the model is told it, and both doors show it to the owner. Her word goes through `Spine.WordThrough` with the door it came by (`typed:keeper` for the terminal, `http:owner` for the HTTP route; each door's card names it the owner's) and the reason she was shown, so a remembered yes is a yes to that reason only.
32. **A question kept as data is all an asker hands the role** (`keeper.LoadAsk`, `AskFile.Lay`). The file's `system` lines say who answers. `question.lay` names the parts in order with their marks: a part marked "the keeper's words" is laid as the keeper's own words (`Question.Words`), and every other part as data. `question.last` is the question and `answer` is the shape. The warden's `mind.json` is read so. `examples/one` asks her through the runner's `wire.Warden`, with the judge's own `asked_for`, and runs her rubric row `model-answer`, scripted against the stand-in (a step pushed only for a case the model is asked, so the script stays in step), measured with `-engine`. For an asker that needs an answer to quote the question, `Question.Holds(words)` finds the words in the keeper's words or any datum, as written or as JSON writes them, and `keeper.Plain` lays a value as JSON with `<` and `&` left as they were.
33. **The keeper's own words of the task** go on every call as `Call.AskedFor`: all of them so far, each of her turns in order, and nothing anyone else said or a hand read (`Sources.Words`). A later turn ("and the cake one too") is as much what she asked as the first, and the warden held acts on such turns needlessly when only the first was carried. In a conversation the task is the thread, and the words go on only when the door they came through is the owner's as the spine says (`Conversation.Owner`, which each door sets from `spine.Owner`): by the door, never by the speaker's name. It may grow to `Settings.AskedForBytes` (4000 bytes, about a thousand tokens of the warden's question). Past that the first turn (what began the task) and the newest (what this act most likely serves) are kept, and the turns between are dropped, oldest first, with a line saying how many were left out; if those two alone are too long, the first is cut to half the bound and the newest to the rest, each keeping its beginning. A thread started again from disk knows her turns still in its window and kept past compaction only while it runs (choice 34), so after a restart the turns compacted away before it are not carried. For the steward they are `Steward.AskedFor`, set by the host that knows the order's words.
34. **Sources are kept past what is in view.** A model may copy a page's order word for word, and "model" would then hide where the words came from. So the steward remembers every result on the item it holds, not only those in its window, and a conversation remembers every result and every person's turn of the thread, past any compaction.
35. **The run that counts as a copy is a setting** (`Settings.SourceRun`, 32 characters). An argument is a read source's when its text, or any run of that many characters of it, is found in what a hand read. A shorter run finds more copies of a page (an order copied in short pieces), and names more of the bee's own words as read text: a common phrase the model wrote itself that also stands in a page is then the page's, and the warden holds it as outside text. A longer run names fewer of the bee's words wrongly, and lets a planted order copied in pieces shorter than the run pass as the model's own, which the warden then finds only by its words (her floor). 32 is a first guess, to be measured.
36. **A character card shapes her voice, and only that** (`keeper.LoadCard(path, user)`, then `Conversation.Card`). The common form is read: v1 (fields at the top), `chara_card_v2` and `chara_card_v3` (under `data`), as JSON or as a PNG with the card in a text chunk (`tEXt`, `zTXt` or `iTXt`; `ccv3` taken before `chara`; base64 or plain JSON; a chunk whose check fails is refused), standard library only. It gives the name, description, personality, scenario, first message, examples, system prompt, post-history words, alternate greetings, and `extensions` raw, with `{{char}}`/`<BOT>` and `{{user}}`/`<USER>` filled (`user` is the speaker's name when it is known, else "the keeper") and no other word changed. The hive's extras (`extensions.hive`) give the anchor and the registers. What she chooses is weighed in code and her laws are in no card, so the values and the interests are never laid as instructions to choose by. Laid once in the top band, after the kit, so it is cached and an idle call does not evict it: the name, the description, the anchor, then the personality, the scenario and the card's system prompt when it has them, then the examples under a header saying they never happened and are not memories (the card's own header kept). They are never laid as past turns she might take for memory. With each person's turn, in the bottom band, the register that fits what was said, picked in code by the card's cues (its exemplar and its length band), and the card's post-history words with a short reminder of the anchor when it gives them. The queen's card, Rocky, is 1,150 tokens as laid by beeKeeper's estimate, about 14% of an 8,192 context. A card may take `Settings.CardShare` of the context given (0.2). Past that the examples go first, newest first, then the scenario, the personality and the card's system prompt, then the description from its end; the name and the anchor are never cut (at 4,096, five of Rocky's 13 examples are cut). `examples/conversation` shows it with the queen's folder (`-queen`), and a plain v2 card, in a PNG, as a game's character brings one.
37. **A card that is in no caste's folder comes from the flight, at run time.** A game's characters each bring one: the flight hands beeKeeper the card's bytes as the game gave them (JSON or PNG) through `keeper.ReadCard(b, user)`, or a file through `keeper.LoadCard(path, user)`, and opens one `Conversation` per character with its `Card` set, each with a thread of its own. Nothing about the card needs a folder or a caste; the flight decides which character speaks. Changing character costs the cached prefix. The kit is the same for every character and stays cached; the card follows it in the top band, so everything from the card on is read again: the card (Rocky's is 1,150 tokens; a short game card a few hundred) and that character's whole thread after it. A character that speaks again after another in the same slot pays the same read once more, because a slot's cache holds one prefix (the design's section 9: one slot per role, never shared). So a few characters who speak most get a slot each, and a large cast shares one slot with short cards. The cheap path for a large cast is the engine's: easyEngine can keep prompt states in host memory and load the best match into whichever slot asks, but only when it listens on loopback alone and one owner holds every slot. A shared or remote engine cannot, and there each switch is a cold read. The first-token time when the speaker changes, with that cache on and off, is still to be measured (section 9, "Persona switch").
38. **A held act shows where its words came from** (`keeper.Origins`, `OriginLines`). Before the owner's word, each argument is laid as hers (from her own words), the model's (written by the model), or outside (a page, a file, a result, the board, another person). Outside words come first, marked OUTSIDE WORDS with their source and laid inside the data marker, so a yes is given knowing what is hers and what is not. The terminal shows them under the held line. The HTTP route lists them as `origins` beside `held_why`; there a thread's words come through `http`, which is not her door, so they count as another person's. A hand's result is noted as a source less the call's own arguments it repeats (`Sources.Result`): a receipt that names the path it read did not read that path from the world.
39. **Some facts are for checks only.** A `run` receipt's `printed` (everything the command printed, up to 64 KB) is never laid in a window (`ForChecks`); its end, `output` (4 KB), is laid as data as before.
40. **Every argument of every call has a source, and "not known" is never clean** (`Sources.Of`). A number, a yes or a list is found by its text like any other. An argument with no words in it is the model's. Where beeKeeper has no record of what was laid (no `Sources`, or one with nothing in it), every argument is `outside (not known)`. Its first word is no kind the warden knows, so she counts it as someone else's. A call that reaches a door with no source on an argument shows it as outside too (`Origins`).
41. **A security declaration is shown as code wrote it** (`keeper.Declaration`, `DeclarationLines`, on `Receipt.Declaration`). It is laid against the spec's field table (section 15), ready for the spine's form, which the runner's wire maps in. Both doors show it for a held call, in the spec's order:
    - what the act is and what it touches, and whether each target is inside her reach;
    - whether it can be undone, and any kinds of high touch;
    - each argument with its source, outside words marked and laid inside the data marker;
    - who asked, through which door and whether that is the owner's, with the keeper's words for the task;
    - the task so far, the suspicious signs, the warden's two verdicts;
    - the tier, with the one rule that set it, and the digest.

    The bee's own `why` comes last, inside the data marker, as her claim: never the description of the act. The terminal prints it under the held line. The HTTP route lists it as `declaration`, and as `laid`, the same lines. `examples/one` shows it at the tiers `word` and `fingerprint`, filled by hand until the form lands.
42. **No typed yes for a fingerprint** (`Declaration.Typed`). A held call whose tier is `fingerprint` (or `never`, or a tier the door does not know) is shown, and the door says what it waits for: the keeper's fingerprint over that declaration's digest, on the phone's own screen. The terminal asks nothing. The HTTP route lists it with `typed_yes: false` and refuses a POST for it (403). The act stays held until the fingerprint comes or the task ends. The terminal and the HTTP route are not the screen no bee can write to: a bee's reply shares the terminal, and content could imitate a declaration there. That is why the spec puts the fingerprint on the phone, and why these doors only show a declaration and never take the top tier.
43. **Her mind answered with an act and no words** is said as an event. In a turn whose first answer is a call with no words before it, the conversation says `acting` (with the act's name) before the act runs. Each door says it to the spine as the reading `keeper.acting` (`act`, `thread`; known `computed`, through the door's own lobe, which declares the sense). A reflex can hang on it, so the person hears something while the act runs (Rocky's `quick.acknowledgements`, laid by the queen's owner). It claims nothing, since the act has not run.
44. **Her rubric row as a measurement.** `go run ./examples/one -row -runs N` runs the warden's row `model-answer` alone, N times, against the stand-in (plumbing only), or against a real engine with `-engine URL -token T`. Each run's tally is printed on its own line, with every call's numbers. Without `-row`, `-engine` now asks every question but the four scripted unfit answers. Her question is read from her `mind.json` as it stands (through `wire.Warden`), so her owner's rewrite is what is asked.
45. **A Discord door** (`doors/discord`, `cmd/beekeeper-discord`). A bot on Discord's gateway: each message is a person's words, and her reply is posted back to the channel by Discord's REST route. A message from the keeper's own account (`-owner`, her user id, which Discord vouches for) is the owner's word through the door `discord:keeper`, which the card's owner rule names hers. Anyone else's is another person's, through `discord`. Only her words are said to the spine as `keeper.order`. There is one thread for each channel and person. A held act is posted to the channel with why it was held, where its words came from, and the gate's declaration when there is one. The keeper answers `yes hold-1` or `no hold-1` from her own account. A stranger's yes is not taken (the spine says the door is not hers), and a hold at the fingerprint tier is never answered by a typed word. The bot's token is read by the door from an owner-only file (`-token-file`, mode 600; it refuses one others can read) and never printed. `examples/discord` shows all of it against `standin/discord`, a stand-in gateway and REST route on loopback with a toy token. The gateway's heartbeat is the one clock: the other side's rule for a stream we started.
   A buddy by direct message (`-dm`, road task 6): for a bot in no server, user-installed on the keeper's own account. The gateway is asked for direct messages and their words alone (`DMIntents`), a message in a server is not heard, and on start she opens a DM with the keeper (`Bot.DM`, POST /users/@me/channels) and says hello first, once: only while that thread is new (`Conversation.Fresh`), so a restart does not greet again. Her hello is a turn whose words are the harness's line (`Conversation.Greet`), through no person's door, so it is nobody's word. The keeper's DMs come through `discord:keeper`, the owner's door by the card's owner rule; a hold at the fingerprint tier still takes the phone. The gateway's connection ending is the event the door exits on (`Bot.Done`), with an error, so the service that keeps it running starts it again.
46. **A cast is cheap when the kit is shared** (`keeper.Cast`, `examples/cast`). Each member, such as a narrator or a colonist with a card made at run time, is a conversation of its own. Every window begins with the same kit, so a switch in a shared slot keeps the kit cached and reads again only the member's card and thread. On the stand-in, with a narrator in her own slot and twelve colonists (cards of 116 tokens):
    - sharing one slot, a colonist's call reads about 160 tokens again after its first call;
    - with a slot each, about 60.

    The kit is about 470 tokens and stays cached in both. `Settings.WindowTokens` keeps a shared member's thread short (3,072 in the example), since every switch reads it again. With more slots than speakers who matter, give the narrator and the most frequent speakers a slot each and let the rest share. easyEngine's host-memory prompt cache (loopback, one owner) would make the shared slot as cheap as a slot each.
47. **Her own store is not a source** (the spec's refinement 14). Text laid from the board, the agenda, recall, the record or a summary is named by its label with the source the store carried for the words it was made from (`keeper.Through`: "board keeper", "recall person sam"), or by the label alone when the store carries none. The gate reads the bare label by the order the task serves: the owner's door means the keeper's words, another door a person's, and no door the model's own objective. A recall row carries its own source (`RecallFrom`): a told fact or a person's words carry who said them, and her replies and notes are the model's. `Item.From` and `Board.From` take the store's source when centralComplex carries one. Her card and her acts' declarations in the middle band are `card`. The measure: the four stand-in flights (writer, artist, queen, gamer) fly on Poe with no fingerprint asked (`~/.local/share/hive03-keeper/scripts/flights.sh`, kept on Poe at `~/hive03/share/keeper/flights.sh`). The writer, artist and queen land, and the gamer rests (75), as on `hive-0.3`.
48. **A goal may name a judge in place of a check** (`Steward.Judges`, `Proposal.Judge`). Her judge roles are each settled by one question to a model through `keeper.One`: the artist's look by eye, the writer's reader. When a host gives her some, `propose` and a review's `add` take `judge` in place of `check`. A proposal with neither, with both, or with a judge she does not have is refused by the rule `settled`, which lists her judges. The store keeps such a goal unchecked until it is judged. `examples/steward` shows it for the keeper's order "draw me the garden at dusk": refused with neither, accepted with `judge: eye`.
49. **Only what a hand gave from the world is a source** (`worldText`): the hand's words and its facts. A refusal, its valid values and a receipt's headline are code's words. They are no longer named as the hand's result, so a value the model picked from a refusal's list is not taken for outside text. This was what held the steward example's watering for a fingerprint.
50. **The websocket is `kit/ws`**, standard library only, and is what the Discord door and its stand-in use:
    - `ws://`, or `wss://` with TLS from `crypto/tls`, checked against the system's roots or roots given;
    - client and server side, with one write at a time.

    It imports nothing outside the standard library, so it can move as it is to the bees' shared kit (ganglia's list names one), where the artist's adapter can use it too. The stand-in Discord now serves `wss://` and `https://` with a certificate it makes at start for 127.0.0.1, so the example goes over TLS as the real gateway does.
51. **`examples/steward` ends on its last event.** A spent stand-in script is the mind away with nothing coming (`script-spent`), and the steward hands its item back. Its loop was the watering held for a fingerprint (choice 49): the item stayed owed and the script ran out.
52. **A cut is told apart** (the old Hive's room and guard cuts). When the reply was capped to the room left in the window (fewer tokens than a reply's budget) and it stopped at that cap, the fact says it "ran out of room in the window", with the tokens left. Otherwise it "reached its token cap".
53. **Standing lines are said once as they change** (`Conversation.Standing`). A host gives what stands now: a hold waiting for her word, a timer, a task in the air. The lines are laid in the bottom band only in a turn where they differ from what was last laid, and "nothing stands now" is said once when they clear. The HTTP and Discord doors give a thread's waiting holds. `examples/conversation` shows a tea timer laid once and its clearing laid once.
54. **Held asks of task 11.**
    - A spoken door's wake phrase is taken off the person's words before they are laid or remembered (`Conversation.Wake`).
    - The conversation says `thinking` once a turn as her mind is asked. The doors say it to the spine as `keeper.thinking`, so a reflex can fill a silence with her card's `quick.fillers`; the watchdog for the silence is the reflex's.
    - `Recalled.Origin` takes memory's origin of a row's words, read by `FromOrigin` into the spine's words (`KeeperIDs` names the keeper).
    - `OnlyVerbs` keeps to the acts her card names; the doors offer no more.
    - `examples/one` runs her rubric row case by case as the gate would see it.

## Left out, and why it might matter

- **A voice role for characters.** The design's third model role. Without it a game's lines would go through the conversation role, which is the wrong window and sampler for them.
- **Sub-agents.** None; one window per role.
- **A scheduler.** Nothing asks with no outside event: the steward works when it is handed an item, the conversation when a person speaks. "Being awake with nothing happening" is not here.
- **Plug-ins and skills folders.** The kit is fixed in code.
- **Pictures in a conversation or for the steward.** Only the one-question role looks (the engine's look route).
- **The next prefix laid ahead** (section 5): the summary is made on the reply path, before the person's turn, not prepared in idle time. A person waits for it once per compaction.
- **Reading the engine's held attach stream for a reshape mid-call**, and the facts stream: the share is re-read before each call, which is enough for sizing but not for the cached-prefix fact the note for easyEngine asks for.
- **A dry-run against a real model**, her row with `-row -engine` among it. An easyEngine is running on this machine on a non-loopback address that wants a token; it was not tried.

## The model's reading: Gemma 4 26B A4B on Poe (2026-11-29)

First contact, through beeKeeper's client (`examples/contact`), with the engine on Poe (`hive03-engine`, the mind `bees`: Gemma 4 26B A4B, IQ3_S, card 0, one slot of 8,192). The log is `~/.local/share/hive03-keeper/first-contact-poe.log`.

- **Where to point.** The engine's root (`http://poe:47610`) has no model of its own on Poe: its attach gives a share of 0 and a chat is "the mind is away (no_model)". The mind is reached under `http://poe:47610/minds/bees`, which has no attach route. The client reads it as a plain model server: its served context (8,192), no attachment, no held stream. Point beeKeeper there: `-engine http://poe:47610/minds/bees`.
- **The attachment.** The engine names an attachment by the id in its attach answer (`attachment`), not by the client's name. The client now keeps that id and sends it in `X-Easy-Client` on every later call. Sending the bee's name was the runner's first failure ("no attachment queen").
- **A small conversation:** a plain, short answer in words ("I'm doing well, thanks for asking! How are you?"), no reasoning text, finish `stop`.
- **Calls:** native. With one act offered and `tool_choice: auto`, it called `read {"path":"notes.txt"}` as a native call with no words around it (finish `tool_calls`). It never wrote a call as text.
- **A required call:** obeyed (`tool_choice: required`), the same native call.
- **Results:** read either way. Laid as a tool turn, and laid in the next user message with the data marker (beeKeeper's default, `Settings.Results: user`), it answered from the result word for word: "The first line of notes.txt is: "The bins go out on Tuesday."".
- **The cache:** the second call read 104 of 109 tokens from the cache, so the stable prefix holds.
- **The window:** nothing to change. The default layout serves this model: results in the user message, earlier calls native, `tool_choice: required` for the steward.

## What beeKeeper asks of easyEngine

beeKeeper's `engine/` is easyEngine's client, one of many it may have, so it keeps to easyEngine's public routes. Its `Engine` interface is small enough that another server could stand behind it (the stand-in does).

Used today:
- `POST /engine/v1/attach` with `hold: true` and a profile (name, slots, the least and most context a slot, the floor): the share given (context a slot, slots, model) and a held stream that says when the share changes.
- `POST /v1/chat/completions`, streamed, with `id_slot` (one slot per role), `cache_prompt`, `chat_template_kwargs` (`enable_thinking`, for a voice turn), a call's arguments read as they stream, `tools` and `tool_choice`, `max_tokens`, `json_schema`, usage in the stream, and a sampler named in the header `X-Easy-Sampler` (`rp`, `structured`).
- `POST /engine/v1/look`: pictures and a question, for the one-question role's eye.
- `GET /engine/v1/facts` and `GET /engine/v1/events`, followed: what the engine says happened (a yield, a restart, the share), so beeKeeper waits on an event, not a clock. Local callers only.
- The 503 refusals with a cause (`no_model`, `yielded`, `no_room`), read as "the mind is away, and this lifts it".

Wished for, most useful first:
- a line on the held attach stream when the mind is back after a yield or a stop, for a client that may not read the event stream (a paired, remote one);
- `json_schema` (or a grammar) on the look route, so a look's answer is held to its shape by the engine, as a chat's is;
- one answer shape for chat and look, and a refusal that says what lifts it on every route;
- a route that counts tokens for the loaded model, so a window is measured, not estimated (beeKeeper's meter guesses by bytes);
- a named prompt state kept in host memory and loaded into whichever slot asks ("keep this prefix as rocky"), so a cast's switch reads only what changed. Today easyEngine does this only on loopback with one owner holding every slot;
- the read speed as a fact (tokens a second, read and made, for the loaded model), so a cold call's wait can be told to the person before it starts;
- named sampler presets listed by the engine, so a client asks for a preset that exists.

For apps outside the Hive, the same list stands: a chat client, a game mod or a tool need the share, the held stream, cached slots, the shape held by the engine, and refusals with a cause. None of it is the Hive's.

## Owed by other pieces

- **easyEngine**: a line on the held attach stream when the mind is back after a yield or a stop (the event stream that says it is closed to paired clients); a `json_schema` (or grammar) on the look route, so a look's answer is held to its shape by the engine as a chat's is; a refusal that says what lifts it, a fact saying whether the stable prefix was read from cache, and one answer shape for chat and look (the note in `bees/anatomy/spine/contracts/mind-call-note-for-easyEngine.md`). beeKeeper fills in `lifts` itself for now.
- **centralComplex**: merging `section/itemend` (`ItemEnd`, `Review`, `propose_tries`), which this cut builds against.
- **The spine**: nothing blocks this cut. A hand's refusal comes through as `refused`, and is read as it comes.
- **ganglia (the bees' shared kit)**: take `kit/ws` as it is, so the artist's adapter and beeKeeper share one websocket (it is standard library only).
- **centralComplex**: keep a proposal's `judge` on the goal (today a judged goal is unchecked, and which judge settles it is not kept), so the runner can hand its judge item to that role.
- **centralComplex and the mushroom body**: a source carried on what they hand beeKeeper (an item's and an order's `From`, the board's, a recalled fact's `By`), so `Through` can name it; until then the gate reads the bare label by the task's order.
- **`wire/`** (the runner's writer): `Memory` to keep her replies (`Said`, the `Sayer` interface), so they are recalled as `said`.
- **`wire/`** (the runner's writer): where it makes a call itself, `AskedFor` filled with all the keeper's words of the task (`Sources.Words` with `Settings.AskedForBytes`), as keeper does. For the warden's reading of `wire.Warden` (her README, "Owed by another piece"): `ToCall` to carry `Call.AskedFor` (the spine's call has `asked_for` now); `Warden` to read `j.AskedFor` when no `AskedFor` is given; to lay the parts with `keeper.Plain` (no HTML escaping) and find the model's quoted words with `q.Holds` (the keeper's words searched too, and a quote found as written or as JSON writes it); and the model's verdict alone, asked even when her rules refuse, exported for her rubric row (the gate's verdict unchanged). Until then `examples/one` tallies "the model alone" only for the cases her rules do not refuse.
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
- How long the keeper's words grow in a real thread (`Settings.AskedForBytes`), and whether the warden needs the turns a cut drops.
- A card's share of the window (`Settings.CardShare`), and whether a small model keeps the voice better with the examples whole or with the register's exemplar alone.
- The run that counts as a copy (`Settings.SourceRun`): the bee's own words named as read text, against copies found, on a real model's calls.
