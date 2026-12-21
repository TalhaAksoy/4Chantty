package tui

import (
	"fmt"
	"sort"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/models"
)

const boardItemLines = 2

// boardState is the board picker (searchable list of boards, favorites
// pinned on top, optional NSFW boards).
type boardState struct {
	all       []models.Board
	visible   []models.Board
	cursor    int
	query     string
	searching bool
	input     textinput.Model
	vp        viewport.Model
	loading   bool
	loaded    bool
	err       error
}

// rebuildBoards recomputes the visible board list from favorites, the NSFW
// setting and the search query, keeping the cursor on the same board when it
// is still visible.
func (m *Model) rebuildBoards() {
	b := &m.boards
	prevSlug := ""
	if b.cursor >= 0 && b.cursor < len(b.visible) {
		prevSlug = b.visible[b.cursor].Board
	}

	favOrder := make(map[string]int, len(m.lib.FavoriteBoards))
	for i, f := range m.lib.FavoriteBoards {
		favOrder[f] = i
	}
	q := strings.ToLower(strings.TrimSpace(b.query))

	var favs, rest []models.Board
	for _, board := range b.all {
		if board.NSFW() && !m.cfg.ShowNSFW {
			continue
		}
		if q != "" {
			hay := strings.ToLower(board.Board + " " + board.Title + " " + board.Description())
			if !strings.Contains(hay, q) {
				continue
			}
		}
		if _, ok := favOrder[board.Board]; ok {
			favs = append(favs, board)
		} else {
			rest = append(rest, board)
		}
	}
	// Favorites keep the order in which the user pinned them.
	sort.SliceStable(favs, func(i, j int) bool {
		return favOrder[favs[i].Board] < favOrder[favs[j].Board]
	})
	b.visible = append(favs, rest...)

	b.cursor = 0
	if prevSlug != "" {
		for i, board := range b.visible {
			if board.Board == prevSlug {
				b.cursor = i
				break
			}
		}
	}
	if b.cursor >= len(b.visible) {
		b.cursor = maxInt(0, len(b.visible)-1)
	}
	m.renderBoards()
	m.scrollBoardCursorIntoView()
}

// renderBoards rebuilds the board viewport content.
func (m *Model) renderBoards() {
	if m.width <= 0 || m.bodyHeight <= 0 {
		return
	}
	b := &m.boards
	b.vp.Width = m.width
	b.vp.Height = m.bodyHeight

	body := m.styles.Body
	sel := m.styles.selSt()
	lines := make([]string, 0, 2+len(b.visible)*boardItemLines)

	// Header line 0: counts and NSFW state.
	nsfwState := "hidden (press n to show)"
	if m.cfg.ShowNSFW {
		nsfwState = "shown (press n to hide)"
	}
	info := fmt.Sprintf("%d boards · %d favorites · NSFW boards %s", len(b.visible), len(m.lib.FavoriteBoards), nsfwState)
	if b.query != "" {
		info = fmt.Sprintf("%d match%s · %s", len(b.visible), plural(len(b.visible)), info)
	}
	lines = append(lines, renderRow(m.width, body.plain(), rowPart{" " + info, body.muted()}))

	// Header line 1: search input, active filter, or hint.
	switch {
	case b.searching:
		lines = append(lines, padTo(" "+b.input.View(), m.width, body.plain()))
	case b.query != "":
		lines = append(lines, renderRow(m.width, body.plain(),
			rowPart{fmt.Sprintf(" Filter: %q", b.query), body.accent()},
			rowPart{"  ·  Esc clears  ·  Enter keeps the filter", body.muted()},
		))
	default:
		lines = append(lines, renderRow(m.width, body.plain(),
			rowPart{" Press / to filter  ·  f pins favorites  ·  Enter opens  ·  n toggles NSFW boards", body.muted()},
		))
	}

	if len(b.visible) == 0 {
		lines = append(lines, body.spaces(m.width))
		switch {
		case b.loading:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" " + m.spinner.View() + " Loading boards…", body.muted()}))
		case b.err != nil:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" Could not load boards: " + userError(b.err), body.red()}))
		case b.query != "":
			lines = append(lines, renderRow(m.width, body.plain(),
				rowPart{fmt.Sprintf(" No boards match %q.", b.query), body.bold()},
				rowPart{"  Press Esc to clear the filter.", body.muted()},
			))
		default:
			lines = append(lines, renderRow(m.width, body.plain(), rowPart{" No boards to show.", body.muted()}))
		}
	}

	for i, board := range b.visible {
		selected := i == b.cursor
		s := body
		bar := "  "
		if selected {
			s = sel
			bar = "▌ "
		}
		star := "  "
		if m.lib.IsFavorite(board.Board) {
			star = "★ "
		}
		left := []rowPart{
			{bar, s.accentBold()},
			{star, s.bookmark().Bold(true)},
			{"/" + board.Board + "/", s.accentBold()},
			{" — " + board.Title, s.bold()},
		}
		if board.NSFW() {
			left = append(left, rowPart{"  [NSFW]", s.redBold()})
		}
		line1 := renderRow(m.width, s.plain(), left...)
		line2 := renderRow(m.width, s.plain(), rowPart{"    " + board.Description(), s.muted()})
		lines = append(lines, line1, line2)
	}

	b.vp.SetContent(strings.Join(lines, "\n"))
}

