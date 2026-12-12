#!/usr/bin/env bash
set -euo pipefail
prefix="${1:-$HOME/.local}"
rm -f -- "$prefix/bin/resonac" "$prefix/bin/resona-cli"
printf 'Resona CLI removed.\n'
