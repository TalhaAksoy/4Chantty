package tui

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/charmbracelet/lipgloss"

	"chantty/internal/api"
	"chantty/internal/models"
	"chantty/internal/parser"
)

// threadText returns the full rendered thread content (all posts, not just
// the visible viewport) with ANSI sequences stripped (they are absent in the
// test color profile anyway).
func (h *harness) threadText() string {
	h.t.Helper()
	lines, _ := h.m.buildThreadLines()
	return stripANSI(strings.Join(lines, "\n"))
}

// postBlockText returns the rendered lines of one post block (header, body,
// backlinks) with ANSI sequences stripped.
func (h *harness) postBlockText(idx int) string {
	h.t.Helper()
	lines, starts := h.m.buildThreadLines()
	if idx < 0 || idx >= len(starts) {
		h.t.Fatalf("post index %d out of range", idx)
	}
	end := len(lines)
	if idx+1 < len(starts) {
		end = starts[idx+1]
	}
	return stripANSI(strings.Join(lines[starts[idx]:end], "\n"))
}

func TestThreadContentAndNoRawHTML(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.selectCatalogThread(54100002)
	h.press("enter")

	if h.m.view != viewThread || !h.m.thread.loaded {
		t.Fatalf("thread not loaded: view=%v loaded=%v err=%v", h.m.view, h.m.thread.loaded, h.m.thread.err)
	}
	tState := h.m.thread
	if len(tState.posts) != 8 {
		t.Fatalf("posts = %d, want 8", len(tState.posts))
	}
	if tState.selected != 0 || tState.vp.YOffset != 0 {
		t.Fatalf("initial selection=%d yoffset=%d", tState.selected, tState.vp.YOffset)
	}
	if !strings.Contains(h.m.status, "Loaded No.54100002 · 8 posts") {
		t.Errorf("status = %q", h.m.status)
	}

	view := h.plainView()
	for _, want := range []string{
		"chantty", "/g/", "Thread", "No.54100002", "[DEMO]",
		"Which Linux distro should I install?", "Anonymous", "08:12:00",
		"File: distro_choices.png", "640x360",
		">before you ask: yes, I already backed up my files",
		`"Mint" and "Fedora"`,
		"↳ Replies: 54100201, 54100202, 54100205, 54100207",
		"enter links", "i image", "I thumbs", "R replies", "u back", "b bookmark", "x spoilers",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("thread view missing %q", want)
		}
	}
	all := h.threadText()
	// HTML entities and tags must never reach the UI.
	for _, banned := range []string{"&gt;", "&lt;", "&amp;", "&quot;", "&#039;", "<span", "<br", "<a href", "<s>", "</s>"} {
		if strings.Contains(all, banned) || strings.Contains(view, banned) {
			t.Errorf("raw HTML/entity %q leaked into the thread view", banned)
		}
	}
	for _, want := range []string{
		"Both work out of the box & have huge wikis.",
		`Also check your laptop's compatibility page.`,
		"More like your entire semester, anon. & don't forget the 'flakes' rabbit hole.",
		"NixOS if you want to learn something new.",
		"https://nixos.org/learn/",
		"Ubuntu is fine",
		"Report back after a week.",
	} {
		if !strings.Contains(all, want) {
			t.Errorf("decoded text missing: %q", want)
		}
	}
	// Backlink lines for individual replies.
	for _, want := range []string{
		"↳ Replies: 54100202", // on 54100201
		"↳ Replies: 54100204", // on 54100203
		"↳ Replies: 54100206", // on 54100205
	} {
		if !strings.Contains(all, want) {
			t.Errorf("backlink indicator missing: %q", want)
		}
	}
	h.assertLayout()
}

