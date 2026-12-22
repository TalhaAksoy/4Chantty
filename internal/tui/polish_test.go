package tui

import (
	"fmt"
	"strings"
	"syscall"
	"testing"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/muesli/termenv"

	"chantty/internal/models"
	"chantty/internal/theme"
)

// withTrueColor forces lipgloss to emit truecolor SGR sequences in the
// non-TTY test process so style/background assertions can inspect them.
func withTrueColor(t *testing.T) {
	t.Helper()
	old := lipgloss.ColorProfile()
	lipgloss.SetColorProfile(termenv.TrueColor)
	t.Cleanup(func() { lipgloss.SetColorProfile(old) })
}

func TestSelectedFailedInlineBoxUsesHighContrastSelectionForeground(t *testing.T) {
	withTrueColor(t)
	for _, th := range theme.All() {
		styles := NewStyles(th)
		sel := styles.selSt()
		lines := inlinePlaceholderLines(18, 6, "conn reset", sel, false, true)
		if len(lines) != 6 {
			t.Fatalf("%s: box lines = %d, want 6", th.Name, len(lines))
		}
		all := strings.Join(lines, "\n")
		wantBorder := sel.selFG().Render("┌" + strings.Repeat("─", 16) + "┐")
		if !strings.Contains(all, wantBorder) {
			t.Errorf("%s: selected failed box border does not use selection foreground", th.Name)
		}
		wantLabel := sel.selFG().Bold(true).Render(" conn reset ")
		if !strings.Contains(all, wantLabel) {
			t.Errorf("%s: selected failed box label does not use bold selection foreground", th.Name)
		}
		if th.Mono {
			// In the mono theme selection is reverse video; both border and
			// bold label must still carry SGR styling rather than plain text.
			for _, want := range []string{wantBorder, wantLabel} {
				if !strings.Contains(want, "\x1b[") {
					t.Errorf("mono: expected styled SGR output, got %q", want)
				}
			}
		}
	}

	// The thread renderer must pass the selected flag through to the box.
	h := newHarness(t, "g")
	h.boot()
	posts := []models.Post{
		inlinePost(940, 0, "OP", "demo1.png", false),
		inlinePost(941, 940, "reply", "", false),
	}
	h.loadCustomThreadRaw(940, posts)
	ts := &h.m.thread
	ent := ts.inline[940]
	if ent == nil {
		t.Fatal("OP image post has no inline entry")
	}
	ent.phase = inlineFailed
	ent.err = fmt.Errorf("read tcp: %w", syscall.ECONNRESET)
	ent.errText = "media: connection reset by peer"
	lines, _ := h.m.buildThreadLines()
	joined := strings.Join(lines, "\n")
	sel := mStylesForTest(t, h.m.cfg.Theme).selSt()
	if !strings.Contains(joined, sel.selFG().Bold(true).Render(" conn reset ")) {
		t.Error("selected failed post rendered without high-contrast selection label")
	}
	if !strings.Contains(joined, sel.selFG().Render("┌"+strings.Repeat("─", 16)+"┐")) {
		t.Error("selected failed post rendered without high-contrast selection border")
	}
}

func mStylesForTest(t *testing.T, name string) Styles {
	t.Helper()
	return NewStyles(theme.Get(name))
}

