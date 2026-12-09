# Plan: upgrade hittable's local model, add code completion + .hit help, fine-tune a commit LoRA

## Context

The shell app downloads one local model, **Qwen2.5-Coder-3B-Instruct Q4_K_M** (2.10 GB, pinned in
`shellapp/internal/llmhost/artifacts.go`), runs it with llama.cpp `b11120`, and uses it for exactly one
thing: drafting commit messages in the Git panel (`internal/commitmsg` → chat route, GBNF-constrained,
validated and repaired, heuristic fallback).

Why change it:
- **Licence.** The 3B Coder is the only Qwen2.5-Coder size under the *Qwen Research* licence (no
  commercial use). Its 1.5B and 7B siblings are Apache-2.0. Auto-downloading it for users is a risk on
  its own, whatever the quality.
- **Newer small models.** Apache-licensed small models released since then score far higher on code
  (live research on 2026-11-04: Qwen3.5-4B, Granite 4.1-3B, Gemma 4 E2B/E4B). Every figure below must be
  re-checked against the Hugging Face API when pinning.
- **Scope you asked for:**
  - better commit messages;
  - editor code completion (fill-in-the-middle);
  - help writing and understanding `.hit` requests;
  - a fine-tuned LoRA for commit messages, planned now.

Problems found in today's code that this plan fixes along the way:
- `ai.model`, `maxPromptBytes`, `idleMinutes` and `temperature` in the config are ignored.
- The docs say messages are validated against `commitlint.config.js`; the rules are actually hard-coded.
- The `Priority` / editor-completion path in `internal/llm` is described but never used.
- Old runtimes and GGUFs are never cleaned up when the pins change.
- There is no eval harness for message quality.

## Target model set (all Apache-2.0, no research licence)

| Role | Model | Download | Notes |
|---|---|---|---|
| Chat (commits, .hit help), default | **Qwen3.5-4B** Q4_K_M | ~2.74 GB | Hybrid attention, so the KV cache is small (~0.27 GB at 8k). Thinking off per request: `chat_template_kwargs:{"enable_thinking":false}`. Works on b11120. No first-party GGUF: pin an unsloth commit, or convert it ourselves and host the file. |
| Chat, low-RAM (<8 GB) | **Qwen3.5-2B** Q4_K_M | ~1.28 GB | Chosen automatically by `Preview` when RAM is low. |
| Chat fallback | Granite 4.1-3B Q4_K_M | 2.10 GB | Official IBM GGUF and no thinking mode. Used only if the Qwen3.5 eval or LoRA path fails. |
| Code completion (FIM) | **Qwen2.5-Coder-1.5B base** Q4_K_M | ~1.12 GB | The reference FIM model for llama.cpp (`/infill`, llama.vscode). Opt-in, a separate download. |
| Commit adapter | LoRA GGUF on Qwen3.5-4B | tens of MB | Phase 5. Applied per request, to commit drafts only. |

## Phase 0: model registry, upgrades, honest config (`internal/llmhost`, `internal/appconfig`, `ui/screens/ai.go`)

- **Registry.** Turn the single-model constants in `artifacts.go` into a small table keyed by role
  (`chat`, `chat-small`, `fim`, `commit-lora`). Each entry keeps the same fields as today: file, HF URL
  pinned to a commit, size, SHA-256, RAM, context. The runtime table stays as it is.
  `TestArtifactTableIsWellFormed` covers every entry.
- **Clean up on a bump.** `installer.gc()` also removes `runtime/<tag>/` directories and `models/*.gguf`
  files that are no longer in the table. The first start after an upgrade re-hashes any model that is
  already present; today it checks size only.
