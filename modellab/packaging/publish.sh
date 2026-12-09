#!/usr/bin/env bash
# LAST STEP · Publish a finished version to Hugging Face so it can be downloaded.
#
#   .venv/bin/hf auth login                       # once, with a write token
#   ./lab publish hittable-0.8b-v2                # asks before uploading
#
# Uploads models/VERSION-q4_k_m.gguf (and -q8_0 when present) as
# hittable-0.8b-q4_k_m.gguf, with the model card (packaging/MODEL_CARD.md filled
# in with the latest exam scores), to $REPO. Then `go run ./cmd/pin` records the
# published commit, size and SHA-256 in models/models.json and
# internal/runner/artifacts.go. Nothing in the hittable app changes: integrating
# the model is a separate, later step (see app-integration/).
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
export MODELLAB_DIR="$ROOT"
VERSION="${1:?usage: ./lab publish VERSION, e.g. hittable-0.8b-v2}"
GO="${GO:-$( [ -x /opt/homebrew/bin/go ] && echo /opt/homebrew/bin/go || command -v go )}"
REPO="${REPO:-$(grep -o 'ModelRepo *= *"[^"]*"' internal/runner/artifacts.go | cut -d'"' -f2)}"
Q4="models/$VERSION-q4_k_m.gguf"
Q8="models/$VERSION-q8_0.gguf"
HF=$(command -v .venv/bin/hf || command -v hf || command -v huggingface-cli || true)
[ -n "$HF" ] || { echo "install the Hugging Face tool: .venv/bin/python -m pip install -U huggingface_hub"; exit 1; }
[ -s "$Q4" ] || { echo "no $Q4: run ./lab package $VERSION first"; exit 1; }

sha() { shasum -a 256 "$1" | cut -d' ' -f1; }
size() { wc -c <"$1" | tr -d ' '; }

echo "This uploads $Q4 to https://huggingface.co/$REPO (public)."
read -r -p "Continue? [y/N] " ok
[ "$ok" = y ] || [ "$ok" = Y ] || { echo "nothing uploaded"; exit 0; }

echo "== model card"
card=$(mktemp)
eval_table=$(ls -t results/*"$VERSION".md 2>/dev/null | head -1 || true)
q8_row=""
[ -s "$Q8" ] && q8_row="| \`hittable-0.8b-q8_0.gguf\` | Q8_0 | $(size "$Q8") | \`$(sha "$Q8")\` |"
python3 - packaging/MODEL_CARD.md "$card" "$(size "$Q4")" "$(sha "$Q4")" "$q8_row" "${eval_table:-}" <<'PY'
import sys
src, dst, q4b, q4s, q8row, evalpath = sys.argv[1:7]
t = open(src).read()
ev = open(evalpath).read().split("\n", 1)[1] if evalpath else "See JOURNAL.md in the modellab folder of the hittable repository."
t = t.replace("{{Q4_BYTES}}", q4b).replace("{{Q4_SHA}}", q4s).replace("{{Q8_ROW}}", q8row).replace("{{EVAL}}", ev.strip())
open(dst, "w").write(t)
PY

echo "== upload to $REPO"
"$HF" repo create "$REPO" --repo-type model >/dev/null 2>&1 || true   # already there is fine
"$HF" upload "$REPO" "$card" README.md --repo-type model
"$HF" upload "$REPO" "$Q4" hittable-0.8b-q4_k_m.gguf --repo-type model
[ -s "$Q8" ] && "$HF" upload "$REPO" "$Q8" hittable-0.8b-q8_0.gguf --repo-type model
[ -s data/work/fim_sources.lock ] && "$HF" upload "$REPO" data/work/fim_sources.lock fim_sources.lock --repo-type model
rm -f "$card"

echo "== record what was published"
"$GO" run ./cmd/pin --repo "$REPO" ${RAM:+--ram "$RAM"}
