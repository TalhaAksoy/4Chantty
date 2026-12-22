package tui

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/charmbracelet/bubbles/key"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"chantty/internal/config"
	"chantty/internal/media"
	"chantty/internal/models"
	"chantty/internal/theme"
)

// ---- Shared overlay types -----------------------------------------------------

type paletteItem struct {
	Title    string
	Keywords string
	Hint     string
	Run      func(m *Model) tea.Cmd
}

type linkItem struct {
	Kind         linkKind
	Ref          models.QuoteRef
	TargetIdx    int // index in thread.posts, -1 when absent
	CrossBoard   bool
	Snippet      string
	ExternalURL  string
	ExternalText string
}

type imageState int

const (
	imgStateLoading imageState = iota
	imgStateRendering
	imgStateReady
	imgStateFailed
)

type imageOverlay struct {
	postNo    int
	caption   string
	fullURL   string
	thumbURL  string
	isVideo   bool
	showThumb bool
	activeURL string
	state     imageState
	errText   string
	data      *media.Image
	content   string
	protocol  media.Protocol
	raw       bool // content is a raw graphics escape (iTerm2/sixel)
	seq       int
	cols      int
	rows      int
	kittyID   int  // explicit image ID used for Kitty placeholders
	kittyUsed bool // a Kitty placement for kittyID may currently exist
}

type boxRow struct {
	content string
	raw     bool
}

// ---- Opening & closing ---------------------------------------------------------

func (m *Model) closeOverlay() {
	// Drop image overlay state first so Kitty delete / ClearScreen cleanup is
	// queued for the frame that reveals the underlying view.
	m.closeImageOverlay()
	m.overlay = overlayNone
	m.paletteInput.Blur()
	m.settingsInput.Blur()
	m.promptInput.Blur()
	m.settingsEditing = false
	m.promptKind = promptNone
	m.promptReturn = overlayNone
	m.paletteItems = nil
}

func (m *Model) openHelp() tea.Cmd {
	m.overlay = overlayHelp
	m.helpTab = helpTabCurrent
	m.renderHelp()
	m.helpVP.GotoTop()
	return nil
}

func (m *Model) openPalette() tea.Cmd {
	m.overlay = overlayPalette
	m.paletteInput.SetValue("")
	m.paletteInput.CursorEnd()
	m.paletteCur = 0
	m.rebuildPalette()
	return m.paletteInput.Focus()
}

func (m *Model) openSettings() tea.Cmd {
	m.overlay = overlaySettings
	m.settingsCursor = 0
	m.settingsEditing = false
	m.settingsInput.Blur()
	return nil
}

func (m *Model) openBookmarks() tea.Cmd {
	m.overlay = overlayBookmarks
	m.bookmarkCursor = 0
	return nil
}

func (m *Model) openPrompt(kind promptKind, title, hint, placeholder string) tea.Cmd {
	// Remember where the prompt was opened from (filters overlay reopens
	// after submit/cancel; prompts from the palette return to the base view).
	m.promptReturn = overlayNone
	if m.overlay == overlayFilters {
		m.promptReturn = overlayFilters
	}
	m.overlay = overlayPrompt
	m.promptKind = kind
	m.promptTitle = title
	m.promptHint = hint
	m.promptInput.Placeholder = placeholder
	m.promptInput.SetValue("")
	m.promptInput.CursorEnd()
	m.styleInput(&m.promptInput, m.styles.Surface)
	return m.promptInput.Focus()
}

// handleOverlayKey routes keys to the active overlay. Ctrl+C is already
// handled globally before this is called.
func (m *Model) handleOverlayKey(msg tea.KeyMsg) tea.Cmd {
	switch m.overlay {
	case overlayHelp:
		return m.helpKey(msg)
	case overlayPalette:
		return m.paletteKey(msg)
	case overlaySettings:
		return m.settingsKey(msg)
	case overlayLinkPicker:
		return m.linkKey(msg)
	case overlayImage:
		return m.imageKey(msg)
	case overlayPrompt:
		return m.promptKey(msg)
	case overlayBookmarks:
		return m.bookmarksKey(msg)
	case overlayFilters:
		return m.filtersKey(msg)
	}
	return nil
}

// ---- Rendering helpers ------------------------------------------------------------

// overlayBox renders a rounded, surface-colored box of total width boxWidth.
// lines are content rows (already styled or plain, each expected to fit
// innerW = boxWidth-4). Rows listed in rawIdx are emitted verbatim without
// borders, padding or styling (used for terminal graphics protocols).
func (m *Model) overlayBox(title string, lines []string, hints string, boxWidth int, rawIdx map[int]bool, borderColor string) string {
	surface := m.styles.Surface
	innerW := maxInt(10, boxWidth-4)
	var rows []boxRow
	titleLine := renderRow(innerW, surface.plain(), rowPart{title, surface.accentBold()})
	rows = append(rows, boxRow{surface.spaces(1) + titleLine + surface.spaces(1), false})
	rows = append(rows, boxRow{surface.spaces(innerW + 2), false})
	for i, ln := range lines {
		if rawIdx[i] {
			rows = append(rows, boxRow{ln, true})
			continue
		}
		ln = fitBoxLine(ln, innerW)
		rows = append(rows, boxRow{surface.spaces(1) + padTo(ln, innerW, surface.plain()) + surface.spaces(1), false})
	}
	if hints != "" {
		rows = append(rows, boxRow{surface.spaces(innerW + 2), false})
		hl := renderRow(innerW, surface.plain(), rowPart{hints, surface.muted()})
		rows = append(rows, boxRow{surface.spaces(1) + hl + surface.spaces(1), false})
	}

	border := lipgloss.NewStyle()
	if !m.styles.T.Mono {
		border = border.Foreground(lipgloss.Color(borderColor)).Background(lipgloss.Color(m.styles.T.Surface))
	}
	top := border.Render("╭" + strings.Repeat("─", boxWidth-2) + "╮")
	bottom := border.Render("╰" + strings.Repeat("─", boxWidth-2) + "╯")
	side := border.Render("│")
	var sb strings.Builder
	sb.WriteString(top)
	for _, r := range rows {
		sb.WriteByte('\n')
		if r.raw {
			sb.WriteString(r.content)
		} else {
			sb.WriteString(side)
			sb.WriteString(r.content)
			sb.WriteString(side)
		}
	}
	sb.WriteByte('\n')
	sb.WriteString(bottom)
	return sb.String()
}

// fitBoxLine guarantees a line does not exceed innerW cells. Layout code
// builds lines to fit already, so the plain truncation fallback is only a
// last-resort safety net.
func fitBoxLine(ln string, innerW int) string {
	if lipgloss.Width(ln) <= innerW {
		return ln
	}
	return truncate(stripANSI(ln), innerW)
}

// centerBox centers a rendered box in the body area, painting the leftover
// space with the theme background.
func (m *Model) centerBox(box string) string {
	opts := []lipgloss.WhitespaceOption{lipgloss.WithWhitespaceChars(" ")}
	if !m.styles.T.Mono {
		opts = append(opts, lipgloss.WithWhitespaceBackground(lipgloss.Color(m.styles.T.BG)))
	}
	return lipgloss.Place(m.width, m.bodyHeight, lipgloss.Center, lipgloss.Center, box, opts...)
}

// renderOverlay renders the active overlay into a body-sized block.
func (m *Model) renderOverlay() string {
	var box string
	switch m.overlay {
	case overlayHelp:
		box = m.viewHelpOverlay()
	case overlayPalette:
		box = m.viewPaletteOverlay()
	case overlaySettings:
		box = m.viewSettingsOverlay()
	case overlayLinkPicker:
		box = m.viewLinkOverlay()
	case overlayImage:
		box = m.viewImageOverlay()
	case overlayFilters:
		box = m.viewFiltersOverlay()
	case overlayPrompt:
		box = m.viewPromptOverlay()
	case overlayBookmarks:
		box = m.viewBookmarksOverlay()
	default:
		return m.fitBody("")
	}
	return m.fitBody(m.centerBox(box))
}

// ---- Help overlay ------------------------------------------------------------------

// helpKeyColumnWidth is the fixed key column (right-aligned) in help rows.
const (
	helpKeyColumnWidth   = 12
	helpColumnGap        = 4
	helpTwoColumnMinBoxW = 72
)

type helpGroup struct {
	Title    string
	Bindings []key.Binding
}

// helpCurrentViewTitle names the section matching the active top-level view.
func (m *Model) helpCurrentViewTitle() string {
	switch m.view {
	case viewBoards:
		return "Board picker"
	case viewCatalog:
		return "Catalog"
	case viewThread:
		return "Thread"
	}
	return "Board picker"
}

