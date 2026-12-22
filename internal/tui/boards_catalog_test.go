package tui

import (
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestBoardPickerLifecycleAndNSFW(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	if h.m.view != viewBoards {
		t.Fatalf("view = %v, want boards", h.m.view)
	}
	if !h.m.boards.loaded || len(h.m.boards.all) != 36 {
		t.Fatalf("boards loaded=%v all=%d, want 36", h.m.boards.loaded, len(h.m.boards.all))
	}
	if len(h.m.boards.visible) != 26 {
		t.Fatalf("SFW visible boards = %d, want 26", len(h.m.boards.visible))
	}
	for _, b := range h.m.boards.visible {
		if b.NSFW() {
			t.Fatalf("NSFW board %q visible by default", b.Board)
		}
	}
	if h.m.loading {
		t.Fatal("loading should be false after boards arrive")
	}

	view := h.plainView()
	for _, want := range []string{"chantty", "Boards", "Technology", "26 boards", "NSFW boards hidden", "[DEMO]", "offline"} {
		if !strings.Contains(view, want) {
			t.Errorf("board view missing %q", want)
		}
	}
	for _, banned := range []string{"/b/ — Random", "/pol/ —", "/gif/ —"} {
		if strings.Contains(view, banned) {
			t.Errorf("NSFW board leaked into default view: %q", banned)
		}
	}
	h.assertLayout()

	// n shows NSFW boards, persists the setting, and marks them.
	h.press("n")
	if !h.m.cfg.ShowNSFW || len(h.m.boards.visible) != 36 {
		t.Fatalf("after n: ShowNSFW=%v visible=%d", h.m.cfg.ShowNSFW, len(h.m.boards.visible))
	}
	if cfg := h.loadConfig(); !cfg.ShowNSFW {
		t.Error("ShowNSFW not persisted")
	}
	if !strings.Contains(h.plainView(), "36 boards") || !strings.Contains(h.plainView(), "NSFW boards shown") {
		t.Error("NSFW state not shown in the picker header after n")
	}

	// The NSFW boards live below the fold; moving to /b/ reveals them (and
	// scrolling keeps the selection visible).
	h.selectBoard("b")
	if got := h.m.boards.visible[h.m.boards.cursor].Board; got != "b" {
		t.Fatalf("cursor board = %q, want b", got)
	}
	view = h.plainView()
	if !strings.Contains(view, "/b/ — Random") || !strings.Contains(view, "[NSFW]") {
		t.Error("NSFW board or badge not shown after selecting it")
	}
	h.assertLayout()

	// Toggling NSFW off again hides the boards and the config is updated.
	h.press("n")
	if h.m.cfg.ShowNSFW || len(h.m.boards.visible) != 26 {
		t.Fatalf("after second n: ShowNSFW=%v visible=%d", h.m.cfg.ShowNSFW, len(h.m.boards.visible))
	}
	if cfg := h.loadConfig(); cfg.ShowNSFW {
		t.Error("ShowNSFW=false not persisted")
	}
	if strings.Contains(h.plainView(), "[NSFW] — hidden") {
		t.Error("NSFW board still rendered after hiding")
	}
}

func TestBoardNavigationAndFavorites(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	// Vim navigation.
	h.press("j")
	h.press("j")
	if h.m.boards.cursor != 2 {
		t.Fatalf("cursor after jj = %d, want 2", h.m.boards.cursor)
	}
	h.press("k")
	if h.m.boards.cursor != 1 {
		t.Fatalf("cursor after k = %d, want 1", h.m.boards.cursor)
	}
	h.press("G")
	if h.m.boards.cursor != len(h.m.boards.visible)-1 {
		t.Fatalf("cursor after G = %d, want last", h.m.boards.cursor)
	}
	h.press("g")
	if h.m.boards.cursor != 0 {
		t.Fatalf("cursor after g = %d, want 0", h.m.boards.cursor)
	}
	h.press("ctrl+d")
	if h.m.boards.cursor == 0 {
		t.Error("ctrl+d did not move the cursor")
	}
	before := h.m.boards.cursor
	h.press("ctrl+u")
	if h.m.boards.cursor >= before {
		t.Error("ctrl+u did not move the cursor up")
	}
	h.press("g")

	// Pin /sci/ as favorite.
	h.selectBoard("sci")
	sciIdx := h.m.boards.cursor
	h.press("f")
	if !h.m.lib.IsFavorite("sci") {
		t.Fatal("sci not favorited")
	}
	if h.m.boards.visible[0].Board != "sci" {
		t.Fatalf("favorite not pinned first: %q", h.m.boards.visible[0].Board)
	}
	if h.m.boards.cursor != 0 {
		t.Fatalf("cursor should stay on pinned board, got %d", h.m.boards.cursor)
	}
	if lib := h.loadLibrary(); len(lib.FavoriteBoards) != 1 || lib.FavoriteBoards[0] != "sci" {
		t.Fatalf("favorite not persisted: %v", lib.FavoriteBoards)
	}
	if !strings.Contains(h.plainView(), "★") {
		t.Error("favorite star not rendered")
	}
	_ = sciIdx

	// Pin a second favorite; order follows pin order.
	h.press("j")
	second := h.m.boards.visible[1].Board
	h.press("f")
	if h.m.boards.visible[0].Board != "sci" || h.m.boards.visible[1].Board != second {
		t.Fatalf("favorites order wrong: %q, %q", h.m.boards.visible[0].Board, h.m.boards.visible[1].Board)
	}
	if lib := h.loadLibrary(); len(lib.FavoriteBoards) != 2 || lib.FavoriteBoards[0] != "sci" || lib.FavoriteBoards[1] != second {
		t.Fatalf("favorites persisted wrong: %v", lib.FavoriteBoards)
	}

	// Unpin the first favorite: it leaves the pinned section.
	h.press("k")
	h.press("f")
	if h.m.lib.IsFavorite("sci") {
		t.Fatal("sci still favorited")
	}
	if h.m.boards.visible[0].Board != second {
		t.Fatalf("remaining favorite should be first, got %q", h.m.boards.visible[0].Board)
	}
	if lib := h.loadLibrary(); len(lib.FavoriteBoards) != 1 {
		t.Fatalf("favorite removal not persisted: %v", lib.FavoriteBoards)
	}
}

func TestBoardSearch(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	h.press("/")
	if !h.m.boards.searching || !h.m.boards.input.Focused() {
		t.Fatal("search input not focused")
	}
	if !strings.Contains(h.plainView(), "type filter") {
		t.Error("footer should show search hints while typing")
	}
	h.typing("math")
	if !h.m.boards.searching {
		t.Fatal("typing letters should not trigger shortcuts")
	}
	// "math" matches /math/ (slug + title) and /sci/ ("Science & Mathematics").
	if len(h.m.boards.visible) != 2 || h.m.boards.visible[0].Board != "sci" || h.m.boards.visible[1].Board != "math" {
		t.Fatalf("visible after search = %+v", h.m.boards.visible)
	}
	h.assertLayout()

	// Enter keeps the filter and leaves the input.
	h.press("enter")
	if h.m.boards.searching || h.m.boards.query != "math" || len(h.m.boards.visible) != 2 {
		t.Fatalf("after enter: searching=%v query=%q visible=%d", h.m.boards.searching, h.m.boards.query, len(h.m.boards.visible))
	}
	if !strings.Contains(h.plainView(), `Filter: "math"`) {
		t.Error("active filter not shown")
	}

	// q quits (not typed) once the input is blurred; esc clears the filter.
	h.press("esc")
	if h.m.boards.query != "" || len(h.m.boards.visible) != 26 {
		t.Fatalf("esc did not clear filter: query=%q visible=%d", h.m.boards.query, len(h.m.boards.visible))
	}

	// Esc while typing clears and stops searching.
	h.press("/")
	h.typing("zzz")
	if len(h.m.boards.visible) != 0 {
		t.Fatalf("expected no matches, got %d", len(h.m.boards.visible))
	}
	if !strings.Contains(h.plainView(), `No boards match "zzz"`) {
		t.Error("empty search state not shown")
	}
	h.press("esc")
	if h.m.boards.searching || h.m.boards.query != "" || len(h.m.boards.visible) != 26 {
		t.Fatal("esc while typing did not clear and unfocus")
	}

	// Case-insensitive search across slug, title and description.
	h.press("/")
	h.typing("TECH")
	if len(h.m.boards.visible) != 1 || h.m.boards.visible[0].Board != "g" {
		t.Fatalf("case-insensitive search failed: %+v", h.m.boards.visible)
	}
	h.press("esc")
}

func TestCatalogOpenAndSorting(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	// Enter on a board opens its catalog.
	h.selectBoard("g")
	h.press("enter")
	if h.m.view != viewCatalog || h.m.catalog.board != "g" {
		t.Fatalf("view=%v board=%q, want catalog g", h.m.view, h.m.catalog.board)
	}
	if !h.m.catalog.loaded || len(h.m.catalog.threads) != 12 || len(h.m.catalog.visible) != 12 {
		t.Fatalf("catalog loaded=%v threads=%d visible=%d", h.m.catalog.loaded, len(h.m.catalog.threads), len(h.m.catalog.visible))
	}

	var bumpOrder []int
	for _, th := range h.m.catalog.visible {
		bumpOrder = append(bumpOrder, th.No)
	}
	wantBump := []int{54100001, 54100002, 54100003, 54100004, 54100005, 54100006, 54100007, 54100008, 54100009, 54100010, 54100011, 54100012}
	if len(bumpOrder) != len(wantBump) {
		t.Fatalf("bump order len = %d", len(bumpOrder))
	}
	for i := range wantBump {
		if bumpOrder[i] != wantBump[i] {
			t.Fatalf("bump order[%d] = %d, want %d (all: %v)", i, bumpOrder[i], wantBump[i], bumpOrder)
		}
	}

	view := h.plainView()
	for _, want := range []string{
		"Catalog", "/g/", "Sort: bump", "12 threads",
		"Technology Sticky", "[PINNED]", "Which Linux distro should I install?",
		"R:7  I:1", "No.54100002", "I have an old ThinkPad (T480, 16GB RAM)",
		"12/21/26(Mon)08:12:00", "[DEMO]",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("catalog view missing %q", want)
		}
	}
	if strings.Contains(view, "<span") || strings.Contains(view, "&gt;") || strings.Contains(view, "&quot;") {
		t.Error("raw HTML leaked into catalog view")
	}
	h.assertLayout()

	// s cycles bump → replies → images → newest → bump.
	h.press("s")
	if h.m.catalog.sort != "replies" {
		t.Fatalf("sort = %q, want replies", h.m.catalog.sort)
	}
	if h.m.catalog.visible[0].No != 54100001 {
		t.Errorf("sticky should stay pinned first, got %d", h.m.catalog.visible[0].No)
	}
	for i := 2; i < len(h.m.catalog.visible); i++ {
		if h.m.catalog.visible[i-1].Replies < h.m.catalog.visible[i].Replies {
			t.Errorf("replies sort broken at %d: %d < %d", i, h.m.catalog.visible[i-1].Replies, h.m.catalog.visible[i].Replies)
		}
	}
	if h.m.catalog.visible[1].No != 54100002 || h.m.catalog.visible[1].Replies != 7 {
		t.Errorf("most-replied thread should follow sticky, got %d", h.m.catalog.visible[1].No)
	}
	if !strings.Contains(h.plainView(), "Sort: replies") {
		t.Error("sort status not shown in view")
	}

	h.press("s")
	if h.m.catalog.sort != "images" {
		t.Fatalf("sort = %q, want images", h.m.catalog.sort)
	}
	if h.m.catalog.visible[0].No != 54100001 || h.m.catalog.visible[1].No != 54100008 || h.m.catalog.visible[1].Images != 2 {
		t.Errorf("images sort wrong: %d, %d", h.m.catalog.visible[0].No, h.m.catalog.visible[1].No)
	}

	h.press("s")
	if h.m.catalog.sort != "newest" {
		t.Fatalf("sort = %q, want newest", h.m.catalog.sort)
	}
	// Sticky stays first; the rest are ordered by creation time descending.
	if h.m.catalog.visible[0].No != 54100001 {
		t.Errorf("sticky not pinned under newest sort")
	}
	for i := 2; i < len(h.m.catalog.visible); i++ {
		if h.m.catalog.visible[i-1].Time < h.m.catalog.visible[i].Time {
			t.Errorf("newest sort broken at %d", i)
		}
	}
	if h.m.catalog.visible[1].No != 54100002 {
		t.Errorf("newest non-sticky = %d, want 54100002", h.m.catalog.visible[1].No)
	}

	h.press("s")
	if h.m.catalog.sort != "bump" {
		t.Fatalf("sort did not wrap to bump: %q", h.m.catalog.sort)
	}
	for i := range wantBump {
		if h.m.catalog.visible[i].No != wantBump[i] {
			t.Fatalf("bump order not restored at %d", i)
		}
	}

	// Esc returns to the board picker without reloading boards.
	h.press("esc")
	if h.m.view != viewBoards || len(h.m.boards.visible) != 26 {
		t.Fatalf("back to boards failed: view=%v visible=%d", h.m.view, len(h.m.boards.visible))
	}
}