- **Runtime.** Bump `RuntimeTag` to the newest stable release that loads Qwen3.5 LoRA adapters (a
  `v0.8.x` stable tag; confirm it includes the Qwen3.5 LoRA support behind fix #28324). Re-pin all six
  platform assets with their SHA-256.
- **Config that works.**
  - `ai.model` / `HITTABLE_AI_MODEL` is sent as `Request.Model`. This matters for a user's own
    Ollama or LM Studio endpoint.
  - `maxPromptBytes` sets the `Pack` budget, `idleMinutes` sets `idleTimeout`, and `temperature` sets
    the draft temperature.
  - The endpoint path already exists (`appconfig.Endpoint` → `llm.New`). Document it as
    "bring your own model".
- **Commands.**
  - `hittable model enable` installs `chat`, or `chat-small` on machines under 8 GB of RAM.
  - `hittable model enable --completion` adds the `fim` model.
  - `status` lists each role.
  - Existing users see one prompt: "a newer model is available (licence + quality), upgrade? frees 2.1 GB".
- Reuse: `llmhost.DownloadVerified`, `install.go` staging/rename, `Preview`, `SmokeTest`, and
  `supervisor.go` lifecycle (adopt, share, idle, restart budget).

## Phase 1: commit-message eval harness (needed before and after the LoRA)

- New `internal/commitmsg/eval/`, plus `go run ./cmd/commiteval`, used by maintainers and not shipped
  as a user command.
  - **Corpus:** held-out commits from permissively licensed repos in CommitChronicle, using its
    per-row licence field. Each one is replayed into a temp git repo, so `Collect`, `Pack` and
    `BuildRequest` produce exactly the prompt users get. Also run on this repo's own history.
  - **Metrics:**
    - the share that passes `Validate` without `Repair`;
    - type accuracy and scope match against the real commit;
    - the grounding pass rate (the existing grounding check in `draft.go`);
    - how often it falls back to the heuristic;
    - latency and tokens/s;
    - optional: an LLM-judge score against the human message.
  - **Output:** a JSON report plus a markdown table, kept in `internal/commitmsg/eval/results/`.
- **Baselines:**
  1. heuristic draft only;
  2. the current Qwen2.5-Coder-3B;
  3. Qwen3.5-4B / 2B with the current prompt;
  4. the same with the prompt improvements from phase 2.

## Phase 2: chat model upgrade and prompt improvements (`internal/commitmsg`, `internal/llm`)

- **Thinking off.** Add `ChatTemplateKwargs` to `llm.Request` (`internal/llm/openai.go`) and set
  `enable_thinking:false` on every chat request.
- **Few-shot from the repo.** `Collect` already samples 200 subjects for `Convention` and scopes. Put
  3–5 recent conventional subjects from the repo into the prompt as examples, in place of the fixed
  httpcache example, so the wording and scopes follow the project.
- **Re-ask while streaming.** Give `DraftStream` the same single re-ask at temperature 0 that `Draft`
  already does.
- **Real commitlint rules.** Read `commitlint.config.{js,cjs,mjs,json}` / `.commitlintrc*` for
  `type-enum`, `scope-enum` and `header-max-length`, using a JSON/regex subset. If parsing fails, fall
  back to `DefaultRules()`. The docs then become true.
- Raise `ModelRAMBytes` to the measured value (about 3.6 GB for 4B at 8k). Re-measure the speed the
  docs quote.
- **Gate:** ship only if phase 1 shows Qwen3.5-4B at least matching the old model on validity and
  grounding, and beating it on type accuracy.

## Phase 3: editor code completion (FIM)

- **Second server.** A second `Supervisor` instance for the `fim` role: its own run file and lock, and
  flags `--ctx-size 4096 --cache-reuse 256 -np 1`. The existing adopt/share/idle code is reused by
  adding a role parameter to the run-file names in `supervisor.go`.
  - llama-server's router mode is the alternative. Leave it until the two-process memory cost is a
    proven problem.
- **Infill route in `internal/llm`.** Requests to `/infill` with `input_prefix`, `input_suffix`,
  `input_extra` (up to 3 neighbouring open buffers) and `n_predict` 64. Use the existing `Priority`
  path (800 ms timeout, skips the queue), streaming off, and stop at a blank line.
- **Editor UI (`ui/components/texteditor`).**
  - **Trigger:** 300 ms after typing stops, in insert position, outside the find bar and prompts.
    Cancel when the next key arrives (use the generation counter, the same way palette searches
    supersede stale results).
  - **Display:** grey ghost text after the cursor on the current row; extra lines are shown dimmed
    below.
  - **Accept and dismiss:** `tab` accepts (one undo step), `alt+→` accepts one word, `esc` dismisses.
    Precedence: an open completion popup or snippet keeps `tab`; ghost text is only drawn when the
    popup is closed.
  - **Scope:** every editor instance, including the `.hit` body/params/headers tabs and Git
    edit-in-preview. `HITTABLE_AI=0` turns it off, as does the config key `ai.completion=false`.
  - **Privacy:** files that match `commitmsg.IsSecret` are never sent. Requests only ever go to
    localhost or the configured endpoint.
- Reuse the editor's popup compositor, `ext.go` (ghost text is a sibling of the extension
  completions), and the debounce pattern from the find palette.

## Phase 4: help in `.hit` files (chat model, no extra download)

