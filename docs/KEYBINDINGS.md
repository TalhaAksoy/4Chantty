# Keybindings

This reference matches `internal/tui/keys.go` and the handlers in `model.go`,
`boards.go`, `catalog.go`, `thread.go`, `filters.go` and `overlays.go`. Press
`?` inside chantty for the same information generated from the live key map.
The Help overlay opens on the **Current** tab (current view plus shared
**Global** keys, with the current view highlighted at the top). Use `Tab` /
`Shift+Tab` or `1`/`2`/`3` to switch between **Current**, **Navigation** and
**All**; wide terminals use two balanced columns and narrow terminals fall
back to one column. Footer hint: `Tab view · j/k scroll · Esc close`.

## Global

| Key | Action |
| --- | --- |
| `?` | Open/close the Help overlay |
| `:` or `Ctrl+P` | Open the Command Palette |
| `S` | Open Settings |
| `Ctrl+B` | Open Bookmarks |
| `q` | Quit (commits thread read state first) |
| `Ctrl+C` | Quit from anywhere, including overlays and search inputs |

## Movement (lists and threads)

| Key | Action |
| --- | --- |
| `j` / `↓` | Move down / select next item or post |
| `k` / `↑` | Move up / select previous item or post |
| `g` / `Home` | Jump to top |
| `G` / `End` | Jump to bottom |
| `Ctrl+D` / `PgDn` | Half page down (in threads: scroll the viewport by half a page) |
| `Ctrl+U` / `PgUp` | Half page up |

## Board Picker

| Key | Action |
| --- | --- |
| Type after `/` | Filter boards by slug, title or description (live) |
| `/` | Focus the board filter |
| `Enter` (in filter) | Keep the filter and return to list navigation |
| `Esc` (in filter) | Clear the filter and leave the input |
| `Esc` (filter kept) | Clear the active filter |
| `Enter` / `l` | Open the selected board's catalog |
| `f` | Toggle favorite (favorites are pinned to the top) |
| `n` | Show/hide NSFW boards (`ws_board == 0`; hidden by default) |

Refreshing the board list is available from the Command Palette (`:` →
**Refresh**). `Enter`/`l` uses the same binding as **Open**; `Esc`/`h` is the
**Back** binding used in other views.

## Catalog

| Key | Action |
| --- | --- |
| `/` | Focus the catalog filter (subject, OP text, author, slug, thread number) |
| `Enter` (in filter) | Keep the filter and return to list navigation |
| `Esc` (in filter) | Clear the filter and leave the input |
| `Esc` (filter kept) | Clear the active filter |
| `Enter` / `l` | Open the selected thread |
| `s` | Cycle sort: `bump` → `replies` → `images` → `newest` |
| `B` | Toggle bookmarks-only view |
| `b` | Toggle bookmark on the selected thread |
| `i` | Open the OP image in the Image Viewer |
| `o` | Open the selected thread in the system browser (`https://boards.4chan.org/<board>/thread/<threadNo>`) |
| `r` | Refresh the catalog (respects the 429 Retry-After cooldown) |
| `h` / `Esc` | Back to the Board Picker (`Esc` clears a kept filter first) |

## Thread View

| Key | Action |
| --- | --- |
| `/` | In-thread search (body text, post number, author, trip, capcode, ID, subject, filename, link URLs) |
| Type (while searching) | Filter live; jumps to the first match and shows `match/total` in the footer |
| `Enter` (while searching) | Keep the search and return to reading |
| `Esc` (while searching) | Clear the search and stay in the thread |
| `n` | Next search match |
| `N` | Previous search match |
| `Enter` / `l` | Open the link selector: `[Quote]`, `[Reply]` (backlinks) and `[Link]` (external URLs) |
| `R` | Open the replies-only selector (backlinks) |
| `u` / `Backspace` | Jump back in the link-jump history |
| `i` | Open the selected post's image in the Image Viewer overlay |
| `I` | Toggle inline thread thumbnails on/off (persisted) |
| `o` | Open the selected post in the system browser (OP: `thread/<no>`; reply: `#p<postNo>`) |
| `y` | Copy the selected post's 4chan URL to the clipboard (OSC 52) |
| `b` | Toggle bookmark on this thread |
| `x` | Reveal/mask spoilers (`<s>` text and spoilered images) |
| `r` | Refresh the thread (appends new posts, marks them `[NEW]`, respects 429 cooldown) |
| `h` / `Esc` | Back to the Catalog (`Esc` clears a kept search first) |

