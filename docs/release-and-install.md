# Resonac releases and installation

## Supported release targets

| Platform | Architectures | Artifact | Notes |
| --- | --- | --- | --- |
| Linux | amd64, arm64 | `.tar.gz` | One static Go build for Debian, Ubuntu, Fedora, Arch, and other Linux distributions. Install `mpv` and Python 3 from your distribution. |
| macOS | Intel amd64, Apple Silicon arm64 | `.tar.gz` | Install `mpv` and Python 3 with Homebrew or another trusted package source. |
| Windows | amd64, arm64 | `.zip` | Requires `mpv.exe` and Python 3 on `PATH`; MPRIS is unavailable. |

Go's static builds make the Linux application binary portable across these distributions. The player still relies on the system `mpv` executable and Python helper dependencies; those are not bundled into release archives.

## One-command installers

Linux and macOS:

```sh
curl -fsSL https://raw.githubusercontent.com/spideydotjs/resonacmusic/main/scripts/get.sh | sh
```

Windows PowerShell:

```powershell
irm https://raw.githubusercontent.com/spideydotjs/resonacmusic/main/scripts/get.ps1 | iex
```

The installers select the matching release asset, verify its SHA-256 checksum, install the binary and Python helper under the current user's profile, and create a private Python virtual environment. They do not use administrator/root privileges. Install `mpv` and Python 3 before running them.

Linux package names vary by distribution. Typical prerequisites are:

| Distribution | Prerequisite command |
| --- | --- |
| Debian / Ubuntu | `sudo apt install mpv python3 python3-venv python3-pip` |
| Fedora | `sudo dnf install mpv python3` |
| Arch Linux | `sudo pacman -S mpv python python-pip` |
| macOS with Homebrew | `brew install mpv python` |
| Windows | Install mpv and Python 3, then ensure both are available on `PATH`. |

On Linux and macOS, the default binary location is `~/.local/bin/resonac`. The installer prints a PATH command if `~/.local/bin` is not already on `PATH`.

## Release workflow

`.github/workflows/release.yml` builds six targets on pull requests and when a version tag is pushed. It uses `CGO_ENABLED=0`, compiles the Go application for each OS/architecture, and packages the binary with the Python helper, requirements file, license, and README. macOS and Windows currently ship unsigned archives; signing and notarization require project-owned signing credentials.

To publish a release after merging the workflow:

```sh
git tag v0.12.0
git push origin v0.12.0
```

The workflow creates a GitHub Release with all archives and a `SHA256SUMS` file. The installer downloads from the latest release. Checksums detect damaged or mismatched downloads; they are not a cryptographic publisher signature.

## Packaging roadmap

1. **Portable releases (implemented):** Linux/macOS tarballs, Windows ZIPs, checksums, and user-level installers.
2. **Native Linux packages:** publish `.deb` and `.rpm` packages with package-manager dependency declarations, then maintain signed apt and RPM repositories.
3. **Arch distribution:** publish and maintain an AUR `PKGBUILD` that verifies release checksums and declares `mpv`/Python dependencies. The AUR package must be submitted and updated by the project maintainer.
4. **Platform-native catalogs:** add Homebrew and Scoop manifests that track release checksums. These provide package-manager updates without changing the portable release format.
5. **Signing:** add Windows Authenticode and Apple Developer ID signing/notarization when maintainer credentials are available.

The first release favors one portable asset per OS/architecture. Debian, Fedora, and Arch do not need separate Go binaries; native packages are useful for dependency management and updates, rather than compilation differences.
