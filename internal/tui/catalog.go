package tui

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/config"
	"chantty/internal/models"
)

const catalogItemLines = 4

// catalogState is the board catalog view: sortable, searchable, filterable
// thread list with bookmark and read indicators.
type catalogState struct {
	board           string
	threads         []models.CatalogThread // everything the server returned
	visible         []models.CatalogThread // after search, bookmark and local filters, sorted
	cursor          int
	query           string
	searching       bool
	input           textinput.Model
	sort            string
	bookmarksOnly   bool
	vp              viewport.Model
	loading         bool
	loaded          bool
	err             error
	hiddenByFilters int
}

// startCatalog switches to the catalog of board and kicks off a load.
func (m *Model) startCatalog(board string) tea.Cmd {
	board = strings.ToLower(strings.TrimSpace(board))
	m.view = viewCatalog

	c := &m.catalog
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
	c.loading = true
	c.loaded = false
	c.err = nil
	c.hiddenByFilters = 0
	c.vp.SetYOffset(0)

	// Tear down inline thumbnails (deleting Kitty placements) of the thread
	// we are leaving before resetting thread state for the new board.
	m.resetInlineState(true)

	// Reset thread state so stale thread responses cannot match.
	t := &m.thread
	t.board = board
	t.no = 0
	t.posts = nil
	t.loaded = false
	t.loading = false
	t.refreshing = false
	t.notFound = false
	t.err = nil
	t.selected = 0
	t.history = nil
	t.newPosts = make(map[int]bool)
	t.lineStarts = nil
	t.searching = false
	t.searchInput.SetValue("")
	t.searchInput.Blur()
	t.searchQuery = ""
	t.searchMatches = nil
	t.searchCur = 0
	m.invalidateWrapCache()

	m.setStatus("", statusInfo)
	m.renderCatalog()
	return m.startLoading(m.loadCatalogCmd(board))
}

// filterText returns the searchable/fallback text of a catalog OP.
func catalogOPText(th models.CatalogThread) string {
	return th.Parsed.Text(true)
}

func catalogMatches(th models.CatalogThread, q string) bool {
	hay := strings.ToLower(th.Sub + "\n" + catalogOPText(th) + "\n" + th.Name + "\n" + th.SemanticURL)
	if strings.Contains(hay, q) {
		return true
	}
	return strings.Contains(fmt.Sprintf("%d", th.No), q)
}

// rebuildCatalog recomputes the visible thread list from the loaded threads,
// applying local filters, bookmarks-only mode, the search query and sorting.
// Sticky threads always stay pinned at the top.
func (m *Model) rebuildCatalog() {
	c := &m.catalog
	prevNo := 0
	if c.cursor >= 0 && c.cursor < len(c.visible) {
		prevNo = c.visible[c.cursor].No
	}
	q := strings.ToLower(strings.TrimSpace(c.query))

	list := make([]models.CatalogThread, 0, len(c.threads))
	hiddenByFilters := 0
	for _, th := range c.threads {
		if c.bookmarksOnly && !m.lib.IsBookmarked(c.board, th.No) {
			continue
		}
		if _, hidden := m.lib.FilterReason(th.Sub, catalogOPText(th)); hidden {
			hiddenByFilters++
			continue
		}
		if q != "" && !catalogMatches(th, q) {
			continue
		}
		list = append(list, th)
	}

	// Sticky threads first; then the selected sort order. SliceStable with a
	// constant comparator keeps the server's bump order for SortBump.
	sort.SliceStable(list, func(i, j int) bool {
		a, b := list[i], list[j]
		if a.Sticky != b.Sticky {
			return a.Sticky
		}
		switch c.sort {
		case config.SortReplies:
			return a.Replies > b.Replies
		case config.SortImages:
			return a.Images > b.Images
		case config.SortNewest:
			return a.Time > b.Time
		default:
			return false
		}
	})

	c.visible = list
	c.hiddenByFilters = hiddenByFilters
	c.cursor = 0
	if prevNo != 0 {
		for i, th := range c.visible {
			if th.No == prevNo {
				c.cursor = i
				break
			}
		}
	}
	if c.cursor >= len(c.visible) {
		c.cursor = maxInt(0, len(c.visible)-1)
	}
}

func postTimeLabel(now string, unix int64) string {
	if now != "" {
		return now
	}
	if unix > 0 {
		return time.Unix(unix, 0).Format("01/02/06 15:04")
	}
	return "unknown time"
}

