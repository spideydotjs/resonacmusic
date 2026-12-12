#!/usr/bin/env bash
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
mkdir -p "$root/build"
cd "$root"
go build -trimpath -ldflags="-s -w" -o "$root/build/resonac" .
printf 'Built %s/build/resonac\n' "$root"