- **Generate a body** (`alt+i` in the Body tab): a one-line prompt such as "create a user with an
  address". The model returns JSON constrained by `response_format: json_object`; the body type sets
  the shape. It is inserted as one undo step.
  - **Context sent:** method, URL template, Content-Type, and the key names in `env.json`. Values are
    never sent, `<<KEY>>` templates are kept as written, and Authorization / Cookie / `*token*`
    headers are redacted.
- **Explain a response** (`alt+e` in the response panel): status, the important headers, and the first
  4 KB of the body go to the chat model. It streams a short explanation (likely cause for a 4xx/5xx, a
  shape summary for a 2xx) into a dismissible strip under the response. Nothing is written to the
  `.hit` file.
- Put both prompts in a new `internal/reqassist` package, with tests that use `llm.Fake` and a
  secrets canary like `commitmsg/security_test.go`.

## Phase 5: commit-message LoRA (planned now, ships only if it beats phase 2)

- **Dataset** (`shellapp/tools/finetune/`, maintainer-only, never shipped):
  1. CommitChronicle rows whose repo licence is permissive (MIT, Apache, BSD), with conventional
     subjects kept only if they pass `Validate`.
  2. For non-conventional repos, optional distilled targets: a larger model rewrites the human message
     into conventional form, then the result is filtered through `Validate` and the grounding check.
  3. A Go exporter (`go run ./tools/commitds`) turns each commit into the *exact* chat messages
     `BuildRequest` produces, so the training prompts match inference.
  4. Split by repository into train, val and test; test is the phase 1 eval set. Aim for about
     20–60k examples.
  5. CommitBench is CC BY-NC, so it is excluded.
- **Training.**
  - Unsloth bf16 LoRA (not QLoRA, which Unsloth advises against for Qwen3.5) on Qwen3.5-4B.
  - Settings: r=16, alpha=32, 1–2 epochs, the model's own chat template, thinking off, loss on the
    assistant turn only.
  - Hardware: one rented L4, A10 or A100, about 1–3 hours. The cost is estimated at under $20 and
    still needs confirming.
  - Optional second pass: DPO, with validator-rejected generations as "rejected" samples.
- **Export.** `convert_lora_to_gguf.py` from a llama.cpp checkout that includes the Qwen3.5 LoRA fix →
  `hittable-commit-lora.gguf`. Pin it as the `commit-lora` artifact (SHA-256, size) and host it in a
  project-owned HF repo with a model card, the Apache-2.0 licence, and the dataset licence notes.
- **Serving.** Start the chat server with `--lora <adapter> --lora-init-without-apply`. Commit drafts
  send `"lora":[{"id":0,"scale":1}]` per request; `.hit` help sends none, so the base model stays
  general. Add a `Lora` field to `llm.Request`.
- **Gate.** On the held-out test set it must beat phase 2 on type accuracy and validity without
  `Repair`, with no regression in grounding or fallback rate. Otherwise the adapter is not shipped and
  the results are recorded.

## Order and checkpoints

0 → 1 → 2 (the licence fix ships here) → 3 and 4 (independent of each other) → 5.
Each phase gets its own commit and docs update:
- `content/docs/shellapp-ai.md` and `shellapp-cli.md`;
- `shellapp/README.md`;
- a `shellapp/CLAUDE.md` changelog entry;
- the in-app help (`ui/screens/view.go`).

## Verification

- **Unit and integration tests:**
  - `/opt/homebrew/bin/go test ./...`;
  - `TestLlamaServerStub` extended to answer `/infill` and `/lora-adapters`;
  - the installer tests cover gc of stale pins and re-hashing a model that is already present;
  - `llm` tests check that `chat_template_kwargs`, `lora` and `model` are sent;
  - the `reqassist` secrets canary.
- **Real model** (`HITTABLE_AI_E2E=1`): the existing `commitmsg` and `gitpanel` real-model tests on the
  new model, plus new ones:
  - an infill test where a Go snippet completes something that compiles;
  - a body test that generates valid JSON for a `.hit` file;
  - an explanation test for a 404 response.
- **Eval:** `go run ./cmd/commiteval` reports for baselines 1–4 and for the LoRA, kept in the repo; the
  phase 2 and 5 gates are decided from these numbers.
- **Real terminal (`ui/e2e`, vt10x harness):**
  - ghost text appears after a pause, `tab` accepts it, a key press cancels it;
  - `alt+i` inserts a body;
  - with a fake infill server, no frame overflows (TestLayoutFits).
- **Manual:** run `hittable model enable` on an 8 GB machine (picks 2B) and a 16 GB one (picks 4B),
  then `model enable --completion`. Use `model status` and `ps` to confirm that two servers share
  memory and stop on idle. Check that cold start and tokens/s match what the docs say.
