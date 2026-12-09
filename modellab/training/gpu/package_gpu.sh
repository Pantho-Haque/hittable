#!/usr/bin/env bash
# Merged checkpoint → one GGUF (Q4_K_M, plus Q8_0 to compare), with its size and
# SHA-256 printed as a models.json entry.
#
#   training/gpu/package_gpu.sh   # reads runs/hittable-0.8b-gpu/merged, writes models/hittable-0.8b-gpu-*.gguf
#
# Needs a llama.cpp checkout for convert_hf_to_gguf.py and llama-quantize. It is
# cloned at the runtime tag the app pins, so the GGUF is one the app's
# llama-server can load.
set -euo pipefail
cd "$(dirname "$0")/../.."   # modellab/

TAG="${LLAMA_TAG:-$(grep -o 'RuntimeTag = "[^"]*"' internal/runner/artifacts.go | cut -d'"' -f2)}"
OUT=runs/hittable-0.8b-gpu
NAME=hittable-0.8b-gpu

if [ ! -d tools/llama.cpp ]; then
  git clone --depth 1 --branch "$TAG" https://github.com/ggml-org/llama.cpp tools/llama.cpp
fi
python -m pip install -q -r tools/llama.cpp/requirements/requirements-convert_hf_to_gguf.txt
if [ ! -x tools/llama.cpp/build/bin/llama-quantize ]; then
  cmake -S tools/llama.cpp -B tools/llama.cpp/build -DLLAMA_CURL=OFF >/dev/null
  cmake --build tools/llama.cpp/build --target llama-quantize -j >/dev/null
fi

python tools/llama.cpp/convert_hf_to_gguf.py "$OUT/merged" --outfile "$OUT/$NAME-f16.gguf" --outtype f16
for q in Q4_K_M Q8_0; do
  lower=$(echo "$q" | tr '[:upper:]' '[:lower:]')
  tools/llama.cpp/build/bin/llama-quantize "$OUT/$NAME-f16.gguf" "$OUT/$NAME-$lower.gguf" "$q"
done

for f in "$OUT/$NAME-q4_k_m.gguf" "$OUT/$NAME-q8_0.gguf"; do
  bytes=$(wc -c <"$f" | tr -d ' ')
  sum=$( (command -v sha256sum >/dev/null && sha256sum "$f" || shasum -a 256 "$f") | cut -d' ' -f1)
  cat <<EOF

$f
  "file": "$(basename "$f")", "bytes": $bytes, "sha256": "$sum"
EOF
done
echo
mkdir -p models && mv "$OUT/$NAME"-q*.gguf models/ && echo "saved in models/"
echo "Test it before publishing:"
echo "  ./lab exam $NAME"
