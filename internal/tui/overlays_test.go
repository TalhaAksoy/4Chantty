package tui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/media"
	"chantty/internal/models"
)

func TestPaletteCommandsAndThemeSwitch(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	h.press(":")
	if h.m.overlay != overlayPalette {
		t.Fatalf("overlay = %v, want palette", h.m.overlay)
	}
	if len(h.m.paletteItems) < 20 {
		t.Fatalf("palette items = %d, want a rich command list", len(h.m.paletteItems))
	}
	view := h.plainView()
	for _, want := range []string{"Command Palette", "Switch board", "Refresh", "Toggle NSFW boards", "Toggle spoiler reveal", "Open settings"} {
		if !strings.Contains(view, want) {
			t.Errorf("palette missing %q", want)
		}
	}
	// Commands further down the list are reachable by filtering; verify they
	// exist in the item list.
	titles := make(map[string]bool)
	for _, it := range h.m.paletteItems {
		titles[it.Title] = true
	}
	for _, want := range []string{"Theme: mocha", "Quit chantty", "Open bookmarks", "Add word filter…", "Go to thread number…", "Back to board picker"} {
		if !titles[want] {
			t.Errorf("palette command %q missing", want)
		}
	}
	h.assertLayout()

	// Typing filters; Enter runs the selected command.
	h.typing("mocha")
	if len(h.m.paletteItems) != 1 || h.m.paletteItems[0].Title != "Theme: mocha" {
		t.Fatalf("filtered palette = %+v", h.m.paletteItems)
	}
	h.assertLayout()
	h.press("enter")
	if h.m.overlay != overlayNone {
		t.Fatalf("overlay should close after running a command, got %v", h.m.overlay)
	}
	if h.m.cfg.Theme != "mocha" || h.m.styles.T.Name != "mocha" {
		t.Fatalf("theme not applied: cfg=%q styles=%q", h.m.cfg.Theme, h.m.styles.T.Name)
	}
	if got := h.loadConfig().Theme; got != "mocha" {
		t.Fatalf("theme not persisted: %q", got)
	}
	if !strings.Contains(h.m.status, "Theme: mocha") {
		t.Errorf("status = %q", h.m.status)
	}
	if !strings.Contains(h.plainView(), "offline") || !strings.Contains(h.plainView(), "Boards") {
		t.Error("view broken after theme switch")
	}
	h.assertLayout()

	// Ctrl+P opens the palette; empty result state; Enter does nothing.
	h.press("ctrl+p")
	if h.m.overlay != overlayPalette {
		t.Fatal("ctrl+p did not open the palette")
	}
	h.typing("zzzz")
	if len(h.m.paletteItems) != 0 {
		t.Fatalf("expected no matches, got %d", len(h.m.paletteItems))
	}
	if !strings.Contains(h.plainView(), "No matching commands") {
		t.Error("empty palette state missing")
	}
	h.press("enter")
	if h.m.overlay != overlayPalette {
		t.Error("Enter with no matches should keep the palette open")
	}
	h.press("esc")
	if h.m.overlay != overlayNone {
		t.Fatal("esc did not close the palette")
	}

	// Toggle spoilers through the palette.
	h.press(":")
	h.typing("spoiler")
	if len(h.m.paletteItems) == 0 || !strings.Contains(h.m.paletteItems[0].Title, "spoiler") {
		t.Fatalf("spoiler palette filter = %+v", h.m.paletteItems)
	}
	h.press("enter")
	if !h.m.cfg.RevealSpoilers || !h.loadConfig().RevealSpoilers {
		t.Fatal("spoiler reveal not toggled/persisted via palette")
	}

	// Toggle NSFW through the palette.
	h.press(":")
	h.typing("nsfw")
	h.press("enter")
	if !h.m.cfg.ShowNSFW || !h.loadConfig().ShowNSFW || len(h.m.boards.visible) != 36 {
		t.Fatalf("NSFW not toggled via palette: cfg=%v visible=%d", h.m.cfg.ShowNSFW, len(h.m.boards.visible))
	}

	// Open settings, help and bookmarks through the palette.
	h.press(":")
	h.typing("open settings")
	h.press("enter")
	if h.m.overlay != overlaySettings {
		t.Fatal("palette did not open settings")
	}
	h.press("esc")

	h.press(":")
	h.typing("show help")
	h.press("enter")
	if h.m.overlay != overlayHelp {
		t.Fatal("palette did not open help")
	}
	h.press("esc")

	h.press(":")
	h.typing("open bookmarks")
	h.press("enter")
	if h.m.overlay != overlayBookmarks {
		t.Fatal("palette did not open bookmarks")
	}
	h.press("esc")

	// "Next theme" cycles from mocha to high-contrast.
	h.press(":")
	h.typing("next theme")
	h.press("enter")
	if h.m.cfg.Theme != "high-contrast" || h.loadConfig().Theme != "high-contrast" {
		t.Fatalf("next theme = %q", h.m.cfg.Theme)
	}
	h.assertLayout()

	// Palette navigation with arrows works independent of filtering.
	h.press(":")
	h.typing("theme")
	first := h.m.paletteItems[0].Title
	h.press("down")
	if h.m.paletteCur != 1 {
		t.Fatalf("palette cursor = %d, want 1", h.m.paletteCur)
	}
	h.press("up")
	if h.m.paletteCur != 0 || h.m.paletteItems[0].Title != first {
		t.Fatal("palette cursor navigation broken")
	}
	h.press("esc")
}

