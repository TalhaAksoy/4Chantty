package tui

import (
	"errors"
	"os"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
)

func TestPostURLFormattingOPAndReply(t *testing.T) {
	cases := []struct {
		name             string
		board            string
		threadNo, postNo int
		want             string
	}{
		{"OP", "g", 54100002, 54100002, "https://boards.4chan.org/g/thread/54100002"},
		{"reply", "g", 54100002, 54100201, "https://boards.4chan.org/g/thread/54100002#p54100201"},
		{"vr reply", "vr", 123456, 123499, "https://boards.4chan.org/vr/thread/123456#p123499"},
	}
	for _, tc := range cases {
		if got := postURL(tc.board, tc.threadNo, tc.postNo); got != tc.want {
			t.Errorf("%s: postURL = %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestOpenSelectedPostInBrowser(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openCatalogG()
	h.selectCatalogThread(54100002)

	assertNoMediaCache := func(stage string) {
		t.Helper()
		entries, err := os.ReadDir(h.cacheDir)
		if err == nil && len(entries) != 0 {
			t.Fatalf("%s: media cache not empty (%d entries); o must not download/materialize media", stage, len(entries))
		}
	}

	// Catalog View: o opens the selected thread's canonical URL in the
	// browser via the ExternalOpener cmd (non-blocking Update, no media).
	const threadURL = "https://boards.4chan.org/g/thread/54100002"
	h.opener.err = nil
	cmd := h.pressRaw("o")
	if cmd == nil {
		t.Fatal("o in Catalog View returned nil command")
	}
	targets, _ := h.opener.calls()
	if len(targets) != 0 {
		t.Fatalf("opener called synchronously in Update: %v", targets)
	}
	if !strings.Contains(h.m.status, "Opening "+threadURL+" in browser") {
		t.Fatalf("catalog opening status = %q", h.m.status)
	}
	h.pump(cmd)
	targets, players := h.opener.calls()
	if len(targets) != 1 || targets[0] != threadURL || players[0] != "" {
		t.Fatalf("catalog o opener = %v / %v, want %q", targets, players, threadURL)
	}
	if h.m.status != "Opened "+threadURL || h.m.statusK != statusOK {
		t.Fatalf("catalog o status = %q kind=%v", h.m.status, h.m.statusK)
	}
	assertNoMediaCache("catalog o")

	// Enter the thread; OP uses the thread URL (no #p fragment).
	h.press("enter")
	if h.m.view != viewThread || !h.m.thread.loaded || h.m.thread.no != 54100002 {
		t.Fatalf("thread did not open: view=%v loaded=%v err=%v", h.m.view, h.m.thread.loaded, h.m.thread.err)
	}
	h.selectThreadPost(0)
	cmd = h.pressRaw("o")
	if cmd == nil {
		t.Fatal("o on OP returned nil command")
	}
	h.pump(cmd)
	targets, players = h.opener.calls()
	if len(targets) != 2 || targets[1] != threadURL || players[1] != "" {
		t.Fatalf("OP o opener = %v / %v, want %q", targets, players, threadURL)
	}
	if h.m.status != "Opened "+threadURL || h.m.statusK != statusOK {
		t.Fatalf("OP o status = %q kind=%v", h.m.status, h.m.statusK)
	}
	h.assertLayout()
	assertNoMediaCache("thread OP o")

	// Reply: URL carries the #p<postNo> fragment; still no media download.
	replyURL := "https://boards.4chan.org/g/thread/54100002#p54100201"
	h.selectThreadPost(1) // No.54100201
	h.press("o")
	targets, players = h.opener.calls()
	if len(targets) != 3 || targets[2] != replyURL || players[2] != "" {
		t.Fatalf("reply o opener = %v / %v, want %q", targets, players, replyURL)
	}
	if h.m.status != "Opened "+replyURL || h.m.statusK != statusOK {
		t.Fatalf("reply o status = %q kind=%v", h.m.status, h.m.statusK)
	}
	assertNoMediaCache("thread reply o")

	// Opener failure is surfaced clearly with statusErr.
	h.opener.err = errors.New("no browser available")
	h.press("o")
	targets, _ = h.opener.calls()
	if len(targets) != 4 || targets[3] != replyURL {
		t.Fatalf("failed browser target = %v", targets)
	}
	wantErr := "Could not open " + replyURL + ": no browser available"
	if h.m.status != wantErr || h.m.statusK != statusErr {
		t.Fatalf("error status = %q kind=%v, want %q", h.m.status, h.m.statusK, wantErr)
	}
	h.assertLayout()
	assertNoMediaCache("failed thread o")
}

func TestCommandPaletteOpenInBrowser(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openCatalogG()
	h.selectCatalogThread(54100002)

	// Catalog palette exposes Open thread in browser.
	const threadURL = "https://boards.4chan.org/g/thread/54100002"
	h.press(":")
	h.typing("browser")
	found := false
	for _, it := range h.m.paletteItems {
		if it.Title == "Open thread in browser" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("catalog palette missing 'Open thread in browser': %+v", h.m.paletteItems)
	}
	h.press("enter")
	targets, players := h.opener.calls()
	if len(targets) != 1 || targets[0] != threadURL || players[0] != "" {
		t.Fatalf("catalog palette browser open = %v / %v, want %q", targets, players, threadURL)
	}
	if h.m.status != "Opened "+threadURL || h.m.statusK != statusOK {
		t.Fatalf("catalog palette browser status = %q kind=%v", h.m.status, h.m.statusK)
	}

	// Thread palette exposes Open post in browser for the selected reply.
	h.press("enter")
	h.selectThreadPost(1) // No.54100201
	h.press(":")
	h.typing("browser")
	found = false
	for _, it := range h.m.paletteItems {
		if it.Title == "Open post in browser" {
			found = true
			break
		}
	}
	if !found {
		t.Fatalf("thread palette missing 'Open post in browser': %+v", h.m.paletteItems)
	}
	h.press("enter")
	targets, players = h.opener.calls()
	want := "https://boards.4chan.org/g/thread/54100002#p54100201"
	if len(targets) != 2 || targets[1] != want || players[1] != "" {
		t.Fatalf("thread palette browser open = %v / %v, want %q", targets, players, want)
	}
	if h.m.status != "Opened "+want || h.m.statusK != statusOK {
		t.Fatalf("thread palette browser status = %q kind=%v", h.m.status, h.m.statusK)
	}
}

func TestHelpOverlayCurrentViewTabsAndLayout(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)
	h.pump(h.send(tea.WindowSizeMsg{Width: 100, Height: 36}))
	h.press("?")

	if h.m.overlay != overlayHelp || h.m.helpTab != helpTabCurrent {
		t.Fatalf("overlay=%v tab=%d, want help Current", h.m.overlay, h.m.helpTab)
	}
	view := h.plainView()
	for _, want := range []string{
		"Help · keybindings", "Current view · Thread", "Global",
		"open in browser",
		"Tab view · j/k scroll · Esc close",
	} {
		if !strings.Contains(view, want) {
			t.Errorf("thread help missing %q:\n%s", want, view)
		}
	}
	h.assertLayout()

	// Current view is the first content line (never clipped at top).
	content := stripANSI(h.m.helpVP.View())
	lines := strings.Split(content, "\n")
	if len(lines) == 0 || !strings.Contains(lines[0], "Current view · Thread") {
		t.Fatalf("first help line = %q, want Current view · Thread", firstLine(lines))
	}
	// Two-column layout on wide terminals: Current view (left) and Global
	// (right) titles share the first row. Shared keys are only in Global.
	if !strings.Contains(lines[0], "Global") {
		t.Errorf("wide help first line does not show two columns: %q", lines[0])
	}
	if n := strings.Count(content, "j/k"); n != 1 {
		t.Errorf("j/k appears %d times in Current help, want once (Global only)", n)
	}
	if n := strings.Count(content, "Global"); n != 1 {
		t.Errorf("Global appears %d times in Current help, want once", n)
	}
	// Thread section does not repeat shared keys (/, r, esc, j/k, g/G).
	// Catalog and Thread both document o as open in browser; the Image viewer
	// group keeps o documented as opening media externally.
	for _, g := range h.m.helpGroups() {
		if g.Title != "Thread" {
			continue
		}
		for _, b := range g.Bindings {
			switch b.Help().Key {
			case "/", "r", "esc", "j/k", "g/G", "q", "?", ":", "S", "ctrl+b":
				t.Errorf("Thread group repeats shared Global key %q", b.Help().Key)
			}
		}
	}
	hasBrowserBinding := func(title string) bool {
		for _, g := range h.m.helpGroups() {
			if g.Title != title {
				continue
			}
			for _, b := range g.Bindings {
				if b.Help().Key == "o" && strings.Contains(b.Help().Desc, "open in browser") {
					return true
				}
			}
		}
		return false
	}
	for _, title := range []string{"Catalog", "Thread"} {
		if !hasBrowserBinding(title) {
			t.Errorf("%s help group missing o open in browser binding", title)
		}
	}
	imageViewerShowsExternal := false
	for _, g := range h.m.helpGroups() {
		if g.Title != "Image viewer" {
			continue
		}
		for _, b := range g.Bindings {
			if b.Help().Key == "o" && strings.Contains(b.Help().Desc, "external") {
				imageViewerShowsExternal = true
			}
		}
	}
	if !imageViewerShowsExternal {
		t.Error("Image viewer help group should still document o as opening media externally")
	}

	// Navigation tab shows other views and search; Current stays at top.
	h.press("2")
	if h.m.helpTab != helpTabNavigation {
		t.Fatalf("tab after 2 = %d", h.m.helpTab)
	}
	nav := stripANSI(h.m.helpVP.View())
	for _, want := range []string{"Current view · Thread", "Global", "Board picker", "Catalog", "In-thread search"} {
		if !strings.Contains(nav, want) {
			t.Errorf("Navigation tab missing %q", want)
		}
	}
	if strings.Contains(nav, "Link picker") {
		t.Error("Navigation tab should leave overlay-specific groups to All")
	}

	// All tab includes overlays and Mouse; current view remains first.
	h.press("3")
	if h.m.helpTab != helpTabAll {
		t.Fatalf("tab after 3 = %d", h.m.helpTab)
	}
	fullH := h.m.helpVP.Height
	h.m.helpVP.Height = 400
	all := stripANSI(h.m.helpVP.View())
	h.m.helpVP.Height = fullH
	for _, want := range []string{"Current view · Thread", "Global", "Board picker", "Catalog", "Link picker", "Image viewer", "Filters", "Mouse"} {
		if !strings.Contains(all, want) {
			t.Errorf("All tab missing %q", want)
		}
	}
	if !strings.Contains(firstLine(strings.Split(all, "\n")), "Current view · Thread") {
		t.Errorf("All tab does not keep Current view first: %q", firstLine(strings.Split(all, "\n")))
	}
	// Tab cycles back to Current and resets to top.
	h.press("tab")
	if h.m.helpTab != helpTabCurrent || h.m.helpVP.YOffset != 0 {
		t.Fatalf("tab cycle = %d offset=%d, want Current top", h.m.helpTab, h.m.helpVP.YOffset)
	}
	// Scrolling down then closing/reopening must never leave the top header
	// clipped (helpTab resets and YOffset returns to 0).
	h.press("3")
	h.press("G")
	if h.m.helpVP.YOffset == 0 {
		t.Fatal("test setup: All tab did not scroll")
	}
	h.press("esc")
	h.press("?")
	reopened := stripANSI(h.m.helpVP.View())
	if h.m.helpVP.YOffset != 0 || !strings.Contains(firstLine(strings.Split(reopened, "\n")), "Current view · Thread") {
		t.Fatalf("reopened help top clipped: offset=%d first=%q", h.m.helpVP.YOffset, firstLine(strings.Split(reopened, "\n")))
	}

	// Narrow terminals fall back to a single column while keeping content.
	h.pump(h.send(tea.WindowSizeMsg{Width: 70, Height: 40}))
	narrowLines := strings.Split(stripANSI(h.m.helpVP.View()), "\n")
	if !strings.Contains(firstLine(narrowLines), "Current view · Thread") {
		t.Fatalf("narrow first help line = %q", firstLine(narrowLines))
	}
	if strings.Contains(firstLine(narrowLines), "Global") {
		t.Errorf("narrow layout should be one column, first line = %q", firstLine(narrowLines))
	}
	h.assertLayout()
	h.press("esc") // close help, back in Thread View

	// Footer hints in Thread View advertise o browser at wide widths.
	h.pump(h.send(tea.WindowSizeMsg{Width: 180, Height: 40}))
	footer := h.plainView()
	if !strings.Contains(footer, "o browser") {
		t.Errorf("wide thread footer missing 'o browser':\n%s", footer[len(footer)-200:])
	}

	// Catalog context picks Catalog as Current view at the top, and its wide
	// footer also advertises o browser.
	h.press("esc") // leave thread -> catalog
	h.press("?")
	catView := stripANSI(h.m.helpVP.View())
	if !strings.Contains(firstLine(strings.Split(catView, "\n")), "Current view · Catalog") {
		t.Errorf("Catalog help does not lead with Current view: %q", firstLine(strings.Split(catView, "\n")))
	}
	if strings.Contains(catView, "Current view · Thread") {
		t.Error("Catalog help leaked Thread as the current view")
	}
	h.assertLayout()
	h.press("esc")
	if footer := h.plainView(); !strings.Contains(footer, "o browser") {
		t.Errorf("wide catalog footer missing 'o browser':\n%s", footer[len(footer)-200:])
	}
}

func firstLine(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return lines[0]
}
