---
license: apache-2.0
base_model: Qwen/Qwen3.5-0.8B
library_name: gguf
pipeline_tag: text-generation
tags:
  - gguf
  - llama.cpp
  - code
  - commit-messages
  - fill-in-the-middle
---

# hittable-0.8b (GGUF)

The local model behind [hittable](https://github.com/Pantho-Haque/hittable)'s terminal app:
**Qwen3.5-0.8B** fine-tuned with one LoRA, then merged, on the app's three jobs.

1. **Commit messages** from a summary of the staged changes, in the repository's conventional-commit style.
2. **Inline code completion**: fill-in-the-middle through llama.cpp's `/infill`.
3. **`.hit` help**: a JSON request body from one line, and a short explanation of an HTTP response.

| file | quant | size | sha256 |
|---|---|---|---|
| `hittable-0.8b-q4_k_m.gguf` | Q4_K_M | {{Q4_BYTES}} | `{{Q4_SHA}}` |
{{Q8_ROW}}

## Use

```sh
hittable model enable                     # downloads this file, pinned by commit and SHA-256
hittable model test                       # each job once
llama-server -m hittable-0.8b-q4_k_m.gguf --jinja -c 8192   # or any llama.cpp build
```

Send `chat_template_kwargs: {"enable_thinking": false}` with chat requests; the app always does.

## Training

- **Base:** Qwen/Qwen3.5-0.8B @ `2fc06364` (Apache-2.0). bf16 LoRA, r=16, merged into the base weights.
- **Commit data:** CommitChronicle's train split, using only repositories under permissive licences (MIT, Apache, BSD, …).
- **Commit labels:** first drafted by the base model itself (v1), then reviewed and corrected by Claude (Anthropic) for v2. Every label was kept only when the app's own validator accepted it as written.
- **`.hit` data (request bodies, response explanations):** written by Claude (Anthropic) at the project owner's request. 55 of the tasks were invented by Qwen3.5-4B (Apache-2.0). Every example passed the app's own checks, and any example close to an evaluation case was removed.
- **Fill-in-the-middle data:** permissively licensed repositories, listed in `fim_sources.lock`.
- **Evaluation:** on held-out sets with the app's own prompts (`shellapp/modellab`). See below.

## Evaluation

{{EVAL}}

## Licence

Apache-2.0, as the base model. Code and commits came only from permissively licensed sources;
CommitBench (CC BY-NC) was not used. Part of the training text was written by Claude, as listed
above; the evaluation sets were also written by Claude and were never used for training.