func TestSettingsLiveEditsPersist(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	h.press("S")
	if h.m.overlay != overlaySettings {
		t.Fatalf("overlay = %v, want settings", h.m.overlay)
	}
	view := h.plainView()
	for _, want := range []string{"Settings", "Theme", "Image protocol", "Show NSFW boards", "Reveal spoilers", "External video player", "Default catalog sort", "dark", "hidden (default)", "masked (default)"} {
		if !strings.Contains(view, want) {
			t.Errorf("settings view missing %q", want)
		}
	}
	h.assertLayout()

	// Row 0: Theme. Right cycles dark → light and persists immediately.
	h.press("right")
	if h.m.cfg.Theme != "light" || h.m.styles.T.Name != "light" {
		t.Fatalf("theme = %q / styles %q, want light", h.m.cfg.Theme, h.m.styles.T.Name)
	}
	if got := h.loadConfig().Theme; got != "light" {
		t.Fatalf("persisted theme = %q, want light", got)
	}
	if !strings.Contains(h.plainView(), "Theme: light") && !strings.Contains(h.m.status, "Theme: light") {
		t.Error("theme change not reflected")
	}
	// Left cycles back, wrapping through the theme list to dark.
	h.press("left")
	if h.m.cfg.Theme != "dark" || h.loadConfig().Theme != "dark" {
		t.Fatalf("theme after left = %q", h.m.cfg.Theme)
	}
	// Left from the first theme wraps to the last (mono).
	h.press("left")
	if h.m.cfg.Theme != "mono" || h.loadConfig().Theme != "mono" {
		t.Fatalf("theme wrap = %q, want mono", h.m.cfg.Theme)
	}
	h.assertLayout()
	h.press("right") // back to dark
	if h.m.cfg.Theme != "dark" {
		t.Fatalf("theme = %q, want dark", h.m.cfg.Theme)
	}

	// Row 1: Image protocol.
	h.press("j")
	h.press("right")
	if h.m.cfg.ImageProtocol != "kitty" || h.loadConfig().ImageProtocol != "kitty" {
		t.Fatalf("image protocol = %q, want kitty", h.m.cfg.ImageProtocol)
	}
	if !strings.Contains(h.plainView(), "kitty") {
		t.Error("protocol value not rendered")
	}
	h.press("left")
	if h.m.cfg.ImageProtocol != "auto" || h.loadConfig().ImageProtocol != "auto" {
		t.Fatalf("image protocol = %q, want auto", h.m.cfg.ImageProtocol)
	}

	// Row 2: NSFW visibility; list and persisted config update.
	h.press("j")
	h.press("enter")
	if !h.m.cfg.ShowNSFW || !h.loadConfig().ShowNSFW || len(h.m.boards.visible) != 36 {
		t.Fatalf("NSFW toggle failed: cfg=%v visible=%d", h.m.cfg.ShowNSFW, len(h.m.boards.visible))
	}
	h.assertLayout()
	if !strings.Contains(h.plainView(), "shown") {
		t.Error("NSFW setting value not updated in view")
	}

	// Row 3: reveal spoilers.
	h.press("j")
	h.press("space")
	if !h.m.cfg.RevealSpoilers || !h.loadConfig().RevealSpoilers {
		t.Fatal("spoiler toggle failed")
	}

	// Row 4: external video player (text edit).
	h.press("j")
	h.press("enter")
	if !h.m.settingsEditing || !h.m.settingsInput.Focused() {
		t.Fatal("external player edit mode not engaged")
	}
	h.assertLayout()
	h.typing("mpv --fs")
	h.assertLayout()
	h.press("enter")
	if h.m.settingsEditing {
		t.Fatal("edit mode should end after Enter")
	}
	if h.m.cfg.ExternalPlayer != "mpv --fs" || h.loadConfig().ExternalPlayer != "mpv --fs" {
		t.Fatalf("external player = %q, want mpv --fs", h.m.cfg.ExternalPlayer)
	}
	if !strings.Contains(h.plainView(), "mpv --fs") && !strings.Contains(h.m.status, "mpv --fs") {
		t.Error("external player value not reflected")
	}

	// Esc cancels an in-progress edit without touching the saved value.
	h.press("enter")
	if !h.m.settingsEditing {
		t.Fatal("edit mode not re-engaged")
	}
	h.typing(" --oops")
	h.press("esc")
	if h.m.settingsEditing || h.m.cfg.ExternalPlayer != "mpv --fs" || h.loadConfig().ExternalPlayer != "mpv --fs" {
		t.Fatalf("cancel leaked: editing=%v player=%q", h.m.settingsEditing, h.m.cfg.ExternalPlayer)
	}

	// Row 5: default catalog sort.
	h.press("j")
	h.press("right")
	if h.m.cfg.DefaultSort != "replies" || h.loadConfig().DefaultSort != "replies" {
		t.Fatalf("default sort = %q, want replies", h.m.cfg.DefaultSort)
	}
	if !strings.Contains(h.plainView(), "replies") {
		t.Error("sort value not rendered")
	}
	// Changing default sort applies to the catalog when it is opened later.
	h.press("S")
	if h.m.overlay != overlayNone {
		t.Fatal("S did not close the settings overlay")
	}
	h.selectBoard("g")
	h.press("enter")
	if h.m.catalog.sort != "replies" {
		t.Fatalf("catalog sort = %q, want stored default replies", h.m.catalog.sort)
	}
	if h.m.catalog.visible[0].No != 54100001 || h.m.catalog.visible[1].Replies < h.m.catalog.visible[2].Replies {
		t.Error("stored default sort not applied to new catalog")
	}

	// Reopen settings from the catalog: h/l keys also cycle, esc closes.
	h.press("S")
	if h.m.overlay != overlaySettings {
		t.Fatal("settings did not open from catalog")
	}
	h.press("h") // Theme: replies? theme is dark → prev wraps to mono
	if h.m.cfg.Theme != "mono" {
		t.Fatalf("h did not cycle theme backwards: %q", h.m.cfg.Theme)
	}
	h.press("esc")
	if h.m.overlay != overlayNone {
		t.Fatal("esc did not close settings")
	}
}

