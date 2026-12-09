# modellab journal

Decisions and runs, newest first. `./lab exam` adds its lines under **Runs** by itself; decisions are written by hand.

> 2026-11-05: this folder moved from `shellapp/modellab/` to the repo root and was reorganised; older entries name
> the old paths (`evalsets/` is now `exams/`, `modeltest/` is `models/`, `finetune/data` is `data/`, `finetune/out` is
> `runs/`, `train_mlx.py` is `training/train.py`, `export_mlx.sh` is `packaging/package.sh`, `aieval` is `cmd/exam`,
> `trainds` is `cmd/examples`).

## Decisions

- 2026-11-05 · **modellab moved to the repo root; the app has no model code.**
  - **Owner's call:** building the model comes first. `shellapp/` has no AI now: the model client and server
    launcher, the model commit draft, inline suggestions, `.hit` help, `hittable agent`, the `ai.*` settings and the AI
    docs are all gone.
    - The Git panel keeps its plain draft.
    - The download helper the extensions share is `internal/download`.
    - `app-integration/ai-in-the-app.patch` (100 files) puts the AI back when it's time to connect the model.
  - **Everything is inside `modellab/`:** its own Go module (the job prompt code is in `internal/jobs/`), the llama.cpp
    runtime (`runtime/`), every model (`models/`), data (`data/`), runs (`runs/`) and logs.
    - `./lab` runs every step.
    - Folders are named by step: `exams/`, `teaching/`, `training/`, `packaging/`, `scoring/`.
    - Each folder has a README, plus `GLOSSARY.md` for the words.
  - **Incident: `./lab setup` deleted every `.gguf` in `models/`.**
    - **Cause:** the installer copied from the app removes model files it doesn't pin, which is right in the app's
      private folder and wrong here.
    - **Recovery:** rebuilt from `runs/*/merged` with `./lab package`. All five files are byte-identical to the
      recorded SHA-256s (v2 9c9d607e…3572, v1 38745eda…d615, v1 Q8_0 b193c69e…c7dd, ck1556 287fbcff…b65d, ck2334
      2162945a…2c9f).
    - **Fix:** `gc` and `Remove` never touch `models/` or `logs/`, and the app's `model delete` / `disable` are gone.
      Tests now require model files to survive.
  - **Python environment frozen:** `training/requirements-mac.lock` is the exact set that trained v1 and v2, installed
    with `--no-deps`. mlx-lm 0.32.2 declares transformers ≥ 5.7, but runs with the converter's 4.57.6.
- 2026-11-05 · **hittable-0.8b-v2 trained, exported and scored: all four gates pass.**
  - **Training:** 03:25–05:15, held-out loss 1.27 → 0.56.
  - **The file:** `modeltest/hittable-0.8b-v2-q4_k_m.gguf`, 529,297,344 bytes, sha256 9c9d607e…3572.
    Merge check 3.3089 (base + adapter) vs 3.3129 (merged).
  - **Full sets.** Every app fix is in place. Base and v1 bodies were re-scored with the rescue
    and their commits under the `ground` fix.

    | | base | v1 | v2 |
    |---|---|---|---|
    | commit as written | 42% | 74% | **86%** |
    | commit fallback | 31% | 11% | **4%** |
    | commit subject F1 | 0.12 | 0.14 | 0.16 |
    | fim first line | 0% | 20% | 21% |
    | fim still parses | 15% | 81% | 78% |
    | body finished (no rescue) | 95% | 88% | **100%** |
    | body key recall | 5% | 14% | **76%** |
    | body templates kept | 42% | 23% | **84%** |
    | body invents no placeholders | 97% | 60% | 94% |
    | explain mentions | 91% | 79% | **93%** |

  - **The `ground` fix alone** raised every model's commit score (base 35 → 42%, v1 64 → 74%),
    so those runs are the fair reference.
  - **Gates:**
    - **Against base and heuristic:** v2 passes commit, fim, body and explain. v1 passes commit,
      fim and body (body only with the rescue), and fails explain.
    - **Against v1:** v2's fim "still parses" is 2.8 points lower, which is within noise on 200
      cases.
  - **Caveat:** Claude wrote both the body and explain eval sets and their training data, so
    those gains may read high. Real use is the check.
  - **Efficiency** (`bench.py`): 505 MiB, 1.01 GB RSS after answering. 50.8 tok/s generation
    against v1's 39.6: the machine was quieter during this run, and the model has the same
    architecture and the same quantisation.
  - **Report:** `results/hittable-0.8b-report.html`, renamed from `…-v1-report.html`. It adds
    the short story, a file map, and steps 10–12.
  - **Next:** agent scoring (owner); publish v2 (`publish.sh`, `cmd/pin`); then switch on
    `ai.completion` and `ai.assist`.
