# Configuration

chantty keeps its user configuration in `config.toml` and its local library
state in `library.toml` next to it. Both files are optional; missing files and
missing keys fall back to the defaults below, so existing Sprint 1/2 files keep
working after upgrades.

## File locations

No OS paths are hardcoded. chantty uses Go's standard directory resolvers:

| Data | Location |
| --- | --- |
| `config.toml` | `<os.UserConfigDir()>/chantty/config.toml` (override with `--config <path>`; `library.toml` is stored beside it) |
| `library.toml` | `<directory of config.toml>/library.toml` |
| Image disk cache | `<os.UserCacheDir()>/chantty/images/` |
| Board list cache | `<os.UserCacheDir()>/chantty/boards.json` |

Typical defaults:

- **Linux:** `~/.config/chantty/config.toml`, `~/.cache/chantty/`
- **macOS:** `~/Library/Application Support/chantty/config.toml`, `~/Library/Caches/chantty/`
- **Windows:** `%AppData%\chantty\config.toml`, `%LocalAppData%\chantty\` (Go's `os.UserConfigDir` / `os.UserCacheDir`)

## `config.toml`

Default file (every field shown with its default):

```toml
theme = "dark"                 # dark | light | latte | frappe | macchiato | mocha | high-contrast | mono
image_protocol = "auto"        # auto | kitty | iterm2 | sixel | halfblocks | disabled
show_nsfw = false              # NSFW boards (ws_board == 0) are hidden in the board picker
reveal_spoilers = false        # <s> text and spoilered images are masked until revealed
external_player = ""           # command for .webm/.mp4 on "o" (e.g. "mpv --fs"); empty = OS default
default_sort = "bump"          # bump | replies | images | newest
filter_replies = false         # collapse replies matching local filters inside threads

[media]
prefer_thumbnail = true        # full image viewer opens the s.jpg thumbnail first; "t" switches to full
inline_thumbnails = true       # lazy inline thumbnails for visible image posts in Thread View ("I" toggles)
inline_thumb_rows = 6          # reserved inline box height, clamped to 4-12 (width is 3 x rows)
image_base_url = "https://i.4cdn.org"  # media CDN base; change to a local proxy/mirror if needed
```

### Fields

| Field | Default | Notes |
| --- | --- | --- |
| `theme` | `dark` | Eight built-in themes: `dark`, `light`, `latte`, `frappe`, `macchiato`, `mocha`, `high-contrast`, `mono`. `mono` emits no colors (reverse video for selection). |
| `image_protocol` | `auto` | See [Image protocols](#image-protocols-and-troubleshooting). Changing it applies immediately and tears down/rebuilds inline thumbnails. |
| `show_nsfw` | `false` | Board-level only (`ws_board == 0`). When turned off while viewing an NSFW board, chantty leaves that board. Also toggled with `n` on the board picker. |
| `reveal_spoilers` | `false` | Toggled quickly with `x` in a thread. Masked spoilers render as `█`; spoilered images render as a masked inline box and are not fetched until revealed. |
| `external_player` | `""` | Split on whitespace and invoked with the cached file path appended. Empty uses the OS default handler (`open`, `xdg-open`, `rundll32`). Used for videos and the Image Viewer's `o`. |
| `default_sort` | `bump` | Initial catalog sort when a board is opened. `s` cycles the current catalog independently. |
| `filter_replies` | `false` | When on, non-selected replies matching any local word/subject filter collapse to one placeholder line in Thread View; selecting the reply expands it. Catalog filtering is always active. |
| `[media] prefer_thumbnail` | `true` | Still images in live mode open `…s.jpg` first; `t` loads full resolution on demand. Embedded demo thumbnails equal the full image, so demo images open full. Videos always show their thumbnail. |
| `[media] inline_thumbnails` | `true` | Reserves a fixed thumbnail box for image posts in Thread View and lazily loads thumbnails for visible posts (plus one post of buffer). Quick toggle: `I` in a thread. Setting `image_protocol = "disabled"` also disables inline boxes (text-only metadata). |
| `[media] inline_thumb_rows` | `6` | Height of the reserved inline box in terminal cells, clamped to 4–12 (`0`/unset → 6). Width is `3 × rows` cells (18×6 by default). Changing it re-renders visible thumbnails. |
| `[media] image_base_url` | `https://i.4cdn.org` | Base URL used to build media URLs (`<base>/<board>/<tim>s.jpg` and full files). Must be `http://` or `https://` with a host; trailing slashes are trimmed and empty/invalid values fall back to the default. Useful for pointing media at a local caching proxy or mirror when the public CDN is blocked. |

