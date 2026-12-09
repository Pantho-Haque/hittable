#!/usr/bin/env python3
"""STEP 5a · Fold the trained layer into the model's own weights (used by package.sh).

Training (STEP 4) leaves two pieces: the original weights, untouched, and a
thin trained layer beside them (runs/NAME/adapters.safetensors). To run the
model as one file, the layer is added into the weights it sits beside:

    weight = weight + scale x (layer_a x layer_b)

Every other number is copied from the original unchanged. Then it proves the
merged model scores a real example exactly as "original + layer" did.

Why not MLX's own `fuse` command: it saves weights in MLX's private layout,
and llama.cpp's converter then shifted some numbers a second time. The first
v1 file spoke gibberish because of it.

  .venv/bin/python packaging/merge.py hittable-0.8b-v2      -> runs/hittable-0.8b-v2/merged/
"""
import glob, json, os, shutil, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]

import mlx.core as mx


def merge(name, base="data/base-model"):
    out_dir = os.path.join("runs", name)
    dest = os.path.join(out_dir, "merged")
    cfg = json.load(open(os.path.join(out_dir, "adapter_config.json")))
    scale = cfg["lora_parameters"]["scale"]
    lora = mx.load(os.path.join(out_dir, "adapters.safetensors"))
    shards = sorted(glob.glob(os.path.join(base, "*.safetensors")))
    if os.path.exists(dest):
        shutil.rmtree(dest)
    shutil.copytree(base, dest, ignore=shutil.ignore_patterns("*.safetensors", ".cache"))
    done = 0
    for shard in shards:
        w = mx.load(shard)
        for k in [k for k in lora if k.endswith(".lora_a")]:
            hf = k[: -len(".lora_a")].replace("language_model.model.", "model.language_model.", 1) + ".weight"
            if hf not in w:
                continue
            a, b = lora[k].astype(mx.float32), lora[k[:-1] + "b"].astype(mx.float32)
            w[hf] = (w[hf].astype(mx.float32) + (scale * (a @ b)).T).astype(w[hf].dtype)
            done += 1
        mx.save_safetensors(os.path.join(dest, os.path.basename(shard)), w, metadata={"format": "pt"})
    want = sum(k.endswith(".lora_a") for k in lora)
    if done != want:
        sys.exit(f"merged {done} of {want} LoRA layers: an adapter key has no matching base weight")
    print(f"merged {done} LoRA layers into {dest}")
    return dest


def check(name, dest, base="data/base-model"):
    """The merged model must score real text as base + adapter does."""
    from mlx_lm import load
    from mlx_lm.tuner.trainer import default_loss

    ex = json.loads(open("data/examples-v1/commit.jsonl").readline())  # any real example will do

    def loss(model, tok):
        text = tok.apply_chat_template(ex["messages"], tokenize=False, enable_thinking=False)
        ids = tok.encode(text)[:600]
        model.eval()
        return default_loss(model, mx.array([ids]), mx.array([[0, len(ids) - 1]]))[0].item()

    with_adapter = loss(*load(base, adapter_path=os.path.join("runs", name)))
    merged = loss(*load(dest))
    plain = loss(*load(base))
    print(f"loss on a training example: base {plain:.4f} · base+adapter {with_adapter:.4f} · merged {merged:.4f}")
    if abs(with_adapter - merged) > 0.02:
        sys.exit("merged model does not match base + adapter")


if __name__ == "__main__":
    os.chdir(ROOT)
    name = sys.argv[1]
    check(name, merge(name))
