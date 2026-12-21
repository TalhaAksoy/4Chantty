package tui

import (
	"fmt"
	"reflect"
	"strconv"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/media"
	"chantty/internal/models"
	"chantty/internal/parser"
)

// inlinePost builds a synthetic post for inline-thumbnail tests. A non-empty
// demoImage makes it an attachment post backed by an embedded demo image.
func inlinePost(no, resto int, com, demoImage string, spoiler bool) models.Post {
	p := models.Post{
		No: no, Resto: resto, Time: int64(no), Now: "12/21/26(Mon)08:00:00", Name: "Anonymous", Com: com,
	}
	if demoImage != "" {
		p.Tim = int64(no) * 1000
		p.Ext = ".png"
		p.Filename = fmt.Sprintf("img%d", no)
		p.Fsize = 4096
		p.W = 250
		p.H = 140
		p.DemoImage = demoImage
		p.Spoiler = spoiler
	}
	return p
}

// loadCustomThreadRaw switches to a synthetic thread and delivers its
// threadLoadedMsg without pumping the returned command. The returned command
// contains the inline thumbnail jobs scheduled by the Update wrapper.
func (h *harness) loadCustomThreadRaw(no int, posts []models.Post) tea.Cmd {
	h.t.Helper()
	parser.ParseThread("g", posts)
	h.m.startThread("g", no) // sets view/loading; its real load cmd is dropped
	th := &models.Thread{Board: "g", No: no, Posts: posts}
	return h.send(threadLoadedMsg{board: "g", no: no, thread: th})
}

func (h *harness) inlineReadyCount() int {
	n := 0
	for _, e := range h.m.thread.inline {
		if e.phase == inlineReady {
			n++
		}
	}
	return n
}

func (h *harness) inlineIndices() []int {
	var out []int
	for no := range h.m.thread.inline {
		if idx := h.m.findPostIndex(no); idx >= 0 {
			out = append(out, idx)
		}
	}
	return out
}

