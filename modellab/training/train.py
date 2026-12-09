#!/usr/bin/env python3
"""STEP 4 · Let the model practise on the teaching examples (on a Mac, with MLX).

What happens, in plain words:
  1. Load the base model (data/base-model). Its own weights are frozen.
  2. Add a thin extra layer beside its weights (a "LoRA", about 1.4% of the model's
     size). Only this layer learns, which is why it fits on a laptop.
  3. Show it every example: the question, then the right answer. It guesses the
     answer word by word, measures how far off it was (the "loss"), and nudges
     the layer to do better. Only the answer part is graded, never the question.
  4. Every so often, check a few held-out examples it never trains on, to see
     whether it is really learning or only memorising.
  5. Save the layer to runs/NAME/adapters.safetensors, plus 4 checkpoints on the way.

Then STEP 5 (./lab package NAME) turns it into a model file the app can run.

  ./lab train hittable-0.8b-v1 --data data/examples-v1
  ./lab train hittable-0.8b-v2 --data data/examples-v2 --from hittable-0.8b-v1 --lr 5e-5 \\
      --mix commit=2,fim=0.2,body=2,explain=2

--mix weights each job: 2 repeats its examples twice, 0.2 uses a fifth of them.
Every version gets a new NAME; an existing one is never overwritten.
"""
import argparse
import glob
import json
import math
import os
import random
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]


def load_examples(data_dir, mix, seed):
    """Read every .jsonl in data_dir and apply --mix per job (commit, fim, body, explain)."""
    by_job = {}
    for path in sorted(glob.glob(os.path.join(data_dir, "*.jsonl"))):
        with open(path) as f:
            for line in f:
                line = line.strip()
                if line and not line.startswith("//"):
                    ex = json.loads(line)
                    by_job.setdefault(ex["task"], []).append(ex)
    rng = random.Random(seed)
    out = []
    for job, rows in sorted(by_job.items()):
        rng.shuffle(rows)
        w = mix.get(job, 1.0)
        take = rows[: int(len(rows) * w)] if w <= 1 else rows * int(w)
        out += take
        print(f"  {job:8s} {len(rows):6d} examples, using {len(take)}")
    rng.shuffle(out)
    return out


