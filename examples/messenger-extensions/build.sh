#!/usr/bin/env bash
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
out="$root/build/messenger-extensions"
python="${PYTHON:-python3}"
mkdir -p "$out"

for name in max yandex vkteams viber express express-botx bitrix24; do
  echo "building $name"
  pkg="$root/examples/messenger-extensions/$name"
  stage="$out/$name"
  mkdir -p "$stage"
  (
    cd "$pkg"
    GOOS=wasip1 GOARCH=wasm CGO_ENABLED=0 GOWORK=off GOFLAGS= \
      go build -buildmode=c-shared -ldflags="-s -w" -o "$stage/backend.wasm" .
  )
  cp "$pkg/manifest.json" "$stage/manifest.json"
  (
    cd "$stage"
    "$python" -m zipfile -c "../$name.zip" manifest.json backend.wasm
  )
done

echo "packages are in $out"
