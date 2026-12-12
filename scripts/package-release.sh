#!/usr/bin/env bash
set -euo pipefail

target_os="${1:?usage: package-release.sh <linux|macos|windows> <amd64|arm64> <tag> <tar.gz|zip>}"
target_arch="${2:?missing architecture}"
tag="${3:?missing release tag}"
archive="${4:?missing archive type}"
version="${tag#v}"
root="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
name="resonac-${target_os}-${target_arch}"
stage="$(mktemp -d)"
trap 'rm -rf "$stage"' EXIT

case "$target_os/$target_arch/$archive" in
  linux/amd64/tar.gz|linux/arm64/tar.gz|macos/amd64/tar.gz|macos/arm64/tar.gz|windows/amd64/zip|windows/arm64/zip) ;;
  *) printf 'Unsupported release target: %s/%s (%s)\n' "$target_os" "$target_arch" "$archive" >&2; exit 2 ;;
esac

goos="$target_os"
[[ "$target_os" == "macos" ]] && goos="darwin"
goexe=""
[[ "$target_os" == "windows" ]] && goexe=".exe"
mkdir -p "$stage/$name/helper" "$root/dist"

cd "$root"
CGO_ENABLED=0 GOOS="$goos" GOARCH="$target_arch" go build \
  -trimpath \
  -ldflags "-s -w -X main.version=$version" \
  -o "$stage/$name/resonac$goexe" .

cp helper/catalog.py helper/online_artwork.py helper/requirements.txt "$stage/$name/helper/"
cp LICENSE README.md "$stage/$name/"

if [[ "$archive" == "zip" ]]; then
  (cd "$stage" && zip -qr "$root/dist/$name.$archive" "$name")
else
  tar -C "$stage" -czf "$root/dist/$name.$archive" "$name"
fi
printf 'Created %s/dist/%s.%s\n' "$root" "$name" "$archive"
