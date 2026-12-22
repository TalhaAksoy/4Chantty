package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/media"
	"chantty/internal/models"
)

func TestImageOverlayFailureWrapsFullTransportError(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.openThreadViaCatalog(54100002)
	h.press("i")
	if h.m.image == nil || h.m.overlay != overlayImage {
		t.Fatal("image overlay did not open")
	}
	longErr := errors.New(`Get "https://i.4cdn.org/vr/1234567890s.jpg": read tcp 192.168.1.23:54321->104.19.234.32:443: recvfrom: connection reset by peer`)
	h.pump(h.send(imageLoadedMsg{url: h.m.image.activeURL, err: longErr}))
	if h.m.image.state != imgStateFailed {
		t.Fatalf("overlay state = %v, want failed", h.m.image.state)
	}
	view := h.plainView()
	if !strings.Contains(view, "Could not load image") {
		t.Fatal("overlay failure heading missing")
	}
	// Every word of the underlying error must be visible; none may be cut off
	// at the right border.
	words := strings.Fields(longErr.Error())
	for _, w := range words {
		if !strings.Contains(view, w) {
			t.Errorf("wrapped overlay error is missing word %q", w)
		}
	}
	// The error must span multiple lines instead of a single truncated row.
	if strings.Count(view, "connection reset by peer") == 0 && !strings.Contains(view, "104.19.234.32:443") {
		t.Error("overlay error seems truncated before the transport reason")
	}
	h.assertLayout()
	h.press("esc")

	// Narrow terminal: hard-reset URL tokens still wrap by cells and the tail
	// of the error remains visible without breaking the frame width.
	h.pump(h.send(keyMsg("i")))
	h.pump(h.send(tea.WindowSizeMsg{Width: 60, Height: 30}))
	h.pump(h.send(imageLoadedMsg{url: h.m.image.activeURL, err: errors.New("media: GET https://i.4cdn.org/" + strings.Repeat("x", 140) + "s.jpg: connection reset by peer")}))
	narrow := h.plainView()
	for _, want := range []string{"Could not load image", "media: GET", "connection reset by peer"} {
		if !strings.Contains(narrow, want) {
			t.Errorf("narrow wrapped overlay missing %q", want)
		}
	}
	h.assertLayout()
}

func TestInlineFailedLoadLabelAndFooterError(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()

	posts := []models.Post{
		inlinePost(900, 0, "OP with an image that fails to load", "does-not-exist.png", false),
		inlinePost(901, 900, "Reply with no attachment", "", false),
	}
	cmd := h.loadCustomThreadRaw(900, posts)
	h.pump(cmd)

	ent := h.m.thread.inline[900]
	if ent == nil || ent.phase != inlineFailed || ent.err == nil || ent.errText == "" {
		t.Fatalf("OP inline entry should have failed: %+v", ent)
	}
	block := h.postBlockText(0)
	if !strings.Contains(block, "load err") {
		t.Fatalf("failed inline box should be labelled load err:\n%s", block)
	}
	if strings.Contains(block, "no thumbnail") {
		t.Fatal("failed inline box still uses the misleading 'no thumbnail' label")
	}
	// Posts without attachment metadata never get an inline box/error label.
	if reply := h.postBlockText(1); strings.Contains(reply, "load err") || strings.Contains(reply, "┌") {
		t.Fatalf("missing-attachment reply should have no inline error box:\n%s", reply)
	}

	// OP is selected, so the full underlying error is shown in the footer.
	if h.m.status != ent.errText || h.m.statusK != statusErr {
		t.Fatalf("selected failed post footer status = %q (%v), want full error %q", h.m.status, h.m.statusK, ent.errText)
	}
	if frame := h.plainView(); !strings.Contains(frame, ent.errText) {
		t.Errorf("rendered footer does not contain full error %q", ent.errText)
	}
	h.assertLayout()

	// Moving away clears the inline error status; moving back restores it.
	h.press("j")
	if h.m.status == ent.errText {
		t.Fatal("inline error status lingered after selecting another post")
	}
	h.press("k")
	if h.m.status != ent.errText || h.m.statusK != statusErr {
		t.Fatalf("returning to failed post footer status = %q, want full error", h.m.status)
	}

	// Pressing i on the failed post keeps the full error in the footer and
	// the overlay shows the wrapped failure too.
	h.press("i")
	if h.m.overlay != overlayImage || h.m.image == nil || h.m.image.state != imgStateFailed {
		t.Fatalf("overlay should show failure: overlay=%v image=%+v", h.m.overlay, h.m.image)
	}
	if h.m.status != ent.errText {
		t.Fatalf("pressing i lost footer error: status=%q, want %q", h.m.status, ent.errText)
	}
	if !strings.Contains(h.plainView(), "Could not load image") || !strings.Contains(h.plainView(), "does-not-exist.png") {
		t.Error("overlay failure should carry the underlying error after pressing i")
	}
	h.assertLayout()
}

