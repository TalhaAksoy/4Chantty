package tui

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"chantty/internal/models"
)

// threadState is the thread view: OP and replies in chronological order,
// selected post, scroll viewport and jump-back history.
type threadState struct {
	board      string
	no         int
	subject    string
	posts      []models.Post
	newPosts   map[int]bool // posts that arrived after the stored read cursor
	selected   int
	vp         viewport.Model
	history    []int // jump-back stack of post numbers
	loading    bool
	loaded     bool
	refreshing bool
	notFound   bool
	err        error

	lineStarts []int // content line index where each post block starts
	totalLines int

	// In-thread search (/). searchMatches holds indices into posts.
	searching     bool
	searchInput   textinput.Model
	searchQuery   string
	searchMatches []int
	searchCur     int

	// Per-post wrap cache keyed by (postNo, width, revealSpoilers). Body and
	// selected variants are stored separately for the same key because the
	// selection background is baked into the styled lines.
	wrapCache       map[wrapKey]*wrapEntry
	wrapCacheWidth  int
	wrapCacheReveal bool
	wrapCacheTheme  string

	// Inline thumbnail pipeline state (see internal/tui/inline.go).
	inline         map[int]*inlineThumb
	inlineQueue    []int
	inlineJobs     int
	inlineGen      int
	inlineSig      inlineSignature
	inlineKittyIDs map[int]int
	inlineKittySeq int
	// inlineResetHintShown records that the one-time repeated-reset hint was
	// already shown for this thread visit.
	inlineResetHintShown bool
}

// wrapKey is the cache key for wrapped comment lines.
type wrapKey struct {
	postNo int
	width  int
	reveal bool
}

// wrapEntry caches the wrapped comment lines of one post, rendered for the
// normal body style and (lazily) for the selected style.
type wrapEntry struct {
	body        []string
	hasBody     bool
	selected    []string
	hasSelected bool
}

// invalidateWrapCache drops every cached wrapped post.
func (m *Model) invalidateWrapCache() {
	t := &m.thread
	t.wrapCache = make(map[wrapKey]*wrapEntry)
	t.wrapCacheWidth = 0
	t.wrapCacheReveal = false
	t.wrapCacheTheme = ""
}

// ensureWrapCache clears the cache when width, spoiler reveal or theme
// changed. The key itself also carries width and reveal so lookups can never
// return stale content even if a caller forgets to reset.
func (m *Model) ensureWrapCache() {
	t := &m.thread
	if t.wrapCache == nil || t.wrapCacheWidth != m.width || t.wrapCacheReveal != m.cfg.RevealSpoilers || t.wrapCacheTheme != m.cfg.Theme {
		t.wrapCache = make(map[wrapKey]*wrapEntry)
		t.wrapCacheWidth = m.width
		t.wrapCacheReveal = m.cfg.RevealSpoilers
		t.wrapCacheTheme = m.cfg.Theme
	}
}

// cachedWrapLines returns the wrapped comment lines for post p. The wrap is
// computed once per (postNo, width, revealSpoilers) key for the body style and
// once for the selected style.
func (m *Model) cachedWrapLines(p models.Post, s st, selected bool, textW int) []string {
	m.ensureWrapCache()
	t := &m.thread
	key := wrapKey{postNo: p.No, width: m.width, reveal: m.cfg.RevealSpoilers}
	e := t.wrapCache[key]
	if e == nil {
		e = &wrapEntry{}
		t.wrapCache[key] = e
	}
	styleFor := func(seg models.Segment) lipgloss.Style { return m.segmentStyle(seg, s) }
	if selected {
		if !e.hasSelected {
			e.selected = wrapComment(p.Parsed.Segments, textW, styleFor, m.cfg.RevealSpoilers)
			e.hasSelected = true
		}
		return e.selected
	}
	if !e.hasBody {
		e.body = wrapComment(p.Parsed.Segments, textW, styleFor, m.cfg.RevealSpoilers)
		e.hasBody = true
	}
	return e.body
}

// startThread switches to the thread view and fetches the thread.
func (m *Model) startThread(board string, no int) tea.Cmd {
	// Leaving the previous thread: delete any active inline Kitty placements.
	m.resetInlineState(true)
	m.view = viewThread
	t := &m.thread
	t.board = board
	t.no = no
	t.subject = ""
	t.posts = nil
	t.newPosts = make(map[int]bool)
	t.selected = 0
	t.history = nil
	t.loading = true
	t.loaded = false
	t.refreshing = false
	t.notFound = false
	t.err = nil
	t.lineStarts = nil
	t.totalLines = 0
	t.searching = false
	t.searchInput.SetValue("")
	t.searchInput.Blur()
	t.searchQuery = ""
	t.searchMatches = nil
	t.searchCur = 0
	t.inlineResetHintShown = false
	m.invalidateWrapCache()
	t.vp.SetYOffset(0)

	m.setStatus("", statusInfo)
	m.renderThread()
	return m.startLoading(m.loadThreadCmd(board, no, false))
}

