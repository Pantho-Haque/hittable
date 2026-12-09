#!/usr/bin/env bash
# STEP 3 (alternative) · An open model writes .hit examples instead of Claude.
#
# The "teacher" is a bigger open model (default Qwen3.5-4B, Apache-2.0) run on
# this Mac's llama.cpp server. It
#   1. invents body and explain tasks             -> data/work/hit_tasks.jsonl
#   2. the app's own prompt is built for each      -> data/work/hit_prompts.jsonl
#   3. answers each one                            -> data/work/hit_labels.jsonl
#   4. the app's checks keep the good answers      -> data/examples-hit-teacher/hit.jsonl
# Stopped runs resume where they left off.
#
#   ./lab examples teacher [N]      N tasks, default 700
#   TEACHER=data/teacher-models/Qwen3.5-9B-Q4_K_M.gguf ./lab examples teacher 300
#
# Slow on a busy 16 GB Mac (about 4-5 words/s, roughly 10 h for 700 tasks; the
# 9B model did not fit beside other work). On a rented GPU use
# training/gpu/whole_pipeline_gpu.sh instead.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export MODELLAB_DIR="$ROOT"
N="${1:-700}"
W=data/work
TEACHER="${TEACHER:-data/teacher-models/Qwen3.5-4B-Q4_K_M.gguf}"   # unsloth/Qwen3.5-4B-GGUF @ e87f1764, sha256 00fe7986…a4
GO="${GO:-$( [ -x /opt/homebrew/bin/go ] && echo /opt/homebrew/bin/go || command -v go )}"
PY=.venv/bin/python
PORT=8090
[ -s "$TEACHER" ] || { echo "no teacher model at $TEACHER (download a GGUF into data/teacher-models/)"; exit 1; }
if pgrep -f "llama-server.*--port $PORT" >/dev/null; then echo "a model server is already running on port $PORT (one at a time)"; exit 1; fi
mkdir -p .state/bin logs $W
"$GO" build -o .state/bin/model ./cmd/model

.state/bin/model serve --gguf "$ROOT/$TEACHER" --port $PORT --ctx 16384 >logs/teacher.log 2>&1 &
SRV=$!
stop() { kill -INT $SRV 2>/dev/null; wait $SRV 2>/dev/null || true; pkill -f "llama-server.*--port $PORT" || true; }
trap stop EXIT
until curl -sf "http://127.0.0.1:$PORT/health" | grep -q ok; do
  kill -0 $SRV 2>/dev/null || { echo "the teacher did not start: see logs/teacher.log"; exit 1; }
  sleep 1
done
T=(--endpoint "http://127.0.0.1:$PORT/v1" --model "$(basename "$TEACHER" .gguf)")

echo "== 1. the teacher invents tasks"
$PY teaching/teacher.py hit-tasks --n "$N" --out $W/hit_tasks.jsonl --workers 2 "${T[@]}"
echo "== 2. the app's prompt for each task"
"$GO" run ./cmd/examples hit-prompts --tasks $W/hit_tasks.jsonl --out $W/hit_prompts.jsonl
echo "== 3. the teacher answers each one"
$PY teaching/teacher.py hit --prompts $W/hit_prompts.jsonl --out $W/hit_labels.jsonl --workers 2 "${T[@]}"
stop; trap - EXIT
echo "== 4. keep the answers the app's checks accept"
mkdir -p data/examples-hit-teacher
"$GO" run ./cmd/examples hit-accept --prompts $W/hit_prompts.jsonl --labels $W/hit_labels.jsonl --out data/examples-hit-teacher/hit.jsonl