func TestInlineBoxFailureLabels(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"connection reset", fmt.Errorf("read tcp: %w", syscall.ECONNRESET), "conn reset"},
		{"timeout", context.DeadlineExceeded, "timeout"},
		{"http status", &media.HTTPStatusError{URL: "https://i.4cdn.org/g/1s.jpg", StatusCode: 403, Status: "403 Forbidden"}, "HTTP 403"},
		{"other", errors.New("media: decode image: invalid format"), "load err"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			h := newHarness(t, "g")
			h.boot()
			posts := []models.Post{
				inlinePost(950, 0, "OP with image metadata", "demo1.png", false),
				inlinePost(951, 950, "Reply without attachment", "", false),
			}
			h.loadCustomThreadRaw(950, posts)
			ts := &h.m.thread
			ent := ts.inline[950]
			if ent == nil {
				t.Fatal("image post has no inline entry")
			}
			// Force the entry into a failed load carrying the classified error.
			ent.phase = inlineFailed
			ent.err = tc.err
			ent.errText = "media: GET https://i.4cdn.org/g/1s.jpg: " + tc.err.Error()
			h.m.renderThread()

			block := h.postBlockText(0)
			if !strings.Contains(block, tc.want) {
				t.Errorf("inline box missing label %q:\n%s", tc.want, block)
			}
			if strings.Contains(block, "no thumbnail") {
				t.Errorf("inline box still shows 'no thumbnail':\n%s", block)
			}
			// Selecting the failed post surfaces the complete error text.
			h.press("j")
			h.press("k")
			if h.m.status != ent.errText || h.m.statusK != statusErr {
				t.Errorf("footer status = %q (%v), want %q", h.m.status, h.m.statusK, ent.errText)
			}
			h.assertLayout()
		})
	}
}

func TestInlineFailedThumbnailsRetryOnRefreshAndReentry(t *testing.T) {
	t.Run("refresh with r", func(t *testing.T) {
		h := newHarness(t, "g")
		h.boot()
		h.openThreadViaCatalog(54100002)
		ts := &h.m.thread
		ent := ts.inline[54100002]
		if ent == nil || ent.phase != inlineReady {
			t.Fatalf("OP thumbnail not ready initially: %+v", ent)
		}
		// Simulate an earlier failed download for the OP thumbnail.
		ent.phase = inlineFailed
		ent.err = errors.New("read tcp: connection reset by peer")
		ent.errText = ent.err.Error()
		h.m.renderThread()
		if !strings.Contains(h.postBlockText(0), "conn reset") {
			t.Fatal("precondition: failed label not rendered")
		}
		h.press("r")
		ent = ts.inline[54100002]
		if ent == nil || ent.phase != inlineReady {
			t.Fatalf("failed thumbnail was not retried after r: %+v", ent)
		}
		if !strings.Contains(h.postBlockText(0), "▀") {
			t.Fatal("thumbnail pixels did not return after retry")
		}
	})

	t.Run("re-enter thread", func(t *testing.T) {
		h := newHarness(t, "g")
		h.boot()
		h.openThreadViaCatalog(54100002)
		ts := &h.m.thread
		ent := ts.inline[54100002]
		if ent == nil || ent.phase != inlineReady {
			t.Fatalf("OP thumbnail not ready initially: %+v", ent)
		}
		ent.phase = inlineFailed
		ent.err = errors.New("timeout")
		ent.errText = ent.err.Error()
		h.m.renderThread()
		h.press("esc") // back to catalog
		if h.m.view != viewCatalog {
			t.Fatalf("view after esc = %v, want catalog", h.m.view)
		}
		h.openThreadViaCatalog(54100002)
		ent = h.m.thread.inline[54100002]
		if ent == nil || ent.phase != inlineReady {
			t.Fatalf("failed thumbnail was not retried on thread re-entry: %+v", ent)
		}
	})
}

func TestInlineErrorFooterWrapsLongErrorAtNormalWidth(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	posts := []models.Post{
		inlinePost(960, 0, "OP with image", "demo1.png", false),
		inlinePost(961, 960, "Reply with no attachment", "", false),
	}
	h.loadCustomThreadRaw(960, posts)
	ts := &h.m.thread
	ent := ts.inline[960]
	if ent == nil {
		t.Fatal("image post has no inline entry")
	}
	longErr := `media: GET https://i.4cdn.org/vr/1745612650141704s.jpg: read tcp 10.0.0.45:51837->104.19.234.32:443: read: connection reset by peer`
	ent.phase = inlineFailed
	ent.err = syscall.ECONNRESET
	ent.errText = longErr
	h.m.renderThread()
	h.press("j") // select reply
	h.press("k") // back to failed OP -> full error footer

	view := h.plainView()
	for _, word := range strings.Fields(longErr) {
		if !strings.Contains(view, word) {
			t.Errorf("wrapped inline error footer missing word %q", word)
		}
	}
	flat := strings.Join(strings.Fields(view), " ")
	if !strings.Contains(flat, "connection reset by peer") {
		t.Error("footer error was truncated before the reset reason")
	}
	// The wrapped footer must occupy more than one row and still keep the
	// complete frame at the exact terminal height/width.
	lines := strings.Split(view, "\n")
	if len(lines) != h.m.height {
		t.Fatalf("view lines = %d, want %d", len(lines), h.m.height)
	}
	// The error block ends with a minimal actionable hint line instead of
	// hiding all hints.
	last := lines[len(lines)-1]
	for _, want := range []string{"I", "hide thumbs", "i", "viewer"} {
		if !strings.Contains(last, want) {
			t.Errorf("footer hint line = %q, missing %q", last, want)
		}
	}
	footerBlock := strings.Join(lines[len(lines)-3:], " ")
	flatFooter := strings.Join(strings.Fields(footerBlock), " ")
	if !strings.Contains(flatFooter, "connection reset by peer") {
		t.Errorf("wrapped footer error lines missing reset reason: %q", footerBlock)
	}
	if h.m.bodyHeight >= h.m.height-2 {
		t.Errorf("bodyHeight = %d, expected extra footer lines to shrink body", h.m.bodyHeight)
	}
	h.assertLayout()

	// Moving to the reply removes the error footer and restores body height.
	h.press("j")
	if got := h.m.bodyHeight; got != h.m.height-2 {
		t.Errorf("bodyHeight after clearing error = %d, want %d", got, h.m.height-2)
	}
	h.assertLayout()
}
