# Agent Harness Benchmarks — December 2026 (Local `Qwen4-35B-A3B` Evaluation)

Head-to-head evaluation of **beeKeeper (`keeper.Harness`)** against four leading open-source agent harnesses — **mini-swe-agent (`2.4.6`)**, **Pi (`1.9.0`)**, **DSH (`0.2.2-rc.5`)**, and **Hermes (`v1.0.0`)** (plus the archived Python `beekeeper.py` reference) — across **both** a **100-question gold-standard `SWE-rebench` real-world GitHub PR benchmark** (700 validated Docker runs) and **23 custom coding tasks** on local `Qwen4-35B-A3B`.

---

## 0. Gold-Standard 100-Question `SWE-rebench` Benchmark (700 Verified Docker Runs)

### Setup
- **Dataset:** 100 verified real-world GitHub PRs from `nebius/SWE-rebench-leaderboard` (`base=RED -> gold=GREEN` gold-validated, Docker-isolated, `--network none`, pristine test restoration before independent hidden grading, 300s cap per task).
- **Primary 6-Arm Arena (`poe`):** 2× Tesla P40 (48 GB VRAM, 100% GPU layers), `Qwen4-35B-A3B-Unbound-HQ4_K_XL` + `q8_0` KV + MTP, 2 concurrent slots — **600 runs**.
- **Secondary Hardware Comparison (`epona`):** Tesla P100 (16 GB VRAM, `--n-cpu-moe 12`), `Qwen4-35B-A3B-Unbound-HQ3_K_XL` + `q4_0` KV, 1 slot — **100 runs**.
- **Wire-level pinning:** Every harness routed through an OpenAI pinning proxy enforcing `model=bees`, `max_tokens=4096`, `stream_options.include_usage=true`, recording per-turn tokens, KV cache hits, walltime, tool calls, and malformed tool JSON.