func TestInlineThumbnailsReservedBoxLazyVisibleFetchAndCoordinates(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	posts := make([]models.Post, 0, 12)
	for i := 0; i < 12; i++ {
		no := 900 + i
		com := "Reply body text for post " + strconv.Itoa(no) + "."
		if i == 0 {
			com = "OP body text with an image."
		}
		posts = append(posts, inlinePost(no, func() int {
			if i == 0 {
				return 0
			}
			return 900
		}(), com, fmt.Sprintf("demo%d.png", (i%4)+1), false))
	}
	cmd := h.loadCustomThreadRaw(900, posts)
	ts := &h.m.thread

	// --- Placeholder stage: the load command has been returned but not run.
	if !ts.loaded || ts.inlineJobs != inlineFetchConcurrency {
		t.Fatalf("initial inline jobs = %d, want %d", ts.inlineJobs, inlineFetchConcurrency)
	}
	loading := 0
	queued := 0
	for _, e := range ts.inline {
		switch e.phase {
		case inlineLoading:
			loading++
		case inlineQueued:
			queued++
		}
	}
	if loading != inlineFetchConcurrency {
		t.Fatalf("loading entries = %d, want concurrency cap %d", loading, inlineFetchConcurrency)
	}
	visibleCount := len(ts.inline)
	if visibleCount == 0 || visibleCount >= len(posts) {
		t.Fatalf("inline entries at top = %d; want only the visible window (buffer included), not all %d posts", visibleCount, len(posts))
	}
	if queued == 0 {
		t.Fatal("expected additional visible posts to be queued behind the two active loads")
	}
	startsBefore := append([]int(nil), ts.lineStarts...)

	placeholder := h.threadText()
	if !strings.Contains(placeholder, "loading thumb") || !strings.Contains(placeholder, "┌") || !strings.Contains(placeholder, "┘") {
		t.Fatal("reserved placeholder box missing while thumbnails load")
	}
	if strings.Contains(placeholder, "▀") {
		t.Fatal("thumbnail pixels appeared before async jobs ran")
	}
	// Reserved box must be exactly inline_thumb_rows tall for each of the 12
	// image posts, regardless of whether its post is loaded yet.
	if got, want := strings.Count(placeholder, "┌"), 12; got != want {
		t.Fatalf("placeholder boxes = %d, want %d (one per image post)", got, want)
	}
	if got, want := strings.Count(placeholder, "┌"), 12; got != want {
		t.Fatalf("placeholder box count = %d, want %d", got, want)
	}
	// Footer hints show the image shortcut and the new thumbs toggle.
	frame := h.plainView()
	if !strings.Contains(frame, "i image") || !strings.Contains(frame, "I thumbs") {
		t.Errorf("thread footer missing 'i image' / 'I thumbs':\n%s", frame[len(frame)-160:])
	}
	h.assertLayout()

	// --- Run loads/renders; only the initially visible window is fetched.
	h.pump(cmd)
	if ts.inlineJobs != 0 {
		t.Fatalf("inline jobs after pump = %d, want 0", ts.inlineJobs)
	}
	if len(ts.inline) != visibleCount {
		t.Fatalf("inline entries after pump = %d, want %d (offscreen posts must not be fetched)", len(ts.inline), visibleCount)
	}
	if ready := h.inlineReadyCount(); ready != visibleCount {
		t.Fatalf("ready thumbnails = %d, want %d", ready, visibleCount)
	}
	loadedIdx := h.inlineIndices()
	for _, idx := range loadedIdx {
		if strings.Contains(h.postBlockText(idx), "loading thumb") {
			t.Errorf("visible post %d still shows a loading placeholder", idx)
		}
		if !strings.Contains(h.postBlockText(idx), "▀") {
			t.Errorf("visible post %d block has no half-block thumbnail pixels", idx)
		}
	}
	// The last post was far below the fold and must still be a placeholder.
	if last := len(posts) - 1; containsInt(loadedIdx, last) {
		t.Fatalf("offscreen post %d was loaded eagerly", last)
	} else if block := h.postBlockText(last); strings.Contains(block, "▀") || !strings.Contains(block, "loading thumb") {
		t.Fatalf("offscreen post %d should still be a loading placeholder", last)
	}
	// Fixed box height => zero layout jump when thumbnails arrive.
	if !reflect.DeepEqual(ts.lineStarts, startsBefore) {
		t.Fatalf("lineStarts changed after thumbnails loaded:\n before %v\n after  %v", startsBefore, ts.lineStarts)
	}
	// Page is still fully composable.
	h.assertLayout()

	// --- Mouse click mapping uses the same stable lineStarts.
	ts.vp.SetYOffset(0)
	clickRow := ts.lineStarts[2] - ts.vp.YOffset
	if clickRow < 0 || clickRow >= h.m.bodyHeight {
		t.Fatalf("test setup: post 2 starts at row %d outside body %d", clickRow, h.m.bodyHeight)
	}
	click := tea.MouseMsg{Action: tea.MouseActionPress, Button: tea.MouseButtonLeft, X: 5, Y: 1 + clickRow}
	h.pump(h.send(click))
	if ts.selected != 2 {
		t.Fatalf("click on row %d selected post %d, want index 2", 1+clickRow, ts.selected)
	}
	if !reflect.DeepEqual(ts.lineStarts, startsBefore) {
		t.Fatal("lineStarts changed after selection click")
	}

	// --- Scrolling to the bottom lazily schedules the offscreen posts.
	h.press("g")
	beforeBottom := len(ts.inline)
	h.press("G") // select last post + scroll to bottom; pump runs the new jobs
	last := len(posts) - 1
	if len(ts.inline) <= beforeBottom {
		t.Fatalf("scrolling to the bottom did not fetch new thumbnails (entries %d -> %d)", beforeBottom, len(ts.inline))
	}
	if containsInt(h.inlineIndices(), last) == false {
		t.Fatal("last post was not scheduled after jumping to the bottom")
	}
	if block := h.postBlockText(last); !strings.Contains(block, "▀") {
		t.Fatalf("bottom post block has no thumbnail pixels after scrolling:\n%s", block)
	}
	if ts.inlineJobs != 0 {
		t.Fatalf("inline jobs after bottom scroll = %d, want 0", ts.inlineJobs)
	}
	// Even with more posts loaded the line geometry is unchanged.
	if !reflect.DeepEqual(ts.lineStarts, startsBefore) {
		t.Fatal("lineStarts changed after bottom thumbnails loaded")
	}
	h.assertLayout()
}

