# Plan: one minimal fine-tuned model (Qwen3.5-0.8B) for commits, code completion and .hit help

The earlier plan, with several models and an adapter, is saved at the repo root as `AI_MODEL_PLAN.md`.

## Context

Today the shell app downloads **Qwen2.5-Coder-3B-Instruct** (2.10 GB download, ~3.2 GB RAM). It uses it
only to draft commit messages. Problems:
- Its licence is *Qwen Research*: no commercial use.
- It is large for a single feature.

The owner wants the AI to be **minimal**: one small model, no stack of models and layers, and to cover
three jobs:
1. commit messages (Git panel);
2. editor code completion (fill-in-the-middle);
3. help in `.hit` files: drafting a body, explaining a response.

Approach: fine-tune one tiny Apache-2.0 model for exactly these three jobs, and ship the result as one
GGUF file.

| | Today | Earlier plan | This plan |
|---|---|---|---|
| Model files | 1 (2.10 GB) | 2 + adapter (~3.9 GB) | **1 (~0.5–0.6 GB, verify)** |
| Server processes | 1 | 2 | **1** |
| RAM while running | ~3.2 GB | ~5 GB | **~1 GB (to measure)** |
| Licence | research-only | Apache | **Apache-2.0** |

## The model

- **Base:** **Qwen3.5-0.8B** (Apache-2.0).
  - Community GGUFs exist (ggml-org, AaryanK, XpressAI); confirm the licence on the official Qwen
    card when pinning.
  - Untuned it is weak (MMLU-Pro ~29.7 in non-thinking mode), so fine-tuning is required, not optional.
- **Fine-tune:** one bf16 LoRA trained on all three tasks, then **merged into the base** and quantised
  to one `hittable-0.8b-q4_k_m.gguf`.
  - Merging means no adapter files, no `--lora` flags and no per-request adapter plumbing. The runtime
    stays exactly as it is today.
- **Host:** a project-owned Hugging Face repo, pinned to a commit and SHA-256 the way `artifacts.go`
  does now. Model card, Apache-2.0 licence, and dataset licence notes.

## Where the work lives: `shellapp/modellab/`

All model-upgrade work goes in one folder, so the process can be tracked. It sits inside `shellapp/`
because the test tools import the app's own `internal/commitmsg`, `internal/llm` and `internal/llmhost`,
which Go only allows from inside the module. Nothing in this folder is part of the shipped binary.

```
shellapp/modellab/
├── README.md        # what this is, how to run each step, the current status of every phase
├── PLAN.md          # this plan
├── JOURNAL.md       # dated log: each run, decision, number and gate result, newest first
├── models.json      # candidate models: name, role, HF URL pinned to a commit, size, SHA-256, licence
├── evalsets/        # small checked-in test sets (commit/, fim/, hit/ as JSONL) + fetch.sh for larger ones
├── results/         # one report per run: <date>-<model>-<task>.json and .md
├── cmd/
│   ├── aieval/      # the model tester (below)
│   └── trainds/    # renders commits into the exact BuildRequest prompts for training data
└── finetune/        # Python: requirements.txt, label.py (teacher), train.py (Unsloth), export.sh (merge → GGUF → Q4_K_M)
```

## How to test a model

`aieval` tests any GGUF, a candidate from `models.json` or a local file, the same way the app runs it.
It uses the pinned llama-server runtime (reusing `llmhost` and the private, non-adopting server that
`SmokeTest` already starts), so results match what users get.

- **Score a model:**
  - `go run ./modellab/cmd/aieval run --model qwen3.5-0.8b --task all` downloads the model (SHA
    checked) if needed, starts a private server, and runs every eval set.
  - It prints the scores and writes `results/<date>-<model>-<task>.{json,md}`.
- **Compare models:** `aieval compare current qwen3.5-0.8b hittable-0.8b` prints one table across
  tasks: validity, type accuracy, FIM exact match / compiles, JSON validity, latency, tokens/s, RSS
  (memory used).
  - It marks each gate as pass or fail.
- **Try it by hand:**
  - `aieval try commit` drafts a message for the staged changes in the current repo.
  - `aieval try fim <file>:<line>` shows the completion at that point.
  - `aieval try hit "<instruction>" --file x.hit` drafts a body.