// helpGroups is the full help catalogue generated from the live key map.
// Shared keys live once in Global; view sections only list view-specific keys.
func (m *Model) helpGroups() []helpGroup {
	k := m.keys
	display := func(helpKey, desc string) key.Binding {
		// Display-only binding (never matched against input).
		return newBinding(helpKey, desc, "display-only")
	}
	return []helpGroup{
		{"Global", []key.Binding{
			display("j/k", "move / scroll"),
			display("g/G", "jump to top / bottom"),
			display("ctrl+d/u", "half page down / up"),
			k.Search, k.Refresh, k.Back, k.Help, k.Palette, k.Settings, k.Bookmarks, k.Quit,
		}},
		{"Board picker", []key.Binding{k.Open, k.Favorite, k.ToggleNSFW}},
		{"Catalog", []key.Binding{k.Open, k.Sort, k.BookmarksOnly, k.Bookmark, k.Image, k.OpenInBrowser}},
		{"Thread", []key.Binding{
			k.Open, k.Backlinks, k.JumpBack, k.NextMatch, k.PrevMatch, k.Bookmark,
			k.ToggleSpoilers, k.Image, k.InlineThumbs, k.OpenInBrowser, k.Yank,
		}},
		{"In-thread search", []key.Binding{
			display("type", "filter matches live"),
			display("enter", "keep search, return to reading"),
		}},
		{"Link picker", []key.Binding{
			display("1-9/enter", "activate selected item"),
			display("[Quote]", "jump to quoted post (u back)"),
			display("[Reply]", "jump to reply post"),
			display("[Link]", "open external URL in browser"),
		}},
		{"Image viewer", []key.Binding{
			display("t", "toggle thumbnail / full image"),
			k.OpenExternal, k.Yank,
		}},
		{"Filters", []key.Binding{
			display("enter", "add / toggle / clear"),
			display("x / d / del", "remove selected filter"),
		}},
		{"Settings & prompts", []key.Binding{
			display("h/l ←/→", "change value"),
			display("enter", "cycle / edit / submit"),
			display("space", "cycle / toggle"),
		}},
		{"Bookmarks overlay", []key.Binding{
			display("enter", "open thread"),
			display("x / d / del", "remove bookmark"),
		}},
		{"Mouse", []key.Binding{
			display("wheel", "scroll lists and threads"),
			display("click", "select / activate row"),
		}},
	}
}

// helpVisibleGroups returns the groups for the active help tab. The current
// view is always first and subtly highlighted; shared keys appear once in
// Global per tab.
func (m *Model) helpVisibleGroups() []helpGroup {
	all := m.helpGroups()
	if len(all) == 0 {
		return nil
	}
	global := all[0]
	rest := all[1:]
	curTitle := m.helpCurrentViewTitle()
	curIdx := -1
	for i, g := range rest {
		if g.Title == curTitle {
			curIdx = i
			break
		}
	}
	out := make([]helpGroup, 0, len(all))
	if curIdx >= 0 {
		cur := rest[curIdx]
		cur.Title = "Current view · " + cur.Title
		out = append(out, cur)
	}
	if m.helpTab == helpTabCurrent {
		return append(out, global)
	}
	out = append(out, global)
	if m.helpTab == helpTabNavigation {
		for i, g := range rest {
			if i == curIdx {
				continue
			}
			if g.Title == "Board picker" || g.Title == "Catalog" || g.Title == "Thread" || g.Title == "In-thread search" {
				out = append(out, g)
			}
		}
		return out
	}
	// All tab: every remaining group in stable order.
	for i, g := range rest {
		if i == curIdx {
			continue
		}
		out = append(out, g)
	}
	return out
}

// renderHelpBinding renders one fixed-width, right-aligned key cell with its
// muted description.
func (m *Model) renderHelpBinding(b key.Binding, width int) string {
	surface := m.styles.Surface
	hk := truncate(b.Help().Key, helpKeyColumnWidth)
	desc := b.Help().Desc
	pad := maxInt(0, helpKeyColumnWidth-runewidth.StringWidth(hk))
	keyText := strings.Repeat(" ", pad) + hk
	return renderRow(width, surface.plain(),
		rowPart{keyText, surface.accentBold()},
		rowPart{"  " + desc, surface.muted()},
	)
}

// renderHelpGroup renders one group with a subtle accent title (no heavy
// full-width bar) and breathing room handled by the caller.
func (m *Model) renderHelpGroup(g helpGroup, width int, highlight bool) []string {
	surface := m.styles.Surface
	title := g.Title
	titleStyle := surface.accentBold()
	if highlight {
		title = "▸ " + title
		titleStyle = surface.accentBold().Underline(true)
	}
	lines := []string{renderRow(width, surface.plain(), rowPart{title, titleStyle})}
	for _, b := range g.Bindings {
		lines = append(lines, m.renderHelpBinding(b, width))
	}
	return lines
}

func joinHelpBlocks(blocks [][]string, width int, surface st) []string {
	var out []string
	for i, b := range blocks {
		if i > 0 {
			out = append(out, surface.spaces(width))
		}
		out = append(out, b...)
	}
	return out
}

func joinHelpColumns(left, right []string, colW, gap, innerW int, surface st) []string {
	h := maxInt(len(left), len(right))
	blank := surface.spaces(colW)
	for len(left) < h {
		left = append(left, blank)
	}
	for len(right) < h {
		right = append(right, blank)
	}
	gapLine := surface.spaces(gap)
	gapLines := make([]string, h)
	for i := range gapLines {
		gapLines[i] = gapLine
	}
	joined := lipgloss.JoinHorizontal(lipgloss.Top,
		strings.Join(left, "\n"),
		strings.Join(gapLines, "\n"),
		strings.Join(right, "\n"),
	)
	lines := strings.Split(joined, "\n")
	for i := range lines {
		lines[i] = padTo(lines[i], innerW, surface.plain())
	}
	return lines
}

// helpContentLines lays out the visible help groups in one or two balanced
// columns (two columns when the overlay box is at least 72 cols wide).
func (m *Model) helpContentLines() []string {
	boxW := overlayBoxWidth(m.width, 104)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	groups := m.helpVisibleGroups()
	if len(groups) == 0 {
		return []string{surface.spaces(innerW)}
	}
	singleColumn := func(width int) []string {
		blocks := make([][]string, len(groups))
		for i, g := range groups {
			blocks[i] = m.renderHelpGroup(g, width, i == 0)
		}
		return joinHelpBlocks(blocks, width, surface)
	}
	if boxW < helpTwoColumnMinBoxW || len(groups) < 2 {
		return singleColumn(innerW)
	}
	colW := (innerW - helpColumnGap) / 2
	if colW < 20 {
		return singleColumn(innerW)
	}
	blocks := make([][]string, len(groups))
	heights := make([]int, len(groups))
	for i, g := range groups {
		blocks[i] = m.renderHelpGroup(g, colW, i == 0)
		heights[i] = len(blocks[i])
	}
	// Choose a contiguous split minimizing the taller column, preserving
	// reading order within each column.
	colHeight := func(from, to int) int {
		h := 0
		for i := from; i < to; i++ {
			if i > from {
				h++ // blank separator line between groups
			}
			h += heights[i]
		}
		return h
	}
	bestSplit := 1
	bestMax := -1
	for split := 1; split < len(groups); split++ {
		hL := colHeight(0, split)
		hR := colHeight(split, len(groups))
		mx := maxInt(hL, hR)
		if bestMax < 0 || mx < bestMax {
			bestMax = mx
			bestSplit = split
		}
	}
	left := joinHelpBlocks(blocks[:bestSplit], colW, surface)
	right := joinHelpBlocks(blocks[bestSplit:], colW, surface)
	return joinHelpColumns(left, right, colW, helpColumnGap, innerW, surface)
}

func (m *Model) renderHelp() {
	boxW := overlayBoxWidth(m.width, 104)
	innerW := maxInt(10, boxW-4)
	lines := m.helpContentLines()
	vpH := clampInt(m.bodyHeight-8, 1, 40)
	m.helpVP.Width = innerW
	m.helpVP.Height = vpH
	m.helpVP.SetContent(strings.Join(lines, "\n"))
}

func (m *Model) setHelpTab(tab int) {
	if tab < helpTabCurrent || tab > helpTabAll {
		return
	}
	m.helpTab = tab
	m.renderHelp()
	m.helpVP.GotoTop()
}

func (m *Model) helpKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q", "?":
		m.closeOverlay()
		return nil
	case "tab":
		m.setHelpTab((m.helpTab + 1) % 3)
	case "shift+tab":
		m.setHelpTab((m.helpTab + 2) % 3)
	case "1":
		m.setHelpTab(helpTabCurrent)
	case "2":
		m.setHelpTab(helpTabNavigation)
	case "3":
		m.setHelpTab(helpTabAll)
	case "j", "down":
		m.helpVP.ScrollDown(1)
	case "k", "up":
		m.helpVP.ScrollUp(1)
	case "g", "home":
		m.helpVP.GotoTop()
	case "G", "end":
		m.helpVP.GotoBottom()
	case "ctrl+d", "pgdown":
		m.helpVP.HalfPageDown()
	case "ctrl+u", "pgup":
		m.helpVP.HalfPageUp()
	case " ":
		m.helpVP.PageDown()
	}
	return nil
}

func (m *Model) renderHelpTabs(innerW int) string {
	surface := m.styles.Surface
	tabs := []string{"Current", "Navigation", "All"}
	parts := []rowPart{{" ", surface.muted()}}
	for i, label := range tabs {
		if i > 0 {
			parts = append(parts, rowPart{"   ", surface.muted()})
		}
		txt := fmt.Sprintf("%d %s", i+1, label)
		if i == m.helpTab {
			parts = append(parts, rowPart{"▸ " + txt, surface.accentBold().Underline(true)})
		} else {
			parts = append(parts, rowPart{txt, surface.muted()})
		}
	}
	return renderRow(innerW, surface.plain(), parts...)
}

func (m *Model) viewHelpOverlay() string {
	boxW := overlayBoxWidth(m.width, 104)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	lines := []string{
		m.renderHelpTabs(innerW),
		surface.spaces(innerW),
	}
	lines = append(lines, strings.Split(m.helpVP.View(), "\n")...)
	return m.overlayBox("Help · keybindings", lines, "Tab view · j/k scroll · Esc close", boxW, nil, m.styles.T.BorderFocus)
}

func overlayBoxWidth(termWidth, maxW int) int {
	w := termWidth - 6
	if w > maxW {
		w = maxW
	}
	if w < 30 {
		w = maxInt(20, termWidth-2)
	}
	return w
}