// commitThreadRead advances the persisted read cursor to the newest loaded
// post and returns the async save command when something changed.
func (m *Model) commitThreadRead() tea.Cmd {
	t := &m.thread
	if m.view != viewThread || !t.loaded || len(t.posts) == 0 {
		return nil
	}
	last := 0
	for _, p := range t.posts {
		if p.No > last {
			last = p.No
		}
	}
	if last == 0 {
		return nil
	}
	if m.lib.SetLastRead(t.board, t.no, last) {
		return m.persistLibrary()
	}
	return nil
}

// leaveThread commits read state and returns to the catalog (loading it when
// the thread was opened directly, e.g. from the bookmarks overlay).
func (m *Model) leaveThread() tea.Cmd {
	t := &m.thread
	var cmds []tea.Cmd
	if cmd := m.commitThreadRead(); cmd != nil {
		cmds = append(cmds, cmd)
	}

	// Tear down inline thumbnails (deleting Kitty placements) before the
	// catalog replaces the thread view.
	m.resetInlineState(true)

	// Any in-flight thread request will be ignored once the view changes.
	t.loading = false
	t.refreshing = false
	t.searching = false
	t.searchInput.Blur()
	t.searchQuery = ""
	t.searchMatches = nil
	t.searchCur = 0
	m.view = viewCatalog
	m.setStatus("", statusInfo)

	c := &m.catalog
	if c.board != t.board || (!c.loaded && !c.loading) {
		board := t.board
		c.board = board
		c.threads = nil
		c.visible = nil
		c.cursor = 0
		c.query = ""
		c.searching = false
		c.input.SetValue("")
		c.input.Blur()
		c.sort = m.cfg.DefaultSort
		c.bookmarksOnly = false
		c.loaded = false
		c.loading = true
		c.err = nil
		c.hiddenByFilters = 0
		c.vp.SetYOffset(0)
		m.renderCatalog()
		cmds = append(cmds, m.loadCatalogCmd(board))
	} else {
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	wasLoading := m.loading
	m.syncLoading()
	if m.loading {
		cmds = append(cmds, m.spinner.Tick)
	} else if wasLoading {
		// nothing else to do; spinner loop stops on its next tick
	}
	return tea.Batch(cmds...)
}

// ---- Rendering ----------------------------------------------------------------

func (m *Model) segmentStyle(seg models.Segment, base st) lipgloss.Style {
	hidden := seg.IsSpoiler() && !m.cfg.RevealSpoilers
	switch {
	case seg.Kind == models.SegQuoteLink:
		return base.link().Bold(true).Underline(true)
	case seg.Kind == models.SegLink:
		return base.link().Underline(true)
	case hidden:
		return base.spoiler().Bold(true)
	case seg.IsSpoiler():
		return base.accent2().Italic(true)
	case seg.Kind == models.SegCode:
		return base.cyan()
	case seg.IsGreen():
		return base.quote()
	default:
		return base.plain()
	}
}

// maskSpoilerText replaces every non-whitespace rune with the mask block.
func maskSpoilerText(s string) string {
	var b strings.Builder
	for _, r := range s {
		if unicode.IsSpace(r) {
			b.WriteRune(r)
		} else {
			b.WriteString(models.MaskChar)
		}
	}
	return b.String()
}

// hardChunks splits a single line into chunks that each fit width cells. It
// always returns at least one chunk ("" for an empty line).
func hardChunks(line string, width int) []string {
	if width < 1 {
		width = 1
	}
	if line == "" {
		return []string{""}
	}
	var chunks []string
	var cur strings.Builder
	used := 0
	for _, r := range line {
		rw := runewidth.RuneWidth(r)
		if used > 0 && used+rw > width {
			chunks = append(chunks, cur.String())
			cur.Reset()
			used = 0
		}
		cur.WriteRune(r)
		used += rw
	}
	if cur.Len() > 0 || len(chunks) == 0 {
		chunks = append(chunks, cur.String())
	}
	return chunks
}

// wrapComment word-wraps a parsed comment into styled lines of at most width
// cells. Newlines become hard breaks, <pre> code keeps its indentation and
// spoilers are masked unless reveal is true.
func wrapComment(segs []models.Segment, width int, styleFor func(models.Segment) lipgloss.Style, reveal bool) []string {
	if width < 4 {
		width = 4
	}
	var out []string
	var cur strings.Builder
	curW := 0
	flush := func() {
		out = append(out, cur.String())
		cur.Reset()
		curW = 0
	}

	for _, seg := range segs {
		style := styleFor(seg)
		hidden := seg.IsSpoiler() && !reveal
		text := seg.Text
		if seg.Kind == models.SegLink && text == "" {
			text = seg.URL
		}
		if hidden {
			text = maskSpoilerText(text)
		}

		// Preformatted code: preserve indentation and line structure.
		if seg.Kind == models.SegCode {
			if curW > 0 {
				flush()
			}
			for _, line := range strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n") {
				for _, chunk := range hardChunks(line, width) {
					if chunk == "" {
						out = append(out, "")
					} else {
						out = append(out, style.Render(chunk))
					}
				}
			}
			continue
		}

		paragraphs := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
		for pi, para := range paragraphs {
			for _, word := range strings.Fields(para) {
				ww := runewidth.StringWidth(word)
				if curW > 0 && curW+1+ww > width {
					flush()
				}
				if curW > 0 {
					cur.WriteString(style.Render(" "))
					curW++
				}
				if ww > width {
					// A single word longer than the line: split by cells.
					runes := []rune(word)
					start := 0
					for start < len(runes) {
						remaining := width - curW
						if remaining < 1 {
							flush()
							remaining = width
						}
						end := start
						used := 0
						for end < len(runes) {
							rw := runewidth.RuneWidth(runes[end])
							if used > 0 && used+rw > remaining {
								break
							}
							used += rw
							end++
						}
						if end == start { // defensive: a single wide rune in a 1-cell gap
							end = start + 1
							used = runewidth.RuneWidth(runes[start])
						}
						cur.WriteString(style.Render(string(runes[start:end])))
						curW += used
						start = end
						if start < len(runes) {
							flush()
						}
					}
				} else {
					cur.WriteString(style.Render(word))
					curW += ww
				}
			}
			if pi < len(paragraphs)-1 {
				flush()
			}
		}
	}
	if curW > 0 || cur.Len() > 0 {
		flush()
	}
	return out
}

