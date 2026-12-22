# chantty

**TL;DR** — a fast, keyboard-first, **read-only** 4chan terminal client in Go.
Built with Charm's Bubble Tea stack, it gives you a searchable board picker, sortable catalog, threaded reader with quotelinks/backlinks and in-thread search, an in-terminal image viewer (Kitty Unicode Placeholders, iTerm2, sixel, half blocks) plus lazy inline thread thumbnails, local filters, OSC 52 clipboard yank, eight themes and a fully offline `--demo` mode.

```sh
chantty --demo        # embedded /g/ fixtures, zero network calls
chantty --board g     # live: https://a.4cdn.org, strictly 1 request/second
```

> Not affiliated with 4chan. Built with AI assistance. chantty never posts, replies, votes or handles CAPTCHAs.

**Repository:** https://github.com/TalhaAksoy/4Chantty

## Screenshots

Screenshots are captured from `chantty --demo` and added to [`assets/`](assets/README.md) right before the public announcement. Planned files (drop-in names are listed in `assets/README.md`):

| Planned file | Shows |
| --- | --- |
| `assets/board-picker.png` | Board picker with favorites, search and NSFW state |
| `assets/catalog.png` | `/g/` catalog with sort, read and bookmark markers |
| `assets/thread.png` | Thread view with greentext, inline thumbnails, backlinks and masked spoilers |
| `assets/image-viewer.png` | Full image overlay |
| `assets/filters.png` | Filters overlay |
| `assets/demo.gif` | Short recording of the offline demo flow |

<!-- Once the files above exist, replace this note with the embeds:
![Thread view](assets/thread.png)
![Image viewer](assets/image-viewer.png)
-->

## Install

### Prebuilt release archives

Each `v*` tag runs the `Build` workflow, which publishes `CGO_ENABLED=0` static binaries, per-asset `.sha256` files and `checksums.txt` through GitHub Releases (`--latest` for stable tags, `--prerelease` for tags containing a hyphen). Archives are folder-wrapped: extracting `chantty-linux-amd64.tar.gz` yields `chantty-linux-amd64/chantty`, `README.md`, `LICENSE` and `NOTICE`.

| Platform | Archive | Binary inside |
| --- | --- | --- |
| Linux x86-64 | `chantty-linux-amd64.tar.gz` | `chantty-linux-amd64/chantty` |
| Linux arm64 | `chantty-linux-arm64.tar.gz` | `chantty-linux-arm64/chantty` |
| macOS Apple Silicon | `chantty-darwin-arm64.tar.gz` | `chantty-darwin-arm64/chantty` |
| macOS Intel | `chantty-darwin-amd64.tar.gz` | `chantty-darwin-amd64/chantty` |
| Windows x86-64 | `chantty-windows-amd64.zip` | `chantty-windows-amd64\chantty.exe` |

Verify downloads with `sha256sum -c checksums.txt` (or `shasum -a 256 -c checksums.txt` on macOS).

**macOS Gatekeeper tip:** binaries downloaded through a browser are quarantined. If macOS blocks the first run, clear the attribute:

```sh
xattr -d com.apple.quarantine ./chantty-darwin-arm64/chantty
```

No Homebrew tap or Scoop manifest exists yet (see [ROADMAP.md](ROADMAP.md)).

### Build from source

Requirements: **Go 1.27.5+** (the `go` directive in `go.mod`; dependencies require Go 1.26 or newer, so older toolchains such as Go 1.23 are **not** supported). CGO is not needed.

```sh
CGO_ENABLED=0 go build -trimpath \
  -ldflags "-s -w -X chantty/internal/version.Version=0.1.0" \
  -o chantty ./cmd/chantty
./chantty --version
```

Or use the Makefile: `make build` (stamps version, commit and UTC build date), `make install PREFIX=/usr/local`, `make test`, `make race`, `make vet`, `make fmt`, `make smoke`, `make live-test`, `make release-dry`. Run `make` or `make help` for the list.

## Quick start

```sh
# Offline tour: board list, /g/ catalog, 12 threads, embedded demo images.
./chantty --demo

# Live, opening /g/ directly.
./chantty --board g

# Custom config file (library.toml is stored beside it).
./chantty --config ~/chantty.toml
```

- `j`/`k` move, `Enter` opens, `/` searches, `q` quits.
- `o` opens the selected thread/post in your browser without downloading media (Catalog: thread URL; Thread: OP thread URL or reply `#p<postNo>` URL).
- In a thread: `Enter` opens the link selector (`[Quote]` / `[Reply]` / `[Link]`), `R` lists replies, `/` searches the thread (`n`/`N` step matches), `i` opens the full image viewer, `I` toggles inline thumbnails, `y` copies the post URL, `x` reveals spoilers, `r` refreshes. (Inside the Image Viewer overlay, `o` still opens the media externally.)
- `:` command palette · `S` settings · `?` help · `Ctrl+B` bookmarks · `Ctrl+C` quits from anywhere.

Full references: [docs/KEYBINDINGS.md](docs/KEYBINDINGS.md) · [docs/CONFIGURATION.md](docs/CONFIGURATION.md).