func TestCatalogNavigationSearchAndBookmarks(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	if h.m.view != viewCatalog || len(h.m.catalog.visible) != 12 {
		t.Fatalf("initial board did not load catalog: view=%v visible=%d", h.m.view, len(h.m.catalog.visible))
	}

	// Navigation.
	h.press("j")
	if h.m.catalog.cursor != 1 {
		t.Fatalf("cursor = %d, want 1", h.m.catalog.cursor)
	}
	h.press("G")
	if h.m.catalog.cursor != 11 {
		t.Fatalf("cursor after G = %d, want 11", h.m.catalog.cursor)
	}
	h.press("g")
	if h.m.catalog.cursor != 0 {
		t.Fatalf("cursor after g = %d, want 0", h.m.catalog.cursor)
	}
	h.press("ctrl+d")
	if h.m.catalog.cursor == 0 {
		t.Fatalf("ctrl+d did not move")
	}
	h.press("g")

	// / search filters live; Enter keeps, Esc clears.
	h.press("/")
	h.typing("generics")
	if len(h.m.catalog.visible) != 1 || h.m.catalog.visible[0].No != 54100004 {
		t.Fatalf("search result = %+v", h.m.catalog.visible)
	}
	if view := h.plainView(); !strings.Contains(view, "generics") || !strings.Contains(view, "/ generics") {
		t.Error("search input not rendered while typing")
	}
	h.press("enter")
	if h.m.catalog.searching || len(h.m.catalog.visible) != 1 {
		t.Fatal("enter should keep the filter and blur the input")
	}
	if !strings.Contains(h.plainView(), `Filter: "generics"`) {
		t.Error("active filter marker missing after enter")
	}
	h.press("esc")
	if h.m.catalog.query != "" || len(h.m.catalog.visible) != 12 {
		t.Fatalf("esc should clear the filter: query=%q visible=%d", h.m.catalog.query, len(h.m.catalog.visible))
	}

	// Search by post number too.
	h.press("/")
	h.typing("54100012")
	if len(h.m.catalog.visible) != 1 || h.m.catalog.visible[0].No != 54100012 {
		t.Fatalf("number search failed: %+v", h.m.catalog.visible)
	}
	h.press("esc")

	// Bookmark the distro thread.
	h.selectCatalogThread(54100002)
	h.press("b")
	if !h.m.lib.IsBookmarked("g", 54100002) {
		t.Fatal("bookmark not set")
	}
	if lib := h.loadLibrary(); !lib.IsBookmarked("g", 54100002) {
		t.Fatal("bookmark not persisted")
	}
	if !strings.Contains(h.plainView(), "★ Which Linux distro") {
		t.Error("bookmark star not rendered in catalog")
	}
	// Moving away keeps the cursor on the same thread after rebuilds.
	if h.m.catalog.visible[h.m.catalog.cursor].No != 54100002 {
		t.Error("cursor lost after bookmarking")
	}

	// B shows bookmarks only; removing the bookmark empties the filtered list.
	h.press("B")
	if !h.m.catalog.bookmarksOnly || len(h.m.catalog.visible) != 1 || h.m.catalog.visible[0].No != 54100002 {
		t.Fatalf("bookmarks-only view = %+v", h.m.catalog.visible)
	}
	if !strings.Contains(h.plainView(), "bookmarks only") {
		t.Error("bookmarks-only marker missing")
	}
	h.press("b") // un-bookmark
	if h.m.lib.IsBookmarked("g", 54100002) {
		t.Fatal("bookmark not removed")
	}
	if len(h.m.catalog.visible) != 0 || !strings.Contains(h.plainView(), "No bookmarks on /g/ yet") {
		t.Errorf("expected empty bookmarks-only state, visible=%d", len(h.m.catalog.visible))
	}
	h.press("B") // back to all threads
	if len(h.m.catalog.visible) != 12 {
		t.Fatalf("visible after B off = %d", len(h.m.catalog.visible))
	}
	if lib := h.loadLibrary(); lib.IsBookmarked("g", 54100002) {
		t.Error("bookmark removal not persisted")
	}
}