func TestSettingsNSFWHideLeavesNSFWBoard(t *testing.T) {
	h := newHarness(t, "")
	h.boot()
	h.press("n") // show NSFW boards
	if !h.m.cfg.ShowNSFW {
		t.Fatal("setup: NSFW not shown")
	}
	h.selectBoard("b")
	h.press("enter")
	if h.m.view != viewCatalog || h.m.catalog.board != "b" {
		t.Fatalf("setup: could not open /b/: view=%v board=%q", h.m.view, h.m.catalog.board)
	}
	// Hide NSFW from settings while on /b/.
	h.press("S")
	h.press("j")
	h.press("j") // Show NSFW boards row
	h.press("left")
	if h.m.cfg.ShowNSFW {
		t.Fatal("NSFW flag still true")
	}
	h.press("esc")
	if h.m.view != viewBoards {
		t.Fatalf("hiding NSFW should leave the NSFW board, view=%v", h.m.view)
	}
	if strings.Contains(h.m.status, "NSFW") == false {
		t.Errorf("status = %q, want NSFW notice", h.m.status)
	}
	for _, b := range h.m.boards.visible {
		if b.NSFW() {
			t.Fatalf("NSFW board %q visible", b.Board)
		}
	}
	if h.loadConfig().ShowNSFW {
		t.Error("NSFW hide not persisted")
	}
}

