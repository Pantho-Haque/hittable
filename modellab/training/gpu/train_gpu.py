#!/usr/bin/env python3
"""Fine-tune Qwen3.5-0.8B on hittable's three jobs with one LoRA, then merge.

Every example is (prompt, answer); the loss covers the answer only.
  - chat examples (commit, body, explain): the prompt is the model's own chat
    template up to the assistant turn, thinking off — what llama-server builds
    with --jinja and enable_thinking=false; the answer ends with <|im_end|>.
  - fim examples: the prompt is already llama-server's /infill text (built by
    cmd/examples); the answer ends with <|endoftext|>.
  - agent examples: a whole `hittable agent` conversation with tool calls and
    results, rendered with the tools; every assistant turn is trained on.

  python training/gpu/train_gpu.py --data data/gpu/train --out runs/hittable-0.8b-gpu
"""
import argparse
import glob
import json
import os
import random

BASE = "Qwen/Qwen3.5-0.8B"
REVISION = "2fc06364715b967f1860aea9cf38778875588b17"  # Apache-2.0, pinned


def load(data_dir, mix, seed):
    by_task = {}
    for path in sorted(glob.glob(os.path.join(data_dir, "*.jsonl"))):
        with open(path) as f:
            for line in f:
                if line.strip():
                    ex = json.loads(line)
                    by_task.setdefault(ex["task"], []).append(ex)
    rng = random.Random(seed)
    out = []
    for task, rows in by_task.items():
        rng.shuffle(rows)
        weight = mix.get(task, 1.0)
        out += rows[: int(len(rows) * weight)] if weight <= 1 else rows * int(weight)
        print(f"{task}: {len(rows)} examples, weight {weight}")
    rng.shuffle(out)
    return out


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--data", default="data/gpu/train")
    ap.add_argument("--out", default="runs/hittable-0.8b-gpu")
    ap.add_argument("--base", default=BASE)
    ap.add_argument("--revision", default=REVISION)
    ap.add_argument("--epochs", type=float, default=2)
    ap.add_argument("--lr", type=float, default=2e-4)
    ap.add_argument("--rank", type=int, default=16)
    ap.add_argument("--max-len", type=int, default=4096)
    ap.add_argument("--batch", type=int, default=8)
    ap.add_argument("--accum", type=int, default=2)
    ap.add_argument("--mix", default="commit=1,fim=1,body=1,explain=1,agent=1", help="per-task weight: <1 subsamples, >1 repeats")
    ap.add_argument("--seed", type=int, default=3407)
    args = ap.parse_args()
    mix = {k: float(v) for k, v in (kv.split("=") for kv in args.mix.split(","))}

    import torch
    from datasets import Dataset
    from transformers import DataCollatorForSeq2Seq, Trainer, TrainingArguments

    # Qwen3.5 checkpoints carry a vision tower; FastModel loads them as they
    # are and trains the text layers. Older Unsloth: FastLanguageModel.
    try:
        from unsloth import FastModel as Loader
    except ImportError:
        from unsloth import FastLanguageModel as Loader
    model, tok = Loader.from_pretrained(
        args.base, revision=args.revision, max_seq_length=args.max_len,
        dtype=torch.bfloat16, load_in_4bit=False,  # Unsloth advises bf16 LoRA, not QLoRA, for Qwen3.5
    )
    tok = getattr(tok, "tokenizer", tok)  # a processor wraps the tokenizer
    model = Loader.get_peft_model(
        model, r=args.rank, lora_alpha=2 * args.rank, lora_dropout=0,
        target_modules=["q_proj", "k_proj", "v_proj", "o_proj", "gate_proj", "up_proj", "down_proj"],
        use_gradient_checkpointing="unsloth", random_state=args.seed,
    )

    eot = "<|endoftext|>"

    def chat_messages(msgs):
        """The trajectory as the chat template wants it: tool-call arguments as objects."""
        out = []
        for m in msgs:
            m = {k: v for k, v in m.items() if v not in (None, "", [])} | {"role": m["role"], "content": m.get("content", "")}
            for c in m.get("tool_calls", []):
                try:
                    c["function"]["arguments"] = json.loads(c["function"]["arguments"])
                except (ValueError, TypeError):
                    pass
            out.append(m)
        return out

    def encode_agent(ex):
        msgs, tools = chat_messages(ex["messages"]), ex.get("tools")
        render = lambda ms, gen: tok.apply_chat_template(ms, tools=tools, tokenize=False, add_generation_prompt=gen, enable_thinking=False)
        ids = tok(render(msgs, False), add_special_tokens=False)["input_ids"]
        if len(ids) > args.max_len:
            return None  # a trajectory cut in half teaches the wrong ending
        labels = [-100] * len(ids)
        for k, m in enumerate(msgs):
            if m["role"] != "assistant":
                continue
            start = len(tok(render(msgs[:k], True), add_special_tokens=False)["input_ids"])
            end = len(tok(render(msgs[: k + 1], False), add_special_tokens=False)["input_ids"])
            labels[start:end] = ids[start:end]
        return {"input_ids": ids, "attention_mask": [1] * len(ids), "labels": labels}

    def encode(ex):
        if ex["task"] == "agent":
            return encode_agent(ex)
        if ex["task"] == "fim":
            prompt, answer = ex["prompt"], ex["completion"] + eot
        else:
            msgs = ex["messages"]
            prompt = tok.apply_chat_template(msgs[:-1], tokenize=False, add_generation_prompt=True, enable_thinking=False)
            answer = msgs[-1]["content"] + "<|im_end|>\n"
        p = tok(prompt, add_special_tokens=False)["input_ids"]
        a = tok(answer, add_special_tokens=False)["input_ids"]
        if len(a) >= args.max_len // 2:
            return None
        p = p[-(args.max_len - len(a)):]  # keep the end of a long prompt, like the server
        return {"input_ids": p + a, "attention_mask": [1] * (len(p) + len(a)), "labels": [-100] * len(p) + a}

    rows = [r for r in (encode(ex) for ex in load(args.data, mix, args.seed)) if r]
    split = max(50, len(rows) // 50)
    train, held = Dataset.from_list(rows[split:]), Dataset.from_list(rows[:split])
    print(f"{len(train)} train, {len(held)} held out")

    trainer = Trainer(
        model=model,
        train_dataset=train,
        eval_dataset=held,
        data_collator=DataCollatorForSeq2Seq(tok, padding=True, label_pad_token_id=-100),
        args=TrainingArguments(
            output_dir=os.path.join(args.out, "checkpoints"),
            per_device_train_batch_size=args.batch, gradient_accumulation_steps=args.accum,
            num_train_epochs=args.epochs, learning_rate=args.lr, lr_scheduler_type="cosine", warmup_ratio=0.03,
            weight_decay=0.01, bf16=True, logging_steps=20, eval_strategy="steps", eval_steps=200,
            save_steps=400, save_total_limit=2, report_to="none", seed=args.seed,
        ),
    )
    trainer.train()

    model.save_pretrained(os.path.join(args.out, "lora"))
    tok.save_pretrained(os.path.join(args.out, "lora"))
    # One file at the end, no adapter at runtime: merge into the base.
    model.save_pretrained_merged(os.path.join(args.out, "merged"), tok, save_method="merged_16bit")
    print(f"merged model in {os.path.join(args.out, 'merged')} — next: ./export.sh")


if __name__ == "__main__":
    main()