// renderThread rebuilds the thread viewport content from the current posts,
// selection and spoiler setting.
func (m *Model) renderThread() {
	if m.width <= 0 || m.bodyHeight <= 0 {
		return
	}
	t := &m.thread
	t.vp.Width = m.width
	t.vp.Height = m.bodyHeight

	lines, starts := m.buildThreadLines()
	t.lineStarts = starts
	t.totalLines = len(lines)
	t.vp.SetContent(strings.Join(lines, "\n"))
	if t.selected >= len(t.posts) {
		t.selected = maxInt(0, len(t.posts)-1)
	}
	if t.selected < 0 {
		t.selected = 0
	}
}

func countryLabel(p models.Post) string {
	if p.CountryName != "" {
		return p.CountryName
	}
	return p.Country
}

// buildThreadLines renders every post into full-width lines and returns the
// line index at which each post block starts.
func (m *Model) buildThreadLines() ([]string, []int) {
	t := &m.thread
	body := m.styles.Body
	width := m.width
	textW := maxInt(8, width-4) // 2-cell bar/indent + textW + 2 trailing cells
	blank := body.spaces(width)
	var lines []string

	if !t.loaded || len(t.posts) == 0 {
		noLabel := strconv.Itoa(t.no)
		switch {
		case t.notFound:
			lines = append(lines, blank,
				renderRow(width, body.plain(), rowPart{"  Thread No." + noLabel + " is no longer available.", body.redBold()}),
				renderRow(width, body.plain(), rowPart{"  4chan answered 404 Not Found: the thread was pruned or archived.", body.muted()}),
				renderRow(width, body.plain(), rowPart{"  Press r to retry, or Esc to go back.", body.muted()}),
			)
		case t.err != nil:
			lines = append(lines, blank,
				renderRow(width, body.plain(), rowPart{"  Could not load thread No." + noLabel + ": " + userError(t.err), body.red()}),
				renderRow(width, body.plain(), rowPart{"  Press r to retry, or Esc to go back.", body.muted()}),
			)
		default:
			lines = append(lines, blank,
				renderRow(width, body.plain(), rowPart{"  " + m.spinner.View() + " Loading thread No." + noLabel + "…", body.muted()}),
			)
		}
		return lines, nil
	}

	m.ensureWrapCache()
	haveFilters := len(m.lib.WordFilters)+len(m.lib.SubjectFilters) > 0
	starts := make([]int, len(t.posts))
	for i := range t.posts {
		p := t.posts[i]
		starts[i] = len(lines)

		selected := i == t.selected
		s := body
		bar := "  "
		if selected {
			s = m.styles.selSt()
			bar = "▌ "
		}
		// add renders one content line with the post's bar/indent, padded to
		// the full terminal width on the post's background.
		add := func(content string) {
			lines = append(lines, s.accentBold().Render(bar)+padTo(content, textW, s.plain())+s.spaces(2))
		}

		// Optional reply filtering: non-selected replies matching a local
		// word/subject filter collapse to a single placeholder line. Selecting
		// the reply expands it (and never filters the OP).
		if i > 0 && !selected && haveFilters && m.cfg.FilterReplies {
			if reason, hidden := m.lib.FilterReason(p.Sub, p.Parsed.Text(true)); hidden {
				row := []rowPart{
					{"▸ ", s.yellowBold()},
				}
				if t.newPosts[p.No] {
					row = append(row, rowPart{"[NEW] ", s.yellowBold()})
				}
				row = append(row,
					rowPart{"Reply No." + strconv.Itoa(p.No) + " hidden by local filter ", s.muted()},
					rowPart{fmt.Sprintf("%q", reason), s.yellow()},
					rowPart{"  ·  select to expand", s.muted()},
				)
				add(renderRow(textW, s.plain(), row...))
				if i < len(t.posts)-1 {
					lines = append(lines, blank)
				}
				continue
			}
		}

		// Header: [NEW] Name [!trip] [## capcode] [country] time No.xxxx
		hdr := make([]rowPart, 0, 8)
		if t.newPosts[p.No] {
			hdr = append(hdr, rowPart{"[NEW] ", s.yellowBold()})
		}
		hdr = append(hdr, rowPart{p.DisplayName(), s.bold()})
		if p.Trip != "" {
			hdr = append(hdr, rowPart{" !" + p.Trip, s.blue().Bold(true)})
		}
		if p.Capcode != "" {
			hdr = append(hdr, rowPart{" ## " + p.Capcode, s.redBold()})
		}
		if c := countryLabel(p); c != "" {
			hdr = append(hdr, rowPart{" [" + c + "]", s.muted()})
		}
		hdr = append(hdr, rowPart{"  " + postTimeLabel(p.Now, p.Time), s.muted()})
		hdr = append(hdr, rowPart{"  No." + strconv.Itoa(p.No), s.accentBold()})
		if i == 0 {
			if p.Sticky {
				hdr = append(hdr, rowPart{"  [PINNED]", s.accent2().Bold(true)})
			}
			if p.Closed {
				hdr = append(hdr, rowPart{"  [LOCKED]", s.yellowBold()})
			}
			if p.Archived {
				hdr = append(hdr, rowPart{"  [ARCHIVED]", s.redBold()})
			}
		}
		add(renderRow(textW, s.plain(), hdr...))

		// Subject (OP only in practice).
		if p.Sub != "" {
			add(renderRow(textW, s.plain(), rowPart{p.Sub, s.accentBold()}))
		}

		// File attachment line.
		if p.HasImage() {
			parts := []rowPart{{"File: " + p.FileName(), s.link()}}
			meta := ""
			if d := p.Dimensions(); d != "" {
				meta += " · " + d
			}
			if fs := p.FileSize(); fs != "" {
				meta += " · " + fs
			}
			if p.IsVideo() {
				meta += " · video (o opens externally)"
			}
			if meta != "" {
				parts = append(parts, rowPart{meta, s.muted()})
			}
			add(renderRow(textW, s.plain(), parts...))

			// Inline thumbnail box: always exactly cols x rows cells so layout
			// never shifts when the image arrives. Disabled protocol or
			// disabled setting keeps the text-only metadata above.
			if m.inlineBoxEnabled() {
				cols, rows := m.inlineThumbSize()
				switch {
				case p.Spoiler && !m.cfg.RevealSpoilers:
					// Spoilered images stay masked until spoilers are revealed
					// and are never fetched while masked.
					for _, l := range inlinePlaceholderLines(cols, rows, "spoiler image", s, true, false) {
						add(l)
					}
				default:
					if fitted, ok := m.inlineReadyLines(p, s, cols, rows); ok {
						for _, l := range fitted {
							add(l)
						}
					} else {
						label := "loading thumb…"
						failedSelected := false
						if ent := t.inline[p.No]; ent != nil && ent.phase == inlineFailed {
							// Posts with image metadata distinguish failed loads
							// from missing attachments with a short cause label;
							// the full error is shown in the footer on selection.
							label = inlineFailureLabel(ent)
							failedSelected = selected
						}
						for _, l := range inlinePlaceholderLines(cols, rows, label, s, false, failedSelected) {
							add(l)
						}
					}
				}
				// One blank spacer line between the thumbnail box and the post
				// text keeps dense threads readable without shifting geometry
				// when thumbnails load.
				add("")
			}
		}

		// Body text (wrapped lines come from the per-post cache).
		bodyLines := m.cachedWrapLines(p, s, selected, textW)
		if len(bodyLines) == 0 {
			if !p.HasImage() {
				add(renderRow(textW, s.plain(), rowPart{"(no comment)", s.italicMuted()}))
			}
		} else {
			for _, bl := range bodyLines {
				add(padTo(bl, textW, s.plain()))
			}
		}

		// Backlink indicators.
		if len(p.Parsed.Backlinks) > 0 {
			ids := make([]string, len(p.Parsed.Backlinks))
			for j, no := range p.Parsed.Backlinks {
				ids[j] = strconv.Itoa(no)
			}
			add(renderRow(textW, s.plain(),
				rowPart{"↳ Replies: ", s.muted()},
				rowPart{strings.Join(ids, ", "), s.accent2()},
			))
		}

		// Separator between posts (not part of the post block).
		if i < len(t.posts)-1 {
			lines = append(lines, blank)
		}
	}
	return lines, starts
}