func TestHelpOverlayIsDynamicAndScrolls(t *testing.T) {
	h := newHarness(t, "")
	h.boot()
	h.send(tea.WindowSizeMsg{Width: 100, Height: 24})

	h.press("?")
	if h.m.overlay != overlayHelp {
		t.Fatalf("overlay = %v, want help", h.m.overlay)
	}
	if h.m.helpTab != helpTabCurrent {
		t.Fatalf("help tab = %d, want Current by default", h.m.helpTab)
	}
	view := h.plainView()
	for _, want := range []string{"Help · keybindings", "Current view · Board picker", "Global", "Tab view · j/k scroll · Esc close"} {
		if !strings.Contains(view, want) {
			t.Errorf("help overlay missing %q:\n%s", want, view)
		}
	}
	h.assertLayout()

	// Every section comes from the live key map.
	var titles []string
	for _, g := range h.m.helpGroups() {
		titles = append(titles, g.Title)
	}
	for _, want := range []string{"Global", "Board picker", "Catalog", "Thread", "In-thread search", "Link picker", "Image viewer", "Settings & prompts", "Bookmarks overlay", "Mouse"} {
		if !strings.Contains(strings.Join(titles, "|"), want) {
			t.Errorf("help groups missing section %q", want)
		}
	}

	// The All tab exposes every group. Render it at full height once to
	// inspect everything, then restore the viewport.
	h.press("3")
	if h.m.helpTab != helpTabAll {
		t.Fatalf("help tab after 3 = %d, want All", h.m.helpTab)
	}
	fullH := h.m.helpVP.Height
	h.m.helpVP.Height = 400
	content := stripANSI(h.m.helpVP.View())
	h.m.helpVP.Height = fullH
	for _, want := range []string{
		"Global", "Board picker", "Catalog", "Thread", "Mouse", "In-thread search",
		"open in browser", "jump back", "bookmark", "spoilers", "links", "copy URL",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("help content missing dynamic text %q", want)
		}
	}
	h.press("1")
	if h.m.helpTab != helpTabCurrent {
		t.Fatalf("help tab after 1 = %d, want Current", h.m.helpTab)
	}
	// Scrolling is testable on the All tab, whose content exceeds the viewport.
	h.press("3")
	h.m.helpVP.GotoTop()
	if h.m.helpVP.TotalLineCount() <= h.m.helpVP.Height {
		t.Fatalf("help content too short to test scrolling: %d lines", h.m.helpVP.TotalLineCount())
	}
	h.press("j")
	h.press("j")
	h.press("j")
	if got := h.m.helpVP.YOffset; got != 3 {
		t.Fatalf("help offset after jjj = %d, want 3", got)
	}
	h.press("G")
	if !h.m.helpVP.AtBottom() {
		t.Error("G did not scroll help to the bottom")
	}
	h.assertLayout()
	h.press("g")
	if h.m.helpVP.YOffset != 0 {
		t.Errorf("g did not scroll help to the top: %d", h.m.helpVP.YOffset)
	}
	h.press("ctrl+d")
	if h.m.helpVP.YOffset == 0 {
		t.Error("ctrl+d did not scroll help")
	}

	// ? and esc both close the overlay; reopening resets to Current at top.
	h.press("?")
	if h.m.overlay != overlayNone {
		t.Fatal("? did not close help")
	}
	h.press("?")
	if h.m.helpTab != helpTabCurrent || h.m.helpVP.YOffset != 0 {
		t.Fatalf("reopening help did not reset tab/top: tab=%d offset=%d", h.m.helpTab, h.m.helpVP.YOffset)
	}
	h.press("esc")
	if h.m.overlay != overlayNone {
		t.Fatal("esc did not close help")
	}
}

func TestBookmarksOverlayOpenAndRemove(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	// Bookmark two threads from the catalog.
	h.selectCatalogThread(54100001)
	h.press("b")
	h.selectCatalogThread(54100002)
	h.press("b")
	lib := h.loadLibrary()
	if len(lib.Bookmarks) != 2 || lib.Bookmarks[0].ThreadNo != 54100002 || lib.Bookmarks[1].ThreadNo != 54100001 {
		t.Fatalf("bookmarks = %+v", lib.Bookmarks)
	}

	h.press("ctrl+b")
	if h.m.overlay != overlayBookmarks {
		t.Fatalf("overlay = %v, want bookmarks", h.m.overlay)
	}
	view := h.plainView()
	for _, want := range []string{"Bookmarks", "/g/ No.54100002", "Which Linux distro should I install?", "/g/ No.54100001", "Technology Sticky", "Enter open thread", "x remove bookmark"} {
		if !strings.Contains(view, want) {
			t.Errorf("bookmarks overlay missing %q", want)
		}
	}
	h.assertLayout()

	// Enter opens the selected bookmark's thread.
	h.press("enter")
	if h.m.overlay != overlayNone || h.m.view != viewThread || !h.m.thread.loaded || h.m.thread.no != 54100002 {
		t.Fatalf("bookmark open failed: overlay=%v view=%v loaded=%v no=%d", h.m.overlay, h.m.view, h.m.thread.loaded, h.m.thread.no)
	}
	// Leaving returns to the already-loaded catalog.
	h.press("esc")
	if h.m.view != viewCatalog || h.m.catalog.board != "g" {
		t.Fatalf("back from thread: view=%v board=%q", h.m.view, h.m.catalog.board)
	}

	// Remove the second bookmark from the overlay with x.
	h.press("ctrl+b")
	h.press("j")
	if h.m.bookmarkCursor != 1 {
		t.Fatalf("bookmark cursor = %d, want 1", h.m.bookmarkCursor)
	}
	h.press("x")
	if h.m.overlay != overlayBookmarks {
		t.Fatal("removing a bookmark should keep the overlay open")
	}
	lib = h.loadLibrary()
	if len(lib.Bookmarks) != 1 || lib.Bookmarks[0].ThreadNo != 54100002 {
		t.Fatalf("bookmark removal failed: %+v", lib.Bookmarks)
	}
	if strings.Contains(h.plainView(), "/g/ No.54100001") {
		t.Error("removed bookmark still visible")
	}
	if !strings.Contains(h.m.status, "Removed bookmark") {
		t.Errorf("status = %q", h.m.status)
	}

	// Opening a bookmark from another board that has no demo fixture yields
	// the 404 state, and backing out loads that board's (empty) catalog.
	h.m.lib.ToggleBookmark("sci", 54100002, "Sci bookmark")
	h.press("g")
	if h.m.bookmarkCursor != 0 {
		t.Fatalf("cursor after g = %d, want 0", h.m.bookmarkCursor)
	}
	h.press("enter")
	if h.m.view != viewThread || !h.m.thread.notFound || h.m.thread.board != "sci" {
		t.Fatalf("expected demo 404 for sci bookmark: view=%v notFound=%v board=%q", h.m.view, h.m.thread.notFound, h.m.thread.board)
	}
	h.press("esc")
	if h.m.view != viewCatalog || h.m.catalog.board != "sci" || !h.m.catalog.loaded {
		t.Fatalf("leaving thread did not load sci catalog: view=%v board=%q loaded=%v", h.m.view, h.m.catalog.board, h.m.catalog.loaded)
	}
	if !strings.Contains(h.plainView(), "No threads on /sci/ in demo mode") {
		t.Error("empty sci catalog message missing")
	}
	h.press("esc")
	if h.m.view != viewBoards {
		t.Fatalf("esc from sci catalog should return to boards, view=%v", h.m.view)
	}

	// Removing the last bookmark shows the empty state.
	h.press("ctrl+b")
	h.press("x")
	h.press("x")
	if len(h.m.lib.Bookmarks) != 0 || !strings.Contains(h.plainView(), "No bookmarked threads yet") {
		t.Fatalf("empty bookmarks state missing: %v", h.m.lib.Bookmarks)
	}
	h.press("esc")
}