- **Try it in the real app:** `HITTABLE_AI_GGUF=/path/to/candidate.gguf hittable` runs the app on a
  candidate model instead of the pinned one, to try it on everyday work before shipping.
  - It is read in `llmhost` (`Supervisor` model path) and shown in `hittable model status`.
- **Record it:** every `run` adds a line to `JOURNAL.md` (date, model, SHA, scores, gate). The status
  table in `README.md` is updated by hand when a phase finishes.
- **Tests for the tester:** `aieval` scoring functions get unit tests on fixed outputs, and a
  `run` against `TestLlamaServerStub` (the existing fake llama-server), so CI covers it without a
  model.

## Phase 1: eval sets first (`modellab/evalsets`, `modellab/cmd/aieval`)

The training is only worth shipping if these numbers say so.
- **Commits:**
  - Corpus: held-out commits from permissively licensed repos in CommitChronicle (it records a licence
    per row), replayed into temp repos so the existing `commitmsg.Collect` / `Pack` / `BuildRequest`
    produce exactly the user's prompt.
  - Metrics: `Validate` pass rate without `Repair`, type accuracy and scope match against the real
    commit, the grounding check from `draft.go`, and how often it falls back to the heuristic.
- **FIM:** held-out functions from permissively licensed Go/TS/Python/JSON files, with a random span
  masked out. Metrics: exact match on the first line, the share whose result still parses/compiles,
  and latency at the size the editor sends.
- **.hit help:**
  - Bodies: about 200 (instruction, method, URL, headers) → JSON body cases. Scored by valid JSON,
    matching the expected keys, and `<<KEY>>` templates kept.
  - Explanations: about 100 response cases, scored by an LLM judge against a rubric.
- **Baselines:** heuristic only, today's 3B model, and untuned Qwen3.5-0.8B.

## Phase 2: dataset and training (`modellab/finetune/`, `modellab/cmd/trainds`; never shipped)

- **Teacher.** An Apache-licensed open model, run once on a rented GPU, writes the labels: Qwen3-Coder-30B-A3B
  or Qwen3.5-27B. Using an open-weight teacher keeps the derived dataset's licence clean.
- **Commits (~30k):**
  - Real conventional messages from permissive CommitChronicle repos, kept only if they pass
    `Validate`.
  - Plus the teacher's rewrites of non-conventional messages, filtered through `Validate` and the
    grounding check.
  - A Go exporter (`go run ./modellab/cmd/trainds`) renders each one through `BuildRequest`, so
    training prompts are identical to inference.