// ---- Scrolling & selection ------------------------------------------------------

// postEndLine returns the exclusive end line of a post's block.
func (m *Model) postEndLine(idx int) int {
	t := &m.thread
	if idx+1 < len(t.lineStarts) {
		return t.lineStarts[idx+1]
	}
	return t.totalLines
}

// scrollThreadToSelected keeps the selected post visible. With alignTop the
// post's first line is placed at the top of the viewport (used for jumps).
func (m *Model) scrollThreadToSelected(alignTop bool) {
	t := &m.thread
	if t.selected < 0 || t.selected >= len(t.lineStarts) {
		return
	}
	start := t.lineStarts[t.selected]
	end := m.postEndLine(t.selected)
	h := t.vp.Height
	top := t.vp.YOffset
	if alignTop {
		top = start
	} else {
		if start < top {
			top = start
		}
		if end > top+h {
			top = end - h
		}
	}
	if maxTop := t.vp.TotalLineCount() - h; top > maxTop {
		top = maxTop
	}
	if top < 0 {
		top = 0
	}
	t.vp.SetYOffset(top)
}

// postIndexAtLine returns the index of the post block containing line.
func (m *Model) postIndexAtLine(line int) int {
	t := &m.thread
	if len(t.lineStarts) == 0 {
		return -1
	}
	idx := 0
	for i, start := range t.lineStarts {
		if start <= line {
			idx = i
		} else {
			break
		}
	}
	return idx
}