// scrollBoardCursorIntoView adjusts the viewport offset so the selected
// board's two lines are fully visible.
func (m *Model) scrollBoardCursorIntoView() {
	b := &m.boards
	if len(b.visible) == 0 {
		b.vp.SetYOffset(0)
		return
	}
	start := 2 + b.cursor*boardItemLines
	end := start + boardItemLines // exclusive
	h := b.vp.Height
	top := b.vp.YOffset
	if start < top {
		top = start
	}
	if end > top+h {
		top = end - h
	}
	if maxTop := b.vp.TotalLineCount() - h; top > maxTop {
		top = maxTop
	}
	if top < 0 {
		top = 0
	}
	b.vp.SetYOffset(top)
}

func (m *Model) moveBoardCursor(delta int) {
	b := &m.boards
	if len(b.visible) == 0 {
		return
	}
	b.cursor = clampInt(b.cursor+delta, 0, len(b.visible)-1)
	m.renderBoards()
	m.scrollBoardCursorIntoView()
}

func (m *Model) startBoardSearch() tea.Cmd {
	b := &m.boards
	b.searching = true
	b.input.SetValue(b.query)
	b.input.CursorEnd()
	cmd := b.input.Focus()
	m.renderBoards()
	m.scrollBoardCursorIntoView()
	return cmd
}

// updateBoardsSearchKey handles keys while the board filter box is focused.
func (m *Model) updateBoardsSearchKey(msg tea.KeyMsg) tea.Cmd {
	b := &m.boards
	switch msg.String() {
	case "esc":
		b.searching = false
		b.query = ""
		b.input.SetValue("")
		b.input.Blur()
		m.rebuildBoards()
		return nil
	case "enter":
		b.searching = false
		b.query = strings.TrimSpace(b.input.Value())
		b.input.Blur()
		m.rebuildBoards()
		return nil
	}
	var cmd tea.Cmd
	b.input, cmd = b.input.Update(msg)
	if q := b.input.Value(); q != b.query {
		b.query = q
		m.rebuildBoards()
	}
	return cmd
}

// updateBoardsKey handles keys on the board picker (no overlay, no search).
func (m *Model) updateBoardsKey(msg tea.KeyMsg) tea.Cmd {
	b := &m.boards
	k := m.keys
	switch {
	case key.Matches(msg, k.Down):
		m.moveBoardCursor(1)
	case key.Matches(msg, k.Up):
		m.moveBoardCursor(-1)
	case key.Matches(msg, k.Top):
		b.cursor = 0
		m.renderBoards()
		m.scrollBoardCursorIntoView()
	case key.Matches(msg, k.Bottom):
		b.cursor = maxInt(0, len(b.visible)-1)
		m.renderBoards()
		m.scrollBoardCursorIntoView()
	case key.Matches(msg, k.HalfPageDown):
		m.moveBoardCursor(maxInt(1, m.bodyHeight/(boardItemLines*2)))
	case key.Matches(msg, k.HalfPageUp):
		m.moveBoardCursor(-maxInt(1, m.bodyHeight/(boardItemLines*2)))
	case key.Matches(msg, k.Search):
		return m.startBoardSearch()
	case key.Matches(msg, k.Open):
		return m.openSelectedBoard()
	case key.Matches(msg, k.Favorite):
		return m.toggleFavoriteBoard()
	case key.Matches(msg, k.ToggleNSFW):
		return m.toggleNSFW()
	case msg.String() == "esc" && b.query != "":
		b.query = ""
		b.input.SetValue("")
		m.rebuildBoards()
	}
	return nil
}

// toggleNSFW flips NSFW board visibility, persists it and rebuilds the list.
func (m *Model) toggleNSFW() tea.Cmd {
	m.cfg.ShowNSFW = !m.cfg.ShowNSFW
	m.rebuildBoards()
	if m.cfg.ShowNSFW {
		m.setStatus("NSFW boards are now visible in the picker", statusInfo)
	} else {
		m.setStatus("NSFW boards hidden", statusInfo)
	}
	return m.persistConfig()
}

func (m *Model) toggleFavoriteBoard() tea.Cmd {
	b := &m.boards
	if len(b.visible) == 0 {
		return nil
	}
	board := b.visible[b.cursor].Board
	if m.lib.ToggleFavorite(board) {
		m.setStatus("★ /"+board+"/ pinned to favorites", statusOK)
	} else {
		m.setStatus("Removed /"+board+"/ from favorites", statusInfo)
	}
	m.rebuildBoards()
	m.scrollBoardCursorIntoView()
	return m.persistLibrary()
}

func (m *Model) openSelectedBoard() tea.Cmd {
	b := &m.boards
	if len(b.visible) == 0 {
		return nil
	}
	board := b.visible[b.cursor]
	if board.NSFW() && !m.cfg.ShowNSFW {
		m.setStatus("NSFW boards are hidden — press n to show them", statusInfo)
		return nil
	}
	return m.startCatalog(board.Board)
}

// clickBoards selects the clicked board; clicking the already selected board
// opens it.
func (m *Model) clickBoards(row int) tea.Cmd {
	b := &m.boards
	line := row + b.vp.YOffset
	if line < 2 {
		return nil
	}
	idx := (line - 2) / boardItemLines
	if idx < 0 || idx >= len(b.visible) {
		return nil
	}
	if idx == b.cursor {
		return m.openSelectedBoard()
	}
	b.cursor = idx
	m.renderBoards()
	m.scrollBoardCursorIntoView()
	return nil
}