func overlayInnerWidth(termWidth, maxW int) int {
	return maxInt(10, overlayBoxWidth(termWidth, maxW)-4)
}

// ---- Command palette ---------------------------------------------------------------

func (m *Model) currentBoard() string {
	if m.catalog.board != "" {
		return m.catalog.board
	}
	return m.thread.board
}

func (m *Model) setTheme(name string) tea.Cmd {
	if !theme.Exists(name) {
		return nil
	}
	m.cfg.Theme = name
	m.applyConfig()
	m.setStatus("Theme: "+name, statusOK)
	return m.persistConfig()
}

// applyConfig re-derives styles and re-renders any cached view content after
// a settings change.
func (m *Model) applyConfig() {
	m.applyTheme()
	if len(m.boards.all) > 0 {
		m.rebuildBoards()
	}
	if m.catalog.board != "" {
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	if m.thread.loaded {
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
}

func (m *Model) setShowNSFW(v bool) tea.Cmd {
	if m.cfg.ShowNSFW == v {
		return nil
	}
	m.cfg.ShowNSFW = v
	m.applyConfig()
	if !v && m.view != viewBoards && m.isHiddenNSFWBoard(m.currentBoard()) {
		// Leaving an NSFW board as soon as it is hidden.
		board := m.currentBoard()
		m.catalog.board = ""
		m.catalog.loading = false
		m.catalog.threads = nil
		m.catalog.visible = nil
		m.thread.loading = false
		m.thread.refreshing = false
		m.thread.loaded = false
		m.thread.posts = nil
		m.view = viewBoards
		m.syncLoading()
		m.rebuildBoards()
		m.setStatus("NSFW boards hidden — left /"+board+"/", statusInfo)
	} else if v {
		m.setStatus("NSFW boards are now visible", statusInfo)
	} else {
		m.setStatus("NSFW boards hidden", statusInfo)
	}
	return m.persistConfig()
}

func (m *Model) setRevealSpoilers(v bool) tea.Cmd {
	if m.cfg.RevealSpoilers == v {
		return nil
	}
	m.cfg.RevealSpoilers = v
	m.applyConfig()
	if v {
		m.setStatus("Spoilers revealed", statusInfo)
	} else {
		m.setStatus("Spoilers masked", statusInfo)
	}
	return m.persistConfig()
}

// setFilterReplies toggles whether local word/subject filters collapse
// matching replies inside thread views (the catalog always filters).
func (m *Model) setFilterReplies(v bool) tea.Cmd {
	if m.cfg.FilterReplies == v {
		return nil
	}
	m.cfg.FilterReplies = v
	if m.thread.loaded {
		m.recomputeThreadSearch()
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
	if v {
		m.setStatus("Local filters now collapse matching replies in threads", statusInfo)
	} else {
		m.setStatus("Filtered replies are shown in threads", statusInfo)
	}
	return m.persistConfig()
}

// setPreferThumbnails toggles thumbnail-first image loading in live mode.
func (m *Model) setPreferThumbnails(v bool) tea.Cmd {
	if m.cfg.Media.PreferThumbnail == v {
		return nil
	}
	m.cfg.Media.PreferThumbnail = v
	if v {
		m.setStatus("Prefer thumbnails: on (images open the fast s.jpg first)", statusOK)
	} else {
		m.setStatus("Prefer thumbnails: off (images open full resolution)", statusOK)
	}
	return m.persistConfig()
}

// setInlineThumbnails enables/disables inline thread thumbnails. The
// signature change is picked up by afterUpdateInline, which deletes active
// Kitty placements and re-renders the thread.
func (m *Model) setInlineThumbnails(v bool) tea.Cmd {
	if m.cfg.Media.InlineThumbnails == v {
		return nil
	}
	m.cfg.Media.InlineThumbnails = v
	if v {
		m.setStatus("Inline thumbnails: on", statusOK)
	} else {
		m.setStatus("Inline thumbnails: off", statusOK)
	}
	return m.persistConfig()
}

// toggleInlineThumbnails is the Thread View I keybinding.
func (m *Model) toggleInlineThumbnails() tea.Cmd {
	return m.setInlineThumbnails(!m.cfg.Media.InlineThumbnails)
}

// setInlineThumbRows sets the reserved inline box height (clamped 4..12).
func (m *Model) setInlineThumbRows(n int) tea.Cmd {
	n = clampInt(n, config.MinInlineThumbRows, config.MaxInlineThumbRows)
	if m.cfg.Media.InlineThumbRows == n {
		return nil
	}
	m.cfg.Media.InlineThumbRows = n
	m.setStatus(fmt.Sprintf("Inline thumbnail rows: %d (%d cols)", n, n*3), statusOK)
	return m.persistConfig()
}

// cycleInlineThumbRows steps the reserved box height with wrap-around.
func (m *Model) cycleInlineThumbRows(dir int) tea.Cmd {
	n := m.cfg.Media.InlineThumbRows + dir
	if n > config.MaxInlineThumbRows {
		n = config.MinInlineThumbRows
	}
	if n < config.MinInlineThumbRows {
		n = config.MaxInlineThumbRows
	}
	return m.setInlineThumbRows(n)
}

func onOff(v bool) string {
	if v {
		return "on"
	}
	return "off"
}

func (m *Model) setImageProtocol(p string) tea.Cmd {
	if !config.ValidProtocol(p) {
		return nil
	}
	m.cfg.ImageProtocol = p
	detected := m.media.Protocol(p)
	if p == config.ProtocolAuto {
		m.setStatus("Image protocol: auto ("+string(detected)+")", statusOK)
	} else {
		m.setStatus("Image protocol: "+p, statusOK)
	}
	return m.persistConfig()
}

func (m *Model) setDefaultSort(sortMode string) tea.Cmd {
	if !config.ValidSort(sortMode) {
		return nil
	}
	m.cfg.DefaultSort = sortMode
	if m.catalog.board != "" {
		m.catalog.sort = sortMode
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	m.setStatus("Default sort: "+sortMode, statusOK)
	return m.persistConfig()
}

// paletteItemsAll builds the full command list for the current context.
func (m *Model) paletteItemsAll() []paletteItem {
	items := []paletteItem{
		{
			Title: "Switch board", Keywords: "boards picker catalog go",
			Hint: "open the board picker",
			Run: func(m *Model) tea.Cmd {
				m.view = viewBoards
				m.renderBoards()
				m.scrollBoardCursorIntoView()
				if !m.boards.loaded && !m.boards.loading {
					m.boards.loading = true
					return m.startLoading(m.loadBoardsCmd())
				}
				return nil
			},
		},
		{
			Title: "Refresh", Keywords: "reload update fetch",
			Hint: "reload the current view",
			Run: func(m *Model) tea.Cmd {
				switch m.view {
				case viewThread:
					return m.refreshThread()
				case viewCatalog:
					return m.refreshCatalog()
				default:
					if m.boards.loading {
						return nil
					}
					if m.blockDuringCooldown() {
						return nil
					}
					m.boards.loading = true
					m.setStatus("Refreshing boards…", statusInfo)
					return m.startLoading(m.loadBoardsCmd())
				}
			},
		},
		{
			Title: "Toggle NSFW boards", Keywords: "nsfw ws_board safety show hide",
			Hint: "NSFW boards are hidden by default",
			Run:  func(m *Model) tea.Cmd { return m.setShowNSFW(!m.cfg.ShowNSFW) },
		},
		{
			Title: "Toggle spoiler reveal", Keywords: "spoilers mask s",
			Hint: "reveal or mask <s> text",
			Run:  func(m *Model) tea.Cmd { return m.setRevealSpoilers(!m.cfg.RevealSpoilers) },
		},
		{
			Title: "Next theme", Keywords: "theme color colours cycle next",
			Hint: "current: " + m.cfg.Theme,
			Run:  func(m *Model) tea.Cmd { return m.setTheme(theme.Next(m.cfg.Theme)) },
		},
		{
			Title: "Open settings", Keywords: "settings preferences config",
			Hint: "edit and persist settings live",
			Run: func(m *Model) tea.Cmd {
				m.overlay = overlaySettings
				m.settingsCursor = 0
				m.settingsEditing = false
				return nil
			},
		},
		{
			Title: "Open bookmarks", Keywords: "bookmarks saved threads library",
			Hint: "open the bookmarks overlay",
			Run: func(m *Model) tea.Cmd {
				m.overlay = overlayBookmarks
				m.bookmarkCursor = 0
				return nil
			},
		},
		{
			Title: "Show help", Keywords: "help keys keybindings ?",
			Hint: "dynamic keybinding reference",
			Run: func(m *Model) tea.Cmd {
				return m.openHelp()
			},
		},
		{
			Title: "Toggle bookmark", Keywords: "bookmark star save thread",
			Hint: "for the selected thread / current thread",
			Run: func(m *Model) tea.Cmd {
				switch m.view {
				case viewThread:
					return m.toggleThreadBookmark()
				case viewCatalog:
					return m.toggleCatalogBookmark()
				}
				return nil
			},
		},
		{
			Title: "Open image viewer", Keywords: "image picture photo preview media",
			Hint: "for the selected post / thread",
			Run: func(m *Model) tea.Cmd {
				switch m.view {
				case viewThread:
					return m.openImageForSelectedPost()
				case viewCatalog:
					if th, ok := m.selectedCatalogThread(); ok {
						return m.openImageForPost(m.catalog.board, th.Post)
					}
				}
				return nil
			},
		},
		{
			Title: "Add word filter…", Keywords: "filter hide word text library",
			Hint: "hide catalog threads containing a phrase",
			Run: func(m *Model) tea.Cmd {
				return m.openPrompt(promptWordFilter, "Add word filter", "Hides catalog threads whose subject or OP text contains this phrase (case-insensitive).", "word or phrase")
			},
		},
		{
			Title: "Add subject filter…", Keywords: "filter hide subject title library",
			Hint: "hide catalog threads by subject",
			Run: func(m *Model) tea.Cmd {
				return m.openPrompt(promptSubjectFilter, "Add subject filter", "Hides catalog threads whose subject contains this text (case-insensitive).", "subject text")
			},
		},
		{
			Title: "Toggle inline thumbnails", Keywords: "inline thumbnails thumbs media images thread",
			Hint: fmt.Sprintf("currently %s · quick key I in a thread", onOff(m.cfg.Media.InlineThumbnails)),
			Run:  func(m *Model) tea.Cmd { return m.setInlineThumbnails(!m.cfg.Media.InlineThumbnails) },
		},
		{
			Title: "Cycle inline thumbnail rows", Keywords: "inline thumbnails rows height size inline_thumb_rows",
			Hint: fmt.Sprintf("currently %d rows (%d cols); cycle 4–12", m.cfg.Media.InlineThumbRows, m.cfg.Media.InlineThumbRows*3),
			Run:  func(m *Model) tea.Cmd { return m.cycleInlineThumbRows(1) },
		},
		{
			Title: "Manage filters…", Keywords: "filter filters word subject hide remove delete manage",
			Hint: fmt.Sprintf("%d word / %d subject active", len(m.lib.WordFilters), len(m.lib.SubjectFilters)),
			Run: func(m *Model) tea.Cmd {
				m.openFilters()
				return nil
			},
		},
		{
			Title: "Toggle filtered replies in threads", Keywords: "filter replies thread hide collapse",
			Hint: fmt.Sprintf("currently %s", onOff(m.cfg.FilterReplies)),
			Run:  func(m *Model) tea.Cmd { return m.setFilterReplies(!m.cfg.FilterReplies) },
		},
		{
			Title: "Clear local filters", Keywords: "filter clear remove word subject",
			Hint: fmt.Sprintf("%d word / %d subject active", len(m.lib.WordFilters), len(m.lib.SubjectFilters)),
			Run: func(m *Model) tea.Cmd {
				m.lib.ClearFilters()
				m.afterFilterChange()
				m.setStatus("Cleared local word and subject filters", statusOK)
				return m.persistLibrary()
			},
		},
		{
			Title: "Go to thread number…", Keywords: "jump open thread number goto",
			Hint: "on board /" + m.currentBoard() + "/",
			Run: func(m *Model) tea.Cmd {
				board := m.currentBoard()
				if board == "" {
					m.setStatus("Pick a board first (Switch board)", statusInfo)
					return nil
				}
				return m.openPrompt(promptGoToThread, "Go to thread number", "Opens a thread by number on /"+board+"/, e.g. 54100002.", "thread number")
			},
		},
		{
			Title: "Quit chantty", Keywords: "exit close quit q",
			Hint: "save state and exit",
			Run:  func(m *Model) tea.Cmd { return m.quitCmd() },
		},
	}
	switch m.view {
	case viewThread:
		items = append(items, paletteItem{
			Title:    "Open post in browser",
			Keywords: "browser open url post comment web o",
			Hint:     "for the selected post (o)",
			Run:      func(m *Model) tea.Cmd { return m.openSelectedPostInBrowser() },
		})
	case viewCatalog:
		items = append(items, paletteItem{
			Title:    "Open thread in browser",
			Keywords: "browser open url thread o",
			Hint:     "for the selected thread (o)",
			Run:      func(m *Model) tea.Cmd { return m.openSelectedThreadInBrowser() },
		})
	}
	// Contextual "back" command.
	backTitle, backHint, backKeywords := "Back to board picker", "leave the catalog", "back return boards catalog"
	if m.view == viewThread {
		backTitle, backHint, backKeywords = "Back to catalog", "leave the thread view", "back return threads catalog"
	}
	items = append(items, paletteItem{
		Title:    backTitle,
		Keywords: backKeywords,
		Hint:     backHint,
		Run: func(m *Model) tea.Cmd {
			if m.view == viewThread {
				return m.leaveThread()
			}
			return m.backToBoards()
		},
	})
	for _, name := range theme.Names() {
		themeName := name
		items = append(items, paletteItem{
			Title:    "Theme: " + themeName,
			Keywords: "theme color palette " + themeName,
			Hint:     "switch the palette live",
			Run:      func(m *Model) tea.Cmd { return m.setTheme(themeName) },
		})
	}
	return items
}

// rebuildPalette filters commands by the palette query.
func (m *Model) rebuildPalette() {
	all := m.paletteItemsAll()
	q := strings.ToLower(strings.TrimSpace(m.paletteInput.Value()))
	tokens := strings.Fields(q)
	if len(tokens) == 0 {
		m.paletteItems = all
	} else {
		filtered := make([]paletteItem, 0, len(all))
		for _, it := range all {
			hay := strings.ToLower(it.Title + " " + it.Keywords + " " + it.Hint)
			ok := true
			for _, tok := range tokens {
				if !strings.Contains(hay, tok) {
					ok = false
					break
				}
			}
			if ok {
				filtered = append(filtered, it)
			}
		}
		m.paletteItems = filtered
	}
	if m.paletteCur >= len(m.paletteItems) {
		m.paletteCur = len(m.paletteItems) - 1
	}
	if m.paletteCur < 0 {
		m.paletteCur = 0
	}
}

func (m *Model) paletteKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.closeOverlay()
		return nil
	case "enter":
		if len(m.paletteItems) == 0 {
			return nil
		}
		it := m.paletteItems[m.paletteCur]
		m.closeOverlay()
		if it.Run != nil {
			return it.Run(m)
		}
		return nil
	case "up", "ctrl+p", "ctrl+k":
		if m.paletteCur > 0 {
			m.paletteCur--
		}
		return nil
	case "down", "ctrl+n", "ctrl+j":
		if m.paletteCur < len(m.paletteItems)-1 {
			m.paletteCur++
		}
		return nil
	}
	var cmd tea.Cmd
	m.paletteInput, cmd = m.paletteInput.Update(msg)
	m.rebuildPalette()
	m.paletteCur = 0
	return cmd
}

func (m *Model) viewPaletteOverlay() string {
	boxW := overlayBoxWidth(m.width, 86)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	sel := m.styles.selSt()

	lines := []string{padTo(" "+m.paletteInput.View(), innerW, surface.plain()), surface.spaces(innerW)}
	maxRows := clampInt(m.bodyHeight-12, 3, 12)
	start := 0
	if m.paletteCur >= maxRows {
		start = m.paletteCur - maxRows + 1
	}
	if len(m.paletteItems) == 0 {
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{"  No matching commands", surface.muted()}))
	}
	for i := start; i < len(m.paletteItems) && i < start+maxRows; i++ {
		it := m.paletteItems[i]
		s := surface
		bar := "  "
		if i == m.paletteCur {
			s = sel
			bar = "▌ "
		}
		line := renderRow(innerW, s.plain(),
			rowPart{bar, s.accentBold()},
			rowPart{it.Title, s.bold()},
			rowPart{"  — " + it.Hint, s.muted()},
		)
		lines = append(lines, line)
	}
	return m.overlayBox("Command Palette", lines, "type to filter · ↑/↓ select · Enter run · Esc close", boxW, nil, m.styles.T.BorderFocus)
}