// markSelectedSeen clears the NEW badge on the currently selected post and
// reports whether anything changed.
func (m *Model) markSelectedSeen() bool {
	t := &m.thread
	if t.selected < 0 || t.selected >= len(t.posts) {
		return false
	}
	no := t.posts[t.selected].No
	if t.newPosts[no] {
		delete(t.newPosts, no)
		return true
	}
	return false
}

func (m *Model) moveThreadSelection(delta int) {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return
	}
	next := clampInt(t.selected+delta, 0, len(t.posts)-1)
	if next == t.selected {
		m.scrollThreadToSelected(false)
		return
	}
	t.selected = next
	m.markSelectedSeen()
	m.renderThread()
	m.scrollThreadToSelected(false)
	m.syncInlineErrorFooter()
}

func (m *Model) selectThreadTop() {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return
	}
	t.selected = 0
	m.markSelectedSeen()
	m.renderThread()
	m.scrollThreadToSelected(true)
	m.syncInlineErrorFooter()
}

func (m *Model) selectThreadBottom() {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return
	}
	t.selected = len(t.posts) - 1
	m.markSelectedSeen()
	m.renderThread()
	m.scrollThreadToSelected(false)
	m.syncInlineErrorFooter()
}

// scrollThreadLines scrolls by deltaLines and moves the selection to the post
// at the top of the viewport.
func (m *Model) scrollThreadLines(deltaLines int) {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return
	}
	maxTop := maxInt(0, t.vp.TotalLineCount()-t.vp.Height)
	top := clampInt(t.vp.YOffset+deltaLines, 0, maxTop)
	if idx := m.postIndexAtLine(top); idx >= 0 && idx != t.selected {
		t.selected = idx
		m.markSelectedSeen()
	}
	m.renderThread()
	t.vp.SetYOffset(top)
	m.syncInlineErrorFooter()
}

// scrollThreadHalf implements Ctrl+D / Ctrl+U: scroll half a page and select
// the post at the top of the viewport.
func (m *Model) scrollThreadHalf(dir int) {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return
	}
	delta := maxInt(1, t.vp.Height/2) * dir
	maxTop := maxInt(0, t.vp.TotalLineCount()-t.vp.Height)
	top := clampInt(t.vp.YOffset+delta, 0, maxTop)
	if idx := m.postIndexAtLine(top); idx >= 0 && idx != t.selected {
		t.selected = idx
		m.markSelectedSeen()
	}
	m.renderThread()
	t.vp.SetYOffset(top)
	m.syncInlineErrorFooter()
}

