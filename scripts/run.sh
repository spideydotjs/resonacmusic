#!/usr/bin/env bash
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
export RESONA_HELPER="${RESONA_HELPER:-$root/helper/catalog.py}"
if [ -x "$root/runtime/bin/python" ]; then
  export RESONA_PYTHON="${RESONA_PYTHON:-$root/runtime/bin/python}"
fi
exec "$root/build/resonac" "$@"