// ---- Settings overlay ---------------------------------------------------------------

type settingRow struct {
	Label  string
	Value  func(m *Model) string
	Cycle  func(m *Model, dir int) tea.Cmd // nil for text-edited / action rows
	Edit   bool
	Action func(m *Model) tea.Cmd // opens a sub-view (e.g. Manage filters…)
	Hint   func(m *Model) string
}

func cycleString(list []string, current string, dir int) string {
	if len(list) == 0 {
		return current
	}
	idx := 0
	for i, v := range list {
		if v == current {
			idx = i
			break
		}
	}
	idx = (idx + dir + len(list)) % len(list)
	return list[idx]
}

func (m *Model) settingsRows() []settingRow {
	return []settingRow{
		{
			Label: "Theme",
			Value: func(m *Model) string { return m.cfg.Theme },
			Cycle: func(m *Model, dir int) tea.Cmd {
				next := theme.Next(m.cfg.Theme)
				if dir < 0 {
					next = theme.Prev(m.cfg.Theme)
				}
				return m.setTheme(next)
			},
			Hint: func(m *Model) string {
				return fmt.Sprintf("Built-in themes: %s", strings.Join(theme.Names(), ", "))
			},
		},
		{
			Label: "Image protocol",
			Value: func(m *Model) string {
				auto := m.media.Protocol("auto")
				if m.cfg.ImageProtocol == config.ProtocolAuto {
					return fmt.Sprintf("auto (%s detected)", auto)
				}
				return m.cfg.ImageProtocol
			},
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.setImageProtocol(cycleString(config.Protocols, m.cfg.ImageProtocol, dir))
			},
			Hint: func(m *Model) string {
				return "auto, kitty, iterm2, sixel, halfblocks (pure Go, always works) or disabled"
			},
		},
		{
			Label: "Show NSFW boards",
			Value: func(m *Model) string {
				if m.cfg.ShowNSFW {
					return "shown"
				}
				return "hidden (default)"
			},
			Cycle: func(m *Model, dir int) tea.Cmd { return m.setShowNSFW(!m.cfg.ShowNSFW) },
			Hint: func(m *Model) string {
				return "Boards with ws_board == 0 stay hidden in the picker unless enabled"
			},
		},
		{
			Label: "Reveal spoilers",
			Value: func(m *Model) string {
				if m.cfg.RevealSpoilers {
					return "revealed"
				}
				return "masked (default)"
			},
			Cycle: func(m *Model, dir int) tea.Cmd { return m.setRevealSpoilers(!m.cfg.RevealSpoilers) },
			Hint: func(m *Model) string {
				return "Text inside <s> is masked with █ until revealed (toggle quickly with x in a thread)"
			},
		},
		{
			Label: "External video player",
			Value: func(m *Model) string {
				if m.cfg.ExternalPlayer == "" {
					return "(OS default)"
				}
				return m.cfg.ExternalPlayer
			},
			Edit: true,
			Hint: func(m *Model) string {
				return "Command for .webm/.mp4 when pressing o (e.g. mpv, mpv --fs, vlc). Empty uses the OS default."
			},
		},
		{
			Label: "Default catalog sort",
			Value: func(m *Model) string { return m.cfg.DefaultSort },
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.setDefaultSort(cycleString(config.Sorts, m.cfg.DefaultSort, dir))
			},
			Hint: func(m *Model) string {
				return "Sort used when opening a catalog: bump, replies, images or newest"
			},
		},
		{
			Label: "Prefer thumbnails",
			Value: func(m *Model) string {
				if m.cfg.Media.PreferThumbnail {
					return "on (default)"
				}
				return "off"
			},
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.setPreferThumbnails(!m.cfg.Media.PreferThumbnail)
			},
			Hint: func(m *Model) string {
				return "[media] prefer_thumbnail: live images open the fast s.jpg thumbnail first; t switches to full resolution"
			},
		},
		{
			Label: "Hide filtered replies",
			Value: func(m *Model) string {
				if m.cfg.FilterReplies {
					return "on (collapsed)"
				}
				return "off (default)"
			},
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.setFilterReplies(!m.cfg.FilterReplies)
			},
			Hint: func(m *Model) string {
				return "filter_replies: collapse replies matching local word/subject filters inside threads (select to expand)"
			},
		},
		{
			Label: "Manage filters…",
			Value: func(m *Model) string {
				return fmt.Sprintf("%d word · %d subject", len(m.lib.WordFilters), len(m.lib.SubjectFilters))
			},
			Action: func(m *Model) tea.Cmd {
				m.openFilters()
				return nil
			},
			Hint: func(m *Model) string {
				return "List, add and delete individual word/subject filters"
			},
		},
		{
			Label: "Inline thumbnails",
			Value: func(m *Model) string {
				if m.cfg.Media.InlineThumbnails {
					return "on (default)"
				}
				return "off"
			},
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.setInlineThumbnails(!m.cfg.Media.InlineThumbnails)
			},
			Hint: func(m *Model) string {
				return "[media] inline_thumbnails: lazy thumbnails for visible image posts in threads (I toggles in a thread)"
			},
		},
		{
			Label: "Inline thumbnail rows",
			Value: func(m *Model) string {
				rows := clampInt(m.cfg.Media.InlineThumbRows, config.MinInlineThumbRows, config.MaxInlineThumbRows)
				return fmt.Sprintf("%d rows · %d cols", rows, rows*3)
			},
			Cycle: func(m *Model, dir int) tea.Cmd {
				return m.cycleInlineThumbRows(dir)
			},
			Hint: func(m *Model) string {
				return "[media] inline_thumb_rows: reserved box height (4–12, default 6); width is 3× rows. Blank space does not jump when images arrive."
			},
		},
	}
}