// findPostIndex returns the index of post no in the loaded thread, or -1.
func (m *Model) findPostIndex(no int) int {
	for i, p := range m.thread.posts {
		if p.No == no {
			return i
		}
	}
	return -1
}

// jumpToPost selects a post by number. When push is true the current post is
// pushed onto the jump-back history.
func (m *Model) jumpToPost(no int, push bool) bool {
	t := &m.thread
	idx := m.findPostIndex(no)
	if idx < 0 {
		m.setStatus(fmt.Sprintf("No.%d is not in this thread (deleted or never posted)", no), statusInfo)
		return false
	}
	if push && t.selected >= 0 && t.selected < len(t.posts) && t.posts[t.selected].No != no {
		t.history = append(t.history, t.posts[t.selected].No)
	}
	t.selected = idx
	m.markSelectedSeen()
	m.renderThread()
	m.scrollThreadToSelected(true)
	m.syncInlineErrorFooter()
	return true
}

// jumpToQuote jumps to a quotelink target.
func (m *Model) jumpToQuote(q models.QuoteRef) tea.Cmd {
	t := &m.thread
	if q.Board != "" && q.Board != t.board {
		m.setStatus(fmt.Sprintf("Cross-board quote >>>/%s/%d — only posts in this thread can be jumped to", q.Board, q.No), statusInfo)
		return nil
	}
	if m.jumpToPost(q.No, true) {
		m.setStatus(fmt.Sprintf("Jumped to No.%d · press u to jump back", q.No), statusInfo)
		m.syncInlineErrorFooter()
	}
	return nil
}

// jumpToReplyRef jumps forward to a reply that quoted the selected post
// (a backlink), pushing the current post onto the jump-back history.
func (m *Model) jumpToReplyRef(no int) tea.Cmd {
	if m.jumpToPost(no, true) {
		m.setStatus(fmt.Sprintf("Jumped to No.%d · press u to jump back", no), statusInfo)
		m.syncInlineErrorFooter()
	}
	return nil
}

// jumpBack pops the jump history and returns to the previous post.
func (m *Model) jumpBack() tea.Cmd {
	t := &m.thread
	if len(t.history) == 0 {
		m.setStatus("Jump history is empty", statusInfo)
		return nil
	}
	target := t.history[len(t.history)-1]
	t.history = t.history[:len(t.history)-1]
	if m.jumpToPost(target, false) {
		m.setStatus(fmt.Sprintf("Jumped back to No.%d", target), statusInfo)
		m.syncInlineErrorFooter()
	}
	return nil
}

// openLinkSelectorOrJump implements Enter on a post. A single in-thread
// quote with no backlinks or external links is followed immediately; any
// other post opens the link selector with [Quote], [Reply] and [Link] items.
func (m *Model) openLinkSelectorOrJump() tea.Cmd {
	return m.openLinks(linkScopeAll)
}

// openBacklinksOrJump implements R: it opens the selector filtered to the
// replies that quoted the selected post, or jumps directly when there is one.
func (m *Model) openBacklinksOrJump() tea.Cmd {
	return m.openLinks(linkScopeReplies)
}

// ---- In-thread search -----------------------------------------------------------

// threadSearchHaystack returns the lower-cased text searched for one post:
// body text, post number, author/trip/capcode/ID, subject, filename and link
// URLs.
func threadSearchHaystack(p models.Post) string {
	var b strings.Builder
	b.WriteString(p.Parsed.Text(true))
	b.WriteByte('\n')
	b.WriteString(strconv.Itoa(p.No))
	b.WriteByte('\n')
	b.WriteString(p.Name)
	b.WriteByte('\n')
	b.WriteString(p.Trip)
	b.WriteByte('\n')
	b.WriteString(p.Capcode)
	b.WriteByte('\n')
	b.WriteString(p.ID)
	b.WriteByte('\n')
	b.WriteString(p.Sub)
	b.WriteByte('\n')
	b.WriteString(p.FileName())
	b.WriteByte('\n')
	b.WriteString(p.Filename)
	b.WriteByte('\n')
	b.WriteString(p.Country)
	b.WriteByte('\n')
	b.WriteString(p.CountryName)
	b.WriteByte('\n')
	b.WriteString(p.SemanticURL)
	for _, seg := range p.Parsed.Segments {
		if seg.Kind == models.SegLink && seg.URL != "" {
			b.WriteByte('\n')
			b.WriteString(seg.URL)
		}
	}
	return strings.ToLower(b.String())
}

