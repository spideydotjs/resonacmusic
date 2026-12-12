# Resonic (`resonac`)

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

## Quick Start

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

- **Author:** Firoj ([@spideydotjs](https://github.com/spideydotjs)) — `sonusid1325@gmail.com`
- **License:** MIT (see [LICENSE](LICENSE))
