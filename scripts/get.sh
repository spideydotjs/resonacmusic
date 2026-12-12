#!/usr/bin/env sh
set -eu

owner="spideydotjs"
repo="resonacmusic"
release="https://github.com/$owner/$repo/releases/latest/download"
prefix="${RESONAC_PREFIX:-$HOME/.local}"
bin_dir="$prefix/bin"
lib_dir="$prefix/lib/resona"
name=""
tmp="$(mktemp -d)"
trap 'rm -rf "$tmp"' EXIT HUP INT TERM

fail() { printf 'Resonac installer: %s\n' "$*" >&2; exit 1; }
download() {
	url="$1" out="$2"
	if command -v curl >/dev/null 2>&1; then
		curl -fsSL "$url" -o "$out"
	elif command -v wget >/dev/null 2>&1; then
		wget -q "$url" -O "$out"
	else
		fail 'curl or wget is required.'
	fi
}

case "$(uname -s)" in
	Linux) os="linux" ;;
	Darwin) os="macos" ;;
	*) fail 'This installer supports Linux and macOS. Use scripts/get.ps1 on Windows.' ;;
esac
case "$(uname -m)" in
	x86_64|amd64) arch="amd64" ;;
	aarch64|arm64) arch="arm64" ;;
	*) fail "Unsupported CPU architecture: $(uname -m). Supported: amd64 and arm64." ;;
esac
name="resonac-$os-$arch"

command -v mpv >/dev/null 2>&1 || fail 'mpv is required. Install it with your OS package manager, then rerun this command.'
command -v python3 >/dev/null 2>&1 || fail 'Python 3 is required. Install it with your OS package manager, then rerun this command.'

asset="resonac-$os-$arch.tar.gz"
download "$release/$asset" "$tmp/$asset"
download "$release/SHA256SUMS" "$tmp/SHA256SUMS"
if command -v sha256sum >/dev/null 2>&1; then
	(cd "$tmp" && sha256sum -c SHA256SUMS --ignore-missing)
elif command -v shasum >/dev/null 2>&1; then
	expected="$(awk -v file="$asset" '$2 == file {print $1}' "$tmp/SHA256SUMS")"
	[ -n "$expected" ] || fail 'The release checksum does not include the downloaded archive.'
	actual="$(shasum -a 256 "$tmp/$asset" | awk '{print $1}')"
	[ "$expected" = "$actual" ] || fail 'Archive checksum verification failed.'
else
	fail 'sha256sum or shasum is required to verify the downloaded release.'
fi

tar -xzf "$tmp/$asset" -C "$tmp"
mkdir -p "$bin_dir" "$lib_dir"
install -m 755 "$tmp/$name/resonac" "$bin_dir/resonac"
install -m 644 "$tmp/$name/helper/catalog.py" "$lib_dir/catalog.py"
install -m 644 "$tmp/$name/helper/online_artwork.py" "$lib_dir/online_artwork.py"
install -m 644 "$tmp/$name/helper/requirements.txt" "$lib_dir/requirements.txt"
install -m 644 "$tmp/$name/LICENSE" "$lib_dir/LICENSE"

if [ ! -x "$lib_dir/runtime/bin/python" ]; then
	python3 -m venv "$lib_dir/runtime" || fail 'Could not create the Python environment. Install your distro’s Python venv package and rerun.'
fi
"$lib_dir/runtime/bin/python" -m pip install --disable-pip-version-check --upgrade -r "$lib_dir/requirements.txt"

printf '\nResonac %s installed in %s\n' "$("$bin_dir/resonac" --version | awk '{print $2}')" "$bin_dir"
case ":$PATH:" in
	*":$bin_dir:"*) ;;
	*) printf 'Add it to PATH with: export PATH="%s:$PATH"\n' "$bin_dir" ;;
esac