// renderCatalog rebuilds the catalog viewport content.
func (m *Model) renderCatalog() {
	if m.width <= 0 || m.bodyHeight <= 0 {
		return
	}
	c := &m.catalog
	c.vp.Width = m.width
	c.vp.Height = m.bodyHeight

	body := m.styles.Body
	sel := m.styles.selSt()
	lines := make([]string, 0, 2+len(c.visible)*catalogItemLines)

	// Header line 0: sort, counts, filters.
	info := []rowPart{
		{" Sort: " + c.sort, body.accent()},
		{fmt.Sprintf("  ·  %d thread%s", len(c.visible), plural(len(c.visible))), body.muted()},
	}
	if c.bookmarksOnly {
		info = append(info, rowPart{"  ·  ★ bookmarks only", body.bookmark().Bold(true)})
	}
	if c.hiddenByFilters > 0 {
		info = append(info, rowPart{fmt.Sprintf("  ·  %d hidden by local filters", c.hiddenByFilters), body.yellow()})
	}
	if n := len(m.lib.WordFilters) + len(m.lib.SubjectFilters); n > 0 {
		info = append(info, rowPart{fmt.Sprintf("  ·  %d local filter%s active", n, plural(n)), body.muted()})
	}
	if b := m.lookupBoard(c.board); b != nil && b.NSFW() {
		info = append(info, rowPart{"  ·  [NSFW]", body.redBold()})
	}
	lines = append(lines, renderRow(m.width, body.plain(), info...))

	// Header line 1: search input, active filter, or hint.
	switch {
	case c.searching:
		lines = append(lines, padTo(" "+c.input.View(), m.width, body.plain()))
	case c.query != "":
		lines = append(lines, renderRow(m.width, body.plain(),
			rowPart{fmt.Sprintf(" Filter: %q", c.query), body.accent()},
			rowPart{"  ·  Esc clears  ·  Enter keeps the filter", body.muted()},
		))
	default:
		lines = append(lines, renderRow(m.width, body.plain(),
			rowPart{" Press / to search  ·  Enter opens  ·  s sort  ·  B bookmarks only  ·  b bookmark  ·  r refresh", body.muted()},
		))
	}

	if len(c.visible) == 0 {
		lines = append(lines, body.spaces(m.width))
		switch {
		case c.loading && !c.loaded:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" " + m.spinner.View() + " Loading catalog…", body.muted()}))
		case c.err != nil && !c.loaded:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" Could not load /" + c.board + "/: " + userError(c.err), body.red()}))
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" Press r to retry  ·  Esc to go back to the board picker.", body.muted()}))
		case c.loaded && len(c.threads) == 0 && m.provider.IsDemo() && c.board != "g":
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" No threads on /" + c.board + "/ in demo mode.", body.bold()}))
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" Demo mode ships the /g/ catalog only. Press Esc to pick /g/, or run without --demo for live data.", body.muted()}))
		case c.loaded && len(c.threads) == 0:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" No threads on /" + c.board + "/ are cached right now.", body.muted()}))
		case c.bookmarksOnly && len(m.lib.Bookmarks) == 0:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" No bookmarks on /" + c.board + "/ yet.", body.bold()}, rowPart{"  Press B to show all threads, then b to bookmark one.", body.muted()}))
		case c.query != "":
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{fmt.Sprintf(" No threads match %q.", c.query), body.bold()}, rowPart{"  Press Esc to clear the filter.", body.muted()}))
		case c.hiddenByFilters > 0:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{fmt.Sprintf(" All %d thread(s) are hidden by local word/subject filters.", len(c.threads)), body.bold()}))
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" Clear them from the command palette (:) → \"Clear local filters\".", body.muted()}))
		default:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" No threads to show.", body.muted()}))
		}
	}

	for i, th := range c.visible {
		selected := i == c.cursor
		s := body
		bar := "  "
		if selected {
			s = sel
			bar = "▌ "
		}

		latest := th.LatestReplyNo()
		bookmarked := m.lib.IsBookmarked(c.board, th.No)
		unread := m.lib.HasUnread(c.board, th.No, latest)
		read := m.lib.IsRead(c.board, th.No, latest)

		// Line 0: indicators, badges, subject, right-aligned counts.
		left := []rowPart{{bar, s.accentBold()}}
		if bookmarked {
			left = append(left, rowPart{"★ ", s.bookmark().Bold(true)})
		}
		switch {
		case unread:
			left = append(left, rowPart{"● ", s.yellowBold()})
		case read:
			left = append(left, rowPart{"✓ ", s.green().Bold(true)})
		}
		if th.Sticky {
			left = append(left, rowPart{"[PINNED] ", s.accent2().Bold(true)})
		}
		if th.Closed {
			left = append(left, rowPart{"[LOCKED] ", s.yellowBold()})
		}
		if th.Archived {
			left = append(left, rowPart{"[ARCHIVED] ", s.redBold()})
		}
		if th.Sub != "" {
			left = append(left, rowPart{th.Sub, s.bold()})
		} else {
			left = append(left, rowPart{"(no subject)", s.italicMuted()})
		}
		right := []rowPart{{fmt.Sprintf("R:%d  I:%d ", th.Replies, th.Images), s.muted()}}
		line0 := renderRowLR(m.width, s.plain(), left, right)

		// Line 1: OP snippet (spoilers masked unless the user reveals them).
		snippet := th.Post.Snippet(maxInt(12, m.width-6), m.cfg.RevealSpoilers)
		snipStyle := s.muted()
		if snippet == "" {
			if th.Images > 0 {
				snippet = "(image only, no comment)"
			} else {
				snippet = "(no comment)"
			}
			snipStyle = s.italicMuted()
		} else if strings.HasPrefix(snippet, ">") {
			snipStyle = s.quote()
		}
		line1 := renderRow(m.width, s.plain(), rowPart{"  " + snippet, snipStyle})

		// Line 2: metadata.
		meta := fmt.Sprintf("  No.%d · %s · %d repl%s · %d image%s",
			th.No, postTimeLabel(th.Now, th.Time), th.Replies, plural(th.Replies), th.Images, plural(th.Images))
		line2 := renderRow(m.width, s.plain(), rowPart{meta, s.muted()})

		// Line 3: spacer.
		line3 := s.spaces(m.width)

		lines = append(lines, line0, line1, line2, line3)
	}

	c.vp.SetContent(strings.Join(lines, "\n"))
}