func TestRepeatedConnectionResetsShowOneTimeHintWithoutHidingErrors(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	h.pump(h.send(tea.WindowSizeMsg{Width: 120, Height: 64}))
	posts := []models.Post{
		inlinePost(970, 0, "image 1", "demo1.png", false),
		inlinePost(971, 970, "image 2", "demo2.png", false),
		inlinePost(972, 970, "image 3", "demo3.png", false),
		inlinePost(973, 970, "text only reply", "", false),
	}
	cmd := h.loadCustomThreadRaw(970, posts)
	h.pump(cmd)
	ts := &h.m.thread
	for _, no := range []int{970, 971, 972} {
		ent := ts.inline[no]
		if ent == nil {
			t.Fatalf("image post %d not scheduled in the tall viewport", no)
		}
		ent.phase = inlineFailed
		ent.err = syscall.ECONNRESET
		ent.errText = fmt.Sprintf("media: GET https://i.4cdn.org/g/%ds.jpg: read: connection reset by peer", no)
	}
	h.m.renderThread()

	// Selecting a failed post must keep showing its real full error, never the
	// compact repeated-reset hint.
	h.press("j") // post 971 (failed conn reset)
	if ts.selected != 1 {
		t.Fatalf("selected = %d, want 1", ts.selected)
	}
	if h.m.status != ts.inline[971].errText || h.m.statusK != statusErr {
		t.Fatalf("real error hidden while failed post selected: status=%q", h.m.status)
	}
	if ts.inlineResetHintShown {
		t.Fatal("repeated-reset hint marked shown while a real error was active")
	}
	if !strings.Contains(h.plainView(), "connection reset by peer") {
		t.Error("full error not visible while failed post selected")
	}

	// Move to the text-only reply: the one-time hint appears, while inline
	// boxes still keep their conn reset labels (errors not hidden).
	h.press("j") // post 972 (failed)
	h.press("j") // post 973 (text only)
	if ts.selected != 3 {
		t.Fatalf("selected = %d, want 3", ts.selected)
	}
	if !ts.inlineResetHintShown {
		t.Fatal("one-time repeated-reset hint was not shown after leaving the error footer")
	}
	for _, want := range []string{"I", "HTTPS_PROXY", "image_base_url", "docs/CONFIGURATION.md"} {
		if !strings.Contains(h.m.status, want) {
			t.Errorf("repeated-reset hint %q missing %q", h.m.status, want)
		}
	}
	for i := 0; i < 3; i++ {
		if block := h.postBlockText(i); !strings.Contains(block, "conn reset") {
			t.Errorf("post %d lost its conn reset label", i)
		}
	}
	h.assertLayout()

	// One-time only: showing it again later must not overwrite a new status.
	h.m.setStatus("unrelated status", statusInfo)
	h.m.maybeShowResetHint()
	if h.m.status != "unrelated status" {
		t.Errorf("repeated-reset hint was shown twice: status=%q", h.m.status)
	}

	// Fewer than three resets never triggers the hint.
	h2 := newHarness(t, "g")
	h2.boot()
	posts2 := []models.Post{
		inlinePost(975, 0, "image 1", "demo1.png", false),
		inlinePost(976, 975, "image 2", "demo2.png", false),
		inlinePost(977, 975, "text reply", "", false),
	}
	cmd2 := h2.loadCustomThreadRaw(975, posts2)
	h2.pump(cmd2)
	for _, no := range []int{975, 976} {
		ent := h2.m.thread.inline[no]
		if ent == nil {
			continue
		}
		ent.phase = inlineFailed
		ent.err = syscall.ECONNRESET
		ent.errText = "connection reset by peer"
	}
	h2.m.maybeShowResetHint()
	if h2.m.thread.inlineResetHintShown {
		t.Fatal("hint triggered with only two resets")
	}
}

func TestEmptyTrailingBodyRowsUseBodyBackground(t *testing.T) {
	withTrueColor(t)
	h := newHarness(t, "g")
	h.boot()
	// A short single-post thread leaves most of the body empty.
	h.m.startThread("g", 980)
	posts := []models.Post{
		{No: 980, Resto: 0, Time: 1, Now: "12/21/26(Mon)08:00:00", Name: "Anonymous", Com: "short OP"},
	}
	h.deliverThread("g", 980, false, posts)
	lines := strings.Split(h.m.View(), "\n")
	if len(lines) != h.m.height {
		t.Fatalf("view lines = %d, want %d", len(lines), h.m.height)
	}
	body := lines[1 : len(lines)-1]
	last := body[len(body)-1]
	bodyStyle := h.m.styles.Body.plain().Render(" ")
	bgPrefix := strings.SplitN(bodyStyle, " ", 2)[0]
	if bgPrefix == "" {
		t.Fatal("test setup: dark theme Body style unexpectedly emitted no ANSI background")
	}
	if !strings.HasPrefix(last, bgPrefix) {
		t.Errorf("last empty body row lacks theme.Body background: %q (want prefix %q)", last, bgPrefix)
	}
	if stripANSI(last) != strings.Repeat(" ", h.m.width) {
		t.Errorf("last body row visible text = %q, want %d spaces", stripANSI(last), h.m.width)
	}
	// Every trailing empty row is filled with the same Body background.
	for i := 5; i < len(body); i++ {
		if !strings.HasPrefix(body[i], bgPrefix) {
			t.Fatalf("trailing body row %d lacks Body background: %q", i, body[i])
		}
	}
	h.assertLayout()
}

func TestInlineThumbnailBoxHasOneBlankSpacerBeforePostText(t *testing.T) {
	h := newHarness(t, "g")
	h.boot()
	posts := []models.Post{
		inlinePost(990, 0, "OP with no image", "", false),
		inlinePost(991, 990, "Reply body text after the box", "demo1.png", false),
	}
	h.loadCustomThreadRaw(990, posts) // loading placeholder box; do not run jobs
	block := strings.Split(h.postBlockText(1), "\n")
	bottom := -1
	for i, l := range block {
		if strings.Contains(l, "└") {
			bottom = i
			break
		}
	}
	if bottom < 0 {
		t.Fatalf("reply inline box bottom border missing:\n%s", strings.Join(block, "\n"))
	}
	if bottom+2 >= len(block) {
		t.Fatalf("reply block too short after inline box:\n%s", strings.Join(block, "\n"))
	}
	if strings.TrimSpace(block[bottom+1]) != "" {
		t.Errorf("line after inline box = %q, want one blank spacer line", block[bottom+1])
	}
	if !strings.Contains(block[bottom+2], "Reply body text after the box") {
		t.Errorf("post text not immediately after spacer: %q", block[bottom+2])
	}
	h.assertLayout()
}
