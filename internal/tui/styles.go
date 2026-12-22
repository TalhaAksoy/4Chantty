package tui

import (
	"regexp"
	"strings"

	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"chantty/internal/theme"
)

// st is a small "style set" bound to one background color. Every piece of
// text rendered on that background gets the background from the same st, so
// lipgloss reset sequences inside nested styled text can never drop the
// background for the rest of a row.
type st struct {
	t   theme.Theme
	bg  string
	rev bool // reverse video (monochrome theme selection)
}

func newSt(t theme.Theme, bg string) st { return st{t: t, bg: bg} }

func (s st) base(color string) lipgloss.Style {
	sty := lipgloss.NewStyle()
	if s.rev {
		sty = sty.Reverse(true)
	}
	if s.t.Mono {
		return sty
	}
	if s.bg != "" {
		sty = sty.Background(lipgloss.Color(s.bg))
	}
	if color != "" {
		sty = sty.Foreground(lipgloss.Color(color))
	}
	return sty
}

func (s st) plain() lipgloss.Style       { return s.base(s.t.FG) }
func (s st) bold() lipgloss.Style        { return s.plain().Bold(true) }
func (s st) muted() lipgloss.Style       { return s.base(s.t.Muted) }
func (s st) italicMuted() lipgloss.Style { return s.muted().Italic(true) }
func (s st) accent() lipgloss.Style      { return s.base(s.t.Accent) }
func (s st) accentBold() lipgloss.Style  { return s.accent().Bold(true) }
func (s st) accent2() lipgloss.Style     { return s.base(s.t.Accent2) }
func (s st) green() lipgloss.Style       { return s.base(s.t.Green) }
func (s st) quote() lipgloss.Style       { return s.base(s.t.Quote) }
func (s st) red() lipgloss.Style         { return s.base(s.t.Red) }
func (s st) redBold() lipgloss.Style     { return s.red().Bold(true) }
func (s st) yellow() lipgloss.Style      { return s.base(s.t.Yellow) }
func (s st) yellowBold() lipgloss.Style  { return s.yellow().Bold(true) }
func (s st) blue() lipgloss.Style        { return s.base(s.t.Blue) }
func (s st) magenta() lipgloss.Style     { return s.base(s.t.Magenta) }
func (s st) cyan() lipgloss.Style        { return s.base(s.t.Cyan) }
func (s st) link() lipgloss.Style        { return s.base(s.t.Link) }
func (s st) bookmark() lipgloss.Style    { return s.base(s.t.Bookmark) }
func (s st) spoiler() lipgloss.Style     { return s.base(s.t.Spoiler) }
func (s st) border() lipgloss.Style      { return s.base(s.t.Border) }
func (s st) borderFocus() lipgloss.Style { return s.base(s.t.BorderFocus) }
func (s st) selFG() lipgloss.Style       { return s.base(s.t.SelectFG) }

// spaces returns n background-colored spaces.
func (s st) spaces(n int) string {
	if n <= 0 {
		return ""
	}
	return s.plain().Render(strings.Repeat(" ", n))
}

// Styles bundles the style sets for each surface of the UI.
type Styles struct {
	T       theme.Theme
	Body    st // main background
	Panel   st // header and footer bars
	Surface st // modal / overlay boxes
	Sel     st // selected rows and posts
}

// NewStyles builds the style sets for a theme.
func NewStyles(t theme.Theme) Styles {
	return Styles{
		T:       t,
		Body:    newSt(t, t.BG),
		Panel:   newSt(t, t.Panel),
		Surface: newSt(t, t.Surface),
		Sel:     newSt(t, t.SelectBG),
	}
}

// selSt returns the style set for selected items. For the monochrome theme
// selection is expressed with reverse video instead of a background color.
func (s Styles) selSt() st {
	if s.T.Mono {
		return st{t: s.T, rev: true}
	}
	return s.Sel
}

