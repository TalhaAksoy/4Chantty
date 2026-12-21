package tui

import (
	"encoding/base64"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/api"
	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
	"chantty/internal/models"
)

// ---- In-thread search --------------------------------------------------------------

func TestInThreadSearchLiveNavigationAndFooter(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	h.press("/")
	if !h.m.thread.searching || !h.m.thread.searchInput.Focused() {
		t.Fatal("thread search input not focused")
	}
	if v := h.plainView(); !strings.Contains(v, "n/N next/prev") {
		t.Errorf("footer should show search hints while typing:\n%s", v)
	}
	h.typing("ubuntu")
	if !h.m.thread.searching {
		t.Fatal("typing letters must not trigger thread shortcuts while searching")
	}
	if len(h.m.thread.searchMatches) != 2 {
		t.Fatalf("matches for ubuntu = %v, want 2 posts", h.m.thread.searchMatches)
	}
	// The OP does not mention Ubuntu, so search jumps to the first matching
	// reply (54100205) automatically while typing.
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100205 {
		t.Fatalf("selected after typing = %d, want 54100205", got)
	}
	if view := h.plainView(); !strings.Contains(view, "ubuntu") || !strings.Contains(view, "1/2") {
		t.Errorf("search footer missing input/counter while typing:\n%s", view)
	}
	h.assertLayout()

	// Enter keeps the search, blurs the input and keeps the counter visible.
	h.press("enter")
	if h.m.thread.searching || h.m.thread.searchQuery != "ubuntu" || len(h.m.thread.searchMatches) != 2 {
		t.Fatalf("after enter: searching=%v query=%q matches=%v", h.m.thread.searching, h.m.thread.searchQuery, h.m.thread.searchMatches)
	}
	view := h.plainView()
	if !strings.Contains(view, "/ubuntu") || !strings.Contains(view, "1/2") {
		t.Errorf("committed search footer missing query/counter:\n%s", view)
	}

	// n / N cycle through matches with wrap-around and announce the counter.
	h.press("n")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100206 {
		t.Fatalf("n landed on %d, want 54100206", got)
	}
	if !strings.Contains(h.m.status, "Match 2/2") || !strings.Contains(h.plainView(), "2/2") {
		t.Errorf("status=%q view missing 2/2", h.m.status)
	}
	h.press("n") // wraps to the first match
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100205 {
		t.Fatalf("n wrap landed on %d, want 54100205", got)
	}
	h.press("N") // wraps backwards to the last match
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100206 {
		t.Fatalf("N wrap landed on %d, want 54100206", got)
	}
	if !strings.Contains(h.m.status, "Match 2/2") {
		t.Errorf("status = %q", h.m.status)
	}

	// Search by post number: / re-opens with the previous query, Ctrl+U clears
	// it, then the number selects the matching post.
	h.press("/")
	if h.m.thread.searchInput.Value() != "ubuntu" {
		t.Fatalf("reopened search value = %q", h.m.thread.searchInput.Value())
	}
	h.press("ctrl+u")
	h.typing("54100204")
	if len(h.m.thread.searchMatches) != 1 || h.m.thread.posts[h.m.thread.selected].No != 54100204 {
		t.Fatalf("number search: matches=%v selected=%d", h.m.thread.searchMatches, h.m.thread.posts[h.m.thread.selected].No)
	}
	if !strings.Contains(h.plainView(), "1/1") {
		t.Error("footer missing 1/1 for number search")
	}
	// Esc while typing clears the search and stays in the thread.
	h.press("esc")
	if h.m.thread.searching || h.m.thread.searchQuery != "" || len(h.m.thread.searchMatches) != 0 {
		t.Fatalf("esc did not clear search: searching=%v query=%q", h.m.thread.searching, h.m.thread.searchQuery)
	}
	if h.m.view != viewThread {
		t.Fatalf("esc while searching should stay in thread, view=%v", h.m.view)
	}
	// The search footer disappears and the normal hints come back.
	if view := h.plainView(); strings.Contains(view, "1/1") || !strings.Contains(view, "enter links") {
		t.Error("footer did not return to normal hints after clearing search")
	}

	// Search by filename and by author.
	h.press("/")
	h.typing("distro_choices")
	if len(h.m.thread.searchMatches) == 0 || !containsInt(h.m.thread.searchMatches, 0) {
		t.Fatalf("filename search matches = %v, want OP (0)", h.m.thread.searchMatches)
	}
	h.press("enter")
	if h.m.thread.selected != 0 {
		t.Fatalf("filename match selected = %d, want 0", h.m.thread.selected)
	}
	// Esc (not searching) clears a committed search instead of leaving.
	h.press("esc")
	if h.m.thread.searchQuery != "" || h.m.view != viewThread {
		t.Fatalf("esc on committed search: query=%q view=%v", h.m.thread.searchQuery, h.m.view)
	}
	// A second Esc leaves the thread.
	h.press("esc")
	if h.m.view != viewCatalog {
		t.Fatalf("second esc should leave the thread, view=%v", h.m.view)
	}

	// Author search on the sticky thread (reply from "Mod").
	h.openThreadViaCatalog(54100001)
	h.press("/")
	h.typing("mod")
	if len(h.m.thread.searchMatches) == 0 {
		t.Fatal("author search for mod found nothing")
	}
	if got := h.m.thread.posts[h.m.thread.selected].DisplayName(); got != "Mod" {
		t.Errorf("author search selected %q, want Mod", got)
	}
	h.press("enter")
	h.press("esc") // clear query
	h.press("esc") // leave thread
}

func TestInThreadSearchNoMatchesAndEmptyNavigation(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// n without a query explains how to search.
	h.press("n")
	if !strings.Contains(h.m.status, "Press / to search this thread") {
		t.Errorf("status = %q", h.m.status)
	}

	h.press("/")
	h.typing("zzzznotfound")
	if len(h.m.thread.searchMatches) != 0 {
		t.Fatalf("unexpected matches: %v", h.m.thread.searchMatches)
	}
	if !strings.Contains(h.m.status, "No matches") {
		t.Errorf("status = %q", h.m.status)
	}
	if !strings.Contains(h.plainView(), "0/0") {
		t.Error("footer should show 0/0 for no matches")
	}
	h.press("enter")
	if h.m.thread.searching {
		t.Fatal("enter should commit even with no matches")
	}
	h.press("n")
	if !strings.Contains(h.m.status, "No matches") {
		t.Errorf("status after n with no matches = %q", h.m.status)
	}
	// Leaving the thread resets search state.
	h.press("esc") // clear committed query
	h.press("esc") // leave
	if h.m.view != viewCatalog || h.m.thread.searchQuery != "" || h.m.thread.searchMatches != nil {
		t.Fatalf("thread search state leaked after leaving: query=%q", h.m.thread.searchQuery)
	}
}

