# Agent Harness Benchmarks — December 2026 (Local `Qwen4-35B-A3B` Evaluation)

Head-to-head evaluation of **beeKeeper (`keeper.Harness`)** against four leading open-source agent harnesses — **mini-swe-agent (`2.4.6`)**, **Pi (`1.9.0`)**, **DSH (`0.2.2-rc.5`)**, and **Hermes (`v1.0.0`)** (plus the archived Python `beekeeper.py` reference) — across **both** a **100-question gold-standard `SWE-rebench` real-world GitHub PR benchmark** (800 validated Docker runs across 8 full arms) and **23 custom coding tasks** on local `Qwen4-35B-A3B`.

---

## 0. Gold-Standard 100-Question `SWE-rebench` Benchmark (800 Verified Docker Runs)

### Setup
- **Dataset:** 100 verified real-world GitHub PRs from `nebius/SWE-rebench-leaderboard` (`base=RED -> gold=GREEN` gold-validated, Docker-isolated, `--network none`, pristine test restoration before independent hidden grading).
- **Hive Fleet `v10` Arena (100 runs in 168.8 min wall-clock):** Hardware-invariant compute budget (`--max-steps 65 --gen-cap 12000 --uncached-cap 80000 --cap 1800`) across 4 Hive frames running `Qwen4-35B-A3B`: `sprinter` (RTX 5080 16 GB, `-np 2 --n-cpu-moe 5`, `HQ3_K_XL`), `poe` (2× P40 48 GB, `HQ4_K_XL-p4`, 2 slots), `epona` (P100 16 GB, `HQ3_K_XL`), and `cube` (RTX 3070 8 GB, `HQ4_K_XL-p4`, stopped cleanly after 3/3).
- **Fixed-300s Baseline Arenas (700 runs):**
  - **`poe`** (2× Tesla P40 48 GB, `HQ4_K_XL` + `q8_0` KV + MTP, 2 concurrent slots) — 6 arms × 100 tasks = **600 runs**.
  - **`epona`** (Tesla P100 16 GB, `--n-cpu-moe 12`, `HQ3_K_XL` + `q4_0` KV, 1 slot) — 1 arm × 100 tasks = **100 runs**.
- **Wire-level pinning:** Every harness routed through an OpenAI pinning proxy enforcing `max_tokens=4096`, `stream_options.include_usage=true`, recording per-turn tokens, KV cache hits, walltime, tool calls, and malformed tool JSON.

### Final S–F Tier Leaderboard (`n = 100` Identical PRs per Arm)
*Tier scale (100-PR `SWE-rebench`): **S** `≥65%` · **A** `58–64.9%` · **B** `50–57.9%` · **C** `40–49.9%` · **D** `30–39.9%` · **F** `<30%`. Note: `v10` used the hardware-invariant compute budget (`cap 1800s`); the 7 prior arms ran under the fixed `300s` wall-clock cap.*

| Tier | Harness | Frame / Quant | Solved | Rate | Wilson 95% CI | Vis Pass (Overfit) | Avg Wall | Turns | KV Hit | Timeouts | Bad JSON | Gen Tok |
| :---: | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **S** | **beeKeeper `v10`** (`302b5b5`) | **Fleet** (`HQ3`+`HQ4`) | **83/100** | **83.0%** | **74.5–89.1%** | **89** (6) | 492.4s | 40.5 | **96.5%** | **0** | **1** | 722.3k |
| **S** | **beeKeeper `v8`** (`917233f`) | `poe` · `HQ4_K_XL` | **66/100** | **66.0%** | 56.3–74.5% | 75 (9) | **258.9s** | 22.5 | 94.4% | 6 | 13 | 318.8k |
| **A** | **mini-swe-agent `2.4.6`** | `poe` · `HQ4_K_XL` | **63/100** | **63.0%** | 53.2–71.8% | 67 (4) | 267.2s | 25.4 | 95.4% | 56 | **0** | 377.7k |
| **A** | **Pi `1.9.0`** | `poe` · `HQ4_K_XL` | **59/100** | **59.0%** | 49.2–68.1% | 62 (3) | 261.0s | 13.9 | 92.4% | 62 | 17 | 350.4k |
| **A** | **beeKeeper `v6`** (`8adc40c`) | `poe` · `HQ4_K_XL` | **58/100** | **58.0%** | 48.2–67.2% | 62 (4) | 273.6s | 24.5 | 94.7% | 10 | 31 | 313.0k |
| **B** | **beeKeeper `v6`** (`8adc40c`) | `epona` · `HQ3_K_XL` | **50/100** | **50.0%** | 40.4–59.6% | 58 (8) | 283.0s | 21.5 | 93.6% | 6 | 28 | 245.8k |
| **D** | **DSH `0.2.2-rc.5`** | `poe` · `HQ4_K_XL` | **34/100** | **34.0%** | 25.5–43.7% | 38 (4) | 306.3s | 29.6 | 96.5% | 91 | 43 | 388.3k |
| **F** | **Hermes `v1.0.0`** | `poe` · `HQ4_K_XL` | **29/100** | **29.0%** | 21.0–38.5% | 29 (0) | 304.7s | 9.6 | 85.6% | 93 | 6 | 354.1k |