// ansiSeqRe matches CSI sequences (SGR, cursor movement, ...), OSC sequences
// (OSC 52 clipboard, OSC 1337 inline images, ...) and DCS/APC/PM/SOS strings
// (Kitty graphics commands, sixel, tmux passthrough, ...).
var ansiSeqRe = regexp.MustCompile(`(?s)\x1b(?:\[[0-9;?]*[ -/]*[@-~]|\][^\x07\x1b]*(?:\x07|\x1b\\)|[P_^X].*?\x1b\\)`)

// stripANSI removes terminal control sequences from s.
func stripANSI(s string) string { return ansiSeqRe.ReplaceAllString(s, "") }

// ellipsis is appended by truncate when text does not fit.
const ellipsis = "…"

// truncate shortens plain text to at most width terminal cells.
func truncate(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if runewidth.StringWidth(s) <= width {
		return s
	}
	return runewidth.Truncate(s, width, ellipsis)
}

// wrapPlainLines word-wraps plain text into lines of at most width cells,
// splitting overlong words/URLs by cell width. It is used for overlay error
// messages that must never be truncated on one line.
func wrapPlainLines(text string, width int) []string {
	if width < 4 {
		width = 4
	}
	var out []string
	for _, para := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
		var cur strings.Builder
		curW := 0
		flush := func() {
			out = append(out, cur.String())
			cur.Reset()
			curW = 0
		}
		for _, word := range strings.Fields(para) {
			ww := runewidth.StringWidth(word)
			if ww > width {
				if curW > 0 {
					flush()
				}
				for _, chunk := range hardChunks(word, width) {
					out = append(out, chunk)
				}
				continue
			}
			if curW > 0 && curW+1+ww > width {
				flush()
			}
			if curW > 0 {
				cur.WriteString(" ")
				curW++
			}
			cur.WriteString(word)
			curW += ww
		}
		flush()
	}
	if len(out) == 0 {
		return []string{""}
	}
	return out
}

// padTo appends background-colored spaces until s spans width cells.
// s may already contain ANSI sequences; lipgloss.Width measures them.
func padTo(s string, width int, fill lipgloss.Style) string {
	w := lipgloss.Width(s)
	if w >= width {
		return s
	}
	return s + fill.Render(strings.Repeat(" ", width-w))
}

// rowPart is a plain-text piece with a style in a single row.
type rowPart struct {
	Text  string
	Style lipgloss.Style
}

// renderRow renders parts left to right, truncating at width, and pads the
// remainder with pad.
func renderRow(width int, pad lipgloss.Style, parts ...rowPart) string {
	var sb strings.Builder
	used := 0
	for _, p := range parts {
		if used >= width {
			break
		}
		if p.Text == "" {
			continue
		}
		txt := truncate(p.Text, width-used)
		if txt == "" {
			continue
		}
		sb.WriteString(p.Style.Render(txt))
		used += runewidth.StringWidth(txt)
	}
	if used < width {
		sb.WriteString(pad.Render(strings.Repeat(" ", width-used)))
	}
	return sb.String()
}

// renderRowLR renders left parts and right-aligned parts on one width-cell
// row. Right parts are dropped if they would take more than half the row.
func renderRowLR(width int, pad lipgloss.Style, left, right []rowPart) string {
	rw := 0
	for _, p := range right {
		rw += runewidth.StringWidth(p.Text)
	}
	if rw == 0 || rw > width/2 || rw+8 > width {
		return renderRow(width, pad, left...)
	}
	leftWidth := width - rw - 1
	out := renderRow(leftWidth, pad, left...)
	out += pad.Render(" ")
	remaining := rw
	for _, p := range right {
		if remaining <= 0 {
			break
		}
		txt := truncate(p.Text, remaining)
		out += p.Style.Render(txt)
		remaining -= runewidth.StringWidth(txt)
	}
	// If a wide-character truncation left a 1-cell hole, fill it.
	if remaining > 0 {
		out += pad.Render(strings.Repeat(" ", remaining))
	}
	return out
}

// clampInt limits v to [lo, hi].
func clampInt(v, lo, hi int) int {
	if hi < lo {
		return lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}