Invalid values are repaired on load/save (unknown theme → `dark`, unknown
protocol → `auto`, unknown sort → `bump`, out-of-range rows clamped 4–12).
Writes use a temp file + rename in the same directory, so files are never
half-written.

### Inline thumbnail behavior

- Only thumbnails are auto-fetched (`s.jpg` on `i.4cdn.org`, or embedded demo
  images with `--demo`); full-size images are never fetched automatically.
- Loading is asynchronous and limited to posts currently visible in the
  viewport plus one post above/below, with at most **2** concurrent
  media jobs. It uses `media.Manager`'s memory LRU + disk cache and never
  touches the `a.4cdn.org` JSON limiter.
- A fixed placeholder box (`inline_thumb_rows` tall) is reserved for every
  image post, so scrolling, `u` jump alignment and mouse clicks do not shift
  when thumbnails arrive.
- **Protocol safety:**
  - `kitty`: each post gets its own Kitty Unicode Placeholder image ID
    (dedicated range `0x200000..0x3FFFFF`, separate from full-viewer IDs at
    `0x600000+`). Deletes are emitted when leaving the thread, switching
    boards, disabling inline thumbnails, toggling spoilers, resizing, pruning
    removed posts after refresh, and quitting.
  - `halfblocks`: rendered natively as colored `▀` cells.
  - `iterm2` / `sixel`: automatically **fall back to `halfblocks` inline**
    because raw pixel graphics are unsafe in a scrolling multi-post viewport.
    The full-screen Image Viewer (`i`) still uses iTerm2/sixel.
  - `disabled`: no inline boxes or fetches; the `File:` metadata line remains.
- **Failed thumbnails:** posts without image metadata simply keep the `File:`
  line (when present) and never show a thumbnail box. For posts with image
  metadata (`tim`), a failed load shows a short cause label inside the box —
  `conn reset`, `timeout`, `HTTP 403` (or the returned status), or `load err` —
  instead of a generic "no thumbnail". Selecting that post displays the full
  underlying error in the footer; pressing `i` also retries it in the viewer,
  where the full error is word-wrapped across lines. Failed loads are never
  cached (neither in memory nor on disk), and pressing `r` or re-entering the
  thread retries failed thumbnails automatically.

### Media downloads, proxies & mirrors

Media requests (`i.4cdn.org` thumbnails/full files or embedded demo images)
never use the `a.4cdn.org` JSON limiter. Downloads send
`User-Agent: chantty/<version>`, `Accept: image/*,*/*;q=0.8`, and no `Referer`.
Each request has a 45-second download timeout with one safe retry for
transient failures (timeouts, temporary network errors, resets, 408/429/5xx);
persistent resets/errors return immediately after that single retry.

The media HTTP client uses Go's environment proxy rules, including SOCKS5:

| Variable | Effect |
| --- | --- |
| `HTTP_PROXY` / `http_proxy` | Proxy for `http://` media URLs. |
| `HTTPS_PROXY` / `https_proxy` | Proxy for `https://` media URLs (e.g. `https://i.4cdn.org`). |
| `ALL_PROXY` / `all_proxy` | Fallback for either scheme when the scheme-specific variable is unset. Supports `socks5://` and `socks5h://` proxies. |
| `NO_PROXY` / `no_proxy` | Comma-separated hosts/domains/CIDRs that bypass proxying (loopback is always bypassed). |

Scheme-specific variables take precedence over `ALL_PROXY`. Example:

