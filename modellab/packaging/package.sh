#!/usr/bin/env bash
# STEP 5 · Turn a trained version into one model file the app can run.
#
#   ./lab package hittable-0.8b-v2          -> models/hittable-0.8b-v2-q4_k_m.gguf  (4-bit, ~505 MB)
#   ./lab package hittable-0.8b-v2 8bit     -> models/hittable-0.8b-v2-q8_0.gguf    (8-bit, ~810 MB)
#
# Three stages:
#   a. merge     fold the trained layer into the weights      (packaging/merge.py, with a check)
#   b. convert   write llama.cpp's .gguf format, 16-bit        (tools/llama.cpp/convert_hf_to_gguf.py)
#   c. compress  shrink the numbers to 4 or 8 bits             (runtime/<tag>/llama-quantize)
# A version that already has a file is never overwritten.
set -euo pipefail
ROOT="$(cd "$(dirname "$0")/.." && pwd)"
cd "$ROOT"
NAME="${1:?usage: ./lab package NAME [8bit]}"
case "${2:-4bit}" in
  4bit|Q4_K_M) QTYPE=Q4_K_M ;;
  8bit|Q8_0)   QTYPE=Q8_0 ;;
  *) echo "size is 4bit (default) or 8bit"; exit 1 ;;
esac
RUN="runs/$NAME"
DEST="models/$NAME-$(echo "$QTYPE" | tr '[:upper:]' '[:lower:]').gguf"
PY=.venv/bin/python
TAG=$(cat runtime/current 2>/dev/null || true)
QUANT="runtime/$TAG/llama-quantize"

[ -s "$RUN/adapters.safetensors" ] || { echo "no trained layer in $RUN: run ./lab train $NAME first"; exit 1; }
[ -e "$DEST" ] && { echo "$DEST already exists: versions are never overwritten"; exit 1; }
[ -x "$QUANT" ] || { echo "no llama.cpp in runtime/: run ./lab setup"; exit 1; }
[ -d tools/llama.cpp ] || { echo "no llama.cpp source in tools/: run ./lab setup"; exit 1; }

echo "== a. merge the trained layer into the weights (and check it)"
$PY packaging/merge.py "$NAME"

echo "== b. convert to .gguf (llama.cpp $TAG)"
# --no-mtp: Qwen3.5 has an extra "predict several words ahead" block that MLX
# drops while training and the app never uses, so it is left out.
$PY tools/llama.cpp/convert_hf_to_gguf.py "$RUN/merged" --outfile "$RUN/$NAME-f16.gguf" --outtype f16 --no-mtp

echo "== c. compress to $QTYPE"
DYLD_LIBRARY_PATH="runtime/$TAG" "$QUANT" "$RUN/$NAME-f16.gguf" "$DEST" "$QTYPE" >"$RUN/compress.log" 2>&1 \
  || { tail -20 "$RUN/compress.log"; exit 1; }
rm -f "$RUN/$NAME-f16.gguf"

echo
echo "saved $DEST"
echo "  $(wc -c <"$DEST" | tr -d ' ') bytes · sha256 $(shasum -a 256 "$DEST" | cut -d' ' -f1)"
echo "next: ./lab exam $NAME"