func TestCatalogRefreshAndEmptyDemoBoard(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	cmd := h.pressRaw("r")
	if !h.m.catalog.loading || !h.m.loading {
		t.Fatal("refresh should mark the catalog loading")
	}
	if second := h.pressRaw("r"); second != nil {
		t.Error("refresh while loading should be ignored")
	}
	h.pump(cmd)
	if h.m.loading {
		t.Fatal("loading flag stuck after refresh")
	}
	if !strings.Contains(h.m.status, "Catalog refreshed") {
		t.Errorf("status = %q, want refresh confirmation", h.m.status)
	}
	h.assertLayout()

	// A demo board without fixtures loads gracefully with a helpful message.
	h.m.boards.loading = false
	h.pump(h.m.startCatalog("sci"))
	if h.m.catalog.board != "sci" || !h.m.catalog.loaded || len(h.m.catalog.visible) != 0 {
		t.Fatalf("sci catalog state: board=%q loaded=%v visible=%d", h.m.catalog.board, h.m.catalog.loaded, len(h.m.catalog.visible))
	}
	view := h.plainView()
	if !strings.Contains(view, "No threads on /sci/ in demo mode") || !strings.Contains(view, "/sci/") {
		t.Error("empty demo catalog message missing")
	}
	h.assertLayout()

	// Starting on an NSFW board in demo mode drops back to the picker.
	h2 := newHarness(t, "b")
	h2.boot()
	if h2.m.view != viewBoards {
		t.Fatalf("NSFW initial board should be blocked, view=%v", h2.m.view)
	}
	if !strings.Contains(h2.m.status, "NSFW boards are hidden") {
		t.Errorf("status = %q", h2.m.status)
	}
}