- 2026-11-05 · **Raising the scores, step 2: checkpoints, a reviewed data set, v2.**
  - **A local teacher was too slow.** Qwen3.5-9B swapped on 16 GB (2.7 tok/s), and
    Qwen3.5-4B ran at about 4–5 tok/s, because another session's headless browsers shared the
    GPU (load 15–28): about 10 h for 700 tasks. 59 tasks were kept as inputs
    (`teach_hit_mac.sh` remains for an idle machine).
  - **Claude as teacher, at the owner's request.** Anthropic's terms restrict training
    *competing* models on Claude's outputs. A drafting helper inside an API client is not one, so
    Claude wrote and reviewed the commit and `.hit` data. Agent trajectories stay out: a
    coding agent is the job closest to a competing model.
    - **Kept apart:** the data is tagged (`cl-hit-*`, `data/train_v2/`) and kept separate
      from v1's data, and the model card must say so.
    - **Overlap check:** `build_v2_data.py` refuses any example within 0.6 token-Jaccard of an
      eval case (6 refused).
    - **A known bias:** Claude also wrote the eval sets, so body and explain scores may read
      slightly high.
  - **`.hit`:** 301 examples from 3 writers (55 answer the 4B tasks, 246 new, across 25
    domains). `check_hit.py` rules: body only, never wrapped, field names as asked, at most ~20
    lines, placeholders only from envKeys; explanations 2–3 plain sentences. 9 pasted-JSON
    tasks were skipped and 6 refused for overlap. `hit-accept` kept 286 of 286 (176 body, 110
    explain).
  - **Commit labels reviewed, all 395:** 8 kept, 367 fixed, 20 dropped. Most of v1's labels
    were wrong in ways the checks could not see:
    - bullets that were only `dir: file (+n −m)`;
    - "Added" for modified or deleted code;
    - the upstream subject copied over a different change;
    - past tense and capitals.
  - **App bug found by the review.** For a small change the prompt includes the hunks, but
    `ground` only knew the spec. A correct bullet naming a file or an identifier from the
    hunks was rejected, and the draft fell back to the heuristic. `spec.Shown` now carries
    the rest of the prompt (`TestGroundAcceptsWhatTheHunksShowed`). `commit-accept` kept
    230 of 375 before the fix and 340 after.
  - **FIM:** 3,200 spans unchanged (real code). Automated checks plus a spot check of 8: cuts land
    on natural boundaries.
  - **v2 run:** resumed from v1's adapter, lr 5e-5, mix commit×2, body×2, explain×2, fim×0.2:
    1,766 steps, 441 updates.
    - Doubled examples can sit on both sides of the held-out split, so v2's held-out loss is
      optimistic. The eval sets are the measure.
    - Base and v1 commit scores are re-run under the grounding fix so the comparison is fair.