func TestInlineThumbnailsConfigDisabledProtocolAndToggle(t *testing.T) {
	t.Run("protocol disabled renders text only", func(t *testing.T) {
		h := newHarness(t, "g")
		h.m.cfg.ImageProtocol = "disabled"
		h.boot()
		h.openThreadViaCatalog(54100002)
		if len(h.m.thread.inline) != 0 || h.m.thread.inlineJobs != 0 {
			t.Fatalf("disabled protocol scheduled inline work: %d entries", len(h.m.thread.inline))
		}
		text := h.threadText()
		if !strings.Contains(text, "File: distro_choices.png") {
			t.Fatal("file metadata should remain in text-only mode")
		}
		if strings.Contains(text, "▀") || strings.Contains(text, "loading thumb") || strings.Contains(text, "┌") {
			t.Fatal("disabled protocol should not reserve or render inline boxes")
		}
	})

	t.Run("I toggles inline thumbnails off and on", func(t *testing.T) {
		h := newHarness(t, "g")
		h.boot()
		h.openThreadViaCatalog(54100002)
		ts := &h.m.thread
		if e := ts.inline[54100002]; e == nil || e.phase != inlineReady {
			t.Fatalf("OP inline thumbnail not ready by default: %+v", e)
		}
		if !strings.Contains(h.postBlockText(0), "▀") {
			t.Fatal("OP block missing thumbnail before toggle")
		}
		// Toggle off with I.
		h.press("I")
		if h.m.cfg.Media.InlineThumbnails || h.loadConfig().Media.InlineThumbnails {
			t.Fatal("I did not disable/persist inline_thumbnails")
		}
		if h.m.status != "Inline thumbnails: off" {
			t.Errorf("status = %q", h.m.status)
		}
		if len(ts.inline) != 0 || ts.inlineSig.enabled {
			t.Fatalf("inline state not torn down on disable: entries=%d sig=%+v", len(ts.inline), ts.inlineSig)
		}
		text := h.threadText()
		if strings.Contains(text, "▀") || strings.Contains(text, "┌") || strings.Contains(text, "loading thumb") {
			t.Fatal("inline boxes still rendered after disabling")
		}
		if !strings.Contains(text, "File: distro_choices.png") {
			t.Fatal("file metadata disappeared when inline thumbnails were disabled")
		}
		h.assertLayout()
		// Toggle back on with I: the fixed box returns and the thumbnail reloads.
		h.press("I")
		if !h.m.cfg.Media.InlineThumbnails || !h.loadConfig().Media.InlineThumbnails {
			t.Fatal("I did not re-enable/persist inline_thumbnails")
		}
		if e := ts.inline[54100002]; e == nil || e.phase != inlineReady {
			t.Fatalf("OP inline thumbnail not ready after re-enable: %+v", e)
		}
		if !strings.Contains(h.postBlockText(0), "▀") {
			t.Fatal("OP block missing thumbnail after re-enable")
		}
	})

	t.Run("inline_thumb_rows setting changes reserved box size", func(t *testing.T) {
		h := newHarness(t, "g")
		h.boot()
		h.openThreadViaCatalog(54100002)
		if cols, rows := h.m.inlineThumbSize(); rows != 6 || cols != 18 {
			t.Fatalf("default inline thumb size = %dx%d, want 18x6", cols, rows)
		}
		// Open Settings -> "Inline thumbnail rows" (row index 10) and step right.
		h.press("S")
		for i := 0; i < 10; i++ {
			h.press("j")
		}
		if view := h.plainView(); !strings.Contains(view, "Inline thumbnail rows") || !strings.Contains(view, "6 rows · 18 cols") {
			t.Fatalf("settings view missing inline rows value:\n%s", view)
		}
		h.press("right")
		if h.m.cfg.Media.InlineThumbRows != 7 || h.loadConfig().Media.InlineThumbRows != 7 {
			t.Fatalf("inline thumb rows = %d, want 7", h.m.cfg.Media.InlineThumbRows)
		}
		if h.m.status != "Inline thumbnail rows: 7 (21 cols)" {
			t.Errorf("status = %q", h.m.status)
		}
		if !strings.Contains(h.plainView(), "7 rows · 21 cols") {
			t.Error("settings value did not update to 7 rows")
		}
		h.press("S")
		// Signature change rebuilt the inline state at the new size.
		if h.m.thread.inlineSig.rows != 7 || h.m.thread.inlineSig.cols != 21 {
			t.Fatalf("inline signature not updated: %+v", h.m.thread.inlineSig)
		}
		if e := h.m.thread.inline[54100002]; e == nil || e.phase != inlineReady || e.rows != 7 || e.cols != 21 {
			t.Fatalf("OP thumbnail not re-rendered at the new box size: %+v", e)
		}
		block := h.postBlockText(0)
		if got := strings.Count(block, "▀"); got == 0 {
			t.Fatal("no thumbnail pixels after resizing inline rows")
		}
	})
}

