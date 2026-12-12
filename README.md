<p align="center">
<picture>
  <source media="(prefers-color-scheme: dark)" srcset="assets/banner-dark.png">
  <img alt="beeKeeper, the layer between a language model and a bee" src="assets/banner-light.png" width="635">
</picture>
</p>

**beeKeeper is the translation layer between a language model and a bee.** It is the only part of HiveOS that lays text in a model's window or reads a model's raw answer. Everything else (a bee's goals, her memory, her senses, her hands, the gate that says whether an act may run, and the engine that runs the model) belongs to other pieces; beeKeeper turns their state into a window a small local model can read well, and turns the model's answer back into typed proposals that code checks.

Go, standard library only in its library (`engine/`, `keeper/`). Its doors and its runner join it to the bees (`wire/`).

## Why it exists

Small models run on the house's own cards are good enough to act for a person only if what surrounds them is careful. beeKeeper is that care, written once so every bee gets it:

- **It cannot be talked into "done".** A model's claim that the work is finished is refused unless code's check holds, and the model is told what is still owed. An act it claims with no receipt behind it is noted as unbacked. This is the line carried over from the first beekeeper, whose whole reason was that it could not lie about being done.
- **State, not transcript.** The window is laid most stable first (the kit and the tools, then the item and its recall, then what changed, with the question last), so a long prefix is served from the engine's cache, and each agenda item gets a clean window.
- **Whose words are whose.** Recalled cases, facts a person told, her own earlier replies and her scratch notes each say what they are; her own words are marked unchecked.
- **Loops stopped in code**: a nudge, then the act withdrawn, then the window started afresh.
- **The mind is asked only when the agenda hands it an item.** It is never asked whether to wake, and a mind that is away is a fact, not a failure.
- **Every call's numbers**: tokens read, tokens from the cache, time.

Bred, not built: each of these traces to a failure seen in an earlier harness.

## What is here

| Folder | What it is |
|---|---|
| `engine/` | A call on a mind: the chat shape, the share it is given, "the mind is away", and a client of easyEngine (attach, streamed chat on a held slot, the look route for pictures, the event stream that says when the mind is back). It also speaks to a plain llama-server. |
| `keeper/` | The library: the window in three bands, the acts offered and the reading of an answer, loop control, clipping, the steward, the conversation and its thread with compaction in layers, the branching session store (`SessionStore`, `tree.jsonl`, `/fork`, `/rewind`, `/undo` checkpoints), pure-stdlib `UnifiedDiff`, the unified interactive tool-calling `Harness`, the one-question role (`One`), a cast of characters made at run time, and planning an answer while the person is still talking (`Ahead`). It declares the small interfaces it needs of the other pieces (`keeper/ports.go`). |
| `wire/` | The join to the bees: the spine's gate as the keeper's hands, centralComplex's store as its agenda, mushroomBody as its memory, ganglia's hands and a body's declared acts as its offered acts, the warden's second answer. |
| `cmd/beekeeper-run` | One bee from her folder, on events, until she lands, is blocked, or rests: the runner HiveOS's `tend` starts for every flight. `-roles a,b` or `-roles all` flies each role of a caste as its own flight at once (a game's steward, narrator and cast). |
| `cmd/beekeeper-chat` | A terminal chat with a bee. |
| `cmd/beekeeper-http` | An HTTP door that speaks the common chat-completions shape, streamed, with a loopback route for the owner's answer to a held act. |
| `cmd/beekeeper-discord`, `doors/discord` | A Discord door. |
| `cmd/beekeeper-bench` | Headless CLI driver for benchmarking `keeper.Harness` against OpenAI/Hive gateways. |
| `standin/engine/` | A scripted stand-in for easyEngine, so everything can be shown with no card and no model. |
| `examples/` | Runnable proofs whose output a person can read: `steward`, `conversation`, `harness`, `one`, `cast`, `claims`, `stewardkit`, `contact` (first contact with a real engine), `stand-in-phone`, `discord`. |

## Building it

beeKeeper is one piece of HiveOS. Its library (`engine/`, `keeper/`) builds with the standard library alone; `go.mod` pins `bees` to a real Git revision so `GOWORK=off go build ./...` works cleanly on any machine. For local cross-repo development, use a local `go.work` beside the checkouts:

```
go 1.24

use (
	./beekeeper
	./bees
)
```

Then, from this folder:

```bash
go build ./...
```

The examples read a bee's folders from `~/bees`.

```bash
go run ./examples/steward
```

An agenda item on a toy garden, worked on the stand-in engine; it ends with each call's tokens and how many came from the cache (about three quarters, on that run).

```bash
go run ./examples/conversation
```

Many turns with tools, a stop, a loop ended by a compaction, and a restart; then the queen's own character card, Rocky.

There are no test files, by the owner's word until everything that can be ported is ported: the examples are the proofs.

## Running a bee

```bash
beekeeper-run -bee ~/bees/queen -state /tmp/queen -order "leave a note: the bins go out tonight" -standin SCRIPT.json
```

```bash
beekeeper-run -bee ~/bees/queen -state /tmp/queen -order - -engine http://poe:47610/minds/bees
```

Under HiveOS, `tend` starts it with `-role`, `-grant` and `-way`. It exits 0 when her task is done, 1 when it is blocked, and 75 when she rests until an event rouses her. The whole of how it runs is in [`docs/worklog.md`](docs/worklog.md), "Running a bee".

## Where it stands

- **Benchmarked #1 / S-tier on 100-question `SWE-rebench` and custom suites (2026-12).** Across 100 gold-validated real-world GitHub PRs (`nebius/SWE-rebench-leaderboard`, Docker-isolated, `--network none`, 300s cap) on local `Qwen4-35B-A3B-Unbound-HQ4_K_XL`, Go `keeper.Harness` `v8` (`917233f`) ranked **#1 overall / S-tier** at **66/100 (66.0%)** in **`258.9s` avg wall** with only **6 hard timeouts** — ahead of `mini-swe-agent` (`63/100`, `56` TO), `Pi` (`59/100`, `62` TO), `beeKeeper v6` (`58/100`), `DSH` (`34/100`, `91` TO), and `Hermes` (`29/100`, `93` TO; `37–0` paired shutout, `p = 1.46×10⁻¹¹`). On the 17-task `sprinter` hard+holdout suite, `v8` also finished standalone #1 (**15/17 = 88.2%**, `0` timeouts). Full tables, exact McNemar tests, ablations, and live cross-frame GPU compaction numbers are in [`docs/BENCHMARKS-2026-12.md`](docs/BENCHMARKS-2026-12.md).
- **Flown on a real model.** Gemma 4 26B A4B on Poe's engine: native tool calls, a required call obeyed, results read from the user message, and the stable prefix served from the cache. The writer, artist and queen land with no fingerprint asked.
- **In the house.** Rocky's conversations, his planning while you talk (his answer begun on your words so far and confirmed or changed on your last ones), and the bees he sends run through it. The RimWorld game's steward, narrator and cast are built on it and flown offline; the live game is next.
- **Owed and open** are listed, piece by piece, in [`docs/worklog.md`](docs/worklog.md).

## The first beekeeper

Until 2026-11-28 this repository held a different program by the same name: a terse coding harness, one standard-library Python file, that fixed code with the fewest moves and gated "done" on a test suite's exit code. It lives on, whole, on the branch [`backup/python-beekeeper`](https://github.com/CharlesMod/beekeeper/tree/backup/python-beekeeper). This beeKeeper was begun afresh for HiveOS and carries its central rule forward.

MIT License.