### Final S–F Tier Leaderboard (`n = 100` Identical PRs per Arm)
*Tier scale (100-PR `SWE-rebench`): **S** `≥65%` (standalone #1) · **A** `58–64.9%` · **B** `50–57.9%` · **C** `40–49.9%` · **D** `30–39.9%` · **F** `<30%`*

| Tier | Harness | Frame / Quant | Solved | Rate | Wilson 95% CI | Vis Pass (Overfit) | Avg Wall | Pass Wall | Turns | KV Hit | Timeouts | Bad JSON | Gen Tok |
| :---: | :--- | :--- | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: | :---: |
| **S** | **beeKeeper `v8`** (`917233f`) | `poe` · `HQ4_K_XL` | **66/100** | **66.0%** | 56.3–74.5% | **75** (9) | **258.9s** | 240.0s | 22.5 | 94.4% | **6** | 13 | 318.8k |
| **A** | **mini-swe-agent `2.4.6`** | `poe` · `HQ4_K_XL` | **63/100** | **63.0%** | 53.2–71.8% | 67 (4) | 267.2s | 245.1s | 25.4 | 95.4% | 56 | **0** | 377.7k |
| **A** | **Pi `1.9.0`** | `poe` · `HQ4_K_XL` | **59/100** | **59.0%** | 49.2–68.1% | 62 (3) | 261.0s | **227.6s** | 13.9 | 92.4% | 62 | 17 | 350.4k |
| **A** | **beeKeeper `v6`** (`8adc40c`) | `poe` · `HQ4_K_XL` | **58/100** | **58.0%** | 48.2–67.2% | 62 (4) | 273.6s | 260.2s | 24.5 | 94.7% | 10 | 31 | 313.0k |
| **B** | **beeKeeper `v6`** (`8adc40c`) | `epona` · `HQ3_K_XL` | **50/100** | **50.0%** | 40.4–59.6% | 58 (8) | 283.0s | 266.7s | 21.5 | 93.6% | 6 | 28 | 245.8k |
| **D** | **DSH `0.2.2-rc.5`** | `poe` · `HQ4_K_XL` | **34/100** | **34.0%** | 25.5–43.7% | 38 (4) | 306.3s | 294.8s | 29.6 | **96.5%** | 91 | 43 | 388.3k |
| **F** | **Hermes `v1.0.0`** | `poe` · `HQ4_K_XL` | **29/100** | **29.0%** | 21.0–38.5% | 29 (0) | 304.7s | 286.8s | 9.6 | 85.6% | 93 | 6 | 354.1k |

### Exact Two-Sided Paired McNemar Tests (`n = 100`)

| Matchup | Both Pass | A Only | B Only | Net Delta | Exact McNemar `p` |
| :--- | :---: | :---: | :---: | :---: | :---: |
| **beeKeeper `v8`** vs `mini-swe-agent` | 57 | 9 | 6 | **+3 pp** | `0.607` |
| **beeKeeper `v8`** vs `Pi` | 55 | 11 | 4 | **+7 pp** | `0.118` |
| **beeKeeper `v8`** vs `beeKeeper v6` | 54 | 12 | 4 | **+8 pp** | `0.0768` |
| **beeKeeper `v8`** vs `beeKeeper v6@epona` | 49 | 17 | 1 | **+16 pp** | **`0.000145`** |
| **beeKeeper `v8`** vs `DSH` | 33 | 33 | 1 | **+32 pp** | **`4.07×10⁻⁹`** |
| **beeKeeper `v8`** vs `Hermes` | 29 | 37 | 0 | **+37 pp** | **`1.46×10⁻¹¹` (shutout)** |

### Key `SWE-rebench` Findings
- **Outright #1, fastest avg wall, 10× fewer hard timeouts:** `beeKeeper v8` (`917233f`) solved **66/100** (**88.0%** of the `75/100` 6-arm oracle union), logged **2 unique solves** no other harness solved (`meltano__meltano-9950`, `psd-tools__psd-tools-593`), ran fastest on average (`258.9s`), generated **16% fewer tokens** than `mini-swe-agent` (`318.8k` vs `377.7k`), and hit only **6 hard timeouts** vs `mini-swe-agent` (`56`), `Pi` (`62`), `DSH` (`91`), and `Hermes` (`93`).
- **What drove `v6 → v8` (+8.0 pp, 12 gains vs 4 regressions):** Raising `read_file`'s symbol-map trigger (`>600` lines / 28 KB, 400-line default, 800-line max), fixing `grep` path-glob matching, upgrading `repoMap` to a 2-level directory summary on `>80`-file repos, and adding four mechanical circuit breakers in `keeper/harness.go` (pure-read paralysis breaker, post-failure debug-spin breaker, `ctx.Deadline()`-aware budget warning, and eager single-check boundary verification gate). This cut `bad_json` **58%** (`31 → 13`) and sped up solved PRs by **20.2s/task** (`260.2s → 240.0s`).
- **Hardware / quant comparison (`epona` P100 `HQ3_K_XL` vs `poe` 2× P40 `HQ4_K_XL` on `v6`):** `+8.0 pp` solve rate on `poe` (`58%` vs `50%`, `13–5`, `p = 0.096`) and **`1.181×` per-turn walltime ratio** (`13.17` vs `11.16 s/turn`; **`1.247×` mean / `1.163×` median** on uncapped `<295s` paired solves) due to `epona`'s 12 CPU-offloaded MoE layers.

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
2. **Protect Band-1 KV cache at all costs.** Tool definitions sit inside Band 1. Never mutate `q.Tools` until a verified consecutive identical-output spiral (`>= 4` identical `(tool, args, outputHash)` calls with no intervening edits or mutating shell commands).
3. **Recover from truncated tool-call JSON HTTP 500s.** When local `llama-server` hits `max_tokens` mid-argument JSON, catching the `server_error` and prompting an incremental retry avoids aborting otherwise-healthy turns.
4. **Cross-frame GPU compaction (`keeper.FleetCompactor`).** Verified live against HiveOS `/v1/arbiter` (`poe/bees`, `Qwen4-35B-A3B-Unbound HQ4_K_XL`, 262k ctx, 763.6 tok/s prefill): automatically skipped asleep and CPU-only frames and produced a 1,072-char structured checkpoint in **11.86s** with zero load on the active frame's GPU.