// scrollCatalogCursorIntoView keeps the selected thread's four lines fully
// visible in the viewport.
func (m *Model) scrollCatalogCursorIntoView() {
	c := &m.catalog
	if len(c.visible) == 0 {
		c.vp.SetYOffset(0)
		return
	}
	start := 2 + c.cursor*catalogItemLines
	end := start + catalogItemLines
	h := c.vp.Height
	top := c.vp.YOffset
	if start < top {
		top = start
	}
	if end > top+h {
		top = end - h
	}
	if maxTop := c.vp.TotalLineCount() - h; top > maxTop {
		top = maxTop
	}
	if top < 0 {
		top = 0
	}
	c.vp.SetYOffset(top)
}

func (m *Model) moveCatalogCursor(delta int) {
	c := &m.catalog
	if len(c.visible) == 0 {
		return
	}
	c.cursor = clampInt(c.cursor+delta, 0, len(c.visible)-1)
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
}

func (m *Model) selectedCatalogThread() (models.CatalogThread, bool) {
	c := &m.catalog
	if c.cursor < 0 || c.cursor >= len(c.visible) {
		return models.CatalogThread{}, false
	}
	return c.visible[c.cursor], true
}

func (m *Model) startCatalogSearch() tea.Cmd {
	c := &m.catalog
	c.searching = true
	c.input.SetValue(c.query)
	c.input.CursorEnd()
	cmd := c.input.Focus()
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	return cmd
}