func (m *Model) settingsKey(msg tea.KeyMsg) tea.Cmd {
	rows := m.settingsRows()
	if m.settingsEditing {
		switch msg.String() {
		case "esc":
			m.settingsEditing = false
			m.settingsInput.Blur()
			return nil
		case "enter":
			m.cfg.ExternalPlayer = strings.TrimSpace(m.settingsInput.Value())
			m.settingsEditing = false
			m.settingsInput.Blur()
			if m.cfg.ExternalPlayer == "" {
				m.setStatus("External video player: OS default", statusOK)
			} else {
				m.setStatus("External video player: "+m.cfg.ExternalPlayer, statusOK)
			}
			return m.persistConfig()
		}
		var cmd tea.Cmd
		m.settingsInput, cmd = m.settingsInput.Update(msg)
		return cmd
	}

	cur := clampInt(m.settingsCursor, 0, len(rows)-1)
	switch msg.String() {
	case "esc", "S", "q":
		m.closeOverlay()
		return nil
	case "j", "down":
		m.settingsCursor = clampInt(cur+1, 0, len(rows)-1)
		return nil
	case "k", "up":
		m.settingsCursor = clampInt(cur-1, 0, len(rows)-1)
		return nil
	case "g", "home":
		m.settingsCursor = 0
		return nil
	case "G", "end":
		m.settingsCursor = len(rows) - 1
		return nil
	case "left", "h":
		if rows[cur].Cycle != nil {
			return rows[cur].Cycle(m, -1)
		}
		return nil
	case "right", "l", "enter", " ":
		if rows[cur].Edit && (msg.String() == "enter") {
			m.settingsEditing = true
			m.styleInput(&m.settingsInput, m.styles.Surface)
			m.settingsInput.SetValue(m.cfg.ExternalPlayer)
			m.settingsInput.CursorEnd()
			return m.settingsInput.Focus()
		}
		if rows[cur].Action != nil && (msg.String() == "enter" || msg.String() == "right" || msg.String() == "l") {
			return rows[cur].Action(m)
		}
		if rows[cur].Cycle != nil {
			return rows[cur].Cycle(m, 1)
		}
		return nil
	}
	return nil
}

func (m *Model) viewSettingsOverlay() string {
	rows := m.settingsRows()
	boxW := overlayBoxWidth(m.width, 88)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	sel := m.styles.selSt()

	labelW := 24
	if innerW < 50 {
		labelW = 18
	}
	maxRows := clampInt(m.bodyHeight-11, 2, len(rows))
	m.settingsCursor = clampInt(m.settingsCursor, 0, len(rows)-1)
	start := 0
	if m.settingsCursor >= maxRows {
		start = m.settingsCursor - maxRows + 1
	}

	var lines []string
	for i := start; i < len(rows) && i < start+maxRows; i++ {
		r := rows[i]
		s := surface
		bar := "  "
		if i == m.settingsCursor {
			s = sel
			bar = "▌ "
		}
		val := r.Value(m)
		switch {
		case r.Edit:
			val = "✎ " + val
		case r.Action != nil:
			val = "→ " + val
		default:
			val = "‹ " + val + " ›"
		}
		line := renderRow(innerW, s.plain(),
			rowPart{bar, s.accentBold()},
			rowPart{padRight(truncate(r.Label, labelW), labelW), s.muted()},
			rowPart{"  " + val, s.accent().Bold(i == m.settingsCursor)},
		)
		lines = append(lines, line)
	}
	lines = append(lines, surface.spaces(innerW))
	cur := rows[m.settingsCursor]
	if m.settingsEditing {
		lines = append(lines, padTo(" External video player: "+m.settingsInput.View(), innerW, surface.plain()))
	} else {
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{" " + cur.Hint(m), surface.muted()}))
	}
	return m.overlayBox("Settings · changes apply and save immediately", lines,
		"j/k select · ←/→/Enter change · Enter edits text · Esc close", boxW, nil, m.styles.T.BorderFocus)
}

// padRight pads plain text with spaces to width cells (for column alignment).
func padRight(s string, width int) string {
	if n := width - len([]rune(s)); n > 0 {
		return s + strings.Repeat(" ", n)
	}
	return s
}

// ---- Prompt overlay -------------------------------------------------------------------

func (m *Model) promptKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.dismissPrompt()
		m.setStatus("Canceled", statusInfo)
		return nil
	case "enter":
		return m.submitPrompt()
	}
	var cmd tea.Cmd
	m.promptInput, cmd = m.promptInput.Update(msg)
	return cmd
}

// dismissPrompt closes the prompt and returns to the filters overlay when the
// prompt was opened from there.
func (m *Model) dismissPrompt() {
	ret := m.promptReturn
	m.closeOverlay()
	if ret == overlayFilters {
		m.openFilters()
	}
}

func (m *Model) submitPrompt() tea.Cmd {
	val := strings.TrimSpace(m.promptInput.Value())
	kind := m.promptKind
	switch kind {
	case promptWordFilter:
		if val == "" {
			m.dismissPrompt()
			m.setStatus("Filter canceled: nothing entered", statusInfo)
			return nil
		}
		if !m.lib.AddWordFilter(val) {
			m.dismissPrompt()
			m.setStatus(fmt.Sprintf("Word filter %q already exists", strings.ToLower(val)), statusInfo)
			return nil
		}
		m.dismissPrompt()
		m.afterFilterChange()
		m.setStatus(fmt.Sprintf("Hiding threads containing %q%s", strings.ToLower(val), m.replyFilterSuffix()), statusOK)
		return m.persistLibrary()
	case promptSubjectFilter:
		if val == "" {
			m.dismissPrompt()
			m.setStatus("Filter canceled: nothing entered", statusInfo)
			return nil
		}
		if !m.lib.AddSubjectFilter(val) {
			m.dismissPrompt()
			m.setStatus(fmt.Sprintf("Subject filter %q already exists", strings.ToLower(val)), statusInfo)
			return nil
		}
		m.dismissPrompt()
		m.afterFilterChange()
		m.setStatus(fmt.Sprintf("Hiding threads with subject %q%s", strings.ToLower(val), m.replyFilterSuffix()), statusOK)
		return m.persistLibrary()
	case promptGoToThread:
		board := m.currentBoard()
		no := parseThreadNo(val)
		if board == "" {
			m.dismissPrompt()
			m.setStatus("Pick a board first", statusErr)
			return nil
		}
		if no <= 0 {
			m.setStatus("Enter a numeric thread number, e.g. 54100002", statusErr)
			return nil
		}
		m.dismissPrompt()
		return m.startThread(board, no)
	}
	m.dismissPrompt()
	return nil
}