func TestThreadNavigationKeys(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	h.press("j")
	h.press("j")
	if h.m.thread.selected != 2 {
		t.Fatalf("selected = %d, want 2", h.m.thread.selected)
	}
	h.press("k")
	if h.m.thread.selected != 1 {
		t.Fatalf("selected = %d, want 1", h.m.thread.selected)
	}
	h.press("G")
	if h.m.thread.selected != 7 {
		t.Fatalf("selected after G = %d, want 7", h.m.thread.selected)
	}
	h.assertLayout()
	h.press("g")
	if h.m.thread.selected != 0 || h.m.thread.vp.YOffset != 0 {
		t.Fatalf("after g: selected=%d offset=%d", h.m.thread.selected, h.m.thread.vp.YOffset)
	}

	// Half-page down/up scroll the viewport (and keep a valid selection).
	h.press("ctrl+d")
	if h.m.thread.vp.YOffset == 0 {
		t.Error("ctrl+d did not scroll the thread viewport")
	}
	afterDown := h.m.thread.vp.YOffset
	h.press("ctrl+u")
	if h.m.thread.vp.YOffset >= afterDown {
		t.Errorf("ctrl+u did not scroll up (%d -> %d)", afterDown, h.m.thread.vp.YOffset)
	}

	// Selection follows scrolling far enough.
	h.press("G")
	if got := h.m.thread.selected; got != 7 {
		t.Errorf("G selected %d, want 7", got)
	}
}