## Minimal configuration

`config.toml` lives at `<os.UserConfigDir()>/chantty/config.toml` (never hardcoded paths). Everything is optional:

```toml
theme = "mocha"             # dark | light | latte | frappe | macchiato | mocha | high-contrast | mono
image_protocol = "auto"     # auto | kitty | iterm2 | sixel | halfblocks | disabled
show_nsfw = false           # NSFW boards (ws_board == 0) hidden by default
reveal_spoilers = false
external_player = ""        # e.g. "mpv --fs"; empty = OS default
default_sort = "bump"       # bump | replies | images | newest
filter_replies = false      # collapse matching replies inside threads

[media]
prefer_thumbnail = true     # live image viewer opens s.jpg first; "t" loads full size
inline_thumbnails = true    # lazy inline thumbnails for visible image posts ("I" toggles)
inline_thumb_rows = 6       # reserved box height, 4-12 (width = 3 x rows)
image_base_url = "https://i.4cdn.org"  # media host/mirror; proxy env vars (HTTP(S)_PROXY/ALL_PROXY) also work
```

`library.toml` (same directory) stores favorite boards, bookmarked threads, read state and word/subject filters. See [docs/CONFIGURATION.md](docs/CONFIGURATION.md) for `library.toml`, cache locations, API compliance (1 req/sec, ETag/`If-Modified-Since`, 24h board cache, 429 Retry-After cooldown), media proxy/mirror settings (`HTTP_PROXY`, `HTTPS_PROXY`, `ALL_PROXY` incl. SOCKS5, `image_base_url`) and image-protocol troubleshooting (including tmux `allow-passthrough` and the `halfblocks` fallback).

## How it works

```text
cmd/chantty            CLI flags + bootstrap
internal/api           Provider interface: LiveProvider (rate limit, ETag/IMS cache, 429 backoff, board cache) + DemoProvider (embedded fixtures)
internal/models        Boards, catalog threads, posts, parsed comment tokens
internal/parser        HTML fragment -> greentext / quotelinks / spoilers / links / code + backlink graph
internal/tui           Bubble Tea root model, views (boards, catalog, thread with inline thumbnails), overlays, filters, wrap cache
internal/media         Async fetch + LRU/disk cache, protocol detection, half blocks / Kitty placeholders / iTerm2 / sixel, external opener
internal/config        config.toml (TOML, atomic writes, legacy defaults)
internal/library       library.toml (favorites, bookmarks, read state, local filters)
internal/theme         8 built-in themes
scripts/pty_smoke.py   End-to-end PTY smoke test (half blocks + Kitty placeholders)
```

- **Nothing blocks the UI thread.** API calls, media downloads/decodes/renders, file saves and external opens run in `tea.Cmd` goroutines and return typed messages.
- **Image protocols.** Kitty uses Unicode Placeholders (`a=T,U=1,i=<id>` + a `U+10EEEE` cell grid) with explicit `a=d,d=i,i=<id>` deletes; iTerm2/sixel are confined to the full-screen viewer with `tea.ClearScreen` around them and fall back to half blocks for inline thread thumbnails; half blocks work everywhere.
- **Strict 4chan wire types.** Integer flags (`sticky: 1`, `spoiler: 1`, …) are decoded through strict DTOs; JSON booleans are rejected, and fixtures use the same wire types.

## Development & testing

```sh
make fmt          # gofmt -l .
make vet          # go vet ./... and go vet -tags=live ./...
make test         # go test -count=1 ./...
make race         # go test -race -count=1 ./...
make smoke        # builds a temp binary and runs scripts/pty_smoke.py --demo
make live-test    # OPT-IN live 4chan API + real i.4cdn.org s.jpg test (needs network)
make release-dry  # folder-wrapped archives + checksums.txt in dist/
make bench        # BenchmarkBuildThreadLines (300-post synthetic thread)
```

Default tests and CI are fully offline. The live test is guarded by `//go:build live` and is never run by `go test ./...` or CI. The single GitHub Actions workflow (`.github/workflows/build.yml`) runs gofmt, vet (including live-tag compile), race tests and the PTY smoke test on Ubuntu, builds `CGO_ENABLED=0` static archives for Linux/macOS/Windows in a matrix, and on a `v*` tag publishes (or updates) a GitHub Release with the five archives, per-asset `.sha256` files and `checksums.txt` (`--latest`, or `--prerelease` when the tag contains a hyphen).

## Roadmap & license

See [ROADMAP.md](ROADMAP.md) for the post-`v0.1.0` backlog (real-terminal visual QA, full post-block wrap cache, filter toggles, automatic 429 retry, Homebrew/Scoop packaging and more).

[MIT License](LICENSE) © 2026 Talha Aksoy (TalhaAksoy).

Attribution is required: any copy, modification, or redistribution of chantty (or a substantial portion of it) must keep the copyright notice naming **Talha Aksoy (TalhaAksoy)**, together with `LICENSE` and [`NOTICE`](NOTICE). The license covers the chantty project itself; third-party Go dependencies remain under their own licenses.