- **FIM (~30k):** spans from permissively licensed code (The Stack v2 permissive subset, or this
  repo's own code), using Qwen's FIM token format. The task teaches short, single-line to few-line
  completions ending at a natural boundary.
- **.hit (~10k):**
  - Teacher-written request bodies for synthetic API specs.
  - Short response explanations.
  - Formatted exactly as `internal/reqassist` will prompt.
- **Training:**
  - Unsloth bf16 LoRA on all three tasks at once: r=16, 1–2 epochs, the model's chat template, thinking
    off, loss on the answer only.
  - An 0.8B model trains in well under an hour on one rented L4/A10. Estimated a few dollars,
    unverified.
  - Then `merge_and_unload` → `convert_hf_to_gguf.py` → `llama-quantize Q4_K_M` (also compare Q8_0).
- **Gate.** Each task must beat untuned 0.8B and the heuristic on its eval set, and commits must at
  least match today's 3B model. **A task that fails its gate is not exposed in the UI.** The heuristic
  commit draft and "bring your own endpoint" remain the fallback.

## Phase 3: ship the model (`internal/llmhost`, `internal/appconfig`, `cmd/hittable/model.go`)

- **`artifacts.go`.** Swap the model constants (file, pinned URL, size, SHA-256, RAM, context) for
  the fine-tuned GGUF. The table stays a single model. Bump `RuntimeTag` only if the pinned build
  can't load Qwen3.5. Research says `b11120` already does; re-verify.
- **Cleanup.** `installer.gc()` also removes model files and `runtime/<tag>` directories that are no
  longer pinned. `hittable model enable` on an upgraded machine frees the old 2.1 GB, and a model that
  is already present is re-hashed once.
- **Launch flags.** Change in `supervisor.go` `spawnArgs`: `--ctx-size` stays 8192 and `--parallel`
  stays 2, so FIM and chat requests share one server. Add `--cache-reuse 256` for FIM.
- **Config that works.**
  - Make the ignored keys take effect: `ai.model` → `Request.Model`, `maxPromptBytes`, `idleMinutes`,
    `temperature`.
  - Add `ai.completion` (on/off).
  - A user pointing `endpoint` at Ollama or LM Studio gets the same three features.
- **Thinking off.** Add `chat_template_kwargs:{"enable_thinking":false}` to `llm.Request` in
  `internal/llm/openai.go`.
- **Prompt changes in `commitmsg`:**
  - few-shot examples come from the repo's own recent subjects instead of the fixed httpcache example;
  - `DraftStream` re-asks once, like `Draft`;
  - `commitlint.config.*` / `.commitlintrc*` are read for `type-enum`, `scope-enum` and
    `header-max-length`, so the docs are finally true.

## Phase 4: features on the one model

- **Editor completion (`internal/llm` + `ui/components/texteditor`).**
  - **Request:** a new `/infill` route in `internal/llm`, sending `input_prefix`, `input_suffix`, and
    `input_extra` from nearby open buffers. It uses the existing `Priority` path (800 ms timeout,
    skips the queue), with `n_predict` 64.
  - **Trigger:** 300 ms after typing stops; any key cancels (the same supersede pattern as the
    palette).
  - **Display and keys:** grey ghost text at the cursor. `tab` accepts as one undo step, `alt+→`
    accepts a word, `esc` dismisses. An open completion popup or snippet keeps `tab`.
  - **Privacy:** never for files that match `commitmsg.IsSecret`, and off with `HITTABLE_AI=0` or
    `ai.completion=false`.
- **`.hit` help (new `internal/reqassist`).**
  - **`alt+i` in the Body tab:** a one-line instruction → a JSON body (`response_format: json_object`),
    inserted as one undo step. The context sent is method, URL template, Content-Type and the env
    *key names*. Values and Authorization/Cookie/token headers are never sent.
  - **`alt+e` in the response panel:** a short streamed explanation in a dismissible strip. Nothing is
    written to the `.hit` file.
  - **Tests:** `llm.Fake`, plus a secrets canary modelled on `commitmsg/security_test.go`.

## Order

Phase 0 (create `modellab/` with README, PLAN, JOURNAL, `models.json`, `aieval` and
`HITTABLE_AI_GGUF`) → 1 (evals, baselines recorded) → 2 (data + train + gate) → 3 (ship model, licence
fixed) → 4 (completion, `.hit` help; only the tasks that passed their gate).
Each phase gets its own commit and docs update:
- `content/docs/shellapp-ai.md`, `shellapp-cli.md`;
- `shellapp/README.md`;
- `shellapp/CLAUDE.md` changelog;
- the in-app help in `ui/screens/view.go`.

## Verification

- **Eval:** `go run ./modellab/cmd/aieval compare current qwen3.5-0.8b hittable-0.8b` produces a
  report per task for the baselines and the fine-tune, saved in `modellab/results/` and logged in
  `modellab/JOURNAL.md`. The ship decision is made from these numbers.
- **The tester itself:** unit tests for the scoring, plus an `aieval run` against the fake llama-server
  (`TestLlamaServerStub`).
- **Unit tests** (`/opt/homebrew/bin/go test ./...`):
  - `TestLlamaServerStub` also answers `/infill`;
  - installer tests cover gc of the old pins and re-hashing;
  - `llm` tests check that `model` and `chat_template_kwargs` are sent;
  - the `reqassist` secrets canary.
- **Real model** (`HITTABLE_AI_E2E=1`):
  - the existing `commitmsg` and `gitpanel` real-model tests on the new GGUF;
  - new: an infill test where a Go snippet compiles after completion;
  - new: a `.hit` body test that produces valid JSON with templates kept.
- **Real terminal (`ui/e2e`):** ghost text appears after a pause, `tab` accepts it, a key cancels it;
  `alt+i` inserts a body; TestLayoutFits passes with ghost text showing.
- **Manual:** `hittable model enable` on 8 GB and 16 GB machines. Record download size, RSS (`model
  status`), cold start and tokens/s, and update the docs with the measured numbers.