def main():
    ap = argparse.ArgumentParser(description="Train one version of the model on the Mac.")
    ap.add_argument("--name", required=True, help="the new version, e.g. hittable-0.8b-v3 (never the base, never an existing one)")
    ap.add_argument("--data", required=True, help="folder of teaching examples, e.g. data/examples-v2")
    ap.add_argument("--from", dest="start", help="continue from an earlier version's layer, e.g. hittable-0.8b-v2")
    ap.add_argument("--base", default="data/base-model", help="the original Qwen3.5-0.8B weights (./lab setup downloads them)")
    ap.add_argument("--epochs", type=float, default=1.0, help="how many times to go through all examples")
    ap.add_argument("--batch", type=int, default=1, help="examples per step; 1 fits 16 GB")
    ap.add_argument("--accum", type=int, default=4, help="steps added up before each nudge (batch x accum = examples per nudge)")
    ap.add_argument("--lr", type=float, default=1e-4, help="learning rate: how big each nudge is")
    ap.add_argument("--rank", type=int, default=16, help="size of the extra layer")
    ap.add_argument("--max-len", type=int, default=2048, help="longer examples are skipped (peak memory ~7.9 GB at 2048)")
    ap.add_argument("--mix", default="commit=1,fim=1,body=1,explain=1,agent=1")
    ap.add_argument("--seed", type=int, default=3407)
    args = ap.parse_args()
    os.chdir(ROOT)

    out = Path("runs") / args.name
    if (out / "adapters.safetensors").exists() or (out / "merged").exists():
        sys.exit(f"{out} already exists: pick a new --name (versions are never overwritten)")
    resume = None
    if args.start:
        resume = Path("runs") / args.start / "adapters.safetensors"
        if not resume.exists():
            sys.exit(f"no trained layer at {resume}")
    out.mkdir(parents=True, exist_ok=True)
    mix = {k: float(v) for k, v in (kv.split("=") for kv in args.mix.split(","))}

    import mlx.optimizers as optim
    from mlx_lm import load
    from mlx_lm.tuner.trainer import TrainingArgs, train
    from mlx_lm.tuner.utils import linear_to_lora_layers, print_trainable_parameters

    sys.path.insert(0, str(ROOT / "training"))
    import memory_fix
    memory_fix.patch()  # without it, one long example needs tens of GB; see memory_fix.py

    model, tok = load(args.base)
    end_of_text, end_of_turn = "<|endoftext|>", "<|im_end|>\n"

    def encode(ex):
        """One example -> (tokens, how many belong to the question). Only the rest is graded."""
        if ex["task"] == "fim":  # code completion: already in llama.cpp's /infill format
            question, answer = ex["prompt"], ex["completion"] + end_of_text
        elif ex["task"] == "agent":
            return None  # multi-turn tool use: training/gpu/train_gpu.py handles these
        else:  # chat jobs: commit, body, explain, in the model's own chat format, thinking off
            msgs = ex["messages"]
            question = tok.apply_chat_template(msgs[:-1], tokenize=False, add_generation_prompt=True, enable_thinking=False)
            answer = msgs[-1]["content"] + end_of_turn
        q = tok.encode(question, add_special_tokens=False)
        a = tok.encode(answer, add_special_tokens=False)
        if len(q) + len(a) > args.max_len:
            return None  # cutting would drop the instructions or the completion markers
        return (q + a, len(q))

    print("examples:")
    exs = load_examples(args.data, mix, args.seed)
    rows = [r for r in (encode(e) for e in exs) if r]
    print(f"  {len(exs) - len(rows)} skipped: longer than {args.max_len} tokens, or agent")
    hold = max(32, len(rows) // 50)
    held_out, trn = rows[:hold], rows[hold:]
    steps = max(1, math.ceil(len(trn) * args.epochs / args.batch))
    nudges = max(1, steps // args.accum)
    print(f"  {len(trn)} to practise on, {len(held_out)} held out · {steps} steps, {nudges} nudges")

    model.freeze()
    lora = {"rank": args.rank, "scale": 2.0, "dropout": 0.0}
    num_layers = len(model.layers)
    linear_to_lora_layers(model, num_layers, lora)
    if resume:
        model.load_weights(str(resume), strict=False)
        print(f"  continuing from {resume}")
    print_trainable_parameters(model)
    (out / "adapter_config.json").write_text(json.dumps(
        {"fine_tune_type": "lora", "num_layers": num_layers, "lora_parameters": lora,
         "base": args.base, "base_revision": "2fc06364715b967f1860aea9cf38778875588b17",
         "data": args.data, "mix": mix, "epochs": args.epochs, "lr": args.lr,
         "batch": args.batch, "accum": args.accum, "resume": str(resume) if resume else None}, indent=2))

    warm = max(1, nudges // 30)  # start gently, then slow down towards the end (cosine)
    schedule = optim.join_schedules([optim.linear_schedule(1e-7, args.lr, warm),
                                     optim.cosine_decay(args.lr, nudges - warm, args.lr / 10)], [warm])
    train(
        model=model,
        optimizer=optim.AdamW(learning_rate=schedule, weight_decay=0.01),
        train_dataset=trn,
        val_dataset=held_out,
        args=TrainingArgs(batch_size=args.batch, iters=steps, val_batches=-1, steps_per_report=50,
                          grad_accumulation_steps=args.accum, steps_per_eval=max(50, steps // 6),
                          steps_per_save=max(100, steps // 4), max_seq_length=args.max_len,
                          adapter_file=str(out / "adapters.safetensors"), grad_checkpoint=True),
    )
    print(f"trained layer in {out}. next: ./lab package {args.name}")


if __name__ == "__main__":
    main()