func TestInlineSpoilerImagesMaskedUntilRevealed(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	posts := []models.Post{
		inlinePost(950, 0, "OP with a normal image", "demo1.png", false),
		inlinePost(951, 950, "reply with a spoilered image", "demo2.png", true),
		inlinePost(952, 950, "plain text reply", "", false),
	}
	cmd := h.loadCustomThreadRaw(950, posts)
	ts := &h.m.thread
	// Before any async work runs, the spoilered image has no entry at all
	// (it must never be fetched while masked).
	for _, no := range []int{951} {
		if _, ok := ts.inline[no]; ok {
			t.Fatal("spoilered image was scheduled while spoilers are masked")
		}
	}
	h.pump(cmd)
	if _, ok := ts.inline[951]; ok {
		t.Fatal("spoilered image was fetched while masked")
	}
	normal := h.postBlockText(0)
	spoilered := h.postBlockText(1)
	if !strings.Contains(normal, "▀") {
		t.Fatal("normal image should render inline")
	}
	if strings.Contains(spoilered, "▀") {
		t.Fatal("spoilered image pixels visible while masked")
	}
	if !strings.Contains(spoilered, "▒") || !strings.Contains(spoilered, "spoiler image") {
		t.Fatalf("spoilered image should show the masked placeholder:\n%s", spoilered)
	}

	// Revealing spoilers (x) rebuilds inline state and fetches the spoilered
	// thumbnail; the placeholder is replaced by pixels.
	h.press("x")
	if _, ok := ts.inline[951]; !ok || ts.inline[951].phase != inlineReady {
		t.Fatalf("spoilered inline thumbnail not ready after reveal: %+v", ts.inline[951])
	}
	spoilered = h.postBlockText(1)
	if !strings.Contains(spoilered, "▀") {
		t.Fatalf("spoilered image should render after reveal:\n%s", spoilered)
	}
	if strings.Contains(spoilered, "spoiler image") || strings.Contains(spoilered, "▒") {
		t.Fatal("masked spoiler placeholder still present after reveal")
	}

	// Masking again removes the thumbnail and the masked placeholder returns.
	h.press("x")
	if _, ok := ts.inline[951]; ok {
		t.Fatal("spoilered image entry survived re-masking")
	}
	spoilered = h.postBlockText(1)
	if strings.Contains(spoilered, "▀") || !strings.Contains(spoilered, "spoiler image") {
		t.Fatal("spoilered image not re-masked after toggling spoilers off")
	}
	if block := h.postBlockText(0); !strings.Contains(block, "▀") {
		t.Fatal("normal image should be fetched again after re-masking spoilers")
	}
}

