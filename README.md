# Resonic (`resonac`)

## Landing page

The project landing page is a Next.js App Router application in `website/`.

```bash
cd website
npm install
npm run dev
```

Then open [http://localhost:3000](http://localhost:3000).

Terminal music client powered by Go, Charmbracelet (`bubbletea`, `bubbles`, `lipgloss`), `mpv`, and `ytmusicapi` / `yt-dlp`.

## Features
- Interactive responsive TUI with `Home`, `Search`, `Library`, `Lyrics`, and side-by-side `Play Queue`
- Synchronized & plain lyrics viewer with Devanagari/Unicode cursor-aligned layout
- `mpv` IPC playback with automatic buffer fallback on stream errors
- Smart Autoplay recommendations, manual queue insertion before autoplay tracks, shuffle, repeat, and radio
- Native Linux MPRIS2 D-Bus integration (`playerctl`, desktop media controls & notifications)

## Requirements
- Go (matching `go.mod`)
- `mpv`
- `python3` with `ytmusicapi` and `yt-dlp` (installed automatically via `./scripts/setup.sh` or `./scripts/install.sh`)
- Release builds target Linux, macOS, and Windows; MPRIS2 media controls are currently Linux-only.

## Quick Start

### Install a release

After the first GitHub Release is published, install the prebuilt version with one command.

Linux or macOS (amd64 / arm64):

```sh
curl -fsSL https://raw.githubusercontent.com/spideydotjs/resonacmusic/main/scripts/get.sh | sh
```

Windows PowerShell (amd64 / arm64):

```powershell
irm https://raw.githubusercontent.com/spideydotjs/resonacmusic/main/scripts/get.ps1 | iex
```

You need `mpv` and Python 3 installed first. The installer verifies the release archive checksum, installs Resonac into your user directory, and creates a private Python environment for helper dependencies. See [release and platform details](docs/release-and-install.md).

### Build from source

```bash
# 1. Set up Python helper runtime
./scripts/setup.sh

# 2. Build binary (build/resonac)
./scripts/build.sh

# 3. Run directly
./scripts/run.sh

# Or install to ~/.local/bin/resonac
./scripts/install.sh
```

## Usage

```bash
resonac [flags] [search query]
```

Flags:
- `--version` — Print version and exit
- `--home` — Start on Home
- `--library` — Start on Library
- `--search <query>` — Start on Search with query
- `--quality <standard|saver>` — Streaming quality (default `standard`)

## Testing

```bash
./scripts/test.sh
```

## Author & License

- **Author:** Firoj ([@spideydotjs](https://github.com/spideydotjs))
- **Website:** [sonusid.in](https://sonusid.in)
- **Contact:** [firojsiddiquie.dev@gmail.com](mailto:firojsiddiquie.dev@gmail.com)
- **License:** MIT (see [LICENSE](LICENSE))

[![Sponsor Resonac](https://img.shields.io/badge/Sponsor-Resonac-c6ff65?logo=githubsponsors&logoColor=111111)](https://github.com/sponsors/spideydotjs)