func containsInt(xs []int, v int) bool {
	for _, x := range xs {
		if x == v {
			return true
		}
	}
	return false
}

// ---- External links, reply links and OSC 52 yank ----------------------------------------

func TestLinkPickerExternalLinksRepliesAndYank(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// 54100203 (index 3) has an external link and one reply (backlink).
	h.selectThreadPost(3)
	h.press("enter")
	if h.m.overlay != overlayLinkPicker || len(h.m.linkItems) != 2 {
		t.Fatalf("overlay=%v items=%d, want picker with [Link] + [Reply]", h.m.overlay, len(h.m.linkItems))
	}
	view := h.plainView()
	for _, want := range []string{
		"Links in No.54100203", "[Link]", "https://nixos.org/learn/", "nixos.org",
		"[Reply]", ">>54100204", "reply in this thread",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("link picker missing %q", want)
		}
	}
	h.assertLayout()

	// Selecting the [Link] item hands the URL itself to the ExternalOpener
	// (no download, player empty).
	h.press("1")
	targets, players := h.opener.calls()
	if len(targets) != 1 || targets[0] != "https://nixos.org/learn/" || players[0] != "" {
		t.Fatalf("external link opener calls = %v / %v", targets, players)
	}
	if !strings.Contains(h.m.status, "Opened link https://nixos.org/learn/ externally") || h.m.statusK != statusOK {
		t.Fatalf("status = %q kind=%v", h.m.status, h.m.statusK)
	}
	if h.m.overlay != overlayNone || h.m.thread.selected != 3 {
		t.Fatalf("opening an external link should not move selection: overlay=%v selected=%d", h.m.overlay, h.m.thread.selected)
	}

	// Reopen and pick the [Reply] item: jumps forward to the reply and pushes
	// history so u returns.
	h.press("enter")
	h.press("j")
	if h.m.linkCursor != 1 || h.m.linkItems[1].Kind != linkKindReply {
		t.Fatalf("link cursor/kind wrong: %d %+v", h.m.linkCursor, h.m.linkItems)
	}
	h.press("enter")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100204 {
		t.Fatalf("reply link landed on %d, want 54100204", got)
	}
	if len(h.m.thread.history) != 1 || h.m.thread.history[0] != 54100203 {
		t.Fatalf("history = %v, want [54100203]", h.m.thread.history)
	}
	if !strings.Contains(h.m.status, "Jumped to No.54100204") {
		t.Errorf("status = %q", h.m.status)
	}
	h.press("u")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100203 {
		t.Fatalf("u landed on %d, want 54100203", got)
	}

	// R on a post with no backlinks explains there are no replies.
	h.selectThreadPost(7)
	h.press("R")
	if h.m.overlay != overlayNone || !strings.Contains(h.m.status, "no replies quoting it") {
		t.Fatalf("R on leaf post: overlay=%v status=%q", h.m.overlay, h.m.status)
	}

	// y copies the selected post's canonical 4chan URL via OSC 52.
	h.selectThreadPost(1) // 54100201
	h.press("y")
	if h.m.status != "Copied URL" || h.m.statusK != statusOK {
		t.Fatalf("yank status = %q kind=%v", h.m.status, h.m.statusK)
	}
	raw := h.takeRaw() // y writes the OSC 52 sequence directly to the output
	const wantURL = "https://boards.4chan.org/g/thread/54100002#p54100201"
	seq, payload, ok := extractOSC52(raw)
	if !ok || seq != "c" {
		t.Fatalf("no OSC 52 clipboard sequence in raw output: %q", raw[:min(160, len(raw))])
	}
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil || string(decoded) != wantURL {
		t.Fatalf("OSC 52 payload = %q (%v), want %q", decoded, err, wantURL)
	}
	// The sequence is emitted once.
	if again := h.takeRaw(); strings.Contains(again, "]52;") {
		t.Error("OSC 52 sequence repeated")
	}
	h.assertLayout()

	// Tmux passthrough wraps the sequence with doubled ESCs.
	tmux := osc52Copy(wantURL, true)
	if !strings.HasPrefix(tmux, "\x1bPtmux;\x1b\x1b]52;c;") || !strings.HasSuffix(tmux, "\x1b\\") {
		t.Errorf("tmux OSC 52 wrapper malformed: %q", tmux[:min(40, len(tmux))])
	}
	if plain := osc52Copy(wantURL, false); strings.Contains(plain, "tmux") {
		t.Errorf("non-tmux OSC 52 unexpectedly wrapped: %q", plain)
	}
}

// extractOSC52 finds ESC ] 52 ; <selection> ; <base64> BEL in s.
func extractOSC52(s string) (selection, payload string, ok bool) {
	const prefix = "\x1b]52;"
	i := strings.Index(s, prefix)
	if i < 0 {
		return "", "", false
	}
	rest := s[i+len(prefix):]
	bel := strings.IndexByte(rest, '\x07')
	if bel < 0 {
		return "", "", false
	}
	body := rest[:bel]
	semi := strings.IndexByte(body, ';')
	if semi < 0 {
		return "", "", false
	}
	return body[:semi], body[semi+1:], true
}

// ---- Per-post wrap cache -----------------------------------------------------------------