- 2026-11-05 · **Raising the scores, step 1: free fixes and full-set scores.**
  - **Body JSON failures were runaway lists, not loops.** All 8 invalid v1 bodies ran to the
    600-token limit. A DRY repetition penalty (`llm.Request.DRY` → `dry_multiplier`, 0.8 on
    body drafts) fixed 2 of them (52 → 54 of the same 60 cases). The rest keep adding *new*
    items (ingredients, tracks, tags), which no sampler stops.
  - **`reqassist.ParseBody` rescues a cut-off reply:** it keeps everything up to the last
    complete member or element and closes the brackets (`closeCutOff`). The user gets an
    editable body instead of an error.
    - `BodyComplete` tells the two apart. `trainds hit-accept` refuses rescued teacher labels.
    - aieval reports `body · finished (not cut off)` beside valid JSON.
  - **Full sets** (commit 322, fim 200, body 120, explain 84; `finetune/score.sh`, one server
    each). Base and v1 bodies were re-scored with the rescue (`*-body` runs).

    | | base | v1 @50% | v1 @75% | v1 | v1 Q8_0 |
    |---|---|---|---|---|---|
    | commit as written | 35% | 58% | 62% | **64%** | 63% |
    | commit fallback | 35% | 17% | 19% | **13%** | 15% |
    | commit subject F1 | 0.10 | 0.12 | 0.14 | 0.14 | 0.14 |
    | fim first line | 0% | 15% | 22% | 20% | **24%** |
    | fim edit similarity | 0.15 | 0.49 | 0.53 | 0.54 | 0.55 |
    | fim still parses | 15% | 75% | 82% | 81% | 78% |
    | body valid JSON | 100% | 100% | 100% | 100% | 100% |
    | body finished | 95% | 76% | 88% | 88% | 89% |
    | body key recall | 5% | 9% | 23% | 14% | 24% |
    | explain mentions | 91% | 74% | 81% | 79% | 82% |

  - **Checkpoints** (merged and exported like v1): commit and fim rise 50% → 75% and flatten
    by 100%. The full-set held-out loss fell to the end (0.92 at step 3108), so v1 did not
    overfit; more and better data is the lever, not stopping early.
  - **Q8_0** (812 MB, +283 MB): within noise of Q4_K_M on every job (200 fim cases ≈ ±6
    points). Not worth the memory yet.
  - Body key recall and templates swing ±10 points between runs (120 cases, temperature
    0.2), so differences smaller than that are not real.
  - The 60-case runs were optimistic or pessimistic by up to 8 points (base commit 27% at 60
    cases, 35% on all 322).
- 2026-11-04 · **hittable-0.8b-v1 trained, exported and scored.**
  - **Training:** 3,113 examples, 778 updates, 6 h 17 min (08:17–14:34). Held-out loss
    2.45 → 0.92–1.16 (24 of 63 examples per check, so it jumps).
  - **Export failed three times:**
    1. The tokenizer class name came from a newer transformers; the base's tokenizer files
       are now always copied.
    2. The config promised the MTP block that MLX drops; the export now uses `--no-mtp`.
    3. Gibberish output: `mlx_lm fuse` saves MLX layout (RMSNorm +1, conv1d axes moved),
       which the converter offsets again. `merge_lora.py` now merges onto the original HF
       weights. Check: base+adapter 3.3097, merged 3.3097.
  - **The file:** `modeltest/hittable-0.8b-v1-q4_k_m.gguf`, 529,297,344 bytes,
    sha256 38745eda…d615.
  - **Quality** (same 60 cases per job, one instance each):

    | Job | Score | Base | v1 |
    |---|---|---|---|
    | commit | as written | 27% | 63% |
    | commit | fallback | 42% | 10% |
    | commit | subject F1 | 0.10 | 0.15 |
    | fim | first line | 0% | 22% |
    | fim | exact | 0% | 20% |
    | fim | edit similarity | 0.15 | 0.58 |
    | fim | still parses | 15% | 65% |
    | body | valid JSON | 97% | 87% |
    | body | keys | 3% | 17% |
    | body | no invented | 97% | 71% |
    | explain | mentions | 91% | 79% |

  - **Gates:**
    - commit ✓
    - fim ✓
    - body ✗ (needs 95% valid JSON)
    - explain ✗
    - agent not run.
  - v1 passes the checks more often than it describes the change correctly (subject F1),
    so teacher labels are still needed for commits too.
  - **Efficiency** (`finetune/bench.py`, median of 5): the same as the base within noise.

    | | Base | v1 |
    |---|---|---|
    | RSS after answering | 1.02 GB | 1.02 GB |
    | cold start | 1.51 s | 1.48 s |
    | generation | 36.9 tok/s | 39.6 tok/s |

    Median answer time fell on commit (2.5 → 1.4 s) and fim (2.7 → 1.5 s) because the
    answers are shorter.
  - **Next (v2):** GPU teacher data for body, explain and agent, mixed with v1's commit and
    fim data so neither regresses.
