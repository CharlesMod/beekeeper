# beekeeper-run: one bee, flown

`beekeeper-run -bee <folder> [-role R] [-state S] ...` flies one bee from her folder. It reads her caste: her card, her adapters' worlds, her bodies (`body.json`) and her judges. It starts her bodies on the spine's wire, and puts every act through her gate (card, grant, warden). It works her agenda (centralComplex) with keeper's steward on a real engine, or with a stand-in script. It keeps her memory (mushroomBody) under `-state` and ends with a code:

- 0: landed (her task is over)
- 75: rests (what is owed waits for an event; tend rouses her)
- 1: fell

Under tend (`-way tend.sock`) her line is tend's: a wake goes up it, and a held act goes to the keeper and comes back as his proof. She ends; tend says her end to her waker.

Flying on a real model on Poe, in three lines an owner can copy:

    poe.sh '~/hive03/share/runner/fly-real.sh "$PWD/<bee>" -role <role> [-grant F -body "CMD" -order "..."]'
    # the mind "bees" on Poe's engine; flights take turns; state under ~/hive03/share/runner/state/<bee>
    # the runner is rebuilt when beeKeeper hive-0.3 or bees master moves; RUNNER=<binary> flies another

Other flags: `-standin script.json` (no model), `-serve` (a game's session), `-start NAME`, `-items N`, `-window` (print each item's first window), `-memory off`, `-idle N`, `-warden-row NAME` (the warden's rubric row, case by case), `-keeper-key FILE`, `-standin-phone`, `-leash-sock`, `-leash-key`, `-order` (words, `-`, or FILE.json). `run.json` under `-state` gives any flag. `BEEKEEPER_CALLS=<dir>` keeps every request as sent.

## What a whole Hive needs of the runner

- done: fly any bee from her folder; her bodies from body.json, or `-body`; her gate (card, grant, reach, strictness, warden at strictness warden); exits 0/75/1 with `ended.json`, `count.jsonl` and `bequest.json`
- done: a person's order by her door (`-order` words or FILE.json; record.json under tend); a typed order says `keeper.acting` for her reflex
- done: under tend: her line (wake up it, outside acts by the door); held acts said up it with their declaration, challenge and declared bytes; the keeper's proof or word back down it, also for a hold kept before a rest; she waits for it, then works on (no deadlock: answered off the reader); `-keeper-key`; the keeper's no by word from tend's line (`{"word":{"call":ID,"yes":false}}`, leash's Decline from his phone) is taken as the owner's no, since a no only refuses; a yes by word from tend stays refused
- done: a woken order comes with the waker's objectives, read from `{says, check, params}` or from one line `says=..., check=..., params=...`
- done: `wake` laid with its words: the general part here, each bee from her `wakes/<bee>.json` (its `says` line)
- done: the store knows what she is offered (`Offered`), so an order owes no tell when she has no act to tell with
- done: judges: a judge item goes to the named role; after a mend her reader is asked again; `Steward.Judges` from her judges; propose offers `judge` only when she has judges
- done: the warden's model answer at her gate; `-warden-row` prints her rules, the raw answer, its shape, her signs and the gate's tier
- done: her eye looks at pictures through the trace (Look by the mind's chat with an image part)
- done: memory: kept and sealed (tend's seal socket); receipts recorded by `RecordReceipt` (a fetch's words marked fetched); her origin carried on what is recalled; recalled items in the trace; `-memory off`; the flight's calls and tokens in `count.jsonl`
- done: the conversation: typed words as her persona arc's reading; a body that hears gives turns too (each reading of her persona arc's `on`, heard.words, is a turn beside the typed lines, its arcs already run on the spine; the run rests once standard input and every hearing body have ended); before each answer her bodies' readings are applied to her store and the board's picture is laid when it has changed (she sees what her eyes report); `keeper.thinking` and `keeper.acting` said for her reflexes; her wake phrases taken off a turn; standing lines (tasks in the air, acts held for the keeper)
- done: she plans while you talk: a body's `heard.partial` begins her answer ahead (`keeper.Conversation.Ahead`), a heard turn goes through `Final` (confirmed: what was made ready is spoken at once; changed: a fresh answer on the warm cache); thinking off for a heard turn; `examples/ahead` and `ahead-fly.sh`
- done: heard.likely begins her answer ahead and its first clause is held as sound (speak hold, release, hush held, ids with source code); a cut ends her answer (the rest not said, held line dropped, her mind stopped, the person's words next); the printed mouth takes last, hold, release and hush held; a speak receipt's first_sound_at said on the room's microphone; `-ahead=false`
- done: the engine: attach on the mind with two slots (her reader and warden on slot 1); attach again on `attachment_unknown`; the window's stable front and append-only turns, so the engine's cache serves all but the newest message; `cache_n` and `prompt_n` on every call
- done: a body asks the frame's secrets socket itself: `-leash-sock` and `-leash-key` (and her `-grant`) are handed to her bodies as `$LEASH_SOCK`, `$LEASH_KEY`, `$LEASH_GRANT` in body.json or `-body` (her card lists `secret:NAME`, her grant carries it); never the secret
- done: the narrow hands the keeper named: her folder's and each adapter's `named.json`, each only under the keeper's approval (`named.LoadFor` with her card's key as bee.json or `-keeper-key` gives it, never `-standin-phone`'s fresh one; a changed or unapproved file is refused, said in the trace)
- done: a body that brings ganglia's hands (ganglia's Serve from her body.json or `-body`) is her hands: the runner plugs none of its own beside it (it said so, and fell silently before); her named commands go with the runner's own hands
- done: a fall says its reason on her log (`== FELL (1): ...` on standard output, which tend keeps) and in `ended.json` (`state: fell`, `why`), not only on standard error
- done: only the verbs her card names are offered (her plugs' acts kept to her card)
- done: the steward's note: up to 600 bytes; a second note with no act on the world between is refused ("do what the note says")
- done: check names alone in propose (a name written with its signature is read as the name); a check refusal lays each check with its params and words
- done: a flight that only talks is stopped: after `-idle` (12) calls of her mind in a row with no act on the world she ends with exit 1 and the reason in `ended.json` (a count, no clock)
- done: on sprinter, `start-gamer.sh` and `fly-sprinter.sh`; on Poe, `fly-real.sh` and `cache-check.sh` (sources in `~/.local/share/hive03-runner/`)
- later (task 1: RimWorld, parked): the gamer's asks: every role of a game's caste in one command (keeper.Cast for each character), her `answer` picks, the stand-in bridge speaking the mod's seam (held `/events`, the digest event, `outside_mind`), `on`/`Expects`/a breach as an order for her world
- later (task 7: a bee's memory survives): the Dreamer on a boundary (`ForDreaming`, `Fold`, `Dreamt` asked of her mind when her world says a new day); `LearnStall` when a goal stalls (her mind's fix kept as a lesson)
- later (task 8: the room and who is in it): `RecallWho` when someone is seen or heard (`seen.who`, `heard.who` from a real room)
- later (task 9: the desktop): serve the screen hand
- later (owed by ganglia): arm her schedules (ganglia's timer hand is plugged; arming the keeper's schedules from her card waits on its form)