func TestWrapCacheInvalidationAndReuse(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)
	ts := &h.m.thread

	if len(ts.wrapCache) != 8 {
		t.Fatalf("wrap cache entries = %d, want 8 posts", len(ts.wrapCache))
	}
	opKey := wrapKey{postNo: 54100002, width: h.m.width, reveal: false}
	if e := ts.wrapCache[opKey]; e == nil || !e.hasSelected {
		t.Fatalf("selected OP should have a cached selected variant: %+v", e)
	}
	otherKey := wrapKey{postNo: 54100203, width: h.m.width, reveal: false}
	if e := ts.wrapCache[otherKey]; e == nil || !e.hasBody || e.hasSelected {
		t.Fatalf("unselected reply should have only a body variant cached: %+v", e)
	}

	// White-box proof that rendering reuses the cached lines: overwrite one
	// entry's body variant and re-render.
	entry := ts.wrapCache[otherKey]
	entry.body = []string{"CACHED-BODY-SENTINEL"}
	entry.hasBody = true
	lines, _ := h.m.buildThreadLines()
	text := stripANSI(strings.Join(lines, "\n"))
	if !strings.Contains(text, "CACHED-BODY-SENTINEL") {
		t.Fatal("buildThreadLines did not reuse cached wrapped body lines")
	}
	if strings.Contains(text, "NixOS if you want to learn something new.") {
		t.Fatal("wrapped body was recomputed instead of using the cache")
	}
	// Repeated renders for scrolling/selection changes do not grow the cache.
	if len(ts.wrapCache) != 8 {
		t.Fatalf("cache grew on re-render: %d", len(ts.wrapCache))
	}

	// Selecting the post lazily adds the selected variant (computed fresh,
	// not polluted by the body-variant sentinel).
	h.selectThreadPost(3)
	selectedText := h.threadText()
	if strings.Contains(selectedText, "CACHED-BODY-SENTINEL") {
		t.Fatal("selected variant reused the body-sentinel cache entry")
	}
	if !strings.Contains(selectedText, "NixOS if you want to learn something new.") {
		t.Fatal("selected variant missing real wrapped text")
	}
	if e := ts.wrapCache[otherKey]; e == nil || !e.hasSelected {
		t.Fatal("selected variant was not cached")
	}

	// Revealing spoilers invalidates the cache: new keys carry reveal=true and
	// sentinel content is gone.
	h.press("x")
	if ts.wrapCacheReveal != true {
		t.Fatal("wrap cache reveal flag not updated")
	}
	if len(ts.wrapCache) != 8 {
		t.Fatalf("cache entries after reveal toggle = %d, want 8", len(ts.wrapCache))
	}
	for k := range ts.wrapCache {
		if k.reveal != true || k.width != h.m.width {
			t.Fatalf("stale cache key after reveal toggle: %+v", k)
		}
	}
	if strings.Contains(h.threadText(), "CACHED-BODY-SENTINEL") {
		t.Fatal("stale cached text survived a reveal toggle")
	}

	// Width change invalidates the cache as well.
	cmd := h.send(tea.WindowSizeMsg{Width: 100, Height: 36})
	h.pump(cmd)
	if ts.wrapCacheWidth != 100 {
		t.Fatalf("wrapCacheWidth = %d, want 100", ts.wrapCacheWidth)
	}
	if len(ts.wrapCache) != 8 {
		t.Fatalf("cache entries after resize = %d, want 8", len(ts.wrapCache))
	}
	for k := range ts.wrapCache {
		if k.width != 100 || k.reveal != true {
			t.Fatalf("stale cache key after resize: %+v", k)
		}
	}

	// Theme change invalidates the cache too (ANSI colors are baked in).
	h.press(":")
	h.typing("mocha")
	h.press("enter")
	if ts.wrapCacheTheme != "mocha" || len(ts.wrapCache) != 8 {
		t.Fatalf("wrap cache not rebuilt for theme: theme=%q entries=%d", ts.wrapCacheTheme, len(ts.wrapCache))
	}

	// Loading another thread starts from an empty cache.
	h.press("esc") // leave thread
	h.openThreadViaCatalog(54100003)
	if len(h.m.thread.wrapCache) != 6 {
		t.Fatalf("new thread cache entries = %d, want 6", len(h.m.thread.wrapCache))
	}
	if _, ok := h.m.thread.wrapCache[wrapKey{postNo: 54100203, width: h.m.width, reveal: false}]; ok {
		t.Fatal("previous thread's cache entries leaked into the new thread")
	}
}

// ---- Filter replies / Filters overlay ----------------------------------------------------

func TestFilterRepliesCollapseAndExpand(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	h.m.lib.AddWordFilter("ubuntu")
	h.m.afterFilterChange()

	// Default filter_replies=false: replies stay fully visible.
	if h.m.cfg.FilterReplies {
		t.Fatal("filter_replies should default to false")
	}
	all := h.threadText()
	if !strings.Contains(all, "Ubuntu is fine too") || !strings.Contains(all, "Mint is just Ubuntu") {
		t.Fatal("replies should be visible while filter_replies is off")
	}

	// Turning it on collapses matching non-selected replies to one line each.
	if cmd := h.m.setFilterReplies(true); cmd == nil {
		t.Fatal("setFilterReplies should persist config")
	} else {
		h.pump(cmd)
	}
	if !h.loadConfig().FilterReplies {
		t.Fatal("filter_replies=true not persisted")
	}
	collapsed := h.threadText()
	if strings.Contains(collapsed, "Ubuntu is fine too") || strings.Contains(collapsed, "Mint is just Ubuntu") {
		t.Fatalf("matching reply bodies still visible while collapsed:\n%s", collapsed)
	}
	for _, want := range []string{
		`Reply No.54100205 hidden by local filter "ubuntu"`,
		`Reply No.54100206 hidden by local filter "ubuntu"`,
		"select to expand",
	} {
		if !strings.Contains(collapsed, want) {
			t.Errorf("collapsed reply text missing %q", want)
		}
	}
	// The OP is never collapsed, and unrelated replies keep their text.
	if !strings.Contains(collapsed, "Which distro should I install?") || !strings.Contains(collapsed, "Report back after a week.") {
		t.Error("non-matching posts were collapsed unexpectedly")
	}

	// Selecting a collapsed reply expands it in place; moving away collapses
	// it again while expanding the next selected reply.
	h.selectThreadPost(5)
	expanded := h.threadText()
	if !strings.Contains(expanded, "Ubuntu is fine too") {
		t.Error("selected filtered reply should expand")
	}
	if strings.Contains(expanded, "Mint is just Ubuntu") {
		t.Error("unselected filtered reply should stay collapsed")
	}
	h.press("j") // select 54100206
	expanded = h.threadText()
	if !strings.Contains(expanded, "Mint is just Ubuntu") {
		t.Error("newly selected filtered reply should expand")
	}
	if strings.Contains(expanded, "Ubuntu is fine too") {
		t.Error("previously selected reply should collapse again")
	}

	// Toggling via the command palette persists and restores full display.
	h.press(":")
	h.typing("filtered replies")
	h.press("enter")
	if h.m.cfg.FilterReplies || h.loadConfig().FilterReplies {
		t.Fatal("palette toggle did not turn filter_replies off")
	}
	if text := h.threadText(); !strings.Contains(text, "Ubuntu is fine too") || !strings.Contains(text, "Mint is just Ubuntu") {
		t.Error("replies not restored after disabling filter_replies")
	}

	// Removing the filter also restores normal rendering when re-enabled.
	h.m.setFilterReplies(true)
	h.m.lib.RemoveWordFilter("ubuntu")
	h.m.afterFilterChange()
	if text := h.threadText(); !strings.Contains(text, "Ubuntu is fine too") || strings.Contains(text, "hidden by local filter") {
		t.Error("removing the filter should un-collapse replies")
	}
}