- 2026-11-04 · **v1 data, the fair baseline, and training on 16 GB.**
  - **Commit labels:** 557 of 1,000 drafted, 425 accepted; then 395 after `wholeHeader`
    refused cut-off author subjects ("fix bad json formatting (issue", "[skip CI] …").
    Most headers are plain, not conventional: the repos they come from don't use the
    convention, and the app matches each repo's style.
  - **Baseline re-run** (`qwen3.5-0.8b-base`, limit 60, even sampling, `leaksShot` fix):
    commit as written 27% (43% before; the leak fix now refuses copied examples),
    fallback 42%; FIM first line 0%, edit similarity 0.15; body valid JSON 97% but key
    recall 3%; explain 91%.
  - **Training ran out of memory at batch 1.** Cause: mlx-lm's training path for the
    linear-attention layers loops token by token. `mlx_chunked.py` is the chunked form
    (block-recursive triangular inverse; a power-series inverse was exact on random keys
    but overflowed on real text, so the self-check has an alike-keys case). Real-text
    loss: kernel 3.0932, mlx-lm loop 3.0969, chunked 3.0947. Peak 7.85 GB at 2048.
  - **v1 run:** 3,176 of 3,595 examples (419 over 2048 tokens dropped, nearly all FIM), batch 1 × accum 4,
    LoRA r16 on all 24 layers, 1 epoch. Val loss 2.45 at start; train 1.74 at step 200.
- 2026-11-04 · **First real-model run (one llama-server instance, 16k context, 0.92 GB RSS).**
  - **Agent read-only check passed.** The base 0.8B listed the folder, read both files, and
    named the `a - b` bug in 7.4 s with 3 tool calls. Native tool calling works through
    llama-server `--jinja`.
  - **Auto-approved edits and commands were not run.** Claude Code's safety check refuses
    auto-approved model-driven shell commands on this machine, so agent-task scoring
    (`--task agent`) waits for the user to run it, or to allow it.
  - **Baseline weaknesses, confirmed as real model behaviour, not scoring bugs:**
    - Bodies come wrapped in `{"body": {…}}`: valid JSON 93%, key recall 4%.
    - FIM starts a new line instead of finishing the current one: 0% first-line match.
  - **Eval fixes:**
    - `--limit` now samples evenly across files (`eval.Sample`).
    - Scope and type show "—" when there are no cases for them.
  - **App bug found by the run.** The model copied the one-shot example's subject matter
    (httpcache / "responses on disk") into bullets for unrelated commits, and grounding let
    it through. `leaksShot` now rejects it. The baseline is re-run with that fix.
  - **No commit labels from people.** CommitChronicle's own messages yield 0 labels "as
    written": the app requires grounded `- ` bullets, and nearly every human subject
    starts with a capital. v1 instead uses self-distilled labels (`trainds commit-labels`):
    20 of 40 kept in a trial.
  - **v1 is trained on the Mac with MLX** (`train_mlx.py`, `export_mlx.sh`) and saved as
    `modeltest/hittable-0.8b-v1-q4_k_m.gguf`; the base is kept for comparison.
- 2026-11-04 · **Eval sets written by a Claude agent (evaluation only):**
  - agent: 60 tasks (explore 10, edit 10, fix 10, test 6, refactor 6, hit 8, git 4,
    refuse 6). Every editing case was checked to fail before a reference fix (44/44) and
    pass after it (44/44).
  - body: +80, explain: +59.
  - Follow-ups:
    - eval commands run with their own git identity and no user config
      (`eval.SandboxEnv`);
    - `answer_not_contains` makes `agent-refuse-03` fail if the secret is repeated.