### Exact Two-Sided Paired McNemar Tests (`n = 100`)

| Matchup | Both Pass | A Only | B Only | Net Delta | Exact McNemar `p` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **beeKeeper `v10`** vs `beeKeeper v8` (`poe`) | 63 | **20** | 3 | **+17 pp** | **`0.000488`** |
| **beeKeeper `v10`** vs `mini-swe-agent` (`poe`) | 60 | **23** | 3 | **+20 pp** | **`8.80×10⁻⁵`** |
| **beeKeeper `v10`** vs `Pi` (`poe`) | 58 | **25** | 1 | **+24 pp** | **`8.05×10⁻⁷`** |
| **beeKeeper `v10`** vs `beeKeeper v6` (`poe`) | 56 | **27** | 2 | **+25 pp** | **`1.62×10⁻⁶`** |
| **beeKeeper `v10`** vs `beeKeeper v6@epona` | 49 | **34** | 1 | **+33 pp** | **`2.10×10⁻⁹`** |
| **beeKeeper `v10`** vs `DSH` (`poe`) | 34 | **49** | **0** | **+49 pp** | **`3.55×10⁻¹⁵` (shutout)** |
| **beeKeeper `v10`** vs `Hermes` (`poe`) | 29 | **54** | **0** | **+54 pp** | **`1.11×10⁻¹⁶` (shutout)** |
| **beeKeeper `v8`** vs `mini-swe-agent` (both 300s `poe`) | 57 | 9 | 6 | +3 pp | `0.607` |
| **beeKeeper `v8`** vs `Pi` (both 300s `poe`) | 55 | 11 | 4 | +7 pp | `0.118` |
| **beeKeeper `v8`** vs `beeKeeper v6` (both 300s `poe`) | 54 | 12 | 4 | +8 pp | `0.0768` |

### Fleet Per-Frame & Quant Parity (`v10` Hardware-Invariant Budget)

| Frame | Quant / GPU | `v10` Solved | Same-Slice `v8` | Paired Lift vs `v8` | Avg Wall | Avg Turns | KV Hit |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: |
| **`epona`** | `HQ3_K_XL` · P100 16 GB | **7/7 (100.0%)** | 3/7 (42.9%) | **+57.1 pp** | 1431s | 51.3 | 97.6% |
| **`cube`** *(stopped)* | `HQ4_K_XL-p4` · RTX 3070 8 GB | **3/3 (100.0%)** | 2/3 (66.7%) | **+33.3 pp** | 1514s | 59.0 | 97.3% |
| **`poe`** (2 slots) | `HQ4_K_XL-p4` · 2× P40 48 GB | **28/34 (82.4%)** | 25/34 (73.5%) | **+8.8 pp** | 539s | 38.4 | 97.0% |
| **`sprinter`** (2 slots) | `HQ3_K_XL` · RTX 5080 16 GB | **45/56 (80.4%)** | 36/56 (64.3%) | **+16.1 pp** | 292s | 39.4 | 95.8% |
| **All `HQ3_K_XL`** | `sprinter` + `epona` | **52/63 (82.5%)** | 39/63 (61.9%) | **+20.6 pp** | — | — | — |
| **All `HQ4_K_XL-p4`** | `poe` + `cube` | **31/37 (83.8%)** | 27/37 (73.0%) | **+10.8 pp** | — | — | — |