func TestFiltersOverlayCRUDAndPersistence(t *testing.T) {
	h := newHarness(t, "g")
	h.boot() // /g/ catalog loaded (12 threads)

	// Open Settings, move to "Manage filters…" (row index 8) and Enter.
	h.press("S")
	for i := 0; i < 8; i++ {
		h.press("j")
	}
	if view := h.plainView(); !strings.Contains(view, "Manage filters…") {
		t.Fatalf("settings view missing Manage filters row:\n%s", view)
	}
	h.press("enter")
	if h.m.overlay != overlayFilters {
		t.Fatalf("overlay = %v, want filters", h.m.overlay)
	}
	view := h.plainView()
	for _, want := range []string{"Filters · 0 active", "Word filters (0)", "Subject filters (0)", "+ Add word filter…", "+ Add subject filter…", "Hide matching replies in threads: off", "Clear all local filters"} {
		if !strings.Contains(view, want) {
			t.Errorf("filters overlay missing %q", want)
		}
	}
	h.assertLayout()

	// Cursor is on "+ Add word filter…": Enter opens the prompt; submitting
	// returns to the Filters overlay (not to the catalog).
	h.press("enter")
	if h.m.overlay != overlayPrompt || h.m.promptKind != promptWordFilter {
		t.Fatalf("prompt not open: overlay=%v kind=%v", h.m.overlay, h.m.promptKind)
	}
	h.typing("Linux")
	h.press("enter")
	if h.m.overlay != overlayFilters {
		t.Fatalf("after adding a filter from the overlay, overlay = %v, want filters", h.m.overlay)
	}
	if len(h.m.lib.WordFilters) != 1 || h.m.lib.WordFilters[0] != "linux" {
		t.Fatalf("word filters = %v", h.m.lib.WordFilters)
	}
	if lib := h.loadLibrary(); len(lib.WordFilters) != 1 || lib.WordFilters[0] != "linux" {
		t.Fatalf("word filter not persisted: %v", lib.WordFilters)
	}
	view = h.plainView()
	for _, want := range []string{"Filters · 1 active", `[word] "linux"`, "Word filters (1)"} {
		if !strings.Contains(view, want) {
			t.Errorf("filters overlay after add missing %q", want)
		}
	}
	if h.m.catalog.hiddenByFilters != 1 || len(h.m.catalog.visible) != 11 {
		t.Fatalf("catalog filter state: hidden=%d visible=%d, want 1/11", h.m.catalog.hiddenByFilters, len(h.m.catalog.visible))
	}
	h.assertLayout()

	// Rows are now: [0] word linux, [1] Add word. Add a second word filter.
	h.press("j")
	if h.m.filterCursor != 1 {
		t.Fatalf("filter cursor = %d, want 1 (Add word)", h.m.filterCursor)
	}
	h.press("enter")
	h.typing("nixos")
	h.press("enter")
	if len(h.m.lib.WordFilters) != 2 || h.m.lib.WordFilters[0] != "linux" || h.m.lib.WordFilters[1] != "nixos" {
		t.Fatalf("word filters = %v", h.m.lib.WordFilters)
	}
	if !strings.Contains(h.plainView(), `[word] "nixos"`) {
		t.Error("second word filter not listed")
	}

	// Cancel a prompt with Esc: returns to the overlay with nothing added.
	h.press("j") // cursor 0 again after prompt return -> this selects nixos (idx 0? check)
	// The prompt return resets the cursor to 0 (first word filter), so move to Add word (index 2).
	h.m.filterCursor = 2
	h.press("enter")
	if h.m.overlay != overlayPrompt {
		t.Fatal("add word prompt did not open")
	}
	h.typing("temporary")
	h.press("esc")
	if h.m.overlay != overlayFilters || len(h.m.lib.WordFilters) != 2 {
		t.Fatalf("cancel should return to filters with no change: overlay=%v filters=%v", h.m.overlay, h.m.lib.WordFilters)
	}
	if !strings.Contains(h.m.status, "Canceled") {
		t.Errorf("status = %q", h.m.status)
	}

	// Delete individual word filter "linux" with x (cursor at 0).
	h.m.filterCursor = 0
	h.press("x")
	if len(h.m.lib.WordFilters) != 1 || h.m.lib.WordFilters[0] != "nixos" {
		t.Fatalf("after removing linux: %v", h.m.lib.WordFilters)
	}
	if lib := h.loadLibrary(); len(lib.WordFilters) != 1 || lib.WordFilters[0] != "nixos" {
		t.Fatalf("removal not persisted: %v", lib.WordFilters)
	}
	if h.m.catalog.hiddenByFilters != 0 || len(h.m.catalog.visible) != 12 {
		t.Fatalf("after removing linux: hidden=%d visible=%d", h.m.catalog.hiddenByFilters, len(h.m.catalog.visible))
	}
	if strings.Contains(h.plainView(), `[word] "linux"`) {
		t.Error("removed word filter still listed")
	}

	// Add a subject filter. Rows: [0] word nixos, [1] Add word, [2] Add subject.
	h.press("j") // 1
	h.press("j") // 2
	if h.m.filterCursor != 2 {
		t.Fatalf("cursor = %d, want 2 (Add subject)", h.m.filterCursor)
	}
	h.press("enter")
	if h.m.promptKind != promptSubjectFilter {
		t.Fatalf("prompt kind = %v, want subject filter", h.m.promptKind)
	}
	h.typing("Home Server")
	h.press("enter")
	if len(h.m.lib.SubjectFilters) != 1 || h.m.lib.SubjectFilters[0] != "home server" {
		t.Fatalf("subject filters = %v", h.m.lib.SubjectFilters)
	}
	if lib := h.loadLibrary(); len(lib.SubjectFilters) != 1 || lib.SubjectFilters[0] != "home server" {
		t.Fatalf("subject filter not persisted: %v", lib.SubjectFilters)
	}
	if h.m.catalog.hiddenByFilters != 1 || len(h.m.catalog.visible) != 11 {
		t.Fatalf("subject filter did not hide the home server thread: hidden=%d visible=%d", h.m.catalog.hiddenByFilters, len(h.m.catalog.visible))
	}
	for _, th := range h.m.catalog.visible {
		if th.No == 54100006 {
			t.Fatal("subject-filtered thread still in catalog")
		}
	}
	if view := h.plainView(); !strings.Contains(view, `[subject] "home server"`) {
		t.Error("subject filter not listed")
	}

	// Toggle reply collapsing from the overlay. Rows: [0] word nixos,
	// [1] Add word, [2] subject, [3] Add subject, [4] toggle, [5] clear.
	h.m.filterCursor = 4
	h.press("enter")
	if !h.m.cfg.FilterReplies || !h.loadConfig().FilterReplies {
		t.Fatal("overlay toggle did not enable filter_replies")
	}
	if !strings.Contains(h.plainView(), "Hide matching replies in threads: on") {
		t.Error("toggle value not updated in overlay")
	}
	h.assertLayout()

	// Delete the subject filter with d (aliases x).
	h.m.filterCursor = 2
	h.press("d")
	if len(h.m.lib.SubjectFilters) != 0 {
		t.Fatalf("subject filter not removed: %v", h.m.lib.SubjectFilters)
	}
	// Remaining rows: [0] word nixos, [1] add word, [2] add subject, [3] toggle, [4] clear.
	h.m.filterCursor = 4
	h.press("enter")
	if len(h.m.lib.WordFilters) != 0 || len(h.m.lib.SubjectFilters) != 0 {
		t.Fatalf("clear all left filters: %v / %v", h.m.lib.WordFilters, h.m.lib.SubjectFilters)
	}
	if lib := h.loadLibrary(); len(lib.WordFilters) != 0 || len(lib.SubjectFilters) != 0 {
		t.Fatalf("cleared filters not persisted: %+v", lib)
	}
	if len(h.m.catalog.visible) != 12 || h.m.catalog.hiddenByFilters != 0 {
		t.Fatalf("catalog not restored after clear: visible=%d hidden=%d", len(h.m.catalog.visible), h.m.catalog.hiddenByFilters)
	}
	if !strings.Contains(h.m.status, "Cleared all local") {
		t.Errorf("status = %q", h.m.status)
	}
	h.assertLayout()
	h.press("esc")
	if h.m.overlay != overlayNone {
		t.Fatal("esc did not close filters overlay")
	}

	// The command palette entry opens the same overlay.
	h.press(":")
	h.typing("manage filters")
	if len(h.m.paletteItems) == 0 || !strings.Contains(h.m.paletteItems[h.m.paletteCur].Title, "Manage filters") {
		t.Fatalf("palette filter = %+v", h.m.paletteItems)
	}
	h.press("enter")
	if h.m.overlay != overlayFilters {
		t.Fatalf("palette did not open filters overlay: overlay=%v", h.m.overlay)
	}
	h.press("esc")
}