// replyFilterSuffix explains whether the new filter also collapses replies.
func (m *Model) replyFilterSuffix() string {
	if m.cfg.FilterReplies {
		return " (catalog + thread replies)"
	}
	return " in the catalog"
}

// afterFilterChange re-applies local filters to the catalog and the loaded
// thread after a filter was added, removed or cleared.
func (m *Model) afterFilterChange() {
	if m.catalog.board != "" {
		m.rebuildCatalog()
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	if m.thread.loaded {
		m.recomputeThreadSearch()
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
}

func parseThreadNo(s string) int {
	s = strings.TrimSpace(s)
	s = strings.TrimPrefix(s, "No.")
	s = strings.TrimPrefix(s, "#")
	n, err := strconv.Atoi(s)
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

func (m *Model) viewPromptOverlay() string {
	boxW := overlayBoxWidth(m.width, 76)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	lines := []string{
		renderRow(innerW, surface.plain(), rowPart{" " + m.promptHint, surface.muted()}),
		surface.spaces(innerW),
		padTo(" "+m.promptInput.View(), innerW, surface.plain()),
	}
	return m.overlayBox(m.promptTitle, lines, "Enter submit · Esc cancel", boxW, nil, m.styles.T.BorderFocus)
}

// ---- Bookmarks overlay ----------------------------------------------------------------

func (m *Model) bookmarksKey(msg tea.KeyMsg) tea.Cmd {
	bms := m.lib.Bookmarks
	switch msg.String() {
	case "esc", "q":
		m.closeOverlay()
		return nil
	case "j", "down":
		if m.bookmarkCursor < len(bms)-1 {
			m.bookmarkCursor++
		}
		return nil
	case "k", "up":
		if m.bookmarkCursor > 0 {
			m.bookmarkCursor--
		}
		return nil
	case "g", "home":
		m.bookmarkCursor = 0
		return nil
	case "G", "end":
		m.bookmarkCursor = maxInt(0, len(bms)-1)
		return nil
	case "enter", "l":
		if len(bms) == 0 {
			return nil
		}
		bm := bms[clampInt(m.bookmarkCursor, 0, len(bms)-1)]
		m.closeOverlay()
		return m.startThread(bm.Board, bm.ThreadNo)
	case "x", "d", "delete":
		if len(bms) == 0 {
			return nil
		}
		idx := clampInt(m.bookmarkCursor, 0, len(bms)-1)
		bm := bms[idx]
		m.lib.RemoveBookmark(bm.Board, bm.ThreadNo)
		if m.bookmarkCursor >= len(m.lib.Bookmarks) {
			m.bookmarkCursor = maxInt(0, len(m.lib.Bookmarks)-1)
		}
		if m.catalog.board != "" {
			m.rebuildCatalog()
			m.renderCatalog()
			m.scrollCatalogCursorIntoView()
		}
		m.setStatus(fmt.Sprintf("Removed bookmark from %s/No.%d", bm.Board, bm.ThreadNo), statusInfo)
		return m.persistLibrary()
	}
	return nil
}

func (m *Model) viewBookmarksOverlay() string {
	boxW := overlayBoxWidth(m.width, 92)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	sel := m.styles.selSt()
	bms := m.lib.Bookmarks

	var lines []string
	if len(bms) == 0 {
		lines = append(lines,
			renderRow(innerW, surface.plain(), rowPart{" No bookmarked threads yet.", surface.bold()}),
			renderRow(innerW, surface.plain(), rowPart{" Press b on a thread in the catalog or thread view to bookmark it.", surface.muted()}),
		)
		return m.overlayBox("Bookmarks", lines, "Esc close", boxW, nil, m.styles.T.BorderFocus)
	}
	maxRows := clampInt(m.bodyHeight-11, 2, 10)
	m.bookmarkCursor = clampInt(m.bookmarkCursor, 0, len(bms)-1)
	start := 0
	if m.bookmarkCursor >= maxRows {
		start = m.bookmarkCursor - maxRows + 1
	}
	for i := start; i < len(bms) && i < start+maxRows; i++ {
		bm := bms[i]
		s := surface
		bar := "  "
		if i == m.bookmarkCursor {
			s = sel
			bar = "▌ "
		}
		subject := bm.Subject
		if subject == "" {
			subject = "(no subject)"
		}
		line := renderRow(innerW, s.plain(),
			rowPart{bar, s.accentBold()},
			rowPart{"★ ", s.bookmark().Bold(true)},
			rowPart{fmt.Sprintf("/%s/ No.%d", bm.Board, bm.ThreadNo), s.accentBold()},
			rowPart{"  " + subject, s.bold()},
		)
		lines = append(lines, line)
	}
	return m.overlayBox("Bookmarks", lines, "j/k select · Enter open thread · x remove bookmark · Esc close", boxW, nil, m.styles.T.BorderFocus)
}

// ---- Link picker overlay ----------------------------------------------------------------

// linkKind distinguishes quoted-post links, reply/backlink jumps and external
// URLs inside the unified link selector.
type linkKind int

const (
	linkKindQuote linkKind = iota
	linkKindReply
	linkKindExternal
)

// linkScope selects which kinds of links the picker collects.
type linkScope int

const (
	linkScopeAll linkScope = iota
	linkScopeReplies
)

// postHasExternalLinks reports whether the post's parsed comment contains at
// least one http(s) link.
func postHasExternalLinks(p models.Post) bool {
	for _, seg := range p.Parsed.Segments {
		if seg.Kind == models.SegLink && seg.URL != "" {
			return true
		}
	}
	return false
}

// buildLinkItems fills m.linkItems for the selected post.
func (m *Model) buildLinkItems(scope linkScope) {
	t := &m.thread
	m.linkItems = nil
	if t.selected < 0 || t.selected >= len(t.posts) {
		return
	}
	p := t.posts[t.selected]

	if scope == linkScopeAll {
		// [Quote] items: posts this post quotes, in order of appearance.
		for _, q := range p.Parsed.Quotes {
			it := linkItem{Kind: linkKindQuote, Ref: q, TargetIdx: -1, CrossBoard: q.Board != ""}
			if it.CrossBoard {
				it.Snippet = fmt.Sprintf("cross-board reference to >>>/%s/%d", q.Board, q.No)
			} else if idx := m.findPostIndex(q.No); idx >= 0 {
				it.TargetIdx = idx
				it.Snippet = t.posts[idx].Snippet(72, m.cfg.RevealSpoilers)
			} else {
				it.Snippet = "not in this thread (deleted or never posted)"
			}
			m.linkItems = append(m.linkItems, it)
		}
		// [Link] items: external URLs, de-duplicated in order of appearance.
		seen := make(map[string]bool)
		for _, seg := range p.Parsed.Segments {
			if seg.Kind != models.SegLink || seg.URL == "" || seen[seg.URL] {
				continue
			}
			seen[seg.URL] = true
			text := strings.TrimSpace(seg.Text)
			if text == "" {
				text = seg.URL
			}
			m.linkItems = append(m.linkItems, linkItem{
				Kind:         linkKindExternal,
				TargetIdx:    -1,
				ExternalURL:  seg.URL,
				ExternalText: text,
				Snippet:      seg.URL,
			})
		}
	}

	// [Reply] items: backlinks (replies that quoted this post), ascending.
	if scope == linkScopeAll || scope == linkScopeReplies {
		for _, no := range p.Parsed.Backlinks {
			it := linkItem{Kind: linkKindReply, Ref: models.QuoteRef{No: no}, TargetIdx: -1}
			if idx := m.findPostIndex(no); idx >= 0 {
				it.TargetIdx = idx
				it.Snippet = t.posts[idx].Snippet(72, m.cfg.RevealSpoilers)
			} else {
				it.Snippet = "not in this thread (deleted?)"
			}
			m.linkItems = append(m.linkItems, it)
		}
	}
}

// openLinks implements Enter (all links) and R (replies only). A single
// in-thread quotelink with nothing else to offer is followed immediately;
// likewise a single backlink for R. Everything else opens the selector.
func (m *Model) openLinks(scope linkScope) tea.Cmd {
	t := &m.thread
	if !t.loaded || t.selected < 0 || t.selected >= len(t.posts) {
		return nil
	}
	p := t.posts[t.selected]
	switch scope {
	case linkScopeAll:
		hasLinks := postHasExternalLinks(p)
		if len(p.Parsed.Quotes) == 0 && len(p.Parsed.Backlinks) == 0 && !hasLinks {
			m.setStatus("This post has no quotelinks, replies or links", statusInfo)
			return nil
		}
		if len(p.Parsed.Quotes) == 1 && len(p.Parsed.Backlinks) == 0 && !hasLinks {
			return m.jumpToQuote(p.Parsed.Quotes[0])
		}
	case linkScopeReplies:
		if len(p.Parsed.Backlinks) == 0 {
			m.setStatus("This post has no replies quoting it (no backlinks)", statusInfo)
			return nil
		}
		if len(p.Parsed.Backlinks) == 1 {
			return m.jumpToReplyRef(p.Parsed.Backlinks[0])
		}
	}
	m.buildLinkItems(scope)
	if len(m.linkItems) == 0 {
		return nil
	}
	m.overlay = overlayLinkPicker
	m.linkCursor = 0
	return nil
}

// activateLinkItem performs the action of the selected link item: jumps to a
// quoted post or reply (pushing onto the u history), or opens an external URL
// with the existing ExternalOpener.
func (m *Model) activateLinkItem(it linkItem) tea.Cmd {
	switch it.Kind {
	case linkKindExternal:
		label := "link " + truncate(it.ExternalText, 36)
		m.setStatus("Opening "+label+" externally…", statusInfo)
		return m.openLinkCmd(it.ExternalURL, label)
	case linkKindReply:
		return m.jumpToReplyRef(it.Ref.No)
	default:
		return m.jumpToQuote(it.Ref)
	}
}

func (m *Model) linkKey(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc", "q":
		m.closeOverlay()
		return nil
	case "j", "down":
		if m.linkCursor < len(m.linkItems)-1 {
			m.linkCursor++
		}
		return nil
	case "k", "up":
		if m.linkCursor > 0 {
			m.linkCursor--
		}
		return nil
	case "g", "home":
		m.linkCursor = 0
		return nil
	case "G", "end":
		m.linkCursor = maxInt(0, len(m.linkItems)-1)
		return nil
	case "enter", "l", "o":
		if m.linkCursor >= 0 && m.linkCursor < len(m.linkItems) {
			it := m.linkItems[m.linkCursor]
			m.closeOverlay()
			return m.activateLinkItem(it)
		}
		return nil
	}
	// Number keys activate the corresponding item directly.
	if r := msg.String(); len(r) == 1 && r[0] >= '1' && r[0] <= '9' {
		idx := int(r[0] - '1')
		if idx < len(m.linkItems) {
			it := m.linkItems[idx]
			m.closeOverlay()
			return m.activateLinkItem(it)
		}
	}
	return nil
}

// hostOf returns the host part of a URL for compact display.
func hostOf(rawURL string) string {
	rest := rawURL
	if i := strings.Index(rest, "://"); i >= 0 {
		rest = rest[i+3:]
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	if rest == "" {
		return rawURL
	}
	return rest
}

func (m *Model) viewLinkOverlay() string {
	boxW := overlayBoxWidth(m.width, 96)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	sel := m.styles.selSt()

	lines := []string{}
	maxItems := clampInt((m.bodyHeight-12)/2, 1, 10)
	m.linkCursor = clampInt(m.linkCursor, 0, maxInt(0, len(m.linkItems)-1))
	start := 0
	if m.linkCursor >= maxItems {
		start = m.linkCursor - maxItems + 1
	}
	onlyQuotes, onlyReplies := len(m.linkItems) > 0, len(m.linkItems) > 0
	for i := start; i < len(m.linkItems) && i < start+maxItems; i++ {
		it := m.linkItems[i]
		s := surface
		bar := "  "
		if i == m.linkCursor {
			s = sel
			bar = "▌ "
		}
		var tag, label string
		var tagStyle lipgloss.Style
		state, stateStyle := "", s.muted()
		switch it.Kind {
		case linkKindQuote:
			onlyReplies = false
			tag, tagStyle = "[Quote]", s.accentBold()
			label = fmt.Sprintf(">>%d", it.Ref.No)
			state = "in this thread"
			stateStyle = s.green()
			if it.CrossBoard {
				label = fmt.Sprintf(">>>/%s/%d", it.Ref.Board, it.Ref.No)
				state = "cross-board (cannot jump)"
				stateStyle = s.red()
			} else if it.TargetIdx < 0 {
				state = "not in this thread"
				stateStyle = s.yellow()
			}
		case linkKindReply:
			onlyQuotes = false
			tag, tagStyle = "[Reply]", s.accent2().Bold(true)
			label = fmt.Sprintf(">>%d", it.Ref.No)
			state = "reply in this thread"
			stateStyle = s.green()
			if it.TargetIdx < 0 {
				state = "not in this thread"
				stateStyle = s.yellow()
			}
		default:
			onlyQuotes, onlyReplies = false, false
			tag, tagStyle = "[Link]", s.accent2().Bold(true)
			label = truncate(it.ExternalText, maxInt(12, innerW-34))
			state = hostOf(it.ExternalURL)
			stateStyle = s.muted()
		}
		labelStyle := s.link().Bold(true).Underline(true)
		lines = append(lines, renderRow(innerW, s.plain(),
			rowPart{bar, s.accentBold()},
			rowPart{fmt.Sprintf("%d. ", i+1), s.muted()},
			rowPart{tag, tagStyle},
			rowPart{" " + label, labelStyle},
			rowPart{"  " + state, stateStyle},
		))
		lines = append(lines, renderRow(innerW, s.plain(), rowPart{"     " + it.Snippet, s.muted()}))
	}
	postNo := 0
	if t := &m.thread; t.selected >= 0 && t.selected < len(t.posts) {
		postNo = t.posts[t.selected].No
	}
	title := fmt.Sprintf("Links in No.%d", postNo)
	if onlyQuotes {
		title = fmt.Sprintf("Quoted posts in No.%d", postNo)
	} else if onlyReplies {
		title = fmt.Sprintf("Replies to No.%d", postNo)
	}
	return m.overlayBox(title, lines,
		"j/k select · 1-9/Enter open · u jumps back after [Quote]/[Reply] · Esc close", boxW, nil, m.styles.T.BorderFocus)
}

// ---- Image overlay ------------------------------------------------------------------------

func imageCaption(post models.Post) string {
	parts := []string{"Image", fmt.Sprintf("No.%d", post.No)}
	if post.HasImage() {
		parts = append(parts, post.FileName())
		if d := post.Dimensions(); d != "" {
			parts = append(parts, d)
		}
		if fs := post.FileSize(); fs != "" {
			parts = append(parts, fs)
		}
		if post.IsVideo() {
			parts = append(parts, "video · thumbnail shown")
		}
	}
	return strings.Join(parts, " · ")
}

// imageArea computes the cell box available for the rendered picture inside
// the image overlay.
func (m *Model) imageArea() (cols, rows int) {
	boxW := overlayBoxWidth(m.width, 110)
	cols = maxInt(10, boxW-4)
	rows = clampInt(m.bodyHeight-8, 1, 48)
	return cols, rows
}

// nextKittyImageID returns a fresh explicit 24-bit Kitty image ID. IDs start
// well above small values so they do not collide with other terminal apps'
// images; 0x434800 + 0xFFFFF stays within three bytes.
func (m *Model) nextKittyImageID() int {
	m.kittySeq++
	return overlayKittyIDBase + (m.kittySeq % overlayKittyIDSpan)
}

// closeImageOverlay queues the protocol-specific cleanup for the active image
// (Kitty delete by ID, or a full screen clear for iTerm2/sixel) and drops the
// overlay state. It is called from closeOverlay and when switching images.
func (m *Model) closeImageOverlay() {
	ov := m.image
	if ov == nil {
		return
	}
	if ov.kittyUsed {
		m.queueControl(media.KittyDelete(ov.kittyID))
	}
	if ov.protocol == media.ITerm2 || ov.protocol == media.Sixel {
		m.pendingClear = true
	}
	m.image = nil
}

// imageNeedsCleanup reports whether an open overlay owns terminal graphics
// state that must be cleaned up before quitting.
func (m *Model) imageNeedsCleanup() bool {
	ov := m.image
	if ov == nil {
		return false
	}
	return ov.kittyUsed || ov.protocol == media.ITerm2 || ov.protocol == media.Sixel
}

// resolvedProtocolIsRaw reports whether the current image protocol setting
// resolves to iTerm2 or sixel, which need a full clear around them.
func (m *Model) resolvedProtocolIsRaw() bool {
	p := m.media.Protocol(m.cfg.ImageProtocol)
	return p == media.ITerm2 || p == media.Sixel
}

func (m *Model) openImageForPost(board string, post models.Post) tea.Cmd {
	// Pressing i on a post whose inline thumbnail failed surfaces the full
	// underlying error in the footer as well as retrying inside the overlay.
	if ent := m.thread.inline[post.No]; ent != nil && ent.phase == inlineFailed && m.view == viewThread {
		m.setStatus(ent.errText, statusErr)
		m.inlineErrStatus = ent.errText
	}
	thumb, full := m.provider.ImageURLs(board, post)
	if thumb == "" && full == "" {
		m.setStatus("This post has no image or video attachment", statusInfo)
		return nil
	}
	if full == "" {
		full = thumb
	}
	if thumb == "" {
		thumb = full
	}
	// Thumbnail-first: videos always use their thumbnail, and still images use
	// the fast s.jpg thumbnail when prefer_thumbnail is enabled (live URLs
	// differ; embedded demo URLs are identical, so they open as "full image").
	useThumb := post.IsVideo() || (m.cfg.Media.PreferThumbnail && thumb != full)
	active := full
	if useThumb {
		active = thumb
	}
	ov := &imageOverlay{
		postNo:    post.No,
		caption:   imageCaption(post),
		fullURL:   full,
		thumbURL:  thumb,
		isVideo:   post.IsVideo(),
		showThumb: useThumb,
		activeURL: active,
		state:     imgStateLoading,
		kittyID:   m.nextKittyImageID(),
	}
	if m.resolvedProtocolIsRaw() {
		// iTerm2 / sixel draw pixels outside the cell grid; start from a
		// clean screen and force a full repaint.
		m.pendingClear = true
	}
	m.image = ov
	m.overlay = overlayImage
	return m.imageLoadCmd(active)
}

func (m *Model) openImageForSelectedPost() tea.Cmd {
	t := &m.thread
	if !t.loaded || t.selected < 0 || t.selected >= len(t.posts) {
		return nil
	}
	return m.openImageForPost(t.board, t.posts[t.selected])
}

// openURLInBrowser hands a canonical 4chan URL directly to the external
// opener (openLinkCmd -> ExternalOpener) without fetching or materialising any
// media file.
func (m *Model) openURLInBrowser(url string) tea.Cmd {
	m.setStatus("Opening "+url+" in browser…", statusInfo)
	return m.openLinkCmd(url, url)
}

// openSelectedThreadInBrowser opens the selected catalog thread's canonical
// 4chan URL in the system browser.
func (m *Model) openSelectedThreadInBrowser() tea.Cmd {
	th, ok := m.selectedCatalogThread()
	if !ok || m.catalog.board == "" {
		return nil
	}
	return m.openURLInBrowser(postURL(m.catalog.board, th.No, th.No))
}

// openSelectedPostInBrowser opens the selected post's canonical 4chan URL in
// the system browser (OP -> thread URL, reply -> #p<postNo> fragment).
func (m *Model) openSelectedPostInBrowser() tea.Cmd {
	t := &m.thread
	if !t.loaded || t.selected < 0 || t.selected >= len(t.posts) {
		return nil
	}
	return m.openURLInBrowser(postURL(t.board, t.no, t.posts[t.selected].No))
}

func (m *Model) onImageLoaded(msg imageLoadedMsg) tea.Cmd {
	ov := m.image
	if ov == nil || m.overlay != overlayImage || msg.url != ov.activeURL {
		return nil
	}
	if msg.err != nil {
		ov.state = imgStateFailed
		ov.errText = msg.err.Error()
		ov.data = nil
		return nil
	}
	ov.data = msg.img
	ov.errText = ""
	ov.state = imgStateRendering
	ov.cols, ov.rows = m.imageArea()
	ov.seq++
	return m.imageRenderCmd(msg.img, msg.url, ov.seq, ov.kittyID, ov.cols, ov.rows, m.cfg.ImageProtocol)
}

// rerenderImage re-renders the current image after a resize or protocol
// change. It returns nil when nothing needs to be redone.
func (m *Model) rerenderImage() tea.Cmd {
	ov := m.image
	if ov == nil || ov.data == nil {
		return nil
	}
	cols, rows := m.imageArea()
	if cols == ov.cols && rows == ov.rows && (ov.state == imgStateReady || ov.state == imgStateRendering) {
		return nil
	}
	if ov.raw {
		// Moving a raw pixel graphic (iTerm2 / sixel) needs a clean repaint.
		m.pendingClear = true
	}
	ov.cols, ov.rows = cols, rows
	ov.seq++
	ov.state = imgStateRendering
	return m.imageRenderCmd(ov.data, ov.activeURL, ov.seq, ov.kittyID, cols, rows, m.cfg.ImageProtocol)
}

func (m *Model) onImageRendered(msg imageRenderedMsg) tea.Cmd {
	ov := m.image
	if ov == nil || m.overlay != overlayImage || msg.url != ov.activeURL || msg.seq != ov.seq {
		return nil
	}
	if msg.err != nil {
		ov.state = imgStateFailed
		ov.errText = msg.err.Error()
		ov.content = ""
		return nil
	}
	ov.content = msg.content
	ov.protocol = msg.protocol
	ov.raw = msg.raw
	ov.state = imgStateReady
	if msg.protocol == media.Kitty {
		// The transmit + virtual-placement command is emitted once, ahead of
		// the frame that carries the U+10EEEE placeholder cells.
		ov.kittyUsed = true
		m.queueControl(msg.control)
	}
	return nil
}

func (m *Model) imageKey(msg tea.KeyMsg) tea.Cmd {
	ov := m.image
	switch msg.String() {
	case "esc", "q", "i":
		m.closeOverlay() // queues Kitty delete / screen clear via closeImageOverlay
		return nil
	case "y":
		if ov == nil {
			return nil
		}
		m.queueControl(OSC52Copy(ov.fullURL))
		m.setStatus("Copied URL", statusOK)
		return nil
	case "t":
		if ov == nil {
			return nil
		}
		if ov.isVideo {
			m.setStatus("Videos show their thumbnail; press o to play the full video externally", statusInfo)
			return nil
		}
		if ov.thumbURL == ov.fullURL {
			m.setStatus("This image has only one resolution", statusInfo)
			return nil
		}
		// Switching images: delete the old Kitty placement and clear old raw
		// pixels before the new image is loaded and rendered under a new ID.
		if ov.kittyUsed {
			m.queueControl(media.KittyDelete(ov.kittyID))
			ov.kittyUsed = false
			ov.kittyID = m.nextKittyImageID()
		}
		if ov.raw || m.resolvedProtocolIsRaw() {
			m.pendingClear = true
		}
		ov.showThumb = !ov.showThumb
		if ov.showThumb {
			ov.activeURL = ov.thumbURL
		} else {
			ov.activeURL = ov.fullURL
		}
		ov.state = imgStateLoading
		ov.data = nil
		ov.content = ""
		ov.errText = ""
		ov.raw = false
		ov.seq++
		if ov.showThumb {
			m.setStatus("Loading thumbnail…", statusInfo)
		} else {
			m.setStatus("Loading full-size image…", statusInfo)
		}
		return m.imageLoadCmd(ov.activeURL)
	case "o":
		if ov == nil {
			return nil
		}
		player := ""
		if ov.isVideo {
			player = m.cfg.ExternalPlayer
		}
		label := "image"
		if ov.isVideo {
			label = "video"
		}
		m.setStatus("Opening "+label+" externally…", statusInfo)
		return m.openExternalCmd(ov.fullURL, player, label)
	}
	return nil
}

func (m *Model) viewImageOverlay() string {
	ov := m.image
	if ov == nil {
		return ""
	}
	boxW := overlayBoxWidth(m.width, 110)
	innerW := maxInt(10, boxW-4)
	surface := m.styles.Surface
	_, areaRows := m.imageArea()

	var lines []string
	rawIdx := map[int]bool{}
	switch ov.state {
	case imgStateLoading:
		lines = append(lines, renderRow(innerW, surface.plain(),
			rowPart{"  " + m.spinner.View() + " Loading image…", surface.muted()}))
		lines = append(lines, renderRow(innerW, surface.plain(),
			rowPart{"  " + truncate(ov.activeURL, innerW-2), surface.italicMuted()}))
	case imgStateRendering:
		lines = append(lines, renderRow(innerW, surface.plain(),
			rowPart{"  " + m.spinner.View() + " Rendering with " + string(m.media.Protocol(m.cfg.ImageProtocol)) + "…", surface.muted()}))
	case imgStateFailed:
		// Word-wrap the full transport error so long URLs/reset reasons are
		// never cut off at the right border of the overlay.
		for _, l := range wrapPlainLines("Could not load image: "+ov.errText, maxInt(8, innerW-4)) {
			lines = append(lines, renderRow(innerW, surface.plain(), rowPart{"  " + l, surface.red()}))
		}
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{"  Press o to try opening it externally, or Esc to close.", surface.muted()}))
		lines = append(lines, renderRow(innerW, surface.plain(), rowPart{"  (Adjust image_protocol in Settings if the format is unsupported.)", surface.muted()}))
	case imgStateReady:
		switch {
		case ov.protocol == media.Kitty:
			// Kitty Unicode placeholders are ordinary cells: U+10EEEE plus
			// row/column diacritics and an image-ID foreground color. Bubble
			// Tea moves, diffs and clips them like any other text, and Kitty
			// paints the picture underneath at exactly those cells.
			rendered := strings.Split(ov.content, "\n")
			if len(rendered) > areaRows {
				rendered = rendered[:areaRows]
			}
			for _, rl := range rendered {
				lines = append(lines, padTo(rl, innerW, surface.plain()))
			}
			if ov.data != nil {
				lines = append(lines, renderRow(innerW, surface.plain(),
					rowPart{fmt.Sprintf("  kitty · Unicode placeholders (%d×%d cells) · id %d · %dx%d px source", ov.cols, ov.rows, ov.kittyID, ov.data.Width, ov.data.Height), surface.muted()}))
			}
		case ov.raw:
			// iTerm2 / sixel draw directly onto the terminal; reserve rows for
			// them and rely on ClearScreen around open/switch/close.
			lines = append(lines, ov.content)
			rawIdx[len(lines)-1] = true
			for i := 1; i < areaRows; i++ {
				lines = append(lines, surface.spaces(innerW))
			}
			if ov.data != nil {
				lines = append(lines, renderRow(innerW, surface.plain(),
					rowPart{fmt.Sprintf("  %s protocol · %dx%d px source · c=%d r=%d cells", ov.protocol, ov.data.Width, ov.data.Height, ov.cols, ov.rows), surface.muted()}))
			}
		default:
			rendered := strings.Split(ov.content, "\n")
			if len(rendered) > areaRows {
				rendered = rendered[:areaRows]
			}
			for _, rl := range rendered {
				lines = append(lines, padTo(rl, innerW, surface.plain()))
			}
			if ov.data != nil {
				lines = append(lines, renderRow(innerW, surface.plain(),
					rowPart{fmt.Sprintf("  %s · %dx%d px source", ov.protocol, ov.data.Width, ov.data.Height), surface.muted()}))
			}
		}
	}

	mode := "full image"
	if ov.isVideo {
		mode = "video thumbnail"
	} else if ov.showThumb {
		mode = "thumbnail"
	}
	title := fmt.Sprintf("%s  [%s]", ov.caption, mode)
	hint := "t thumbnail/full · o open externally · y copy URL · Esc close"
	return m.overlayBox(title, lines, hint, boxW, rawIdx, m.styles.T.BorderFocus)
}
