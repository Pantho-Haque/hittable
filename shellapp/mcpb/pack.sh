#!/bin/sh
# pack.sh <binary> <goos> <tag> <out.mcpb>
# Builds a Claude Desktop extension (.mcpb, a zip): manifest.json with the
# release version and platform, and the binary under server/.
set -eu
bin=$1 goos=$2 tag=$3 out=$4
case $goos in
  darwin) platform=darwin exe=hittable ;;
  linux) platform=linux exe=hittable ;;
  windows) platform=win32 exe=hittable.exe ;;
  *) echo "pack.sh: unknown os $goos" >&2; exit 2 ;;
esac
version=${tag#sh-}
version=${version#v}
here=$(cd "$(dirname "$0")" && pwd)
stage=$(mktemp -d)
trap 'rm -rf "$stage"' EXIT
mkdir "$stage/server"
cp "$bin" "$stage/server/$exe"
chmod 755 "$stage/server/$exe"
jq --arg v "$version" --arg p "$platform" --arg e "server/$exe" \
  '.version = $v | .compatibility.platforms = [$p] | .server.entry_point = $e | .server.mcp_config.command = "${__dirname}/" + $e' \
  "$here/manifest.json" > "$stage/manifest.json"
out=$(cd "$(dirname "$out")" && pwd)/$(basename "$out")
rm -f "$out"
(cd "$stage" && zip -qr -X "$out" manifest.json server)