// recomputeThreadSearch refreshes the match list for the current query.
func (m *Model) recomputeThreadSearch() {
	t := &m.thread
	q := strings.ToLower(strings.TrimSpace(t.searchQuery))
	if q == "" || len(t.posts) == 0 {
		t.searchMatches = nil
		t.searchCur = 0
		return
	}
	matches := make([]int, 0, 8)
	for i := range t.posts {
		if strings.Contains(threadSearchHaystack(t.posts[i]), q) {
			matches = append(matches, i)
		}
	}
	t.searchMatches = matches
	if t.searchCur >= len(matches) {
		t.searchCur = maxInt(0, len(matches)-1)
	}
	if t.searchCur < 0 {
		t.searchCur = 0
	}
}

// startThreadSearch focuses the in-thread search input (/).
func (m *Model) startThreadSearch() tea.Cmd {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return nil
	}
	t.searching = true
	t.searchInput.SetValue(t.searchQuery)
	t.searchInput.CursorEnd()
	m.setStatus("", statusInfo)
	cmd := t.searchInput.Focus()
	m.renderThread()
	m.scrollThreadToSelected(false)
	return cmd
}

// clearThreadSearch stops searching and removes the query and matches.
func (m *Model) clearThreadSearch() {
	t := &m.thread
	t.searching = false
	t.searchQuery = ""
	t.searchInput.SetValue("")
	t.searchInput.Blur()
	t.searchMatches = nil
	t.searchCur = 0
}

// updateThreadSearchKey handles keys while the thread search input is focused.
func (m *Model) updateThreadSearchKey(msg tea.KeyMsg) tea.Cmd {
	t := &m.thread
	switch msg.String() {
	case "esc":
		m.clearThreadSearch()
		m.setStatus("", statusInfo)
		m.renderThread()
		m.scrollThreadToSelected(false)
		return nil
	case "enter":
		t.searching = false
		t.searchQuery = strings.TrimSpace(t.searchInput.Value())
		t.searchInput.Blur()
		m.applyThreadSearch()
		return nil
	}
	var cmd tea.Cmd
	t.searchInput, cmd = t.searchInput.Update(msg)
	if q := t.searchInput.Value(); q != t.searchQuery {
		t.searchQuery = q
		m.applyThreadSearch()
	}
	return cmd
}

// applyThreadSearch jumps to a match after the query changed. The currently
// selected post is kept when it is still a match; otherwise the first match is
// selected.
func (m *Model) applyThreadSearch() {
	t := &m.thread
	prevSelected := t.selected
	m.recomputeThreadSearch()
	if strings.TrimSpace(t.searchQuery) == "" {
		m.setStatus("", statusInfo)
		m.renderThread()
		m.scrollThreadToSelected(false)
		return
	}
	if len(t.searchMatches) == 0 {
		m.setStatus("No matches", statusInfo)
		m.renderThread()
		m.scrollThreadToSelected(false)
		return
	}
	cur := 0
	for i, idx := range t.searchMatches {
		if idx == prevSelected {
			cur = i
			break
		}
	}
	m.setStatus("", statusInfo)
	m.selectThreadSearchMatch(cur, false)
}

// selectThreadSearchMatch selects the i-th match (wrapping) and scrolls it to
// the top of the viewport.
func (m *Model) selectThreadSearchMatch(i int, announce bool) {
	t := &m.thread
	if len(t.searchMatches) == 0 {
		return
	}
	i = ((i % len(t.searchMatches)) + len(t.searchMatches)) % len(t.searchMatches)
	t.searchCur = i
	idx := t.searchMatches[i]
	if idx < 0 || idx >= len(t.posts) {
		return
	}
	t.selected = idx
	m.markSelectedSeen()
	if announce {
		m.setStatus(fmt.Sprintf("Match %d/%d", i+1, len(t.searchMatches)), statusInfo)
	}
	m.renderThread()
	m.scrollThreadToSelected(true)
	m.syncInlineErrorFooter()
}

// stepThreadSearch moves to the next (delta=+1) or previous (delta=-1) match.
func (m *Model) stepThreadSearch(delta int) tea.Cmd {
	t := &m.thread
	if len(t.searchMatches) == 0 {
		if strings.TrimSpace(t.searchQuery) == "" {
			m.setStatus("Press / to search this thread", statusInfo)
		} else {
			m.setStatus("No matches", statusInfo)
		}
		return nil
	}
	m.selectThreadSearchMatch(t.searchCur+delta, true)
	return nil
}

// yankSelectedPostURL copies the selected post's canonical 4chan URL to the
// clipboard via OSC 52 and confirms in the footer.
func (m *Model) yankSelectedPostURL() tea.Cmd {
	t := &m.thread
	if !t.loaded || t.selected < 0 || t.selected >= len(t.posts) {
		return nil
	}
	url := postURL(t.board, t.no, t.posts[t.selected].No)
	m.queueControl(OSC52Copy(url))
	m.setStatus("Copied URL", statusOK)
	return nil
}

