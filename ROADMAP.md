# chantty roadmap

Post-`v0.1.0` backlog. Nothing here is a promise of a date; items are ordered
roughly by user impact. Scope for `v0.1.0` deliberately stopped at the features
listed in the README (no regex filters, no full post-block cache, no automatic
429 retry).

## Before / right after announcing v0.1.0

- **Real-terminal visual QA matrix.** Capture and sign off screenshots on:
  kitty ≥ 0.28 and Ghostty (Kitty Unicode Placeholders, full overlay + inline
  thread thumbnails), WezTerm (Kitty placeholders), iTerm2 (OSC 1337 + inline
  fallback), foot (sixel), a plain xterm-like terminal (half blocks), and
  tmux with and without `allow-passthrough`. Current automated coverage checks
  emitted escape sequences in a PTY, not rendered pixels.
- **Screenshots.** Add the six captures listed in `assets/README.md` and
  replace the placeholder section in `README.md`.
- **Homebrew tap / Scoop / AUR packaging.** Publish manifests or formulae that
  download the release archives and verify `checksums.txt`. (No Homebrew tap
  exists today.)
- **Release signing/notarization (optional).** Document Gatekeeper quarantine
  removal now; evaluate Developer ID signing later.

## Performance & rendering

- **Full post-block cache + benchmarks.** The per-post wrap cache already
  removes repeated word wrapping. Extend it to cache whole rendered post
  blocks (headers, file lines, inline thumbnail boxes, backlinks) keyed by
  `(postNo, width, revealSpoilers, theme, inline layout)` so scrolling 300+
  post threads does not rebuild every block per frame. Track with
  `BenchmarkBuildThreadLines` (see baseline below).
- **Incremental thread refresh.** Merge new posts without re-rendering the
  whole viewport and consider an incremental thread endpoint if 4chan offers a
  stable one, while keeping the 1 req/sec rule and a minimum refresh interval.
- **Animated GIF / media previews.** GIFs currently decode the first frame;
  inline `.webm`/`.mp4` previews are not attempted (videos open externally).

## Image protocols

- **Kitty capability query.** `auto` currently trusts environment variables.
  A short feature query (`a=q` with `U=1`) could detect terminals that claim
  kitty but do not support Unicode Placeholders (kitty < 0.28) and fall back
  to half blocks automatically.
- **tmux Kitty passthrough.** Evaluate wrapping Kitty transmit/delete in tmux
  DCS passthrough when `allow-passthrough` is enabled (needs a real tmux test
  matrix; not enabled by default in `v0.1.0`).
- **Inline thumbnail tuning.** Optional per-board width/aspect policy or
  user-selectable inline columns; currently width is fixed at `3 × rows`.

## Threads, search & filters

- **Regex / per-filter toggles.** Word and subject filters are literal
  case-insensitive substrings managed one at a time. Add optional regex mode,
  per-filter enable/disable switches, and editing in place.
- **Richer in-thread search.** Highlight matches inside the rendered text,
  fuzzy/regex modes, search history, and jumping without expanding collapsed
  replies by default.
- **Individual link yank.** `y` copies the post URL (or overlay media URL).
  Add copying a single `[Link]` item's URL from the link picker.
- **Collapsed-reply inline cleanup.** Collapsing a filtered reply hides its
  thumbnail cells but does not immediately delete an already-transmitted Kitty
  inline placement; it is deleted when the thread is left, resized, or
  reconfigured. Delete eagerly if Kitty placement limits become an issue.

## Networking & reliability

- **Automatic 429 retry/countdown.** Today a 429 returns immediately, the
  provider enforces `Retry-After`, refresh during the window reports the
  remaining wait, and the user retries manually. Add an automatic retry with a
  live countdown (without bypassing the 1 req/sec limiter) and persist
  cooldowns across restarts.
- **Conditional board cache refresh.** Store the server's `Last-Modified` /
  `ETag` with the 24h board cache so background refreshes can receive 304.
  Consider using a structurally valid but expired cache only for NSFW
  validation while refreshing.
- **Incremental thread updates / polling.** Optional watched threads with slow,
  rate-limited polling (4chan recommends ≥ 10 s thread update intervals).

## Types & cleanup

- **`no` / `resto` as `int64`.** Post numbers are currently Go `int`
  (currently ~1×10⁸, well within 32-bit range); timestamps and sizes are
  already `int64`. Evaluate a mechanical `int64` migration for post IDs and
  map keys before post numbers approach 2³¹ or if 32-bit platforms remain
  supported long-term.
- **Windows terminal test pass.** Cross-compilation is verified in CI; add a
  manual smoke pass on Windows Terminal (ConPTY) for mouse, resize and
  clipboard behaviour.

## Baseline: `BenchmarkBuildThreadLines`

Synthetic 300-post thread (every 5th post has an image, 120×40 terminal,
inline box 18×6), Apple M1 (darwin/arm64), Go 1.27.5, `go test -run '^$' -bench
BenchmarkBuildThreadLines -benchmem ./internal/tui`:

| Variant | Time / op | Bytes / op | Allocs / op |
| --- | ---: | ---: | ---: |
| `thumbnails-off/cold` (wrap cache cleared each iteration) | 30.9 ms | 7.72 MB | 363,357 |
| `thumbnails-off/cached` (wrap cache warm) | 11.0 ms | 3.06 MB | 115,533 |
| `thumbnails-on/cold` | 34.6 ms | 8.13 MB | 377,879 |
| `thumbnails-on/cached` | 12.2 ms | 3.47 MB | 130,053 |

Takeaways: the wrap cache cuts rebuild time by ~3× and allocations by ~3×;
inline thumbnail boxes add ~3.73 ms cold / ~1.22 ms cached (and ~0.41 MB) per
full 300-post rebuild over the thumbnails-off variant (constant 6-row boxes,
no image bytes in the frame for half blocks). Most of the remaining cached
cost is per-post header/row construction — the motivation for the full
post-block cache above. Numbers are single-machine samples; re-run `make
bench` locally before optimizing.