func TestCatalogLocalFiltersViaPalette(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	// Add a word filter through the command palette prompt.
	h.press(":")
	h.typing("word filter")
	if len(h.m.paletteItems) == 0 || !strings.Contains(h.m.paletteItems[h.m.paletteCur].Title, "Add word filter") {
		t.Fatalf("palette filter = %+v", h.m.paletteItems)
	}
	h.press("enter")
	if h.m.overlay != overlayPrompt || h.m.promptKind != promptWordFilter {
		t.Fatalf("prompt not open: overlay=%v kind=%v", h.m.overlay, h.m.promptKind)
	}
	if !strings.Contains(h.plainView(), "Add word filter") {
		t.Error("prompt title missing")
	}
	h.typing("linux")
	h.assertLayout()
	h.press("enter")

	if len(h.m.lib.WordFilters) != 1 || h.m.lib.WordFilters[0] != "linux" {
		t.Fatalf("word filters = %v", h.m.lib.WordFilters)
	}
	if lib := h.loadLibrary(); len(lib.WordFilters) != 1 || lib.WordFilters[0] != "linux" {
		t.Fatalf("word filter not persisted: %v", lib.WordFilters)
	}
	if len(h.m.catalog.visible) != 11 || h.m.catalog.hiddenByFilters != 1 {
		t.Fatalf("visible=%d hidden=%d, want 11/1", len(h.m.catalog.visible), h.m.catalog.hiddenByFilters)
	}
	if !strings.Contains(h.plainView(), "1 hidden by local filters") {
		t.Error("hidden filter count not shown")
	}
	for _, th := range h.m.catalog.visible {
		if th.No == 54100002 {
			t.Fatal("filtered thread still visible")
		}
	}

	// Duplicate filter is rejected with a message and no file change.
	h.press(":")
	h.typing("word filter")
	h.press("enter")
	h.typing("LINUX")
	h.press("enter")
	if len(h.m.lib.WordFilters) != 1 {
		t.Fatalf("duplicate filter added: %v", h.m.lib.WordFilters)
	}
	if !strings.Contains(h.m.status, "already exists") {
		t.Errorf("status = %q, want duplicate notice", h.m.status)
	}

	// Subject filter via palette.
	h.press(":")
	h.typing("subject filter")
	h.press("enter")
	h.typing("keyboard")
	h.press("enter")
	if len(h.m.lib.SubjectFilters) != 1 || h.m.lib.SubjectFilters[0] != "keyboard" {
		t.Fatalf("subject filters = %v", h.m.lib.SubjectFilters)
	}
	if h.m.catalog.hiddenByFilters != 2 || len(h.m.catalog.visible) != 10 {
		t.Fatalf("visible=%d hidden=%d, want 10/2", len(h.m.catalog.visible), h.m.catalog.hiddenByFilters)
	}
	for _, th := range h.m.catalog.visible {
		if th.No == 54100005 {
			t.Fatal("subject-filtered thread still visible")
		}
	}

	// Clear filters via palette: everything returns.
	h.press(":")
	h.typing("clear local filters")
	h.press("enter")
	if len(h.m.lib.WordFilters) != 0 || len(h.m.lib.SubjectFilters) != 0 {
		t.Fatalf("filters not cleared: %v / %v", h.m.lib.WordFilters, h.m.lib.SubjectFilters)
	}
	if len(h.m.catalog.visible) != 12 || h.m.catalog.hiddenByFilters != 0 {
		t.Fatalf("visible=%d hidden=%d after clear", len(h.m.catalog.visible), h.m.catalog.hiddenByFilters)
	}
	if lib := h.loadLibrary(); len(lib.WordFilters) != 0 || len(lib.SubjectFilters) != 0 {
		t.Fatalf("cleared filters not persisted: %+v", lib)
	}
}

