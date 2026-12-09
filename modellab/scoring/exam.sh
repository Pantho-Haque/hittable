#!/usr/bin/env bash
# STEP 2 and 6 · Give one model the exams.
#
# Starts the model on its own llama.cpp server (the same settings the app
# would use: 16k context, port 8090), sends it every exam case in exams/
# (commit, fim, body, explain), grades each answer, saves the score in
# results/ and adds a line to JOURNAL.md, then stops the server.
#
#   ./lab exam hittable-0.8b-v2                     (the usual way)
#   scoring/exam.sh NAME FILE.gguf [--task commit,fim] [--limit 20]
#
# Only one model runs at a time: a second server would slow both down and
# make the timings meaningless.
set -euo pipefail
NAME="${1:?usage: exam.sh NAME FILE.gguf [exam flags]}"
GGUF="$(cd "$(dirname "$2")" && pwd)/$(basename "$2")"
shift 2
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export MODELLAB_DIR="$ROOT"
GO="${GO:-$( [ -x /opt/homebrew/bin/go ] && echo /opt/homebrew/bin/go || command -v go )}"
PORT=8090

if pgrep -f "llama-server.*--port $PORT" >/dev/null; then
  echo "a model server is already running on port $PORT: stop it first (one model at a time)"; exit 1
fi
mkdir -p .state/bin logs
"$GO" build -o .state/bin/model ./cmd/model
"$GO" build -o .state/bin/exam ./cmd/exam

.state/bin/model serve --gguf "$GGUF" --port $PORT --ctx 16384 >"logs/exam-$NAME.log" 2>&1 &
SRV=$!
# Stop the server however this script ends. ctrl+c (INT) lets `model serve`
# shut llama-server down; a plain kill would leave it running.
stop() { kill -INT $SRV 2>/dev/null; wait $SRV 2>/dev/null || true; pkill -f "llama-server.*--port $PORT" || true; }
trap stop EXIT

until curl -sf "http://127.0.0.1:$PORT/health" | grep -q ok; do
  kill -0 $SRV 2>/dev/null || { echo "the model server stopped before it was ready: see logs/exam-$NAME.log"; exit 1; }
  sleep 1
done
# The agent exam is left out: it auto-approves the model's commands, so you run it yourself (./lab agent).
.state/bin/exam run --endpoint "http://127.0.0.1:$PORT" --name "$NAME" --task commit,fim,body,explain "$@"