func TestImageOverlayHalfblocksAndExternalOpen(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	// A post without an attachment.
	h.selectThreadPost(4) // 54100204
	h.press("i")
	if h.m.overlay != overlayNone || !strings.Contains(h.m.status, "no image or video attachment") {
		t.Fatalf("no-image post: overlay=%v status=%q", h.m.overlay, h.m.status)
	}

	// OP has an embedded demo image (demo1.png, 640x360).
	h.selectThreadPost(0)
	h.press("i")
	if h.m.overlay != overlayImage || h.m.image == nil {
		t.Fatalf("image overlay not open: overlay=%v", h.m.overlay)
	}
	ov := h.m.image
	if ov.state != imgStateReady || ov.protocol != "halfblocks" {
		t.Fatalf("image state = %v protocol = %q err=%q", ov.state, ov.protocol, ov.errText)
	}
	if !strings.Contains(ov.content, "▀") || len(ov.content) == 0 {
		t.Fatal("halfblocks renderer output missing")
	}
	if ov.data == nil || ov.data.Width != 640 || ov.data.Height != 360 || !ov.data.Embedded {
		t.Fatalf("unexpected decoded image: %+v", ov.data)
	}
	if h.m.loading {
		t.Error("header spinner should not be active for image loading")
	}
	view := h.plainView()
	for _, want := range []string{
		"Image · No.54100002 · distro_choices.png · 640x360 · 14.5 KB", "[full image]",
		"halfblocks", "▀", "t thumbnail/full", "o open externally", "Esc close",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("image overlay missing %q", want)
		}
	}
	h.assertLayout()

	// Embedded demo URLs have no separate thumbnail: t explains that.
	h.press("t")
	if ov.state != imgStateReady || !strings.Contains(h.m.status, "only one resolution") {
		t.Fatalf("t on single-resolution image: state=%v status=%q", ov.state, h.m.status)
	}

	// o materialises the embedded image and opens it with the OS opener.
	h.press("o")
	targets, players := h.opener.calls()
	if len(targets) != 1 || players[0] != "" {
		t.Fatalf("opener calls = %v %v", targets, players)
	}
	got, err := os.ReadFile(targets[0])
	if err != nil {
		t.Fatalf("open target missing: %v", err)
	}
	ref, err := h.m.media.Load(context.Background(), "embedded://demo1.png")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, ref.Raw) {
		t.Error("materialised file differs from the embedded demo image")
	}
	if !strings.Contains(h.m.status, "Opened image externally") || h.m.statusK != statusOK {
		t.Fatalf("status = %q kind=%v", h.m.status, h.m.statusK)
	}

	// Esc closes the overlay and returns to the untouched thread view.
	h.press("esc")
	if h.m.overlay != overlayNone || h.m.image != nil {
		t.Fatalf("overlay not closed: overlay=%v image=%v", h.m.overlay, h.m.image)
	}
	if h.m.view != viewThread || !strings.Contains(h.plainView(), "Which Linux distro should I install?") {
		t.Error("thread view not restored after closing image overlay")
	}

	// The disabled protocol renders an explanatory placeholder.
	h.m.cfg.ImageProtocol = "disabled"
	h.press("i")
	ov = h.m.image
	if ov == nil || ov.state != imgStateReady || ov.protocol != "disabled" || !strings.Contains(ov.content, "disabled") {
		t.Fatalf("disabled render: %+v", ov)
	}
	if !strings.Contains(h.plainView(), "rendering is disabled") {
		t.Error("disabled placeholder not visible")
	}
	h.press("esc")
}

