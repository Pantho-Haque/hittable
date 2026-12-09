# Glossary

Every word used in this folder, in plain terms, in the order you meet them.

## The model

**Model.** A very large list of numbers that turns text in into text out. It predicts the next word, then the next,
until the answer is complete. Ours has about 750 million numbers.

**Weights / parameters.** Those numbers. "0.8B" means about 0.8 billion of them.

**Token.** The unit a model reads and writes: a word, part of a word, or a symbol. "128 tokens" is about 90 words.

**Base model.** A model as its makers released it, before we taught it anything. Ours is **Qwen3.5-0.8B** by Alibaba's
Qwen team, licence Apache-2.0 (free, also for commercial use).

**Version.** A base model after we taught it: `hittable-0.8b-v1`, `-v2`. Each is kept; none is overwritten.

**GGUF (`.gguf`).** One file holding a whole model, in the format llama.cpp runs. What the app would download.

**Quantise / compress (4-bit, 8-bit).** Store each number with fewer bits. 4-bit (`q4_k_m`) makes the file about a
quarter of its training size (505 MB) and costs a little accuracy; 8-bit (`q8_0`) is bigger (810 MB) and closer to the
original.

**llama.cpp / llama-server.** The open-source program that runs a `.gguf` file on a laptop's CPU and GPU, and answers
over HTTP. It lives in `runtime/`.

**Context (16k).** How much text the model can look at once, in tokens.

**Inference.** Running a model to get an answer (as opposed to training it).

## Exams

**Exam / eval set.** Test cases with what a right answer must contain. They live in `exams/` and are never shown to
the model during training.

**Score names.**
- *as written*: the app's own checks accept the commit message without fixing it.
- *falls back*: the message was unusable, so the app used its plain draft instead. Lower is better.
- *subject F1*: how much the subject's wording overlaps the developer's real subject (0 to 1).
- *first line right / exact*: the completion matches what the author actually wrote (first line / all of it).
- *edit similarity*: how close the completion is to the real code, 0 to 1, even when not exact.
- *still parses*: the file is still valid code after the completion.
- *valid JSON / finished*: the body is JSON; *finished* means it was not cut off and rescued.
- *right keys / placeholders kept*: the body has the fields that were asked for, and keeps `<<KEY>>` values.
- *mentions*: the explanation names the facts that matter for that response.

**Gate.** The bar a job must clear before the app may use it: beat the base model and the plain heuristic draft.

**Noise.** Scores move a few points between runs by chance. With 200 cases, ±6 points is not a real difference.

## Teaching examples

**Training example / pair.** One question with its right answer, in exactly the form the app will ask it.

**Label.** The right-answer half of an example.

**Teacher.** Whoever writes the labels. Here: real code (for completion), Claude (for `.hit` jobs and commit
reviews in v2), or an open model such as Qwen3.5-4B (`teaching/teach_with_open_model.sh`).

**FIM (fill in the middle).** Code completion examples: the code before and after a gap, and what was in the gap.

**Self-distillation.** The model writes labels for itself and checks keep the good ones. v1's commit labels were made
this way, and most turned out wrong in ways the checks could not see.

**Overlap check.** Removing any example too similar to an exam case, so the exam stays fair.

## Training

**Fine-tuning.** Continuing to train an existing model on a narrow set of examples so it gets good at specific jobs.

**LoRA (the "thin layer").** Instead of changing all 750 million numbers, add a small extra layer (about 11 million
numbers, 1.4%) next to them and train only that. Cheap enough for a laptop. Saved as `adapters.safetensors`.

**MLX.** Apple's library for running and training models on a Mac's GPU. `training/train.py` uses it.

**Loss.** How wrong the model's guess at the right answer was. It falls as the model learns.

**Held-out examples.** A few examples set aside and never trained on, checked now and then. If their loss stops
falling while training loss keeps falling, the model is memorising rather than learning (**overfitting**).

**Step / nudge / epoch.** A step is one example; a nudge (an "update") adjusts the layer after a few steps
(here 4); an epoch is one pass through all examples.

**Learning rate.** How big each nudge is. Too big jumps around, too small learns slowly.

**Checkpoint.** A copy of the layer saved partway through training (here at 25, 50, 75 and 100%).

**Resume (`--from`).** Start a new version from an earlier version's layer instead of from scratch.

**Memory fix (`training/memory_fix.py`).** Our change that does one part of the training maths in chunks, so a
16 GB Mac doesn't run out of memory. Same maths, checked against the original.

## Packaging

**Merge.** Add the trained layer into the original numbers, so the model is one piece again.

**Convert.** Write the merged model as a `.gguf` file.

**Model card.** The description published with the model: what it does, how it was made, its scores, its licence.

**Publish / pin.** Upload a version to Hugging Face (a public model host) and record the exact file's checksum, so
every download is provably the same file.

**SHA-256 / checksum.** A fingerprint of a file. If one byte changes, the fingerprint changes.