func TestCatalogFooterHintsAndKeys(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	view := h.plainView()
	for _, want := range []string{"enter open", "/ search", "s sort", "b bookmark", "o browser", "r refresh", "? help"} {
		if !strings.Contains(view, want) {
			t.Errorf("catalog footer missing %q", want)
		}
	}
	// Mouse wheel is covered in the mouse test; ensure unknown keys do nothing.
	cursor := h.m.catalog.cursor
	h.press("z")
	h.press("up")
	if h.m.catalog.cursor != cursor {
		t.Error("unexpected cursor change from unknown key")
	}
}

func TestWindowResizeRecomputesLayout(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	// Shrink: layout still fills the screen exactly.
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	h.assertLayout()
	h.press("j")
	h.press("j")
	h.press("enter") // sticky thread 54100001
	if h.m.view != viewThread || !h.m.thread.loaded {
		t.Fatalf("thread did not open: view=%v loaded=%v", h.m.view, h.m.thread.loaded)
	}
	h.assertLayout()

	h.send(tea.WindowSizeMsg{Width: 64, Height: 18})
	h.assertLayout()
	h.send(tea.WindowSizeMsg{Width: 200, Height: 50})
	h.assertLayout()

	// Overlays also fit the layout at various sizes.
	for _, size := range [][2]int{{80, 24}, {120, 40}, {60, 18}} {
		h.send(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		h.press("?")
		h.assertLayout()
		h.press("esc")
		h.press("S")
		h.assertLayout()
		h.press("esc")
		h.press(":")
		h.assertLayout()
		h.press("esc")
		h.press("ctrl+b")
		h.assertLayout()
		h.press("esc")
	}
}

func TestSmallTerminalNotice(t *testing.T) {
	h := newHarness(t, "")
	h.boot()
	h.send(tea.WindowSizeMsg{Width: 30, Height: 8})
	if !strings.Contains(h.plainView(), "Terminal too small") {
		t.Error("small terminal notice missing")
	}
	h.send(tea.WindowSizeMsg{Width: 80, Height: 24})
	if strings.Contains(h.plainView(), "Terminal too small") {
		t.Error("notice should disappear after growing")
	}
	h.assertLayout()
}