func TestInlineThumbnailsCollapsedFilteredRepliesAreNotFetched(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.m.lib.AddWordFilter("ubuntu")
	h.m.cfg.FilterReplies = true

	posts := []models.Post{
		inlinePost(970, 0, "OP text and image", "demo1.png", false),
		inlinePost(971, 970, "normal text reply", "", false),
		inlinePost(972, 970, "ubuntu hidden image reply", "demo2.png", false),
		inlinePost(973, 970, "another text reply", "", false),
	}
	cmd := h.loadCustomThreadRaw(970, posts)
	ts := &h.m.thread
	h.pump(cmd)

	if _, ok := ts.inline[972]; ok {
		t.Fatal("collapsed filtered reply must not be fetched while collapsed")
	}
	collapsed := h.postBlockText(2)
	if !strings.Contains(collapsed, `Reply No.972 hidden by local filter "ubuntu"`) {
		t.Fatalf("filtered reply not collapsed:\n%s", collapsed)
	}
	if strings.Contains(collapsed, "▀") || strings.Contains(collapsed, "┌") || strings.Contains(collapsed, "ubuntu hidden image reply") {
		t.Fatalf("collapsed reply leaked thumbnail/body content:\n%s", collapsed)
	}
	if ts.inlineJobs != 0 || h.inlineReadyCount() == 0 {
		t.Fatalf("unexpected inline state: jobs=%d ready=%d", ts.inlineJobs, h.inlineReadyCount())
	}

	// Selecting the collapsed reply expands it and only then schedules its
	// thumbnail.
	h.selectThreadPost(2)
	if !strings.Contains(h.postBlockText(2), "ubuntu hidden image reply") {
		t.Fatal("selected filtered reply did not expand")
	}
	e := ts.inline[972]
	if e == nil || e.phase != inlineReady {
		t.Fatalf("expanded reply thumbnail not loaded/ready: %+v", e)
	}
	if block := h.postBlockText(2); !strings.Contains(block, "▀") {
		t.Fatal("expanded filtered reply should show its inline thumbnail")
	}

	// Turning reply filtering off shows all replies and the thumbnail stays.
	h.m.setFilterReplies(false)
	h.press("g") // move selection away; collapse no longer applies
	if block := h.postBlockText(2); !strings.Contains(block, "ubuntu hidden image reply") || !strings.Contains(block, "▀") {
		t.Fatal("reply should remain expanded/rendered after disabling filter_replies")
	}
}

func TestInlineProtocolFallbackForITerm2AndSixel(t *testing.T) {
	for _, proto := range []string{"iterm2", "sixel"} {
		t.Run(proto, func(t *testing.T) {
			h := newHarness(t, "g")
			h.m.cfg.ImageProtocol = proto
			h.boot()
			if got := h.m.inlineProtocol(); got != media.Halfblocks {
				t.Fatalf("inlineProtocol(%s) = %s, want halfblocks fallback", proto, got)
			}
			h.openThreadViaCatalog(54100002)
			ts := &h.m.thread
			e := ts.inline[54100002]
			if e == nil || e.phase != inlineReady {
				t.Fatalf("inline thumbnail not ready: %+v", e)
			}
			if e.protocol != media.Halfblocks {
				t.Fatalf("inline entry protocol = %s, want halfblocks", e.protocol)
			}
			if !strings.Contains(e.content, "▀") {
				t.Fatal("inline thumbnail content is not half blocks")
			}
			block := h.postBlockText(0)
			if !strings.Contains(block, "▀") {
				t.Fatal("thread block missing half-block thumbnail")
			}
			// No raw iTerm2 / sixel graphics sequence leaks into the scrolling
			// thread content.
			if strings.Contains(e.content, "\x1b]1337") || strings.Contains(e.content, "\x1bPq") {
				t.Fatalf("raw %s sequence leaked into inline content", proto)
			}
			if ts.inlineSig.protocol != media.Halfblocks {
				t.Fatalf("inline signature protocol = %s, want halfblocks", ts.inlineSig.protocol)
			}

			// The full-screen overlay still uses the configured raw protocol.
			h.press("i")
			ov := h.m.image
			if ov == nil || ov.state != imgStateReady || string(ov.protocol) != proto || !ov.raw {
				t.Fatalf("full overlay should still use %s: %+v", proto, ov)
			}
			h.press("esc")
			if _, ok := ts.inline[54100002]; !ok {
				t.Fatal("closing the full overlay must not destroy inline thumbnails")
			}
		})
	}
}

