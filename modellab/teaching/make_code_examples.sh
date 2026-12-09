#!/usr/bin/env bash
# STEP 3 · Code-completion examples from real open-source code.
#
# For each project in teaching/code-sources.txt (all permissively licensed):
# download it into data/code-sources/, then pick N spots in its files, hide the
# rest of the line (or a few lines) at each spot, and save "the code before and
# after the gap" as the question and "what was hidden" as the right answer.
#
#   ./lab examples code                    -> data/examples-code/fim_<project>.jsonl (400 each)
#   ./lab examples code data/examples-v3 800
#
# data/work/fim_sources.lock records the exact commit of every project used.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export MODELLAB_DIR="$ROOT"
OUT="${1:-data/examples-code}"
N="${2:-400}"
GO="${GO:-$( [ -x /opt/homebrew/bin/go ] && echo /opt/homebrew/bin/go || command -v go )}"
mkdir -p "$OUT" data/code-sources data/work
: > data/work/fim_sources.lock
grep -v '^#' teaching/code-sources.txt | while read -r repo licence _; do
  [ -z "$repo" ] && continue
  dir="data/code-sources/${repo//\//__}"
  [ -d "$dir" ] || git clone -q --depth 1 "https://github.com/$repo" "$dir"
  echo "$repo $licence $(git -C "$dir" rev-parse HEAD)" >> data/work/fim_sources.lock
  out="$OUT/fim_${repo//\//__}.jsonl"
  [ -s "$out" ] || "$GO" run ./cmd/examples fim --src "$dir" --n "$N" --seed 1 --out "$out"
  echo "  $repo ($licence): $(wc -l < "$out" | tr -d ' ') examples"
done