func (m *Model) updateCatalogSearchKey(msg tea.KeyMsg) tea.Cmd {
	c := &m.catalog
	rebuild := func() {
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	switch msg.String() {
	case "esc":
		c.searching = false
		c.query = ""
		c.input.SetValue("")
		c.input.Blur()
		rebuild()
		return nil
	case "enter":
		c.searching = false
		c.query = strings.TrimSpace(c.input.Value())
		c.input.Blur()
		rebuild()
		return nil
	}
	var cmd tea.Cmd
	c.input, cmd = c.input.Update(msg)
	if q := c.input.Value(); q != c.query {
		c.query = q
		rebuild()
	}
	return cmd
}

// updateCatalogKey handles keys on the catalog view.
func (m *Model) updateCatalogKey(msg tea.KeyMsg) tea.Cmd {
	c := &m.catalog
	k := m.keys
	switch {
	case key.Matches(msg, k.Down):
		m.moveCatalogCursor(1)
	case key.Matches(msg, k.Up):
		m.moveCatalogCursor(-1)
	case key.Matches(msg, k.Top):
		c.cursor = 0
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	case key.Matches(msg, k.Bottom):
		c.cursor = maxInt(0, len(c.visible)-1)
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	case key.Matches(msg, k.HalfPageDown):
		m.moveCatalogCursor(maxInt(1, m.bodyHeight/(catalogItemLines*2)))
	case key.Matches(msg, k.HalfPageUp):
		m.moveCatalogCursor(-maxInt(1, m.bodyHeight/(catalogItemLines*2)))
	case key.Matches(msg, k.Search):
		return m.startCatalogSearch()
	case key.Matches(msg, k.Open):
		return m.openSelectedThread()
	case msg.String() == "esc" && c.query != "":
		c.query = ""
		c.input.SetValue("")
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	case key.Matches(msg, k.Back):
		return m.backToBoards()
	case key.Matches(msg, k.Sort):
		return m.cycleSort()
	case key.Matches(msg, k.BookmarksOnly):
		return m.toggleBookmarksOnly()
	case key.Matches(msg, k.Bookmark):
		return m.toggleCatalogBookmark()
	case key.Matches(msg, k.Refresh):
		return m.refreshCatalog()
	case key.Matches(msg, k.Image):
		if th, ok := m.selectedCatalogThread(); ok {
			return m.openImageForPost(c.board, th.Post)
		}
	case key.Matches(msg, k.OpenExternal):
		if th, ok := m.selectedCatalogThread(); ok {
			return m.openPostExternally(c.board, th.Post)
		}
	}
	return nil
}

// backToBoards returns to the board picker, loading boards if necessary.
func (m *Model) backToBoards() tea.Cmd {
	m.view = viewBoards
	m.setStatus("", statusInfo)
	m.renderBoards()
	m.scrollBoardCursorIntoView()
	if !m.boards.loaded && !m.boards.loading {
		m.boards.loading = true
		return m.startLoading(m.loadBoardsCmd())
	}
	return nil
}

func (m *Model) openSelectedThread() tea.Cmd {
	th, ok := m.selectedCatalogThread()
	if !ok {
		return nil
	}
	subject := th.Sub
	if subject == "" {
		subject = "No subject"
	}
	return m.startThread(m.catalog.board, th.No)
}

func (m *Model) cycleSort() tea.Cmd {
	c := &m.catalog
	next := config.SortBump
	for i, s := range config.Sorts {
		if s == c.sort {
			next = config.Sorts[(i+1)%len(config.Sorts)]
			break
		}
	}
	c.sort = next
	m.rebuildCatalog()
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	m.setStatus("Sort: "+next, statusInfo)
	return nil
}

func (m *Model) toggleBookmarksOnly() tea.Cmd {
	c := &m.catalog
	c.bookmarksOnly = !c.bookmarksOnly
	m.rebuildCatalog()
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	if c.bookmarksOnly {
		m.setStatus("Showing bookmarked threads only", statusInfo)
	} else {
		m.setStatus("Showing all threads", statusInfo)
	}
	return nil
}

func (m *Model) toggleCatalogBookmark() tea.Cmd {
	c := &m.catalog
	th, ok := m.selectedCatalogThread()
	if !ok {
		return nil
	}
	if m.lib.ToggleBookmark(c.board, th.No, th.Sub) {
		m.setStatus(fmt.Sprintf("★ Bookmarked No.%d", th.No), statusOK)
	} else {
		m.setStatus(fmt.Sprintf("Removed bookmark from No.%d", th.No), statusInfo)
	}
	m.rebuildCatalog()
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	return m.persistLibrary()
}

func (m *Model) refreshCatalog() tea.Cmd {
	c := &m.catalog
	if c.loading {
		return nil
	}
	if m.blockDuringCooldown() {
		return nil
	}
	c.loading = true
	m.setStatus("Refreshing /"+c.board+"/ catalog…", statusInfo)
	return m.startLoading(m.loadCatalogCmd(c.board))
}

// clickCatalog selects the clicked thread; clicking the already selected
// thread opens it.
func (m *Model) clickCatalog(row int) tea.Cmd {
	c := &m.catalog
	line := row + c.vp.YOffset
	if line < 2 {
		return nil
	}
	idx := (line - 2) / catalogItemLines
	if idx < 0 || idx >= len(c.visible) {
		return nil
	}
	if idx == c.cursor {
		return m.openSelectedThread()
	}
	c.cursor = idx
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	return nil
}
