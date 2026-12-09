#!/usr/bin/env python3
"""STEP 3 · Build v2's teaching examples in data/examples-v2/ (v1's stay as they were).

Inputs, all in teaching/claude-written/ (Claude acted as teacher at the owner's request):
  hit-examples-*.jsonl     .hit tasks with the right answer: a request body, or an explanation
  commit-reviews-*.jsonl   every v1 commit example, kept, fixed or dropped after review

What it does:
  1. .hit: drops any example too close to an exam question (exams/body, exams/explain),
     then builds the app's exact prompt for each one (`examples hit-prompts`) and keeps
     only answers the app's own checks accept (`examples hit-accept`).
  2. commits: rebuilds each commit's prompt from the real change and keeps the reviewed
     message only if the app's commit checks accept it (`examples commit-accept`).
  3. code completion: copies v1's examples unchanged (they are real code).

  ./lab examples v2
"""
import glob, json, os, re, shutil, subprocess, sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
SRC = sys.argv[1] if len(sys.argv) > 1 else "teaching/claude-written"
WORK = "data/work"
OUT = "data/examples-v2"
GO = "/opt/homebrew/bin/go" if os.path.exists("/opt/homebrew/bin/go") else "go"


def rows(path):
    return [json.loads(l) for l in open(path) if l.strip() and not l.startswith("//")]


def write(path, rs):
    with open(path, "w") as f:
        for r in rs:
            f.write(json.dumps(r, ensure_ascii=False) + "\n")


def examples_tool(*args):
    subprocess.run([GO, "run", "./cmd/examples", *args], check=True, env={**os.environ, "MODELLAB_DIR": str(ROOT)})


def words(s):
    return set(re.findall(r"[a-z0-9]+", (s or "").lower()))


def close(a, b):
    """Too similar: 60% or more of the words are shared."""
    a, b = words(a), words(b)
    return bool(a and b) and len(a & b) / len(a | b) >= 0.6


os.makedirs(OUT, exist_ok=True)
os.makedirs(WORK, exist_ok=True)

# 1. .hit examples, checked against the exams
exam_bodies = [c["instruction"] for f in glob.glob("exams/body/*.jsonl") for c in rows(f)]
exam_explains = [(c.get("status"), c.get("body", "")) for f in glob.glob("exams/explain/*.jsonl") for c in rows(f)]
tasks, labels, near, echo = [], [], 0, 0
for f in sorted(glob.glob(os.path.join(SRC, "hit-examples-*.jsonl"))):
    for r in rows(f):
        t = dict(r["task"])
        if t["kind"] == "body" and t.get("instruction", "").lstrip().startswith(("{", "[")):
            echo += 1; continue  # a body pasted in as the instruction teaches only copying
        if t["kind"] == "body" and any(close(t.get("instruction"), e) for e in exam_bodies):
            near += 1; continue
        if t["kind"] == "explain" and any(s == t.get("status") and b and close(b, t.get("body")) for s, b in exam_explains):
            near += 1; continue
        t["id"] = f"cl-hit-{len(tasks):05d}"
        tasks.append(t)
        labels.append({"id": t["id"], "text": r["answer"]})
print(f".hit: {len(tasks)} examples ({near} too close to an exam question, {echo} pasted-JSON tasks left out)")
write(f"{WORK}/hit_claude_tasks.jsonl", tasks)
write(f"{WORK}/hit_claude_labels.jsonl", labels)
examples_tool("hit-prompts", "--tasks", f"{WORK}/hit_claude_tasks.jsonl", "--out", f"{WORK}/hit_claude_prompts.jsonl")
examples_tool("hit-accept", "--prompts", f"{WORK}/hit_claude_prompts.jsonl", "--labels", f"{WORK}/hit_claude_labels.jsonl",
              "--out", f"{OUT}/hit_claude.jsonl")

# 2. commit messages: v1's examples with the reviewed messages, re-checked by the app
reviews = [r for f in sorted(glob.glob(os.path.join(SRC, "commit-reviews-*.jsonl"))) for r in rows(f)]
verdicts = {}
for r in reviews:
    verdicts[r["verdict"]] = verdicts.get(r["verdict"], 0) + 1
keep = {r["id"]: r["answer"] for r in reviews if r["verdict"] != "drop" and r["answer"].strip()}
print(f"commit review: {verdicts}")
write(f"{WORK}/commit_cases_v2.jsonl", [c for c in rows(f"{WORK}/commit_cases_1k.jsonl") if c["id"] in keep])
write(f"{WORK}/commit_labels_v2.jsonl", [{"id": i, "text": t} for i, t in keep.items()])
examples_tool("commit-accept", "--cases", f"{WORK}/commit_cases_v2.jsonl", "--labels", f"{WORK}/commit_labels_v2.jsonl",
              "--out", f"{OUT}/commit.jsonl")

# 3. code completion: unchanged real code
for f in glob.glob("data/examples-v1/fim_*.jsonl"):
    shutil.copy(f, OUT)
for f in sorted(glob.glob(f"{OUT}/*.jsonl")):
    print(f"  {os.path.basename(f):40s} {sum(1 for _ in open(f))}")
print(f"next: ./lab train NAME --data {OUT} --from hittable-0.8b-v1")