// ---- Kitty placeholders, thumbnail-first and cleanup --------------------------------------

// thumbFirstProvider serves distinct thumbnail and full-size URLs from the
// embedded demo images so thumbnail-first behavior can be tested offline.
type thumbFirstProvider struct {
	*api.DemoProvider
}

func (p *thumbFirstProvider) ImageURLs(board string, post models.Post) (thumbURL, fullURL string) {
	if post.DemoImage == "" {
		return "", ""
	}
	return "embedded://demo3.png", "embedded://demo1.png"
}

func TestThumbnailFirstAndKittyPlaceholderLifecycle(t *testing.T) {
	h := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
	h.m.provider = &thumbFirstProvider{DemoProvider: h.provider}
	h.boot()
	h.openThreadViaCatalog(54100002)

	// prefer_thumbnail defaults to true: live-style distinct URLs open the
	// thumbnail first using a Kitty Unicode-placeholder placement.
	h.takeRaw() // drop inline-thumbnail protocol output from opening the thread
	h.press("i")
	ov := h.m.image
	if ov == nil || ov.state != imgStateReady || ov.protocol != media.Kitty {
		t.Fatalf("image not ready as kitty placeholders: %+v", ov)
	}
	if !ov.showThumb || ov.activeURL != "embedded://demo3.png" {
		t.Fatalf("thumbnail-first not applied: showThumb=%v active=%q", ov.showThumb, ov.activeURL)
	}
	firstID := ov.kittyID
	raw := h.takeRaw() // overlay transmit is written directly to protocol output
	if !strings.Contains(raw, fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d", firstID)) {
		t.Errorf("missing kitty placeholder transmit for id %d: %q", firstID, raw[:min(120, len(raw))])
	}
	view := h.plainView()
	if !strings.Contains(view, "[thumbnail]") {
		t.Error("overlay title should say [thumbnail]")
	}
	if !strings.Contains(view, string(media.KittyPlaceholderRune)) {
		t.Error("frame missing U+10EEEE placeholder cells")
	}
	// The placeholder foreground color encodes the 24-bit image ID.
	idSGR := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", (firstID>>16)&0xFF, (firstID>>8)&0xFF, firstID&0xFF)
	if !strings.Contains(ov.content, idSGR) {
		t.Errorf("placeholder cells missing image-ID foreground color %q", idSGR)
	}
	h.assertLayout()

	// t switches to full resolution: old placement is deleted, a new image ID
	// is used, and the new transmit follows the delete in the frame.
	h.press("t")
	ov = h.m.image
	if ov == nil || ov.state != imgStateReady || ov.showThumb || ov.activeURL != "embedded://demo1.png" {
		t.Fatalf("toggle to full failed: %+v", ov)
	}
	if ov.kittyID == firstID {
		t.Fatal("switching images should allocate a new kitty image ID")
	}
	raw = h.takeRaw()
	delPos := strings.Index(raw, media.KittyDelete(firstID))
	txPos := strings.Index(raw, fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d", ov.kittyID))
	if delPos < 0 || txPos < 0 || delPos > txPos {
		t.Fatalf("switching images should delete id %d before transmitting id %d (del=%d tx=%d, raw=%q)", firstID, ov.kittyID, delPos, txPos, raw[:min(120, len(raw))])
	}
	if !strings.Contains(h.plainView(), "[full image]") {
		t.Error("overlay title should say [full image] after toggle")
	}
	secondID := ov.kittyID

	// q inside the image viewer closes the overlay (same cleanup path as Esc).
	h.press("q")
	if h.m.image != nil || h.m.overlay != overlayNone {
		t.Fatalf("q should close the image overlay: image=%v overlay=%v", h.m.image, h.m.overlay)
	}
	raw = h.takeRaw()
	if !strings.Contains(raw, media.KittyDelete(secondID)) {
		t.Errorf("closing overlay missing Kitty delete for id %d: %q", secondID, raw[:min(120, len(raw))])
	}

	// Ctrl+C while the overlay is open quits: the overlay is closed first so
	// the delete command rides on one final frame, then quitAfterCleanupMsg
	// asks Update to actually exit.
	h2 := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
	h2.boot()
	h2.openThreadViaCatalog(54100002)
	h2.takeRaw()
	h2.press("i")
	id := h2.m.image.kittyID
	cmd := h2.pressRaw("ctrl+c")
	if h2.m.image != nil || h2.m.overlay != overlayNone {
		t.Fatalf("ctrl+c cleanup should close the overlay first: image=%v overlay=%v", h2.m.image, h2.m.overlay)
	}
	h2.pump(cmd) // runs the short cleanup tick and sends quitAfterCleanupMsg
	raw = h2.takeRaw()
	if !strings.Contains(raw, media.KittyDelete(id)) {
		t.Errorf("ctrl+c cleanup missing KittyDelete(%d): %q", id, raw[:min(120, len(raw))])
	}
}

func TestRawImageProtocolsForceClearScreen(t *testing.T) {
	hasClear := func(msgs []tea.Msg) bool {
		for _, m := range msgs {
			// tea.ClearScreen() returns an unexported message type; compare
			// against it with reflect.DeepEqual.
			if reflect.DeepEqual(m, tea.ClearScreen()) {
				return true
			}
		}
		return false
	}
	for _, proto := range []string{"sixel", "iterm2"} {
		t.Run(proto+" open switch close", func(t *testing.T) {
			h := newHarness(t, "g")
			h.m.provider = &thumbFirstProvider{DemoProvider: h.provider}
			h.m.cfg.ImageProtocol = proto
			h.boot()
			h.openThreadViaCatalog(54100002)

			// Opening: ClearScreen is batched with the image load command.
			cmd := h.pressRaw("i")
			if !hasClear(runCmd(cmd)) {
				t.Fatalf("opening %s overlay did not include tea.ClearScreen", proto)
			}
			// pump() re-runs the same load/render commands; no network is used
			// because the provider serves embedded:// demo images.
			h.pump(cmd)
			ov := h.m.image
			if ov == nil || ov.state != imgStateReady || string(ov.protocol) != proto {
				t.Fatalf("overlay not ready after open: %+v", ov)
			}

			// Switching thumbnail ↔ full: ClearScreen + load.
			cmd = h.pressRaw("t")
			if !hasClear(runCmd(cmd)) {
				t.Fatalf("switching %s image did not include tea.ClearScreen", proto)
			}
			h.pump(cmd)
			if h.m.image == nil || h.m.image.state != imgStateReady {
				t.Fatalf("image not ready after switch: %+v", h.m.image)
			}

			// Closing: ClearScreen forces a clean repaint over the old pixels.
			cmd = h.pressRaw("esc")
			if h.m.overlay != overlayNone {
				t.Fatalf("esc did not close overlay: %v", h.m.overlay)
			}
			if !hasClear(runCmd(cmd)) {
				t.Fatalf("closing %s overlay did not include tea.ClearScreen", proto)
			}
		})
	}
}

func TestPreferThumbnailSettingOffAndConfig(t *testing.T) {
	h := newHarness(t, "g")
	h.m.provider = &thumbFirstProvider{DemoProvider: h.provider}
	h.boot()
	h.openThreadViaCatalog(54100002)

	// Default on: thumbnail first.
	h.press("i")
	if ov := h.m.image; ov == nil || !ov.showThumb || ov.activeURL != "embedded://demo3.png" {
		t.Fatalf("default thumbnail-first: %+v", ov)
	}
	h.press("esc")

	// Toggle off via Settings row "Prefer thumbnails" (index 6).
	h.press("S")
	for i := 0; i < 6; i++ {
		h.press("j")
	}
	if view := h.plainView(); !strings.Contains(view, "Prefer thumbnails") || !strings.Contains(view, "on (default)") {
		t.Fatalf("settings view missing Prefer thumbnails row:\n%s", view)
	}
	h.press("right")
	if h.m.cfg.Media.PreferThumbnail || h.loadConfig().Media.PreferThumbnail {
		t.Fatal("Prefer thumbnails not toggled off/persisted")
	}
	if !strings.Contains(h.m.status, "Prefer thumbnails: off") {
		t.Errorf("status = %q", h.m.status)
	}
	if !strings.Contains(h.plainView(), "off") {
		t.Error("settings value did not update to off")
	}
	h.press("S") // close

	// With prefer_thumbnail off, the full-size URL is fetched directly.
	h.press("i")
	if ov := h.m.image; ov == nil || ov.showThumb || ov.activeURL != "embedded://demo1.png" {
		t.Fatalf("prefer_thumbnail=false should open full URL: %+v", ov)
	}
	if !strings.Contains(h.plainView(), "[full image]") {
		t.Error("overlay should label full image")
	}
	h.press("esc")
}

func TestYankMediaURLInImageOverlay(t *testing.T) {
	h := newHarness(t, "g")
	h.m.provider = &thumbFirstProvider{DemoProvider: h.provider}
	h.boot()
	h.openThreadViaCatalog(54100002)
	h.press("i") // thumbnail active, full URL is the media URL
	h.takeRaw()  // drop the overlay's Kitty transmit if any
	h.press("y")
	if h.m.status != "Copied URL" || h.m.statusK != statusOK {
		t.Fatalf("status = %q", h.m.status)
	}
	raw := h.takeRaw()
	_, payload, ok := extractOSC52(raw)
	if !ok {
		t.Fatalf("image overlay yank did not emit OSC 52: %q", raw[:min(120, len(raw))])
	}
	decoded, _ := base64.StdEncoding.DecodeString(payload)
	if string(decoded) != "embedded://demo1.png" {
		t.Fatalf("copied media URL = %q, want the full media URL", decoded)
	}
	h.press("esc")
}

// ---- 429 footer status / settings rows ----------------------------------------------------

func TestRateLimitedErrorsUseStandaloneFooterMessage(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	h.m.thread.refreshing = true
	h.pump(h.send(threadLoadedMsg{board: "g", no: 54100002, refresh: true, err: &api.RateLimitError{RetryAfter: 5 * time.Second}}))
	if h.m.status != "Rate limited — retry in 5s" || h.m.statusK != statusErr {
		t.Fatalf("thread 429 status = %q kind=%v", h.m.status, h.m.statusK)
	}
	if len(h.m.thread.posts) != 8 {
		t.Fatal("rate-limited refresh should keep cached posts")
	}
	if !strings.Contains(h.plainView(), "Rate limited — retry in 5s") {
		t.Error("footer does not show retry message")
	}
	h.assertLayout()

	// Catalog 429: standalone message too, old threads kept on refresh.
	h.m.catalog.loading = true
	h.pump(h.send(catalogLoadedMsg{board: "g", err: &api.RateLimitError{RetryAfter: 12 * time.Second}}))
	if h.m.status != "Rate limited — retry in 12s" || h.m.statusK != statusErr {
		t.Fatalf("catalog 429 status = %q kind=%v", h.m.status, h.m.statusK)
	}
	if len(h.m.catalog.threads) != 12 || !h.m.catalog.loaded {
		t.Fatal("failed catalog refresh should keep existing threads")
	}

	// Boards 429 on a cold start.
	h2 := newHarness(t, "")
	h2.m.boards.loading = true
	h2.pump(h2.send(boardsLoadedMsg{err: &api.RateLimitError{RetryAfter: 30 * time.Second}}))
	if h2.m.status != "Rate limited — retry in 30s" || h2.m.boards.loaded {
		t.Fatalf("boards 429: status=%q loaded=%v", h2.m.status, h2.m.boards.loaded)
	}
	if h2.m.loading {
		t.Error("loading stuck after 429")
	}
	// userError formatting rounds fractional seconds up.
	if got := userError(fmt.Errorf("wrapped: %w", &api.RateLimitError{RetryAfter: 1500 * time.Millisecond})); got != "Rate limited — retry in 2s" {
		t.Errorf("userError = %q", got)
	}
}

func TestSprint2SettingsRows(t *testing.T) {
	h := newHarness(t, "")
	h.boot()
	h.press("S")
	view := h.plainView()
	for _, want := range []string{"Default catalog sort", "Prefer thumbnails", "Hide filtered replies", "Manage filters…", "on (default)", "off (default)"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings view missing %q", want)
		}
	}
	// Row 7: Hide filtered replies toggles via Enter and right.
	for i := 0; i < 7; i++ {
		h.press("j")
	}
	if h.m.settingsCursor != 7 {
		t.Fatalf("settings cursor = %d, want 7", h.m.settingsCursor)
	}
	h.press("right")
	if !h.m.cfg.FilterReplies || !h.loadConfig().FilterReplies {
		t.Fatal("Hide filtered replies toggle failed")
	}
	if !strings.Contains(h.plainView(), "on (collapsed)") {
		t.Error("settings value did not update to on (collapsed)")
	}
	// Row 8: Manage filters opens the filters overlay.
	h.press("j")
	h.press("enter")
	if h.m.overlay != overlayFilters {
		t.Fatalf("Manage filters action: overlay=%v", h.m.overlay)
	}
	h.press("esc")
	if h.m.overlay != overlayNone {
		t.Fatalf("closing filters overlay: overlay=%v", h.m.overlay)
	}
}

