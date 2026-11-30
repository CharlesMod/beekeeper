# examples/ahead: she plans while you talk

Stand-in ears and a mouth (`ears/`, a body on the spine's wire under the dorsal lobe's names) say each line of `turns.txt` a word at a time as `heard.partial`, then the final words as `heard.words`; the runner begins her answer ahead on each partial and confirms or changes it on the final. It needs a mind: fly it on Poe's `bees` with `~/.local/share/hive03-beekeeper/scripts/ahead-fly.sh` (copied to `~/hive03/share/beekeeper-ahead/` on Poe), from this worktree:

    poe.sh 'bash ~/hive03/share/beekeeper-ahead/ahead-fly.sh [-word 300ms] [-end 250ms]'

It builds this worktree's runner and the ears, takes the queen's folder from the landed bees, and flies her conversation through `fly-real.sh`. What to read in its output: `HEARING ... begun again ... in` (a replacement's cost), `AHEAD her first clause is ready`, `CONFIRMED` / `CHANGED`, `FIRST WORDS ... after the ears' final words`, and each call's `tokens:` line.
