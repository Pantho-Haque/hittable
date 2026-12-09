#!/usr/bin/env bash
# The whole process on one rented Nvidia GPU (24 GB+ for the teacher; 48-80 GB
# lets the 30B teacher run at full speed): an open teacher writes examples for
# every job, including the agent, then the model trains and is packaged.
# Run from the modellab folder with Go, git and Python 3.11+:
#
#   training/gpu/whole_pipeline_gpu.sh             # every step; finished steps are skipped
#   STEP=train training/gpu/whole_pipeline_gpu.sh  # from one step on
#
# Steps: data -> teacher -> accept -> train -> export. Everything goes to
# data/gpu/ and runs/ (both git-ignored).
set -euo pipefail
cd "$(dirname "$0")/../.."          # modellab/
DATA=data/gpu
TEACHER_MODEL="${TEACHER_MODEL:-Qwen/Qwen3-Coder-30B-A3B-Instruct}"
export TEACHER_ENDPOINT="${TEACHER_ENDPOINT:-http://127.0.0.1:8000/v1}" TEACHER_MODEL
STEP="${STEP:-data}"
steps=(data teacher accept train export)
run() { local s; for s in "${steps[@]}"; do [ "$s" = "$STEP" ] && return 0; [ "$s" = "$1" ] && return 1; done; return 0; }
mkdir -p "$DATA/train"

if run data; then
  echo "== data: commit cases (CommitChronicle train split, permissive repos, eval repos excluded)"
  [ -s "$DATA/commit_cases.jsonl" ] || go run ./cmd/examples commits --rows 40000 --n 30000 --out "$DATA/commit_cases.jsonl"
  [ -s "$DATA/commit_prompts.jsonl" ] || go run ./cmd/examples commit-prompts --cases "$DATA/commit_cases.jsonl" --out "$DATA/commit_prompts.jsonl"
  echo "== data: fill-in-the-middle from permissive repos"
  mkdir -p "$DATA/src"
  : > "$DATA/fim_sources.lock"
  grep -v '^#' teaching/code-sources.txt | while read -r repo lic _; do
    [ -z "$repo" ] && continue
    dir="$DATA/src/${repo//\//__}"
    [ -d "$dir" ] || git clone -q --depth 1 "https://github.com/$repo" "$dir"
    echo "$repo $lic $(git -C "$dir" rev-parse HEAD)" >> "$DATA/fim_sources.lock"
    out="$DATA/train/fim_${repo//\//__}.jsonl"
    [ -s "$out" ] || go run ./cmd/examples fim --src "$dir" --n 1800 --seed 1 --out "$out"
  done
fi

if run teacher; then
  if ! curl -sf "$TEACHER_ENDPOINT/models" >/dev/null; then
    echo "== teacher: starting vLLM with $TEACHER_MODEL"
    python -m vllm.entrypoints.openai.api_server --model "$TEACHER_MODEL" --port 8000 --max-model-len 16384 >"$DATA/vllm.log" 2>&1 &
    until curl -sf "$TEACHER_ENDPOINT/models" >/dev/null; do sleep 5; done
  fi
  python teaching/teacher.py commit --prompts "$DATA/commit_prompts.jsonl" --out "$DATA/commit_labels.jsonl"
  [ -s "$DATA/hit_tasks.jsonl" ] || python teaching/teacher.py hit-tasks --n 8000 --out "$DATA/hit_tasks.jsonl"
  [ -s "$DATA/hit_prompts.jsonl" ] || go run ./cmd/examples hit-prompts --tasks "$DATA/hit_tasks.jsonl" --out "$DATA/hit_prompts.jsonl"
  python teaching/teacher.py hit --prompts "$DATA/hit_prompts.jsonl" --out "$DATA/hit_labels.jsonl"
  [ -s "$DATA/agent_tasks.jsonl" ] || python teaching/teacher.py agent-tasks --n 3000 --out "$DATA/agent_tasks.jsonl"
  echo "== teacher: agent trajectories in the real harness (only passing runs are kept)"
  [ -s "$DATA/train/agent.jsonl" ] || go run ./cmd/examples agent --tasks "$DATA/agent_tasks.jsonl" \
    --endpoint "$TEACHER_ENDPOINT" --model "$TEACHER_MODEL" --workers 16 --out "$DATA/train/agent.jsonl"
fi

if run accept; then
  echo "== accept: keep only labels the app itself would use"
  go run ./cmd/examples commit-accept --cases "$DATA/commit_cases.jsonl" --labels "$DATA/commit_labels.jsonl" --out "$DATA/train/commit.jsonl"
  go run ./cmd/examples hit-accept --prompts "$DATA/hit_prompts.jsonl" --labels "$DATA/hit_labels.jsonl" --out "$DATA/train/hit.jsonl"
fi

if run train; then
  pkill -f vllm.entrypoints || true   # give the GPU back
  python training/gpu/train_gpu.py --data "$DATA/train" --out runs/hittable-0.8b-gpu
fi

if run export; then
  training/gpu/package_gpu.sh
fi