func TestImageOverlayFailureAndVideo(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	// Custom thread: one broken image post and one webm video post.
	h.m.startThread("g", 900)
	posts := []models.Post{
		{No: 900, Time: 1, Resto: 0, Com: "OP with missing image", Tim: 1, Ext: ".png", Filename: "gone", Fsize: 100, W: 10, H: 10, DemoImage: "does-not-exist.png"},
		{No: 901, Time: 2, Resto: 900, Com: "video reply", Tim: 1797840720, Ext: ".webm", Filename: "clip", Fsize: 1048576, W: 640, H: 360, DemoImage: "demo1.png"},
		{No: 902, Time: 3, Resto: 900, Com: "image reply", Tim: 1797840721, Ext: ".jpg", Filename: "photo", Fsize: 2048, W: 640, H: 360, DemoImage: "demo3.png"},
	}
	h.deliverThread("g", 900, false, posts)

	h.press("i")
	if h.m.image == nil || h.m.image.state != imgStateFailed {
		t.Fatalf("missing embedded image should fail gracefully: %+v", h.m.image)
	}
	view := h.plainView()
	if !strings.Contains(view, "Could not load image") || !strings.Contains(view, "opening it externally") {
		t.Errorf("failure state not rendered:\n%s", view)
	}
	h.assertLayout()
	h.press("esc")

	// Video post: thumbnail is shown, t explains that, o uses the configured
	// external player.
	h.m.cfg.ExternalPlayer = "mpv --fs"
	h.press("j") // select the webm post
	if h.m.thread.posts[h.m.thread.selected].No != 901 {
		t.Fatalf("selected = %d, want 901", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("i")
	ov := h.m.image
	if ov == nil || !ov.isVideo || !ov.showThumb || ov.state != imgStateReady {
		t.Fatalf("video overlay state: %+v", ov)
	}
	view = h.plainView()
	for _, want := range []string{"video · thumbnail shown", "[video thumbnail]", "clip.webm", "1.0 MB", "webm"} {
		if !strings.Contains(view, want) {
			t.Errorf("video overlay missing %q", want)
		}
	}
	h.assertLayout()
	h.press("t")
	if !strings.Contains(h.m.status, "Videos show their thumbnail") || ov.showThumb != true {
		t.Fatalf("t on video: status=%q showThumb=%v", h.m.status, ov.showThumb)
	}
	h.press("o")
	targets, players := h.opener.calls()
	if len(targets) != 1 || players[0] != "mpv --fs" {
		t.Fatalf("video open calls = %v / %v", targets, players)
	}
	if _, err := os.Stat(targets[0]); err != nil {
		t.Fatalf("video target not materialised: %v", err)
	}
	if !strings.Contains(h.m.status, "Opened video externally") {
		t.Errorf("status = %q", h.m.status)
	}
	h.press("esc")

	// In Thread View, o now opens the selected post's canonical 4chan URL in
	// the browser without downloading or opening the attached media (even for
	// videos and even when an external video player is configured).
	h.press("o")
	targets, players = h.opener.calls()
	wantVideoURL := "https://boards.4chan.org/g/thread/900#p901"
	if len(targets) != 2 || targets[1] != wantVideoURL || players[1] != "" {
		t.Fatalf("thread o browser calls = %v / %v, want %q with empty player", targets, players, wantVideoURL)
	}
	if h.m.status != "Opened "+wantVideoURL || h.m.statusK != statusOK {
		t.Fatalf("thread o status = %q kind=%v", h.m.status, h.m.statusK)
	}
	// A non-video reply also opens its #p URL, never the media attachment.
	h.press("j") // select post 902 (JPEG image)
	if h.m.thread.posts[h.m.thread.selected].No != 902 {
		t.Fatalf("selected = %d, want 902", h.m.thread.posts[h.m.thread.selected].No)
	}
	h.press("o")
	targets, players = h.opener.calls()
	wantImgURL := "https://boards.4chan.org/g/thread/900#p902"
	if len(targets) != 3 || targets[2] != wantImgURL || players[2] != "" {
		t.Fatalf("image reply o browser calls = %v / %v, want %q", targets, players, wantImgURL)
	}
	if h.m.status != "Opened "+wantImgURL || h.m.statusK != statusOK {
		t.Fatalf("image reply o status = %q kind=%v", h.m.status, h.m.statusK)
	}
	// An opener failure is surfaced in the status bar with the URL.
	h.opener.mu.Lock()
	h.opener.err = errors.New("no handler")
	h.opener.mu.Unlock()
	h.press("o")
	if h.m.statusK != statusErr || !strings.Contains(h.m.status, "Could not open "+wantImgURL) || !strings.Contains(h.m.status, "no handler") {
		t.Fatalf("opener error not surfaced: kind=%v status=%q", h.m.statusK, h.m.status)
	}
}

func TestImageOverlayRawProtocolsAndResize(t *testing.T) {
	h := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
	h.boot()
	h.openThreadViaCatalog(54100002)

	// Kitty: the overlay is a grid of U+10EEEE placeholder cells; the
	// transmit+virtual-placement control is emitted once ahead of the frame.
	h.press("i")
	ov := h.m.image
	if ov == nil || ov.state != imgStateReady || ov.protocol != "kitty" {
		t.Fatalf("kitty render state: %+v", ov)
	}
	if !ov.kittyUsed || ov.kittyID <= 0 {
		t.Fatalf("kitty placement state: used=%v id=%d", ov.kittyUsed, ov.kittyID)
	}
	if !strings.Contains(ov.content, string(media.KittyPlaceholderRune)) {
		t.Fatal("kitty cell content missing U+10EEEE placeholders")
	}
	if strings.Contains(ov.content, "\x1b_G") {
		t.Error("kitty transmit must be in the control field, not in the cell grid")
	}
	if strings.Contains(ov.content, "\x1b[38;5;") {
		t.Error("kitty placeholders must use 24-bit foreground colors for the image ID")
	}
	// Protocol output is written directly (not embedded in the frame).
	raw := h.takeRaw()
	overlayTx := fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d,c=%d,r=%d", ov.kittyID, ov.cols, ov.rows)
	for _, want := range []string{overlayTx, "q=2"} {
		if !strings.Contains(raw, want) {
			t.Errorf("kitty protocol output missing %q", want)
		}
	}
	if strings.Count(raw, overlayTx) != 1 {
		t.Errorf("overlay transmit count = %d, want 1 (output %q)", strings.Count(raw, overlayTx), raw[:min(120, len(raw))])
	}
	if again := h.takeRaw(); again != "" {
		t.Errorf("kitty overlay transmit repeated: %q", again[:min(80, len(again))])
	}
	view := h.plainView()
	for _, want := range []string{string(media.KittyPlaceholderRune), "kitty · Unicode placeholders"} {
		if !strings.Contains(view, want) {
			t.Errorf("kitty frame missing %q", want)
		}
	}
	h.assertLayout()

	// Resizing while the overlay is open re-renders at the new cell size with
	// the same explicit image ID (the virtual placement is replaced).
	oldCols := ov.cols
	cmd := h.send(tea.WindowSizeMsg{Width: 100, Height: 30})
	if cmd == nil {
		t.Fatal("resize should schedule an image re-render")
	}
	h.pump(cmd)
	if h.m.image.state != imgStateReady {
		t.Fatalf("state after resize = %v", h.m.image.state)
	}
	if h.m.image.cols == oldCols || h.m.image.rows != h.m.imageAreaRowsForTest() {
		t.Errorf("image area not updated: cols %d -> %d rows %d", oldCols, h.m.image.cols, h.m.image.rows)
	}
	raw = h.takeRaw()
	if !strings.Contains(raw, fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d,c=%d,r=%d", ov.kittyID, h.m.image.cols, h.m.image.rows)) {
		t.Errorf("resized transmit does not carry the new placement size / same id: %q", raw[:min(120, len(raw))])
	}

	// Closing the overlay emits the Kitty delete command for the explicit ID.
	h.press("esc")
	if h.m.overlay != overlayNone || h.m.image != nil {
		t.Fatalf("overlay not closed: overlay=%v image=%v", h.m.overlay, h.m.image)
	}
	raw = h.takeRaw()
	if !strings.Contains(raw, media.KittyDelete(ov.kittyID)) {
		t.Errorf("closing kitty overlay did not emit delete %q: %q", media.KittyDelete(ov.kittyID), raw[:min(120, len(raw))])
	}
	// Delete is one-shot as well.
	if again := h.takeRaw(); again != "" {
		t.Errorf("kitty delete was emitted more than once: %q", again[:min(80, len(again))])
	}

	// Explicit protocol overrides choose the matching renderer. iTerm2 and
	// sixel are raw graphics that request a ClearScreen around open/close.
	for _, tc := range []struct {
		setting string
		prefix  string
		proto   string
		raw     bool
	}{
		{"sixel", "\x1bPq", "sixel", true},
		{"iterm2", "\x1b]1337;File=", "iterm2", true},
		{"halfblocks", "\x1b[38;2;", "halfblocks", false},
		{"disabled", "(", "disabled", false},
	} {
		h.m.cfg.ImageProtocol = tc.setting
		cmd := h.pressRaw("i")
		if tc.raw && cmd == nil {
			t.Fatalf("%s: opening a raw overlay should return cleanup + load commands", tc.setting)
		}
		h.pump(cmd)
		ov = h.m.image
		if ov == nil || ov.state != imgStateReady || string(ov.protocol) != tc.proto || ov.raw != tc.raw {
			t.Fatalf("%s: unexpected state %+v", tc.setting, ov)
		}
		if !strings.HasPrefix(ov.content, tc.prefix) {
			t.Errorf("%s render should start with %q, got %q", tc.setting, tc.prefix, ov.content[:min(30, len(ov.content))])
		}
		if tc.raw {
			// Raw protocols still render the sequence verbatim in the body.
			if view := h.m.View(); !strings.Contains(view, tc.prefix) {
				t.Errorf("%s raw content not present in frame", tc.setting)
			}
		}
		h.press("esc")
	}
}

func TestMouseWheelAndClickSelection(t *testing.T) {
	h := newHarness(t, "")
	h.boot()

	wheel := func(button tea.MouseButton) {
		h.pump(h.send(tea.MouseMsg{Action: tea.MouseActionPress, Button: button, X: 10, Y: 10}))
	}
	click := func(y int) tea.Cmd {
		return h.send(tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 10, Y: y})
	}
	bodyRowY := func(bodyRow int) int { return 1 + bodyRow }

	// Wheel scrolls the board list one item per notch.
	wheel(tea.MouseButtonWheelDown)
	wheel(tea.MouseButtonWheelDown)
	if h.m.boards.cursor != 2 {
		t.Fatalf("cursor after two wheel-downs = %d, want 2", h.m.boards.cursor)
	}
	wheel(tea.MouseButtonWheelUp)
	if h.m.boards.cursor != 1 {
		t.Fatalf("cursor after wheel-up = %d, want 1", h.m.boards.cursor)
	}

	// Board item i occupies content lines 2+2i and 3+2i.
	visible := append([]models.Board(nil), h.m.boards.visible...)
	rowY := bodyRowY(2 + 2*3) // board index 3
	h.pump(click(rowY))
	if h.m.boards.cursor != 3 {
		t.Fatalf("click did not select board 3: cursor=%d", h.m.boards.cursor)
	}
	if h.m.view != viewBoards {
		t.Fatal("single click should only select")
	}
	// Clicking the selected board opens it.
	h.pump(click(rowY))
	if h.m.view != viewCatalog || h.m.catalog.board != visible[3].Board {
		t.Fatalf("second click should open %q: view=%v board=%q", visible[3].Board, h.m.view, h.m.catalog.board)
	}

	// Go back and open /g/ with clicks (index 0).
	h.press("esc")
	if h.m.view != viewBoards {
		t.Fatalf("view = %v", h.m.view)
	}
	h.pump(click(bodyRowY(2))) // select board 0 (/g/)
	if h.m.boards.cursor != 0 {
		t.Fatalf("cursor = %d, want 0", h.m.boards.cursor)
	}
	h.pump(click(bodyRowY(2))) // open /g/
	if h.m.view != viewCatalog || h.m.catalog.board != "g" || !h.m.catalog.loaded {
		t.Fatalf("catalog not opened by click: view=%v board=%q loaded=%v", h.m.view, h.m.catalog.board, h.m.catalog.loaded)
	}

	// Catalog item i occupies content lines 2+4i .. 5+4i.
	catVisible := append([]models.CatalogThread(nil), h.m.catalog.visible...)
	catY := bodyRowY(2 + 4*2) // third thread
	h.pump(click(catY))
	if h.m.catalog.cursor != 2 {
		t.Fatalf("click did not select catalog item 2: cursor=%d", h.m.catalog.cursor)
	}
	h.pump(click(catY))
	if h.m.view != viewThread || h.m.thread.no != catVisible[2].No || !h.m.thread.loaded {
		t.Fatalf("second catalog click should open thread %d: view=%v no=%d", catVisible[2].No, h.m.view, h.m.thread.no)
	}

	// Thread click selects the post under the mouse; clicking it again opens
	// its links (post index 3 quotes the OP and has replies, so the unified
	// selector opens; choosing [Quote] 1 jumps to the OP).
	h.m.thread.vp.SetYOffset(0)
	h.m.renderThread()
	line := h.m.thread.lineStarts[3]
	if line < 0 || line >= h.m.bodyHeight {
		t.Fatalf("test setup: post 3 starts at line %d outside body height %d", line, h.m.bodyHeight)
	}
	threadY := bodyRowY(line)
	h.pump(click(threadY))
	if h.m.thread.selected != 3 {
		t.Fatalf("click did not select post 3: selected=%d", h.m.thread.selected)
	}
	h.pump(click(threadY))
	if h.m.overlay != overlayLinkPicker {
		t.Fatalf("second click should open the link selector, overlay=%v", h.m.overlay)
	}
	if view := h.plainView(); !strings.Contains(view, "[Quote]") || !strings.Contains(view, "[Reply]") {
		t.Errorf("click-opened selector missing labels:\n%s", view)
	}
	h.press("1")
	if h.m.thread.selected != 0 {
		t.Fatalf("choosing the first quote should jump to OP: selected=%d", h.m.thread.selected)
	}

	// Clicks on the header and footer rows are ignored.
	before := h.m.thread.selected
	h.pump(click(0))
	h.pump(click(h.m.height - 1))
	if h.m.thread.selected != before {
		t.Error("header/footer clicks should be ignored")
	}
	h.assertLayout()
}

// imageAreaRowsForTest exposes the overlay's image area height to tests.
func (m *Model) imageAreaRowsForTest() int {
	_, rows := m.imageArea()
	return rows
}