func TestInlineKittyPlaceholdersMultiIDAndCleanupLifecycle(t *testing.T) {
	h := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
	h.boot()

	var posts []models.Post
	for i := 0; i < 3; i++ {
		no := 980 + i
		resto := 0
		if i > 0 {
			resto = 980
		}
		posts = append(posts, inlinePost(no, resto, fmt.Sprintf("image post %d", i), fmt.Sprintf("demo%d.png", i+1), false))
	}
	cmd := h.loadCustomThreadRaw(980, posts)
	ts := &h.m.thread
	// Only two jobs may be in flight at once, even on Kitty.
	if ts.inlineJobs != inlineFetchConcurrency {
		t.Fatalf("initial kitty inline jobs = %d, want %d", ts.inlineJobs, inlineFetchConcurrency)
	}
	h.pump(cmd)
	if ts.inlineJobs != 0 || len(ts.inline) != 3 {
		t.Fatalf("inline state after pump: jobs=%d entries=%d", ts.inlineJobs, len(ts.inline))
	}
	ids := map[int]int{}
	seenID := map[int]bool{}
	for no, e := range ts.inline {
		if e.phase != inlineReady || e.protocol != media.Kitty || !e.kittyActive {
			t.Fatalf("post %d inline state wrong: %+v", no, e)
		}
		if e.kittyID < inlineKittyIDBase || e.kittyID > inlineKittyIDMax {
			t.Fatalf("post %d inline kitty id %#x outside inline range", no, e.kittyID)
		}
		if seenID[e.kittyID] {
			t.Fatalf("duplicate inline kitty id %d", e.kittyID)
		}
		seenID[e.kittyID] = true
		ids[no] = e.kittyID
		if !strings.Contains(e.content, string(media.KittyPlaceholderRune)) {
			t.Fatalf("post %d inline content has no U+10EEEE cells", no)
		}
		if e.rows != 6 || e.cols != 18 {
			t.Fatalf("post %d inline box = %dx%d, want 18x6", no, e.cols, e.rows)
		}
	}

	// Every visible post gets its own U=1 transmit (written directly to the
	// protocol output), and the frame carries the U+10EEEE placeholder cells.
	raw := h.takeRaw()
	for no, id := range ids {
		tx := fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d,c=18,r=6", id)
		if strings.Count(raw, tx) != 1 {
			t.Errorf("post %d inline transmit count = %d, want 1 (id=%d)", no, strings.Count(raw, tx), id)
		}
	}
	frame := h.plainView()
	if !strings.Contains(frame, string(media.KittyPlaceholderRune)) {
		t.Fatal("kitty inline frame has no placeholder cells")
	}
	// Transmits are one-shot; nothing more is written to the raw output until
	// the next state change.
	if again := h.takeRaw(); again != "" {
		t.Fatalf("inline transmit repeated: %q", again[:min(60, len(again))])
	}
	h.assertLayout()

	// Full overlay uses a separate ID range; closing it deletes only its ID.
	h.press("i")
	ov := h.m.image
	if ov == nil || ov.kittyID < overlayKittyIDBase {
		t.Fatalf("overlay kitty id = %#x, want >= %#x", func() int {
			if ov == nil {
				return 0
			}
			return ov.kittyID
		}(), overlayKittyIDBase)
	}
	for _, id := range ids {
		if ov.kittyID == id {
			t.Fatalf("overlay id %d collides with inline id", id)
		}
	}
	overlayRaw := h.takeRaw()
	if !strings.Contains(overlayRaw, fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d", ov.kittyID)) {
		t.Error("overlay transmit missing after opening viewer")
	}
	h.press("esc") // close overlay
	afterOverlay := h.takeRaw()
	if !strings.Contains(afterOverlay, media.KittyDelete(ov.kittyID)) {
		t.Error("closing overlay did not delete overlay kitty id")
	}
	for no, id := range ids {
		if strings.Contains(afterOverlay, media.KittyDelete(id)) {
			t.Errorf("closing overlay deleted inline placement of post %d (id %d)", no, id)
		}
	}

	// Leaving the thread deletes every active inline placement.
	h.press("esc")
	if h.m.view != viewCatalog || len(ts.inline) != 0 {
		t.Fatalf("leaving thread: view=%v inline entries=%d", h.m.view, len(ts.inline))
	}
	leaveRaw := h.takeRaw()
	for no, id := range ids {
		if !strings.Contains(leaveRaw, media.KittyDelete(id)) {
			t.Errorf("leaving thread did not delete inline placement of post %d (id %d)", no, id)
		}
	}
	if again := h.takeRaw(); again != "" {
		t.Errorf("inline kitty deletes repeated: %q", again[:min(60, len(again))])
	}
}