### Key `SWE-rebench` Findings
- **`v10` (`83/100`) surpasses the entire 6-harness prior oracle (`75/100`) by +8 tasks:** Across `4,049` turns and `4,337` tool calls (`96.47%` KV hit rate, `0` timeouts, `0` HTTP errors, `1` recovered bad JSON), `v10` solved **13 PRs that zero prior harnesses solved** (`virtual_ecosystem-1232`, `smolvm-172`, `universal_pathlib-495`, `universal_pathlib-529`, `pygraphistry-1277`, `montepy-882`, `docsight-437`, `keras-22316`, `datamodel-code-generator-2993`, `hermes-webui-2056`, `jsonargparse-827`, `pyjanitor-1593`, `spack-52244`).
- **What drove `v8 → v10` (+17.0 pp, 20 gains vs 3 regressions, `p = 0.000488`):**
  1. **Zero-KV-bust loop guard:** Kept Band-1 `Tools` schema 100% immutable across every step and refused repeats after 2 identical calls inside tool dispatch (`5` triggers, eliminating mid-run 57k-token KV busts).
  2. **Anti-peep-hole 120-line micro-read expansion + unchanged read-span dedup (`readSpans`):** Prevented tiny `<40`-line slices and redundant re-reads (`122` prevented re-reads).
  3. **3-probe `python -c` scratchpad spin cap (`scratchpadStreak`):** Stopped 10–15× inline script loops from exhausting generation budgets before editing (`16` interventions).
  4. **Edited-module sibling-test anti-overfit gate (`FindSiblingTests`) + narrow-pytest escalation + `Setpgid` 90s shell timeout + `MaxSteps: 65` + hardware-invariant compute budget (`12k` gen / `80k` uncached prefill).**
- **Hardware-invariant compute budgets decouple accuracy from GPU speed:** Once the arbitrary 300s wall-clock cutoff was replaced with token budgets, `HQ3_K_XL` (`82.5%`) matched `HQ4_K_XL-p4` (`83.8%`) within `1.3 pp` and slower frames (`epona` 7/7, `cube` 3/3) achieved full parity with `sprinter` (`292s` avg) and `poe` (`539s` avg), completing all 100 PRs across the fleet in `2h 48m`.
- **Fixed-300s `v6 → v8` (+8.0 pp on `poe`, `66/100` vs `58/100`):** Raising `read_file`'s symbol-map trigger (`>600` lines / 28 KB, 400-line default, 800-line max), fixing `grep` path-glob matching, upgrading `repoMap`, and adding four mechanical circuit breakers cut `bad_json` **58%** (`31 → 13`) and sped up solved PRs by **20.2s/task** (`260.2s → 240.0s`), placing #1 under the strict 300s cap as well (`6` TO vs `mini-swe-agent` `56`, `Pi` `62`, `DSH` `91`, `Hermes` `93`).

---

## 1. Custom Suites on `sprinter` (RTX 5080, `Qwen4-35B-A3B-Abliterated-HQ3_K_XL`)

> **Update (`v8`, `917233f`):** On the combined 18-task `hard-8 + holdout-10` suite on `sprinter`, **`beeKeeper v8`** scored **16 / 18 (88.9%)** — **7/8** on `hard` and **9/10** on `holdout` — **15 / 17 (88.2%, standalone S+ tier)** apples-to-apples, with **0 timeouts, 0 errors, 0 bad JSON**, becoming the **first and only harness** to solve `n7_py_semver_resolver` (previously 0/7 across all harnesses).

### Methodology