```sh
HTTPS_PROXY=socks5h://127.0.0.1:1080 ./chantty --board vr
```

If you run a local caching proxy or mirror for 4chan media, you can also point
chantty directly at it without setting process-wide proxy variables:

```toml
[media]
image_base_url = "http://127.0.0.1:8080/i"
```

The JSON API (`a.4cdn.org`) is unaffected by `image_base_url`; it always talks
to `https://a.4cdn.org` through the 1 req/sec limiter.

## `library.toml`

```toml
favorite_boards = ["g", "sci"]

[[bookmarks]]
board = "g"
thread_no = 54100002
subject = "Which Linux distro should I install?"
added_at = 1797840000

[read_state]
"g/54100002" = 54100207

word_filters = ["homework"]
subject_filters = ["sticky"]
```

| Field | Meaning |
| --- | --- |
| `favorite_boards` | Board slugs pinned to the top of the Board Picker, in pin order (`f`). |
| `[[bookmarks]]` | Bookmarked threads (`b` in Catalog/Thread View), newest first. `subject` is cached for display; `added_at` is Unix seconds. |
| `[read_state]` | `"<board>/<thread>" = <last read post No.>`. Advances monotonically when leaving a thread, refreshing it, or quitting from it. Used for `✓` read / `●` unread markers and reopening `[NEW]` badges. |
| `word_filters` | Case-insensitive substrings that hide catalog threads whose subject or OP text matches, and (with `filter_replies`) collapse matching replies in threads. |
| `subject_filters` | Case-insensitive substrings matched only against catalog subjects. |

Individual filters are managed in the Filters overlay (Settings → **Manage
filters…** or Command Palette → **Manage filters…**): add word/subject filters,
remove one with `x`/`d`, toggle reply collapsing, or clear all.

## 4chan API compliance

- **Read-only:** only `GET` requests exist; there is no posting, replying,
  voting or CAPTCHA code. `library.toml` is purely local.
- **Rate limit:** every `a.4cdn.org` request passes through a token bucket with
  burst 1 and a one-second interval (1 req/sec). Concurrent callers queue.
  Media downloads go to `i.4cdn.org` / embedded demo images and never consume
  the JSON API limiter.
- **Conditional requests:** responses are cached per endpoint with
  `Last-Modified` and `ETag`; subsequent requests send `If-Modified-Since`
  and/or `If-None-Match`. A `304 Not Modified` for either validator reuses the
  cached parsed value without re-parsing.
- **429 Retry-After:** both delay-seconds and HTTP-date forms are parsed. The
  provider enforces a cooldown before the next request (the 1 req/sec limiter
  still applies afterwards). While the cooldown is active, pressing refresh
  immediately reports `Rate limited — wait Ns before retrying` instead of
  spinning; previously the error was shown as `Rate limited — retry in Ns`.
- **Board cache:** `boards.json` is cached at
  `<os.UserCacheDir()>/chantty/boards.json` in 4chan wire format with a 24-hour
  TTL. With a non-expired cache, `--board <slug>` validates NSFW visibility
  immediately and sends the catalog request first (first limiter slot), then
  refreshes `boards.json` in the background. Without a valid cache, boards are
  fetched first and the catalog opens afterwards.
- **Strict decoding:** 4chan encodes boolean flags as integer `1`, `0` or
  omitted (`sticky`, `closed`, `archived`, `bumplimit`, `imagelimit`,
  `filedeleted`, `spoiler`, `m_img`, `ws_board`, `spoilers`, `is_archived`, …).
  chantty decodes through strict DTOs that reject JSON booleans; `tim`,
  `time`, `fsize`, `last_modified` and `archived_on` are `int64`.
- **User-Agent:** `chantty/<version>` (e.g. `chantty/0.1.0`).
- **404:** mapped to a clear `[404 PRUNED/ARCHIVED]` badge; a refresh that
  returns 404 keeps the cached posts and shows the badge.

## Image protocols and troubleshooting

`image_protocol = "auto"` (default) detects the terminal from environment
variables and falls back to `halfblocks`:

| Resolved protocol | Detection hints | Rendering |
| --- | --- | --- |
| `kitty` | `KITTY_WINDOW_ID`, `TERM` containing `kitty`/`ghostty`, `TERM_PROGRAM=ghostty|WezTerm`, `WEZTERM_EXECUTABLE` | **Unicode Placeholders:** one chunked transmit + virtual placement (`a=T,U=1,i=<id>,c,r`) and a grid of `U+10EEEE` cells with row/column diacritics and the image ID in the 24-bit foreground color. Bubble Tea moves the cells as text. Deletes use `a=d,d=i,i=<id>`. |
| `iterm2` | `TERM_PROGRAM=iTerm.app`, `LC_TERMINAL=iTerm2`, `ITERM_SESSION_ID` | OSC 1337 inline images in the full viewer; `tea.ClearScreen` on open/switch/close. Inline thread thumbnails use `halfblocks`. |
| `sixel` | `TERM` containing `sixel`, or starting with `foot`, `mlterm`, `yaft`, `contour`; `TERM_PROGRAM=mintty` | Pure-Go sixel encoder (216-color cube, RLE) in the full viewer; `tea.ClearScreen` around it. Inline thread thumbnails use `halfblocks`. |
| `halfblocks` | Fallback for every other terminal | Unicode `▀` with 24-bit colors; works everywhere, including inline thread thumbnails. |
| `disabled` | Explicit setting | Explanatory placeholder in the viewer; no inline thumbnail boxes/fetches; `o` still opens externally. |

Supported image formats: PNG, JPEG, GIF (first frame), WebP — all pure Go
(CGO not required).

### Kitty not showing images?

- **Warp:** Warp supports Kitty/iTerm2 graphics for the full-screen `i` overlay
  but does not implement Kitty `U=1` Unicode Placeholders, which inline thread
  thumbnails use. Use `halfblocks` for inline thumbnails — for example set
  `image_protocol = "iterm2"` (inline thumbnails automatically fall back to
  `halfblocks`, while the `i` overlay uses iTerm2), or set
  `image_protocol = "halfblocks"` for half blocks everywhere.
- Unicode Placeholders require **kitty ≥ 0.28**, or a compatible terminal such
  as Ghostty or WezTerm. Older kitty builds may show placeholder cells without
  pixels; set `image_protocol = "halfblocks"` explicitly.
- If the terminal is misdetected, force the protocol in Settings (`S`) or
  `config.toml`.
- **tmux:** chantty does **not** wrap Kitty graphics sequences in tmux DCS
  passthrough automatically. For Kitty images inside tmux, enable passthrough
  in `~/.tmux.conf`:

  ```tmux
  set -g allow-passthrough on
  ```

  and ensure the outer terminal supports Kitty graphics. Depending on the tmux
  version, Unicode Placeholder images may still be unreliable; if so, use
  `image_protocol = "halfblocks"` inside tmux. (OSC 52 clipboard yanks *are*
  wrapped for tmux automatically; tmux must allow clipboard access via
  `set -g set-clipboard on`.)
- **iTerm2 / sixel ghosting:** these raw protocols rely on `tea.ClearScreen`
  on open, switch, resize and close. Inside tmux or unusual multiplexers,
  pixel graphics may be unreliable; `halfblocks` is the safe fallback.

### Clipboard (OSC 52)

`y` copies the selected post's 4chan URL (Thread View) or the media URL (Image
Viewer) using OSC 52 (`ESC ] 52 ; c ; <base64> BEL`), wrapped in a tmux
passthrough DCS when `$TMUX` is set. It needs no external tools or CGO. Some
terminals require enabling clipboard access in their settings.

## CLI flags

| Flag | Meaning |
| --- | --- |
| `--demo` | Run entirely from embedded offline fixtures (zero network calls). |
| `--board <slug>` | Open this board's catalog first. |
| `--config <path>` | Use a custom `config.toml`; `library.toml` sits beside it. |
| `--version` | Print `chantty <version>` plus optional commit/build date stamped at build time. |
| `-h`, `--help` | Usage summary. |