// ---- Fast --board startup with the cached board list --------------------------------------

type boardRequestLog struct {
	mu    sync.Mutex
	paths []string
}

func (l *boardRequestLog) add(p string) {
	l.mu.Lock()
	l.paths = append(l.paths, p)
	l.mu.Unlock()
}

func (l *boardRequestLog) get() []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]string(nil), l.paths...)
}

const (
	testServerBoardsJSON = `{"boards":[
		{"board":"g","title":"Technology","ws_board":1,"meta_description":"Technology","spoilers":1},
		{"board":"b","title":"Random","ws_board":0,"meta_description":"NSFW"}
	]}`
	testServerCatalogJSON = `[{"page":1,"threads":[{"no":1001,"now":"12/21/26(Mon)08:12:00","name":"Anonymous","com":"OP from server","time":1797840720,"resto":0,"sticky":1,"replies":0,"images":0}]}]`
)

func newBoardCacheServer(t *testing.T) (*httptest.Server, *boardRequestLog) {
	t.Helper()
	log := &boardRequestLog{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		log.add(r.URL.Path)
		switch r.URL.Path {
		case "/boards.json":
			_, _ = w.Write([]byte(testServerBoardsJSON))
		case "/g/catalog.json":
			_, _ = w.Write([]byte(testServerCatalogJSON))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, log
}

func storeTestBoardCache(t *testing.T, path string, at time.Time) {
	t.Helper()
	cache := &api.BoardCache{Path: path, TTL: api.BoardsCacheTTL, Now: func() time.Time { return at }}
	boards := []models.Board{
		{Board: "g", Title: "Technology", WSBoard: 1, Spoilers: true},
		{Board: "b", Title: "Random", WSBoard: 0},
	}
	if err := cache.Store(boards, at); err != nil {
		t.Fatalf("store board cache: %v", err)
	}
}

func newLiveHarnessForBoard(t *testing.T, srv *httptest.Server, cachePath string, now time.Time, initialBoard string) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{
		t:        t,
		dir:      dir,
		cfgPath:  filepath.Join(dir, "config.toml"),
		libPath:  filepath.Join(dir, "library.toml"),
		opener:   &fakeOpener{},
		cacheDir: filepath.Join(dir, "cache"),
		raw:      &rawSink{},
	}
	provider := api.NewLiveProvider(api.LiveOptions{
		BaseURL:         srv.URL,
		Client:          srv.Client(),
		Limiter:         api.NewRateLimiter(time.Millisecond),
		BoardsCachePath: cachePath,
		Now:             func() time.Time { return now },
	})
	mgr := media.NewManager(media.Options{
		CacheDir:  h.cacheDir,
		LookupEnv: func(string) string { return "" },
		Opener:    h.opener,
		GOOS:      "linux",
	})
	h.m = NewModel(Options{
		Config:       config.Default(),
		ConfigPath:   h.cfgPath,
		Library:      library.New(),
		LibraryPath:  h.libPath,
		Provider:     provider,
		Media:        mgr,
		InitialBoard: initialBoard,
		RawOutput:    h.raw,
	})
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return h
}

func TestCachedBoardsFastBoardStartup(t *testing.T) {
	srv, log := newBoardCacheServer(t)
	cachePath := filepath.Join(t.TempDir(), "boards.json")
	base := time.Now()
	storeTestBoardCache(t, cachePath, base)
	now := base.Add(time.Hour) // within the 24h TTL

	h := newLiveHarnessForBoard(t, srv, cachePath, now, "g")

	// The cached boards are already loaded and validated at construction, so
	// the model is in the catalog view immediately (no board-list wait).
	if !h.m.boards.loaded || !h.m.catalog.loading || h.m.view != viewCatalog {
		t.Fatalf("cached startup state: boards.loaded=%v catalog.loading=%v view=%v", h.m.boards.loaded, h.m.catalog.loading, h.m.view)
	}
	if len(h.m.boards.all) != 2 || len(h.m.boards.visible) != 1 {
		t.Fatalf("cached boards not seeded: all=%d visible=%d", len(h.m.boards.all), len(h.m.boards.visible))
	}

	h.pump(h.m.Init())

	reqs := log.get()
	if len(reqs) != 2 || reqs[0] != "/g/catalog.json" || reqs[1] != "/boards.json" {
		t.Fatalf("request order = %v, want [/g/catalog.json /boards.json] (catalog first = no extra 1s wait)", reqs)
	}
	if h.m.view != viewCatalog || !h.m.catalog.loaded || len(h.m.catalog.threads) != 1 {
		t.Fatalf("catalog not loaded: view=%v loaded=%v threads=%d err=%v", h.m.view, h.m.catalog.loaded, len(h.m.catalog.threads), h.m.catalog.err)
	}
	if h.m.catalog.threads[0].Parsed.Text(true) != "OP from server" || !h.m.catalog.threads[0].Sticky {
		t.Fatalf("catalog content wrong: %+v", h.m.catalog.threads[0].Post)
	}
	if h.m.boards.loading || h.m.refreshBoardsAfterCatalog {
		t.Fatalf("background boards refresh state: loading=%v flag=%v", h.m.boards.loading, h.m.refreshBoardsAfterCatalog)
	}
	if !h.plainViewContains("OP from server") {
		t.Error("catalog view does not show the thread")
	}
	h.assertLayout()
}

func (h *harness) plainViewContains(s string) bool { return strings.Contains(h.plainView(), s) }

func TestCachedBoardsBlocksNSFWBoardWithoutCatalogRequest(t *testing.T) {
	srv, log := newBoardCacheServer(t)
	cachePath := filepath.Join(t.TempDir(), "boards.json")
	base := time.Now()
	storeTestBoardCache(t, cachePath, base)

	h := newLiveHarnessForBoard(t, srv, cachePath, base.Add(time.Hour), "b")
	if h.m.view != viewBoards || !strings.Contains(h.m.status, "NSFW boards are hidden") {
		t.Fatalf("cached NSFW startup should land on board picker: view=%v status=%q", h.m.view, h.m.status)
	}
	h.pump(h.m.Init())
	reqs := log.get()
	if len(reqs) != 1 || reqs[0] != "/boards.json" {
		t.Fatalf("requests = %v, want only the background /boards.json refresh", reqs)
	}
	if h.m.view != viewBoards || len(h.m.catalog.threads) != 0 {
		t.Fatalf("NSFW catalog must not be loaded: view=%v threads=%d", h.m.view, len(h.m.catalog.threads))
	}
	for _, b := range h.m.boards.visible {
		if b.NSFW() {
			t.Fatalf("NSFW board %q visible in picker", b.Board)
		}
	}
}

func TestExpiredOrMissingBoardCacheFallsBackToBoardsFirst(t *testing.T) {
	t.Run("expired cache", func(t *testing.T) {
		srv, log := newBoardCacheServer(t)
		cachePath := filepath.Join(t.TempDir(), "boards.json")
		base := time.Now()
		storeTestBoardCache(t, cachePath, base)

		h := newLiveHarnessForBoard(t, srv, cachePath, base.Add(25*time.Hour), "g")
		if h.m.view != viewBoards || h.m.autoBoard != "g" {
			t.Fatalf("expired cache should wait for boards: view=%v autoBoard=%q", h.m.view, h.m.autoBoard)
		}
		h.pump(h.m.Init())
		reqs := log.get()
		if len(reqs) != 2 || reqs[0] != "/boards.json" || reqs[1] != "/g/catalog.json" {
			t.Fatalf("requests = %v, want [/boards.json /g/catalog.json]", reqs)
		}
		if h.m.view != viewCatalog || !h.m.catalog.loaded || h.m.autoBoard != "" {
			t.Fatalf("auto-board flow did not finish: view=%v loaded=%v auto=%q", h.m.view, h.m.catalog.loaded, h.m.autoBoard)
		}
		if h.m.boards.loading || h.m.loading {
			t.Error("loading flags stuck after auto-board flow")
		}
		h.assertLayout()
	})

	t.Run("missing cache", func(t *testing.T) {
		srv, log := newBoardCacheServer(t)
		cachePath := filepath.Join(t.TempDir(), "does-not-exist.json")
		h := newLiveHarnessForBoard(t, srv, cachePath, time.Now(), "g")
		h.pump(h.m.Init())
		reqs := log.get()
		if len(reqs) != 2 || reqs[0] != "/boards.json" || reqs[1] != "/g/catalog.json" {
			t.Fatalf("requests = %v", reqs)
		}
		if _, err := os.Stat(cachePath); err != nil {
			t.Errorf("boards.json fetch should have populated the cache: %v", err)
		}
	})

	t.Run("auto board NSFW rejected", func(t *testing.T) {
		srv, log := newBoardCacheServer(t)
		cachePath := filepath.Join(t.TempDir(), "missing.json")
		h := newLiveHarnessForBoard(t, srv, cachePath, time.Now(), "b")
		h.pump(h.m.Init())
		reqs := log.get()
		if len(reqs) != 1 || reqs[0] != "/boards.json" {
			t.Fatalf("requests = %v, want only /boards.json for hidden NSFW board", reqs)
		}
		if h.m.view != viewBoards || !strings.Contains(h.m.status, "NSFW boards are hidden") {
			t.Fatalf("NSFW auto-board should stay on picker: view=%v status=%q", h.m.view, h.m.status)
		}
	})
}
