#!/usr/bin/env bash
set -euo pipefail
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
prefix="${1:-$HOME/.local}"
"$root/scripts/build.sh"
install -Dm755 "$root/build/resonac" "$prefix/bin/resonac"
install -Dm644 "$root/helper/catalog.py" "$prefix/lib/resona/catalog.py"
install -Dm644 "$root/helper/online_artwork.py" "$prefix/lib/resona/online_artwork.py"
install -Dm644 "$root/helper/requirements.txt" "$prefix/lib/resona/requirements.txt"
if [ ! -x "$prefix/lib/resona/runtime/bin/python" ]; then
  python3 -m venv "$prefix/lib/resona/runtime"
  "$prefix/lib/resona/runtime/bin/python" -m pip install --disable-pip-version-check -r "$prefix/lib/resona/requirements.txt"
fi
rm -f -- "$prefix/bin/resona-cli"
printf 'Installed Resona CLI to %s/bin/resonac\n' "$prefix"