func TestInlineKittyCleanupOnResizeDisableAndQuit(t *testing.T) {
	makeThread := func(t *testing.T) (*harness, []int) {
		t.Helper()
		h := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
		h.boot()
		posts := []models.Post{
			inlinePost(990, 0, "OP image", "demo1.png", false),
			inlinePost(991, 990, "reply image", "demo2.png", false),
		}
		h.pump(h.loadCustomThreadRaw(990, posts))
		ids := []int{}
		for _, e := range h.m.thread.inline {
			if e.kittyActive {
				ids = append(ids, e.kittyID)
			}
		}
		if len(ids) != 2 {
			t.Fatalf("setup: active inline ids = %v, want 2", ids)
		}
		h.takeRaw() // drop the initial inline transmits so assertions see only cleanup
		return h, ids
	}

	t.Run("resize deletes old placements then re-transmits", func(t *testing.T) {
		h, ids := makeThread(t)
		cmd := h.send(tea.WindowSizeMsg{Width: 100, Height: 34})
		if cmd == nil {
			t.Fatal("resize should schedule inline re-render jobs")
		}
		// Before the new jobs run, the deletes for every old ID are written.
		raw := h.takeRaw()
		for _, id := range ids {
			if !strings.Contains(raw, media.KittyDelete(id)) {
				t.Errorf("resize did not delete old inline id %d", id)
			}
		}
		h.pump(cmd)
		ts := &h.m.thread
		if ts.inlineSig.width != 100 || len(ts.inline) != 2 || h.inlineReadyCount() != 2 {
			t.Fatalf("inline state not rebuilt after resize: sig=%+v entries=%d ready=%d", ts.inlineSig, len(ts.inline), h.inlineReadyCount())
		}
		raw = h.takeRaw()
		for _, e := range ts.inline {
			if e.kittyID < inlineKittyIDBase || !e.kittyActive {
				t.Fatalf("rebuilt entry invalid: %+v", e)
			}
			if !strings.Contains(raw, fmt.Sprintf("\x1b_Ga=T,f=100,t=d,U=1,i=%d", e.kittyID)) {
				t.Errorf("rebuilt inline id %d was not re-transmitted after resize", e.kittyID)
			}
		}
		if !strings.Contains(h.plainView(), string(media.KittyPlaceholderRune)) {
			t.Error("placeholder cells missing after resize re-render")
		}
	})

	t.Run("disabling inline thumbnails deletes placements", func(t *testing.T) {
		h, ids := makeThread(t)
		h.press("I")
		if h.m.cfg.Media.InlineThumbnails {
			t.Fatal("setup: inline thumbnails still enabled")
		}
		raw := h.takeRaw()
		for _, id := range ids {
			if !strings.Contains(raw, media.KittyDelete(id)) {
				t.Errorf("disabling inline thumbnails did not delete id %d", id)
			}
		}
		if strings.Contains(h.plainView(), string(media.KittyPlaceholderRune)) {
			t.Error("placeholder cells still rendered after disabling inline thumbnails")
		}
		if h.m.thread.inlineSig.enabled || len(h.m.thread.inline) != 0 {
			t.Fatalf("inline state not cleared on disable: %+v entries=%d", h.m.thread.inlineSig, len(h.m.thread.inline))
		}
		// Re-enabling rebuilds and re-transmits (deleted IDs may be reused).
		h.press("I")
		raw = h.takeRaw()
		if h.inlineReadyCount() != 2 {
			t.Fatalf("inline thumbnails not re-fetched after re-enable: ready=%d", h.inlineReadyCount())
		}
		txCount := strings.Count(raw, "\x1b_Ga=T")
		if txCount != 2 {
			t.Errorf("re-enable transmit count = %d, want 2", txCount)
		}
	})

	t.Run("ctrl+c quits after deleting inline placements", func(t *testing.T) {
		h, ids := makeThread(t)
		cmd := h.pressRaw("ctrl+c")
		if !h.m.quitting {
			t.Fatal("quitCmd did not mark the model as quitting")
		}
		h.pump(cmd) // runs the cleanup tick, sends quitAfterCleanupMsg -> tea.Quit
		raw := h.takeRaw()
		for _, id := range ids {
			if !strings.Contains(raw, media.KittyDelete(id)) {
				t.Errorf("quit cleanup missing delete for inline id %d", id)
			}
		}
		if strings.Contains(h.plainView(), string(media.KittyPlaceholderRune)) {
			t.Error("quit frame still contains placeholder cells")
		}
		if h.m.thread.inlineJobs != 0 {
			t.Errorf("quit cleanup restarted inline jobs: %d", h.m.thread.inlineJobs)
		}
	})
}