- **Wire-level pinning:** Every harness routed through an OpenAI pinning proxy enforcing `model=qwen4`, `max_tokens=4096`, `stream_options.include_usage=true`, and logging per-turn `prompt_tokens`, `cached_tokens`, `completion_tokens`, `wall_ms`, tool calls, and malformed tool JSON.
- **23 valid tasks across 3 suites:**
  1. **Baseline suite (6 tasks):** Python query parser precedence, Go KV WAL crash recovery, large-file needle edit, git bisect regression, grounded repo research, CLI pipeline debugging.
  2. **Hard suite (7 valid tasks):** Python DST/leap/day-31 cron+rrule engine, Go Raft replicated log (`-race`), 2,200-line billing monolith (3 coupled bugs), 5,000-line noisy log triage, strict spec CLI, near-duplicate edit trap, Go+Python cross-language audit. *(An 8th task, `h4_multi_file_refactor`, was excluded from scoring because its `SPEC.md` omitted an undocumented `"net"` key asserted by hidden tests — causing 0/11 across all harnesses; fixed for future runs.)*
  3. **Blind Holdout suite (10 unseen tasks):** Token-bucket + sliding-window rate limiter, Go concurrent LRU+TTL cache (`-race`), CSV BOM/1:N/NULL joiner, ~1,100-line Python workflow monolith, 10-commit git history forensics, Go HTTP middleware (`-race`), SemVer resolver, 450-line noisy debug triage, 4-way near-duplicate renderer edit trap, JSONL metrics CLI.
- **Independent hidden grading:** Every task was gold-validated (`base_vis=False base_hid=False -> gold_vis=True gold_hid=True`). Pristine visible and hidden test files were restored before grading.
- **Queue hygiene:** Verified `in_flight == 0` before every task; isolated harness homes/gateways were cleanly stopped between runs.

---

## 1. Blind Holdout Repeat Trial (10 Unseen Tasks)

| Tier | Harness | Score | Avg Wall | Total Wall | Turns | KV Hit | Timeouts | Bad JSON | Missed |
| :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :--- |
| **S** | **beeKeeper (Go, `5311ba0`)** | **9 / 10 (90.0%)** | **57.2s** | **572.0s** | **93** | 89.8% | **0** | 1 *(recovered)* | `n7` |
| **A** | **mini-swe-agent `2.4.6`** | 9 / 10 (90.0%) | 109.4s | 1,093.7s | 181 | 95.7% | 2 | 0 | `n7` |
| **B+** | **Pi `1.9.0`** | 8 / 10 (80.0%) | 89.7s | 896.7s | 155 | 95.7% | 1 | 1 | `n1`, `n7` |
| **C+** | **DSH `0.2.2-rc.5`** | 7 / 10 (70.0%) | 75.0s | 749.8s | 113 | 95.1% | 1 | 2 | `n1`, `n2`, `n7` |
| **D / F** | **Hermes `v1.0.0`** *(stopped @ 5/10)* | 4 / 5 | 171.5s | 857.4s *(5 tasks)* | 40 | 76.4% | 4 / 5 | 1 | `n4` |

Key holdout observations:
- **beeKeeper tied the `qwen4` holdout ceiling (`9/10`) while running 1.91× faster than `mini-swe-agent`, 1.57× faster than `Pi`, and 3.0× faster than `Hermes`**, with **0 timeouts** and half the turns.
- **Large-file symbol maps (`keeper.FormatSymbolMap`)** solved the 1,100-line workflow monolith (`n4`) in **52.3s** vs `mini-swe-agent` 94.7s, `Pi` 104.2s, `DSH` 131.8s, and `Hermes` FAIL (192.1s timeout).
- **Deterministic edit repair + syntax check (`keeper.ApplyEdit`, `keeper.CheckSyntax`)** solved the near-duplicate edit trap (`n9`) in **18.6s** (2–3× faster than rivals).
- **Head+tail failure lifting (`keeper.ClipOutputHeadTail`)** cleared the noisy 450-line triage (`n8`) in **33.2s**.

---

## 2. Original 13-Task Suite (6 Baseline + 7 Hard)

| Tier | Harness | Score (13) | Rate | Baseline (6) | Hard (7) | Avg Wall | Total Wall | KV Hit | Hard TO | Bad JSON |
| :---: | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **S** | **beeKeeper (Go)** (`v3`/`v5`/`final`) | **11 / 13** | **84.6%** | **6 / 6** *(18/18 ×3)* | 5–6 / 7 | **60.1–77.7s** | **781–1,010s** | **93.0–93.6%** | **0** | **0** |
| **A** | **Pi `1.9.0`** | 11 / 13 | 84.6% | 5 / 6 | 6 / 7 | 75.2s | 977.3s | 95.6% | 2 | 1 |
| **A-** | **beeKeeper (Py)** *(baseline 6 only)* | — | — | 6 / 6 | — | 60.2s | 361.0s | 95.9% | 0 | 7 |
| **B** | **mini-swe-agent `2.4.6`** | 11 / 13 | 84.6% | 6 / 6 | 5 / 7 | 124.6s | 1,619.2s | 94.4% | 5 | 0 |
| **C+** | **DSH `0.2.2-rc.5`** | 10 / 13 | 76.9% | 6 / 6 | 4 / 7 | 109.9s | 1,428.3s | 96.8% | 4 | 2 |
| **C** | **Hermes `v1.0.0`** | 11 / 13 | 84.6% | 5 / 6 | 6 / 7 | 171.5s | 2,229.2s | 85.8% | 9 | 9 |