Thread footer hints are responsive: `enter links`, `i image` and `I thumbs`
have the highest priority, followed by `R replies`, `u back`, `b bookmark`,
`x spoilers`, `y copy URL`, `o browser` and `r refresh` as terminal width
allows.

## Image Overlay (full-size viewer)

| Key | Action |
| --- | --- |
| `t` | Toggle thumbnail ↔ full-resolution image (videos always show the thumbnail) |
| `o` | Open the full image/video externally (Image Viewer only; Catalog/Thread `o` opens the browser URL instead) |
| `y` | Copy the media URL to the clipboard (OSC 52) |
| `i`, `q` or `Esc` | Close the viewer (cleans up Kitty placements / clears raw protocols) |

## Link Picker / Bookmarks / Prompt overlays

| Context | Keys |
| --- | --- |
| Link picker | `j`/`k`/`↑`/`↓` select · `g`/`G` top/bottom · `1`–`9` activate item · `Enter`/`l`/`o` activate · `Esc`/`q` close |
| Bookmarks | `j`/`k`/`↑`/`↓` select · `g`/`G` top/bottom · `Enter`/`l` open thread · `x`/`d`/`Delete` remove bookmark · `Esc`/`q` close |
| Prompt (filters / go to thread) | Type value · `Enter` submit · `Esc` cancel (returns to Filters when opened from there) |

## Filters Overlay

Reachable from Settings → **Manage filters…** or Command Palette → **Manage
filters…**.

| Key | Action |
| --- | --- |
| `j`/`k` or `↓`/`↑` | Move selection |
| `g` / `G` | First / last row |
| `Enter` / `l` / `Space` | On a filter row: hint (use `x` to remove) · on **Add word filter…** / **Add subject filter…**: open prompt · on the reply toggle: toggle `filter_replies` · on **Clear all local filters**: clear all |
| `x` / `d` / `Delete` | Remove the selected word or subject filter |
| `Esc` / `q` | Close |

## Command Palette

| Key | Action |
| --- | --- |
| Type | Filter commands by title, keywords and hint |
| `↑` / `Ctrl+P` / `Ctrl+K` | Previous command |
| `↓` / `Ctrl+N` / `Ctrl+J` | Next command |
| `Enter` | Run the selected command |
| `Esc` | Close |

Available commands: Switch board, Refresh, Toggle NSFW boards, Toggle spoiler
reveal, Next theme, all eight `Theme: <name>` entries, Open settings, Open
bookmarks, Show help, Toggle bookmark, Open image viewer, Open thread in
browser (Catalog), Open post in browser (Thread View), Toggle inline
thumbnails, Cycle inline thumbnail rows, Manage filters…, Toggle filtered
replies in threads, Add word filter…, Add subject filter…, Clear local filters,
Go to thread number…, Back to board picker / Back to catalog, Quit chantty.

## Settings

| Key | Action |
| --- | --- |
| `j`/`↓`, `k`/`↑` | Select setting |
| `g` / `G` | First / last setting |
| `←` / `h` | Previous value |
| `→` / `l` / `Enter` / `Space` | Next value, toggle, or open action row |
| `Enter` on **External video player** | Edit the player command; `Enter` applies, `Esc` cancels |
| `Esc` / `S` / `q` | Close (changes are applied and saved immediately) |

Settings rows: Theme, Image protocol, Show NSFW boards, Reveal spoilers,
External video player, Default catalog sort, Prefer thumbnails, Hide filtered
replies, Manage filters…, Inline thumbnails, Inline thumbnail rows.

## Mouse

| Action | Result |
| --- | --- |
| Wheel up/down | Scroll lists by one item; scroll the thread viewport by three lines and move selection to the top visible post |
| Left click a row | Select that board, thread or post |
| Click the selected row again | Open the board/thread, or open the post's Link Picker (in Thread View) |
| Header/footer click | Ignored |
| Overlays | Keyboard-only; mouse events are ignored while an overlay is open |

Click coordinates are computed from the stable `lineStarts` table. Inline
thumbnail boxes always reserve their full `inline_thumb_rows` height, so click
and scroll mapping does not shift when thumbnails finish loading.