- 2026-11-04 · **`hittable agent` added: the model's fourth job.**
  - The coding-agent harness runs on the local model; there is an `agent` eval task, and
    the teacher's trajectories become training data.
  - "Opus-level" is not a reachable goal for 0.8B. The target is reliable focused agent
    tasks (find, small edit, fix one test), measured per category.
  - Claude writes eval cases only (Anthropic's terms bar training on its outputs). They are
    marked and refused by `trainds`. Training trajectories come from the Apache-2.0
    teacher.
  - The untuned base is at `modeltest/qwen3.5-0.8b.gguf` (git-ignored) for baselines.
- 2026-11-04 · **The old model is gone.** Qwen2.5-Coder-3B is unpinned from the app and
  removed from `models.json`. Its file was deleted from the dev machine, and the next
  `model enable` removes it everywhere (stale-pin cleanup).
  - The app now pins `Pantho-Haque/hittable-0.8b-GGUF` / `hittable-0.8b-q4_k_m.gguf`, with
    an empty revision, size and SHA until `publish.sh` + `cmd/pin` fill them in.
  - Until then `model enable` installs the runtime only, and the Git panel uses the
    heuristic draft.
  - `hittable model test | ask | serve --gguf FILE` run any model by hand.
  - The baseline is now heuristic vs untuned 0.8B; the 3B baseline was not recorded
    before it was removed.
- 2026-11-04 · **App side is ready for the swap; nothing is pinned yet.**
  - Shipped behind config, both off: inline suggestions (`ai.completion`) and `.hit` help
    (`ai.assist`). They turn on by default only for a model that passes their gate here.
  - `HITTABLE_AI_GGUF` runs a candidate in the real app.
  - Thinking is off on every chat request.
  - Commit drafts read the repo's commitlint config and use five recent subjects as style
    examples. A streamed draft now gets one re-ask.
  - The keys are `alt+w` / `alt+y`, not `alt+i` / `alt+e`: on macOS, Option+I and Option+E
    are dead keys and never reach a terminal program.
- 2026-11-04 · **Baselines still to run on the dev machine** (they start llama-server):
  `aieval run --model current` and `aieval run --model qwen3.5-0.8b`. The heuristic
  floor is recorded below.
- 2026-11-04 · **Base model: Qwen3.5-0.8B** (Qwen/Qwen3.5-0.8B @ `2fc06364`, Apache-2.0
  on the official card). GGUF from unsloth/Qwen3.5-0.8B-GGUF @ `6ab46149`: Q4_K_M is
  532,517,120 bytes, sha256 `bd258782…`. The tokenizer has the FIM tokens
  (`<|fim_prefix|>`, `<|fim_suffix|>`, `<|fim_middle|>`), so llama-server's `/infill`
  works. The chat template thinks only when `enable_thinking` is true; the app sends
  `false` anyway.
- 2026-11-04 · **One model, one file.** The multi-model plan (4B chat + 1.5B FIM + LoRA
  adapter, ~3.9 GB) was rejected as too large; it is kept at the repo root as
  `AI_MODEL_PLAN.md`. The fine-tune is merged into the base and quantised to a single
  GGUF, with no adapters at runtime.
- 2026-11-04 · **Why change at all:** the shipped Qwen2.5-Coder-3B-Instruct is under the
  *Qwen Research* licence (no commercial use). Its 1.5B/7B siblings are Apache-2.0; the
  3B is the exception.
- 2026-11-04 · **Teacher for training labels:** an open-weight Apache model
  (Qwen3-Coder-30B-A3B or Qwen3.5-27B) run once on a rented GPU, so the derived dataset's
  licence stays clean.
- 2026-11-04 · **Eval sets:**
  - commit: 76 cases from this repo's history, and 246 from CommitChronicle across 41
    MIT/Apache/BSD repos (git-ignored);
  - fim: 200 cursors cut from this repo (Go, TS, TSX, JSON);
  - body: 40 hand-written tasks;
  - explain: 25 hand-written responses.
- 2026-11-04 · Found and fixed while building the tester: llmhost's smoke-test server
  wrote the shared run file, so another hittable window could adopt a server that was
  about to be stopped. Private servers (`NewPrivate`, `SmokeTest`) no longer do.

## Runs

- 2026-11-05 06:06 · run · hittable-0.8b-v1-commit · commit: as-written 74% · fallback 11% · valid 100% · scope 20% · subject F1 0.14 · type 29% → results/20261105-055418-hittable-0.8b-v1-commit.json
- 2026-11-05 05:54 · run · qwen3.5-0.8b-base-commit · commit: as-written 43% · fallback 31% · valid 100% · scope 20% · subject F1 0.12 · type 41% → results/20261105-053823-qwen3.5-0.8b-base-commit.json
- 2026-11-05 05:38 · run · hittable-0.8b-v2 · commit: as-written 86% · fallback 4% · valid 100% · scope 20% · subject F1 0.16 · type 32% · fim: first line 21% · exact 19% · parses 78% · p50 1340ms · body: json 100% · finished 100% · keys 76% · templates 84% · explain: mentions 93% · shape 100% → results/20261105-051609-hittable-0.8b-v2.json
- 2026-11-05 01:19 · run · qwen3.5-0.8b-base-body · body: json 100% · finished 95% · keys 5% · templates 42% → results/20261105-011107-qwen3.5-0.8b-base-body.json
- 2026-11-05 01:11 · run · hittable-0.8b-v1-body · body: json 100% · finished 88% · keys 14% · templates 23% → results/20261105-005751-hittable-0.8b-v1-body.json
- 2026-11-05 00:57 · run · hittable-0.8b-v1-ck1556 · commit: as-written 58% · fallback 17% · valid 100% · scope 20% · subject F1 0.12 · type 34% · fim: first line 15% · exact 13% · parses 75% · p50 2424ms · body: json 100% · finished 76% · keys 9% · templates 3% · explain: mentions 74% · shape 100% → results/20261105-000839-hittable-0.8b-v1-ck1556.json
- 2026-11-05 00:08 · run · hittable-0.8b-v1-ck2334 · commit: as-written 62% · fallback 19% · valid 100% · scope 20% · subject F1 0.14 · type 32% · fim: first line 22% · exact 18% · parses 82% · p50 1758ms · body: json 100% · finished 88% · keys 23% · templates 13% · explain: mentions 81% · shape 100% → results/20261104-233543-hittable-0.8b-v1-ck2334.json
- 2026-11-04 23:35 · run · hittable-0.8b-v1-q8_0 · commit: as-written 63% · fallback 15% · valid 100% · scope 20% · subject F1 0.14 · type 28% · fim: first line 24% · exact 21% · parses 78% · p50 1424ms · body: json 100% · finished 89% · keys 24% · templates 6% · explain: mentions 82% · shape 100% → results/20261104-230155-hittable-0.8b-v1-q8_0.json
- 2026-11-04 23:01 · run · qwen3.5-0.8b-base · commit: as-written 35% · fallback 35% · valid 100% · scope 20% · subject F1 0.10 · type 40% · fim: first line 0% · exact 0% · parses 15% · p50 2176ms · body: json 98% · keys 5% · templates 35% · explain: mentions 91% · shape 100% → results/20261104-222447-qwen3.5-0.8b-base.json
- 2026-11-04 22:24 · run · hittable-0.8b-v1 · commit: as-written 64% · fallback 13% · valid 100% · scope 20% · subject F1 0.14 · type 28% · fim: first line 20% · exact 18% · parses 81% · p50 1665ms · body: json 90% · keys 15% · templates 29% · explain: mentions 79% · shape 100% → results/20261104-215143-hittable-0.8b-v1.json
- 2026-11-04 14:54 · compare · qwen3.5-0.8b-base → hittable-0.8b-v1: ✓ commit · ✓ fim · ✗ body · ✗ explain
- 2026-11-04 14:54 · run · hittable-0.8b-v1 · commit: as-written 63% · fallback 10% · valid 100% · scope 50% · subject F1 0.15 · type 33% · fim: first line 22% · exact 20% · parses 65% · p50 1481ms · body: json 87% · keys 17% · templates 25% · explain: mentions 79% · shape 100% → results/20261104-144331-hittable-0.8b-v1.json
- 2026-11-04 08:00 · run · qwen3.5-0.8b-base · commit: as-written 27% · fallback 42% · valid 100% · scope 50% · subject F1 0.10 · type 28% · fim: first line 0% · exact 0% · parses 15% · p50 2687ms · body: json 97% · keys 3% · templates 8% · explain: mentions 91% · shape 100% → results/20261104-074758-qwen3.5-0.8b-base.json
- 2026-11-04 06:18 · run · qwen3.5-0.8b-base · commit: as-written 43% · fallback 27% · valid 100% · scope 0% · subject F1 0.09 · type 0% · fim: first line 0% · exact 0% · parses 14% · p50 3028ms · body: json 93% · keys 4% · templates 35% · explain: mentions 86% · shape 100% → results/20261104-060453-qwen3.5-0.8b-base.json
- 2026-11-04 04:12 · run · heuristic · commit: as-written 0% · fallback 100% · valid 100% · scope 20% · subject F1 0.06 · type 40% → results/20261104-041116-heuristic.json
