# translation

The code that belongs to beeKeeper, the translation layer: the only piece that lays text in a model's window or reads a model's raw answer.

Copied on 2026-11-28, on branch `bees-cut`, from Hive 0.2 @ 9bf3b62, as a stock-take. Not wired to `beekeeper.py`, which is unchanged; Go import paths still name the Hive.

- `hive-0.2/bee/`: the asking half of Hive 0.2's `bee`: `think.go` (the loop that asks, the window), `prompt.go` (the prompt's layers and the head cut, which is compaction), `whole.go`, `seat.go` and `standing.go` (a seat held across calls), `ask.go` (tools offered and the mind's calls read back), `proto.go`, `laid.go`, `dry.go`, with their tests.
- `hive-0.2/door-minds/systemfirst.go`: how a thread is laid to a model whose template takes a system turn only first.

Straddles not copied: `bee/flight.go` (the Hive's flight, which also drives the ask loop) and the window-laying half of `bee/memory.go` (in `bees/anatomy/mushroomBody`). See `STOCK.md` in `~/bees`.

## What was placed

28 files, 7,140 non-blank lines (binaries count 0). Per file: `MANIFEST.tsv` at the repository root.

| Here | Files | Non-blank lines | Kinds | From (repository @ commit: path) |
|---|---|---|---|---|
| `hive-0.2/bee` | 27 | 7,095 | 18 Go test, 9 Go | hive-0.2 @ 9bf3b621d: bee |
| `hive-0.2/door-minds` | 1 | 45 | 1 Go | hive-0.2 @ 9bf3b621d: door/minds |