// ---- Key handling ----------------------------------------------------------------

func (m *Model) refreshThread() tea.Cmd {
	t := &m.thread
	if t.loading || t.refreshing {
		return nil
	}
	if m.blockDuringCooldown() {
		return nil
	}
	refresh := t.loaded
	if refresh {
		t.refreshing = true
		// Pressing r retries thumbnails that failed earlier (failed loads are
		// never cached, so the pipeline refetches them from the network).
		m.resetFailedInline()
	} else {
		t.loading = true
	}
	m.setStatus("Refreshing thread No."+strconv.Itoa(t.no)+"…", statusInfo)
	return m.startLoading(m.loadThreadCmd(t.board, t.no, refresh))
}

func (m *Model) toggleThreadBookmark() tea.Cmd {
	t := &m.thread
	subject := t.subject
	if subject == "" && len(t.posts) > 0 {
		subject = t.posts[0].Sub
	}
	if m.lib.ToggleBookmark(t.board, t.no, subject) {
		m.setStatus(fmt.Sprintf("★ Bookmarked No.%d", t.no), statusOK)
	} else {
		m.setStatus(fmt.Sprintf("Removed bookmark from No.%d", t.no), statusInfo)
	}
	return m.persistLibrary()
}

// toggleSpoilers flips the spoiler reveal setting live and persists it.
func (m *Model) toggleSpoilers() tea.Cmd {
	m.cfg.RevealSpoilers = !m.cfg.RevealSpoilers
	if m.cfg.RevealSpoilers {
		m.setStatus("Spoilers revealed", statusInfo)
	} else {
		m.setStatus("Spoilers masked", statusInfo)
	}
	if m.thread.loaded {
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
	if m.catalog.loaded {
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	return m.persistConfig()
}

// updateThreadKey handles keys on the thread view.
func (m *Model) updateThreadKey(msg tea.KeyMsg) tea.Cmd {
	t := &m.thread
	k := m.keys
	switch {
	case key.Matches(msg, k.Down):
		m.moveThreadSelection(1)
	case key.Matches(msg, k.Up):
		m.moveThreadSelection(-1)
	case key.Matches(msg, k.Top):
		m.selectThreadTop()
	case key.Matches(msg, k.Bottom):
		m.selectThreadBottom()
	case key.Matches(msg, k.HalfPageDown):
		m.scrollThreadHalf(1)
	case key.Matches(msg, k.HalfPageUp):
		m.scrollThreadHalf(-1)
	case key.Matches(msg, k.Search):
		return m.startThreadSearch()
	case key.Matches(msg, k.NextMatch):
		return m.stepThreadSearch(1)
	case key.Matches(msg, k.PrevMatch):
		return m.stepThreadSearch(-1)
	case key.Matches(msg, k.Open):
		return m.openLinkSelectorOrJump()
	case key.Matches(msg, k.Backlinks):
		return m.openBacklinksOrJump()
	case key.Matches(msg, k.JumpBack):
		return m.jumpBack()
	case msg.String() == "esc" && (t.searchQuery != "" || len(t.searchMatches) > 0):
		m.clearThreadSearch()
		m.setStatus("", statusInfo)
		m.renderThread()
		m.scrollThreadToSelected(false)
	case key.Matches(msg, k.Back):
		return m.leaveThread()
	case key.Matches(msg, k.Yank):
		return m.yankSelectedPostURL()
	case key.Matches(msg, k.Bookmark):
		return m.toggleThreadBookmark()
	case key.Matches(msg, k.Refresh):
		return m.refreshThread()
	case key.Matches(msg, k.ToggleSpoilers):
		return m.toggleSpoilers()
	case key.Matches(msg, k.Image):
		return m.openImageForSelectedPost()
	case key.Matches(msg, k.InlineThumbs):
		return m.toggleInlineThumbnails()
	case key.Matches(msg, k.OpenExternal):
		return m.openSelectedPostExternally()
	}
	return nil
}

// clickThread selects the clicked post; clicking the already selected post
// opens its quotelinks.
func (m *Model) clickThread(row int) tea.Cmd {
	t := &m.thread
	if !t.loaded || len(t.posts) == 0 {
		return nil
	}
	line := row + t.vp.YOffset
	idx := m.postIndexAtLine(line)
	if idx < 0 || idx >= len(t.posts) {
		return nil
	}
	if idx == t.selected {
		return m.openLinkSelectorOrJump()
	}
	t.selected = idx
	m.markSelectedSeen()
	m.renderThread()
	m.scrollThreadToSelected(false)
	m.syncInlineErrorFooter()
	return nil
}