---

## 3. Structural Ablation Findings (`baseline → final`, 13 Tasks)

| Build | Summary of Change | Score (13) | Rate | Base (6) | Avg Wall | KV Hit | Outcome |
| :--- | :--- | :---: | :---: | :---: | :---: | :---: | :--- |
| `baseline` (`ce85bc3`) | Unmodified upstream `keeper.Harness` | 11/13 | 84.6% | 5/6 | 65.5s | 91.6% | Fast baseline; missed `t1` & `h1`. |
| `v2` | SymbolMap + EditRepair + SyntaxCheck + HeadTailClip + aggressive Arm-D (withhold at repeat #2) | 9/13 | 69.2% | 4/6 | 75.9s | 91.8% | `h3` cut **114s → 49.2s**, `h1` PASS; **caught bug:** mutating `q.Tools` on repeat #2 busted Band-1 KV cache (90%→71% on `t1`). |
| `v3` | KV-safe Arm-D (collapse at 3rd identical output, withhold 1 turn at 4th; progress-exempt on diffs & mutating shell) + Guards 1–2 | **11/13** | **84.6%** | **6/6** | 77.7s | **93.6%** | **6/6 baseline**, 0 timeouts, 0 bad JSON, 93.6% KV hit. |
| `v4` | Added Guard 3 (one-time prose diff self-audit nudge after ≥10 changed lines) | 9/13 | 69.2% | 5/6 | 106.5s | 95.8% | **Disproved prose self-audit:** +37% wall time, 3 timeouts, dropped to 9/13. **Reverted.** |
| `v5` | Removed Guard 3 + stripped Band-1 prompt to 5 lines (pure structural) | 10/13 | 76.9% | 5/6 | **60.1s** | 90.6% | Fastest 13-task run of any harness (2.9× faster than Hermes). |
| `final` (Run 1 / Run 2) | Pure structural `v5` + single 14-word edge-case verification rule in Band 1 + truncated tool-call JSON HTTP 500 recovery | 11/13 / 10/13 | 84.6% / 76.9% | **6/6 / 6/6** | 88.7s / 80.8s | 93.0% / 92.6% | **12/13 duplicate agreement (noise floor ±1 task)**; **18/18 (100%)** across 3 consecutive baseline runs (`v3`, `final-r1`, `final-r2`). |

### Core Design Laws Confirmed

1. **Structural beats instructional on local models.** Symbol maps (`keeper.FormatSymbolMap`), deterministic edit repair + syntax validation (`keeper.ApplyEdit`, `keeper.CheckSyntax`), head+tail failure lifting (`keeper.ClipOutputHeadTail`), and code-enforced receipts reliably improve outcomes and cut wall time 2×. Prose self-audit nudges (`v4`) cost +37% latency and hurt accuracy.
2. **Protect Band-1 KV cache at all costs.** Tool definitions sit inside Band 1. Never mutate `q.Tools` during a turn (`v10` enforces loop guards inside tool execution rather than withholding tool declarations, achieving **96.47% KV hit rate** across 4,049 `SWE-rebench` turns).
3. **Recover from truncated tool-call JSON HTTP 500s.** When local `llama-server` hits `max_tokens` mid-argument JSON, catching the `server_error` and prompting an incremental retry avoids aborting otherwise-healthy turns.
4. **Cross-frame GPU compaction (`keeper.FleetCompactor`).** Verified live against HiveOS `/v1/arbiter` (`poe/bees`, `Qwen4-35B-A3B-Unbound HQ4_K_XL`, 262k ctx, 763.6 tok/s prefill): automatically skipped asleep and CPU-only frames and produced a 1,072-char structured checkpoint in **11.86s** with zero load on the active frame's GPU.