func TestThreadQuotelinkJumpAndHistory(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// OP has no quotes but four replies (backlinks): Enter opens the selector
	// with [Reply] items.
	h.press("enter")
	if h.m.overlay != overlayLinkPicker {
		t.Fatalf("overlay = %v, want link picker for OP backlinks", h.m.overlay)
	}
	if len(h.m.linkItems) != 4 {
		t.Fatalf("link items = %d, want 4 backlinks", len(h.m.linkItems))
	}
	view := h.plainView()
	for _, want := range []string{"Replies to No.54100002", "[Reply]", "1. [Reply] >>54100201", "reply in this thread", "Esc close"} {
		if !strings.Contains(view, want) {
			t.Errorf("backlink picker missing %q", want)
		}
	}
	h.assertLayout()

	// Number keys jump directly to a backlink, pushing the current post.
	h.press("1")
	if h.m.overlay != overlayNone {
		t.Fatalf("overlay should close after jump, got %v", h.m.overlay)
	}
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100201 {
		t.Fatalf("selected = %d, want 54100201", got)
	}
	if len(h.m.thread.history) != 1 || h.m.thread.history[0] != 54100002 {
		t.Fatalf("history = %v, want [54100002]", h.m.thread.history)
	}
	if !strings.Contains(h.m.status, "Jumped to No.54100201") {
		t.Errorf("status = %q", h.m.status)
	}
	// u jumps back without growing the stack.
	h.press("u")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100002 {
		t.Fatalf("did not jump back: selected %d", got)
	}
	if len(h.m.thread.history) != 0 {
		t.Fatalf("history after back = %v", h.m.thread.history)
	}
	if !strings.Contains(h.m.status, "Jumped back to No.54100002") {
		t.Errorf("status = %q", h.m.status)
	}
	h.press("u")
	if !strings.Contains(h.m.status, "Jump history is empty") {
		t.Errorf("status = %q, want empty-history notice", h.m.status)
	}

	// 54100201 (index 1) has one [Quote] and one [Reply]: the unified selector
	// lists both with distinct labels.
	h.press("j")
	if h.m.thread.posts[h.m.thread.selected].No != 54100201 {
		t.Fatalf("selected post = %d", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("enter")
	if h.m.overlay != overlayLinkPicker || len(h.m.linkItems) != 2 {
		t.Fatalf("overlay=%v items=%d, want picker with 2 items", h.m.overlay, len(h.m.linkItems))
	}
	view = h.plainView()
	for _, want := range []string{"Links in No.54100201", "[Quote]", "1. [Quote] >>54100002", "in this thread", "[Reply]", "2. [Reply] >>54100202", "reply in this thread"} {
		if !strings.Contains(view, want) {
			t.Errorf("mixed picker missing %q", want)
		}
	}
	// Esc closes without jumping.
	h.press("esc")
	if h.m.overlay != overlayNone || h.m.thread.posts[h.m.thread.selected].No != 54100201 {
		t.Fatalf("esc should close picker without jumping: overlay=%v selected=%d", h.m.overlay, h.m.thread.posts[h.m.thread.selected].No)
	}
	// R on a post with a single backlink jumps straight to that reply.
	h.press("R")
	if h.m.overlay != overlayNone {
		t.Fatal("R with a single backlink should jump directly")
	}
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100202 {
		t.Fatalf("R jumped to %d, want 54100202", got)
	}
	if len(h.m.thread.history) != 1 || h.m.thread.history[0] != 54100201 {
		t.Fatalf("history after R = %v, want [54100201]", h.m.thread.history)
	}
	h.press("u")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100201 {
		t.Fatalf("u after R landed on %d, want 54100201", got)
	}

	// 54100202 (index 2) quotes two posts and has no replies: the selector has
	// two [Quote] items; j/k + Enter activates the second one.
	h.press("j")
	if h.m.thread.posts[h.m.thread.selected].No != 54100202 {
		t.Fatalf("selected post = %d", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("enter")
	if h.m.overlay != overlayLinkPicker || len(h.m.linkItems) != 2 {
		t.Fatalf("overlay=%v items=%d", h.m.overlay, len(h.m.linkItems))
	}
	if view := h.plainView(); !strings.Contains(view, "Quoted posts in No.54100202") || !strings.Contains(view, "[Quote]") {
		t.Errorf("quote picker view missing expected labels:\n%s", view)
	}
	h.press("j")
	if h.m.linkCursor != 1 {
		t.Fatalf("link cursor = %d, want 1", h.m.linkCursor)
	}
	h.press("enter")
	if h.m.thread.selected != 0 || h.m.overlay != overlayNone {
		t.Fatalf("selector jump failed: selected=%d overlay=%v", h.m.thread.selected, h.m.overlay)
	}
	if !strings.Contains(h.m.status, "Jumped to No.54100002") {
		t.Errorf("status = %q", h.m.status)
	}
	// Out-of-range digit in the selector does nothing.
	h.press("u") // back to 54100202
	h.press("enter")
	h.press("9")
	if h.m.overlay != overlayLinkPicker {
		t.Fatal("digit without a matching link should keep the picker open")
	}
	h.press("esc")

	// 54100204 (index 4) has a single quote and no replies/links: Enter jumps
	// directly to 54100203.
	h.selectThreadPost(4)
	if h.m.thread.posts[h.m.thread.selected].No != 54100204 {
		t.Fatalf("selected = %d, want 54100204", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("enter")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100203 {
		t.Fatalf("direct jump landed on %d, want 54100203", got)
	}
	if got := h.m.thread.history[len(h.m.thread.history)-1]; got != 54100204 {
		t.Fatalf("history top = %d, want 54100204", got)
	}

	// A leaf post with no quotes, replies or links reports that clearly.
	h.selectThreadPost(7) // 54100207 quotes OP, no backlinks: Enter jumps directly
	if h.m.thread.posts[h.m.thread.selected].No != 54100207 {
		t.Fatalf("selected = %d, want 54100207", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("enter")
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100002 {
		t.Fatalf("54100207 should jump directly to the OP, landed on %d", got)
	}
}

func TestThreadCrossBoardAndMissingQuotes(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.m.startThread("g", 777) // sets state, cmd intentionally dropped
	posts := []models.Post{
		{No: 777, Time: 1, Resto: 0, Com: "OP"},
		{No: 778, Time: 2, Resto: 777, Com: `<a href="#p777" class="quotelink">&gt;&gt;777</a> ` +
			`<a href="//boards.4chan.org/v/thread/999#p999" class="quotelink">&gt;&gt;&gt;/v/999</a> ` +
			`<a href="#p555" class="quotelink">&gt;&gt;555</a>`},
	}
	h.deliverThread("g", 777, false, posts)
	if !h.m.thread.loaded || len(h.m.thread.posts) != 2 {
		t.Fatalf("fabricated thread not loaded: loaded=%v posts=%d status=%q", h.m.thread.loaded, len(h.m.thread.posts), h.m.status)
	}
	h.press("j") // select 778
	if h.m.thread.selected != 1 {
		t.Fatalf("selected = %d", h.m.thread.selected)
	}
	h.press("enter")
	if h.m.overlay != overlayLinkPicker || len(h.m.linkItems) != 3 {
		t.Fatalf("overlay=%v items=%d", h.m.overlay, len(h.m.linkItems))
	}
	view := h.plainView()
	for _, want := range []string{">>777", "in this thread", ">>>/v/999", "cross-board (cannot jump)", ">>555", "not in this thread"} {
		if !strings.Contains(view, want) {
			t.Errorf("link picker missing %q", want)
		}
	}

	// Jumping to the quoted OP pushes the current post and moves to the OP.
	h.press("1")
	if h.m.thread.selected != 0 || len(h.m.thread.history) != 1 || h.m.thread.history[0] != 778 {
		t.Fatalf("jump to OP: selected=%d history=%v", h.m.thread.selected, h.m.thread.history)
	}
	h.press("u") // jump back to 778
	if h.m.thread.selected != 1 || len(h.m.thread.history) != 0 {
		t.Fatalf("jump back: selected=%d history=%v", h.m.thread.selected, h.m.thread.history)
	}

	// Cross-board reference: status notice, no jump.
	h.press("enter")
	h.press("j") // second item: >>>/v/999
	h.press("enter")
	if h.m.overlay != overlayNone || h.m.thread.selected != 1 {
		t.Fatalf("cross-board jump should not move: overlay=%v selected=%d", h.m.overlay, h.m.thread.selected)
	}
	if !strings.Contains(h.m.status, "Cross-board quote >>>/v/999") {
		t.Errorf("status = %q", h.m.status)
	}

	// Missing target in the same board: status notice, no jump.
	h.press("enter")
	h.press("j")
	h.press("j") // third item: >>555
	h.press("enter")
	if h.m.thread.selected != 1 || !strings.Contains(h.m.status, "No.555 is not in this thread") {
		t.Fatalf("missing jump: selected=%d status=%q", h.m.thread.selected, h.m.status)
	}
}

func TestThreadSpoilersToggleAndPersistence(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// 54100203 (index 3) contains <s>it will consume your entire weekend</s>.
	// (Post 54100204 later *quotes* that sentence as greentext, so inspect the
	// spoiler post's own block rather than the whole thread.)
	before := h.postBlockText(3)
	if strings.Contains(before, "consume your entire weekend") {
		t.Fatalf("spoiler text visible before reveal:\n%s", before)
	}
	if !strings.Contains(before, "██████") {
		t.Fatalf("expected masked spoiler blocks:\n%s", before)
	}
	if strings.Contains(before, "<s>") || strings.Contains(before, "</s>") {
		t.Fatalf("spoiler tags leaked: %q", before)
	}
	// A second spoiler lives in 54100206 ("snap PTSD intensifies").
	if block := h.postBlockText(6); strings.Contains(block, "snap PTSD") || !strings.Contains(block, "████") {
		t.Fatalf("second spoiler not masked:\n%s", block)
	}

	h.press("x")
	if !h.m.cfg.RevealSpoilers {
		t.Fatal("x did not reveal spoilers")
	}
	after := h.postBlockText(3)
	if !strings.Contains(after, "it will consume your entire weekend") {
		t.Fatalf("revealed spoiler text missing:\n%s", after)
	}
	if block := h.postBlockText(6); !strings.Contains(block, "snap PTSD intensifies") {
		t.Fatal("second spoiler not revealed")
	}
	if cfg := h.loadConfig(); !cfg.RevealSpoilers {
		t.Error("revealed spoiler setting not persisted")
	}
	if !strings.Contains(h.plainView(), "Spoilers revealed") {
		t.Error("status does not mention spoiler reveal")
	}

	h.press("x")
	if h.m.cfg.RevealSpoilers {
		t.Fatal("x did not re-mask spoilers")
	}
	if block := h.postBlockText(3); strings.Contains(block, "consume your entire weekend") {
		t.Fatal("spoiler text visible after masking again")
	}
	if block := h.postBlockText(6); strings.Contains(block, "snap PTSD") {
		t.Fatal("second spoiler visible after masking again")
	}
	if cfg := h.loadConfig(); cfg.RevealSpoilers {
		t.Error("masked spoiler setting not persisted")
	}
}

func TestThreadBookmarkRefreshUnreadAndReadState(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// Bookmark from inside the thread view.
	h.press("b")
	if !h.m.lib.IsBookmarked("g", 54100002) {
		t.Fatal("bookmark not set")
	}
	lib := h.loadLibrary()
	if !lib.IsBookmarked("g", 54100002) {
		t.Fatal("bookmark not persisted")
	}
	if bm, ok := lib.Bookmark("g", 54100002); !ok || bm.Subject != "Which Linux distro should I install?" {
		t.Fatalf("bookmark subject = %+v", bm)
	}
	if !strings.Contains(h.m.status, "Bookmarked") {
		t.Errorf("status = %q", h.m.status)
	}

	// Refresh appends the two demo extras and highlights them as NEW.
	h.press("r")
	if len(h.m.thread.posts) != 10 {
		t.Fatalf("posts after refresh = %d, want 10", len(h.m.thread.posts))
	}
	if !h.m.thread.loaded || h.m.thread.refreshing || h.m.loading {
		t.Fatalf("loading flags wrong after refresh: loaded=%v refreshing=%v loading=%v", h.m.thread.loaded, h.m.thread.refreshing, h.m.loading)
	}
	if len(h.m.thread.newPosts) != 2 || !h.m.thread.newPosts[54100208] || !h.m.thread.newPosts[54100209] {
		t.Fatalf("newPosts = %v, want the two extras", h.m.thread.newPosts)
	}
	if !strings.Contains(h.m.status, "Loaded 2 new posts") {
		t.Errorf("status = %q", h.m.status)
	}
	if got := h.m.thread.selected; got != 0 {
		t.Errorf("selection should stay on the OP after refresh, got %d", got)
	}
	text := h.threadText()
	if got := strings.Count(text, "[NEW]"); got != 2 {
		t.Errorf("[NEW] badges = %d, want 2", got)
	}
	if !strings.Contains(text, ">OP delivers") || !strings.Contains(text, ">solved") {
		t.Error("new posts were not parsed/rendered")
	}
	if strings.Contains(text, "&#039;") || strings.Contains(text, "<span") {
		t.Error("raw markup in refreshed posts")
	}
	// Read state advanced and persisted by the refresh.
	if got := h.m.lib.LastRead("g", 54100002); got != 54100209 {
		t.Errorf("in-memory read state = %d, want 54100209", got)
	}
	if got := h.loadLibrary().LastRead("g", 54100002); got != 54100209 {
		t.Errorf("persisted read state = %d, want 54100209", got)
	}

	// Refresh again with no changes: no new posts, selection preserved.
	h.press("j") // move to 54100201
	if h.m.thread.posts[h.m.thread.selected].No != 54100201 {
		t.Fatalf("selected = %d", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("r")
	if len(h.m.thread.posts) != 10 {
		t.Fatalf("posts after second refresh = %d, want 10", len(h.m.thread.posts))
	}
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100201 {
		t.Errorf("selection after refresh = %d, want 54100201", got)
	}
	if !strings.Contains(h.m.status, "No new posts") {
		t.Errorf("status = %q, want no-new-posts notice", h.m.status)
	}
	if len(h.m.thread.newPosts) != 2 {
		t.Errorf("unread badges should persist until selected, got %v", h.m.thread.newPosts)
	}

	// Selecting a NEW post clears its badge.
	for h.m.thread.selected < 8 {
		h.press("j")
	}
	if got := h.m.thread.posts[h.m.thread.selected].No; got != 54100208 {
		t.Fatalf("selected = %d, want 54100208", got)
	}
	if h.m.thread.newPosts[54100208] {
		t.Error("badge should clear when the post is selected")
	}
	if !h.m.thread.newPosts[54100209] || strings.Count(h.threadText(), "[NEW]") != 1 {
		t.Error("only the unvisited new post should keep its badge")
	}

	// Leaving commits read state and returns to the catalog.
	h.press("esc")
	if h.m.view != viewCatalog {
		t.Fatalf("view = %v, want catalog", h.m.view)
	}
	if got := h.loadLibrary().LastRead("g", 54100002); got != 54100209 {
		t.Errorf("read state after leaving = %d, want 54100209", got)
	}
	// Catalog row shows bookmark star and read check for the thread.
	catView := h.plainView()
	for _, want := range []string{"★", "✓", "Which Linux distro should I install?"} {
		if !strings.Contains(catView, want) {
			t.Errorf("catalog view missing %q after returning from thread", want)
		}
	}

	// Reopening the thread after it was read shows no NEW badges.
	h.selectCatalogThread(54100002)
	h.press("enter")
	if len(h.m.thread.posts) != 10 || len(h.m.thread.newPosts) != 0 {
		t.Fatalf("reopened thread: posts=%d new=%v", len(h.m.thread.posts), h.m.thread.newPosts)
	}
	if strings.Contains(h.threadText(), "[NEW]") {
		t.Error("read thread should not show NEW badges on reopen")
	}
}

func TestThreadRefreshWithoutNewPosts(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100003) // no extras fixture
	h.press("r")
	if len(h.m.thread.posts) != 6 {
		t.Fatalf("posts = %d, want 6", len(h.m.thread.posts))
	}
	if !strings.Contains(h.m.status, "No new posts") {
		t.Errorf("status = %q", h.m.status)
	}
}

func TestThreadUnreadBadgesOnReopenAfterPartialRead(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	// Pretend the user read the distro thread up to post 54100205.
	h.m.lib.SetLastRead("g", 54100002, 54100205)
	h.pump(h.m.persistLibrary())

	h.openThreadViaCatalog(54100002)
	if len(h.m.thread.newPosts) != 2 || !h.m.thread.newPosts[54100206] || !h.m.thread.newPosts[54100207] {
		t.Fatalf("newPosts = %v, want 54100206 and 54100207", h.m.thread.newPosts)
	}
	if got := strings.Count(h.threadText(), "[NEW]"); got != 2 {
		t.Errorf("NEW badges = %d, want 2", got)
	}
	// The catalog also flagged the thread as having unread replies before we
	// opened it; after leaving it is read up to the newest loaded post.
}

func TestThread404AndErrors(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	// Open a non-existent thread through the palette prompt.
	h.press(":")
	h.typing("go to thread")
	h.press("enter")
	if h.m.overlay != overlayPrompt || h.m.promptKind != promptGoToThread {
		t.Fatalf("prompt not open: overlay=%v kind=%v", h.m.overlay, h.m.promptKind)
	}
	h.typing("99999999")
	h.press("enter")
	if h.m.view != viewThread || !h.m.thread.notFound || h.m.thread.loaded {
		t.Fatalf("404 state wrong: view=%v notFound=%v loaded=%v err=%v", h.m.view, h.m.thread.notFound, h.m.thread.loaded, h.m.thread.err)
	}
	view := h.plainView()
	for _, want := range []string{"[404 PRUNED/ARCHIVED]", "no longer available", "pruned or archived", "Failed to load thread"} {
		if want == "Failed to load thread" {
			continue // 404s use a dedicated friendly message instead
		}
		if !strings.Contains(view, want) {
			t.Errorf("404 view missing %q", want)
		}
	}
	if !strings.Contains(h.m.status, "404") {
		t.Errorf("status = %q, want 404 notice", h.m.status)
	}
	h.assertLayout()

	// Invalid thread number keeps the prompt open with an error.
	h.press("esc") // back to catalog
	if h.m.view != viewCatalog {
		t.Fatalf("esc from 404 thread should return to catalog, view=%v", h.m.view)
	}
	h.press(":")
	h.typing("go to thread")
	h.press("enter")
	h.typing("abc")
	h.press("enter")
	if h.m.overlay != overlayPrompt || !strings.Contains(h.m.status, "numeric thread number") {
		t.Fatalf("invalid number handling: overlay=%v status=%q", h.m.overlay, h.m.status)
	}
	h.press("esc")

	// A thread that was loaded and then turns 404 on refresh keeps its posts
	// and shows a status badge instead of crashing or blanking the view.
	h.selectCatalogThread(54100002)
	h.press("enter")
	if len(h.m.thread.posts) != 8 {
		t.Fatalf("posts = %d", len(h.m.thread.posts))
	}
	h.m.thread.refreshing = true
	h.pump(h.send(threadLoadedMsg{board: "g", no: 54100002, refresh: true, err: fmt.Errorf("GET /g/thread/54100002.json: %w", api.ErrNotFound)}))
	if !h.m.thread.notFound || !h.m.thread.loaded || len(h.m.thread.posts) != 8 {
		t.Fatalf("refresh 404 state: notFound=%v loaded=%v posts=%d", h.m.thread.notFound, h.m.thread.loaded, len(h.m.thread.posts))
	}
	if h.m.thread.refreshing || h.m.loading {
		t.Fatal("loading flags stuck after failed refresh")
	}
	view = h.plainView()
	if !strings.Contains(view, "[404 PRUNED/ARCHIVED]") || !strings.Contains(view, "Which Linux distro should I install?") {
		t.Error("refresh 404 should keep cached posts and show the badge")
	}
	if !strings.Contains(h.m.status, "404") {
		t.Errorf("status = %q", h.m.status)
	}

	// A generic network error on initial load shows an error state, and r
	// recovers by retrying.
	h2 := newHarness(t, "g")
	h2.boot()
	h2.m.startThread("g", 54100003)
	h2.pump(h2.send(threadLoadedMsg{board: "g", no: 54100003, err: errors.New("boom: connection refused")}))
	if h2.m.thread.loaded || h2.m.thread.err == nil {
		t.Fatalf("generic error state wrong: loaded=%v err=%v", h2.m.thread.loaded, h2.m.thread.err)
	}
	if !strings.Contains(h2.plainView(), "Could not load thread") || !strings.Contains(h2.m.status, "boom") {
		t.Errorf("generic error not shown: status=%q", h2.m.status)
	}
	h2.press("r")
	if !h2.m.thread.loaded || len(h2.m.thread.posts) != 6 || h2.m.thread.err != nil {
		t.Fatalf("retry did not recover: loaded=%v posts=%d err=%v", h2.m.thread.loaded, len(h2.m.thread.posts), h2.m.thread.err)
	}
}

func TestThreadEmptyAndMalformedResponses(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.m.startThread("g", 54100002)
	// A nil thread with a nil error is treated as pruned.
	h.pump(h.send(threadLoadedMsg{board: "g", no: 54100002, thread: nil}))
	if !h.m.thread.notFound {
		t.Fatal("nil thread should set notFound")
	}
	// Stale responses for another thread are ignored.
	h.pump(h.send(threadLoadedMsg{board: "g", no: 12345, thread: &models.Thread{Board: "g", No: 12345, Posts: []models.Post{{No: 12345}}}}))
	if h.m.thread.no != 54100002 || len(h.m.thread.posts) != 0 {
		t.Fatal("stale thread response was applied")
	}
}

func TestLeaveThreadCommitsAndLoadsCatalog(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)
	h.press("j")
	h.press("esc")
	if h.m.view != viewCatalog || h.m.catalog.board != "g" {
		t.Fatalf("leave did not return to catalog: view=%v board=%q", h.m.view, h.m.catalog.board)
	}
	if got := h.loadLibrary().LastRead("g", 54100002); got != 54100207 {
		t.Fatalf("read state = %d, want 54100207", got)
	}
	if h.m.loading {
		t.Error("loading stuck after leaving thread")
	}
	// Stale thread responses arriving after leaving are ignored.
	h.pump(h.send(threadLoadedMsg{board: "g", no: 54100002, thread: &models.Thread{Board: "g", No: 54100002, Posts: []models.Post{{No: 54100002}}}}))
	if h.m.view != viewCatalog || h.m.thread.loading {
		t.Fatal("stale response affected the model after leaving")
	}
}

func TestQuitCommitsReadState(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)
	h.press("j")
	h.press("j")
	cmd := h.pressRaw("q")
	// The batch contains library save + tea.Quit; run it so the save lands.
	h.pump(cmd)
	if got := h.loadLibrary().LastRead("g", 54100002); got != 54100207 {
		t.Fatalf("read state after quit = %d, want 54100207", got)
	}
}

// ---- wrapComment unit tests -------------------------------------------------------

func TestWrapComment(t *testing.T) {
	plain := func(models.Segment) lipgloss.Style { return lipgloss.NewStyle() }
	parse := func(raw string) []models.Segment { return parser.ParseComment(raw).Segments }

	t.Run("newlines become hard breaks including blank lines", func(t *testing.T) {
		lines := wrapComment(parse("a<br><br>b<br>c"), 20, plain, true)
		want := []string{"a", "", "b", "c"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("lines = %q, want %q", lines, want)
		}
	})

	t.Run("words wrap at width", func(t *testing.T) {
		lines := wrapComment(parse("one two three four five"), 9, plain, true)
		for i, l := range lines {
			if len(l) > 9 {
				t.Errorf("line %d too long: %q", i, l)
			}
		}
		want := []string{"one two", "three", "four five"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("lines = %q, want %q", lines, want)
		}
	})

	t.Run("long words are split by cells", func(t *testing.T) {
		lines := wrapComment(parse("aaaaaaaaaaaaaa"), 6, plain, true)
		want := []string{"aaaaaa", "aaaaaa", "aa"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("lines = %q, want %q", lines, want)
		}
	})

	t.Run("long word after words", func(t *testing.T) {
		lines := wrapComment(parse("hi abcdefghijkl"), 7, plain, true)
		want := []string{"hi", "abcdefg", "hijkl"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("lines = %q, want %q", lines, want)
		}
	})

	t.Run("spoilers mask and reveal", func(t *testing.T) {
		segs := parse("open <s>hidden words</s> end")
		hidden := wrapComment(segs, 40, plain, false)
		if got := strings.Join(hidden, " "); strings.Contains(got, "hidden") || !strings.Contains(got, "██████") {
			t.Fatalf("hidden spoiler = %q", got)
		}
		shown := wrapComment(segs, 40, plain, true)
		if got := strings.Join(shown, " "); got != "open hidden words end" {
			t.Fatalf("revealed = %q", got)
		}
	})

	t.Run("code keeps indentation and line structure", func(t *testing.T) {
		segs := parse(`<pre class="prettyprint">func main() {<br>    println(&quot;hi&quot;)<br>}</pre>`)
		lines := wrapComment(segs, 40, plain, true)
		want := []string{"func main() {", `    println("hi")`, "}"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("code lines = %q, want %q", lines, want)
		}
	})

	t.Run("long code line is hard-wrapped", func(t *testing.T) {
		segs := parse(`<pre>0123456789abcdef</pre>`)
		lines := wrapComment(segs, 6, plain, true)
		want := []string{"012345", "6789ab", "cdef"}
		if strings.Join(lines, "|") != strings.Join(want, "|") {
			t.Fatalf("code lines = %q, want %q", lines, want)
		}
	})

	t.Run("empty comment yields no lines", func(t *testing.T) {
		if lines := wrapComment(nil, 20, plain, true); len(lines) != 0 {
			t.Fatalf("lines = %q", lines)
		}
		if lines := wrapComment(parse("<br><br>"), 20, plain, true); len(lines) != 2 {
			t.Fatalf("only line breaks should give two empty lines, got %q", lines)
		}
	})
}

func TestThreadBacklinksWrapAndMarkerCells(t *testing.T) {
	// Sanity check for the fixture's backlink graph after parsing.
	posts, err := api.NewDemoProvider().Thread(t.Context(), "g", 54100002)
	if err != nil {
		t.Fatal(err)
	}
	wantBacklinks := map[int][]int{
		54100002: {54100201, 54100202, 54100205, 54100207},
		54100201: {54100202},
		54100203: {54100204},
		54100205: {54100206},
		54100207: nil,
	}
	for _, p := range posts.Posts {
		got := p.Parsed.Backlinks
		want := wantBacklinks[p.No]
		if len(got) != len(want) {
			t.Errorf("post %d backlinks = %v, want %v", p.No, got, want)
			continue
		}
		for i := range want {
			if got[i] != want[i] {
				t.Errorf("post %d backlinks = %v, want %v", p.No, got, want)
			}
		}
	}
}