func TestInlineThreadFooterHintsResponsive(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)

	at := func(width, height int) string {
		cmd := h.send(tea.WindowSizeMsg{Width: width, Height: height})
		h.pump(cmd)
		h.assertLayout()
		return h.plainView()
	}
	// 120 cols with the "Loaded ... posts" status: i image and I thumbs fit.
	view := at(120, 40)
	for _, want := range []string{"i image", "I thumbs", "enter links"} {
		if !strings.Contains(view, want) {
			t.Errorf("120-col thread footer missing %q:\n%s", want, view[len(view)-150:])
		}
	}
	// Wide terminal: lower-priority hints appear too.
	view = at(180, 40)
	for _, want := range []string{"i image", "I thumbs", "y copy URL", "r refresh"} {
		if !strings.Contains(view, want) {
			t.Errorf("180-col thread footer missing %q", want)
		}
	}
	// Narrower: i image stays visible; I thumbs only while it still fits.
	view = at(80, 30)
	for _, want := range []string{"i image", "I thumbs"} {
		if !strings.Contains(view, want) {
			t.Errorf("80-col thread footer missing %q:\n%s", want, view[len(view)-150:])
		}
	}
	view = at(58, 24)
	if !strings.Contains(view, "i image") {
		t.Errorf("58-col thread footer should still show 'i image':\n%s", view[len(view)-150:])
	}
}

func TestInlineKittyPrunesRemovedPostsOnRefresh(t *testing.T) {
	h := newHarnessWithEnv(t, "g", map[string]string{"TERM": "xterm-kitty"})
	h.boot()
	posts := []models.Post{
		inlinePost(995, 0, "OP image", "demo1.png", false),
		inlinePost(996, 995, "reply image one", "demo2.png", false),
		inlinePost(997, 995, "reply image two", "demo3.png", false),
	}
	h.pump(h.loadCustomThreadRaw(995, posts))
	before := map[int]int{}
	for no, e := range h.m.thread.inline {
		if !e.kittyActive {
			t.Fatalf("post %d not active before refresh: %+v", no, e)
		}
		before[no] = e.kittyID
	}
	if len(before) != 3 {
		t.Fatalf("setup: active inline entries = %d, want 3", len(before))
	}
	h.takeRaw() // drop the initial inline transmits

	// Refresh returns fewer posts: 996 and 997 were deleted/pruned.
	parser.ParseThread("g", posts[:1])
	h.pump(h.send(threadLoadedMsg{board: "g", no: 995, refresh: true, thread: &models.Thread{Board: "g", No: 995, Posts: posts[:1]}}))
	ts := &h.m.thread
	if len(ts.posts) != 1 {
		t.Fatalf("posts after refresh = %d, want 1", len(ts.posts))
	}
	if len(ts.inline) != 1 || ts.inline[995] == nil {
		t.Fatalf("inline entries after refresh = %d, want only post 995", len(ts.inline))
	}
	if ts.inlineJobs != 0 {
		t.Fatalf("inline jobs after pruning refresh = %d, want 0", ts.inlineJobs)
	}
	raw := h.takeRaw()
	for _, no := range []int{996, 997} {
		if !strings.Contains(raw, media.KittyDelete(before[no])) {
			t.Errorf("evicted post %d (id %d) was not deleted after refresh", no, before[no])
		}
	}
	if strings.Contains(raw, media.KittyDelete(before[995])) {
		t.Errorf("surviving post 995 (id %d) was deleted unexpectedly", before[995])
	}
}
