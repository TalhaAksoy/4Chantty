package tui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/help"
	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
	"github.com/mattn/go-runewidth"

	"chantty/internal/api"
	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
	"chantty/internal/models"
	"chantty/internal/theme"
)

// viewKind is the main content view currently shown.
type viewKind int

const (
	viewBoards viewKind = iota
	viewCatalog
	viewThread
)

// overlayKind is the modal overlay on top of the current view.
type overlayKind int

const (
	overlayNone overlayKind = iota
	overlayHelp
	overlayPalette
	overlaySettings
	overlayLinkPicker
	overlayImage
	overlayPrompt
	overlayBookmarks
	overlayFilters
)

// Help overlay tabs.
const (
	helpTabCurrent = iota
	helpTabNavigation
	helpTabAll
)

// promptKind distinguishes what a generic text prompt is for.
type promptKind int

const (
	promptNone promptKind = iota
	promptWordFilter
	promptSubjectFilter
	promptGoToThread
)

// statusKind controls the color of the status message in the footer.
type statusKind int

const (
	statusInfo statusKind = iota
	statusOK
	statusErr
)

const (
	// minWidth and minHeight are the smallest terminal sizes the layout
	// supports; below them a friendly resize notice is shown.
	minWidth  = 48
	minHeight = 12

	requestTimeout = 30 * time.Second
)

// Options are the dependencies handed to NewModel by main (or by tests).
type Options struct {
	Config       config.Config
	ConfigPath   string
	Library      *library.Library
	LibraryPath  string
	Provider     api.Provider
	Media        *media.Manager
	InitialBoard string
	// RawOutput receives zero-width terminal protocol sequences (Kitty
	// transmit/delete, OSC 52 clipboard). main passes a mutex-guarded writer
	// shared with Bubble Tea's output; nil defaults to os.Stdout.
	RawOutput io.Writer
}

// Model is the root Bubble Tea model.
type Model struct {
	width, height int
	bodyHeight    int

	cfg     config.Config
	cfgPath string
	lib     *library.Library
	libPath string

	provider api.Provider
	media    *media.Manager
	rawOut   io.Writer
	styles   Styles
	keys     KeyMap

	view    viewKind
	boards  boardState
	catalog catalogState
	thread  threadState

	overlay overlayKind

	help         help.Model
	helpVP       viewport.Model
	helpTab      int // 0 Current, 1 Navigation, 2 All
	paletteInput textinput.Model
	paletteItems []paletteItem
	paletteCur   int

	settingsCursor  int
	settingsEditing bool
	settingsInput   textinput.Model

	linkItems  []linkItem
	linkCursor int

	image *imageOverlay

	promptTitle  string
	promptHint   string
	promptKind   promptKind
	promptReturn overlayKind
	promptInput  textinput.Model

	bookmarkCursor int
	filterCursor   int

	// pendingClear requests a full terminal clear (tea.ClearScreen) with the
	// next command, used around iTerm2/sixel image overlays.
	pendingClear bool

	// autoBoard is an --board slug waiting for the board list (no valid
	// on-disk cache) before NSFW validation and catalog loading.
	autoBoard string
	// refreshBoardsAfterCatalog triggers a background boards.json refresh
	// after a fast --board startup that used the on-disk board cache.
	refreshBoardsAfterCatalog bool
	// kittySeq hands out unique 24-bit Kitty image IDs for the full overlay.
	kittySeq int
	// quitting suppresses new inline thumbnail work once quitCmd has run.
	quitting bool
	// inlineErrStatus is the exact footer status last set for a selected
	// post's failed inline thumbnail, so moving away can clear it again.
	inlineErrStatus string

	spinner spinner.Model
	loading bool
	status  string
	statusK statusKind
}

// NewModel builds the root model in its initial state. It performs no I/O;
// Init returns the commands that start the first data load.
func NewModel(opts Options) *Model {
	cfg := opts.Config
	cfg.Normalize()

	cfgPath := opts.ConfigPath
	if cfgPath == "" {
		if p, err := config.DefaultPath(); err == nil {
			cfgPath = p
		}
	}
	libPath := opts.LibraryPath
	if libPath == "" {
		libPath = config.LibraryPath(cfgPath)
	}
	lib := opts.Library
	if lib == nil {
		lib = library.New()
	}
	lib.Normalize()
	provider := opts.Provider
	if provider == nil {
		provider = api.NewDemoProvider()
	}
	mgr := opts.Media
	if mgr == nil {
		mgr = media.NewManager(media.Options{})
	}

	m := &Model{
		cfg:      cfg,
		cfgPath:  cfgPath,
		lib:      lib,
		libPath:  libPath,
		provider: provider,
		media:    mgr,
		rawOut:   opts.RawOutput,
		keys:     DefaultKeyMap(),
		help:     help.New(),
	}
	if m.rawOut == nil {
		m.rawOut = os.Stdout
	}
	m.styles = NewStyles(theme.Get(cfg.Theme))
	m.helpVP = viewport.New(0, 0)

	m.boards.vp = viewport.New(0, 0)
	m.boards.input = textinput.New()
	m.boards.input.Prompt = "/ "
	m.boards.input.Placeholder = "filter boards by name…"
	m.boards.input.CharLimit = 64

	m.catalog.vp = viewport.New(0, 0)
	m.catalog.input = textinput.New()
	m.catalog.input.Prompt = "/ "
	m.catalog.input.Placeholder = "filter threads by subject, text or number…"
	m.catalog.input.CharLimit = 96
	m.catalog.sort = cfg.DefaultSort

	m.paletteInput = textinput.New()
	m.paletteInput.Prompt = ":"
	m.paletteInput.Placeholder = "type a command…"
	m.paletteInput.CharLimit = 96

	m.settingsInput = textinput.New()
	m.settingsInput.Prompt = "> "
	m.settingsInput.Placeholder = "player command, e.g. mpv"
	m.settingsInput.CharLimit = 128

	m.promptInput = textinput.New()
	m.promptInput.CharLimit = 96

	m.thread.vp = viewport.New(0, 0)
	m.thread.newPosts = make(map[int]bool)
	m.thread.searchInput = textinput.New()
	m.thread.searchInput.Prompt = "/ "
	m.thread.searchInput.Placeholder = "search text, No., author, filename…"
	m.thread.searchInput.CharLimit = 96
	m.thread.wrapCache = make(map[wrapKey]*wrapEntry)

	initial := strings.ToLower(strings.TrimSpace(opts.InitialBoard))
	m.thread.board = initial
	if initial != "" {
		m.catalog.board = initial
		m.thread.board = initial
		usedCache := false
		if cp, ok := provider.(api.CachedBoardsProvider); ok {
			if boards, ok := cp.CachedBoards(); ok && len(boards) > 0 {
				usedCache = true
				// Fast --board startup: validate NSFW status from the valid
				// on-disk cache immediately and fetch the catalog first.
				m.boards.all = boards
				m.boards.loaded = true
				m.rebuildBoards()
				if m.isHiddenNSFWBoard(initial) {
					m.catalog.board = ""
					m.thread.board = ""
					m.view = viewBoards
					m.boards.loading = true
					m.setStatus("NSFW boards are hidden — press n on the board picker to show them", statusInfo)
				} else {
					m.catalog.loading = true
					m.view = viewCatalog
					m.refreshBoardsAfterCatalog = true
				}
			}
		}
		if !usedCache {
			// No usable board cache: load boards first, then validate NSFW and
			// open the catalog from onBoardsLoaded.
			m.autoBoard = initial
			m.view = viewBoards
			m.boards.loading = true
		}
	} else {
		m.boards.loading = true
		m.view = viewBoards
	}
	m.loading = true

	sp := spinner.New()
	sp.Spinner = spinner.Dot
	m.spinner = sp
	m.applyTheme()
	return m
}

// applyTheme refreshes every derived style after a theme or settings change.
func (m *Model) applyTheme() {
	m.styles = NewStyles(theme.Get(m.cfg.Theme))
	body := m.styles.Body
	surface := m.styles.Surface
	panel := m.styles.Panel

	for _, ti := range []*textinput.Model{&m.boards.input, &m.catalog.input, &m.thread.searchInput, &m.paletteInput, &m.settingsInput, &m.promptInput} {
		m.styleInput(ti, body)
	}
	// Inputs that live inside overlays use the overlay surface.
	m.styleInput(&m.paletteInput, surface)
	m.styleInput(&m.settingsInput, surface)
	m.styleInput(&m.promptInput, surface)

	m.help.Width = 0
	m.help.Styles.ShortKey = panel.accentBold()
	m.help.Styles.ShortDesc = panel.muted()
	m.help.Styles.ShortSeparator = panel.muted()
	m.help.Styles.FullKey = surface.accentBold()
	m.help.Styles.FullDesc = surface.plain()
	m.help.Styles.FullSeparator = surface.muted()
	m.help.Styles.Ellipsis = surface.muted()
	m.spinner.Style = lipgloss.NewStyle()
}

func (m *Model) styleInput(ti *textinput.Model, base st) {
	ti.TextStyle = base.plain()
	ti.PromptStyle = base.accentBold()
	ti.PlaceholderStyle = base.italicMuted()
	ti.CompletionStyle = base.muted()
	ti.Cursor.Style = base.accentBold()
}

func (m *Model) syncLoading() {
	m.loading = m.boards.loading || m.catalog.loading || m.thread.loading || m.thread.refreshing
}

// startLoading recomputes the loading flag and makes sure the spinner is
// ticking when work begins.
func (m *Model) startLoading(cmds ...tea.Cmd) tea.Cmd {
	was := m.loading
	m.syncLoading()
	if !was && m.loading {
		cmds = append(cmds, m.spinner.Tick)
	}
	return tea.Batch(cmds...)
}

func (m *Model) setStatus(text string, kind statusKind) {
	m.status = text
	m.statusK = kind
}

// cooldownRemaining reports the provider's remaining Retry-After window, if
// it exposes one (LiveProvider does; DemoProvider never cools down).
func (m *Model) cooldownRemaining() time.Duration {
	cp, ok := m.provider.(api.CooldownReporter)
	if !ok {
		return 0
	}
	return cp.RetryAfter()
}

// blockDuringCooldown refuses a manual refresh while a 429 Retry-After window
// is active, explaining the remaining wait in the footer immediately instead
// of starting a request that would block inside the provider's backoff gate.
func (m *Model) blockDuringCooldown() bool {
	d := m.cooldownRemaining()
	if d <= 0 {
		return false
	}
	m.setStatus("Rate limited — wait "+api.FormatRetryAfter(d)+" before retrying", statusErr)
	return true
}

// Init starts the initial asynchronous load.
//
// Fast path: NewModel already loaded and NSFW-validated a non-expired board
// cache, so the catalog request goes out immediately (first in the 1 req/sec
// queue) and boards.json is refreshed in the background afterwards.
// Otherwise the board list is fetched first, validated, and the catalog is
// opened from onBoardsLoaded.
func (m *Model) Init() tea.Cmd {
	if m.view == viewCatalog && m.catalog.board != "" {
		return tea.Batch(m.spinner.Tick, m.loadCatalogCmd(m.catalog.board))
	}
	return tea.Batch(m.spinner.Tick, m.loadBoardsCmd())
}

// Update implements tea.Model. It wraps update to attach cleanup commands
// (full-screen clears around iTerm2/sixel overlays) to whichever command path
// ran.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	model, cmd := m.update(msg)
	if m.pendingClear {
		m.pendingClear = false
		cmd = tea.Batch(tea.ClearScreen, cmd)
	}
	// Inline thumbnail scheduling/teardown runs after every message so
	// scrolling, selection changes, refreshes, config toggles and resizes all
	// keep the lazy fetch window in sync without threading commands through
	// every view helper.
	if extra := m.afterUpdateInline(); extra != nil {
		cmd = tea.Batch(cmd, extra)
	}
	m.maybeShowResetHint()
	// A selected post's full inline-load error may need extra footer lines;
	// reflow the body height after every update so the layout stays exact.
	if extra := m.syncBodyHeight(); extra != nil {
		cmd = tea.Batch(cmd, extra)
	}
	return model, cmd
}

func (m *Model) update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		return m, m.resize(msg.Width, msg.Height)

	case quitAfterCleanupMsg:
		return m, tea.Quit

	case boardsLoadedMsg:
		return m, m.onBoardsLoaded(msg)
	case catalogLoadedMsg:
		return m, m.onCatalogLoaded(msg)
	case threadLoadedMsg:
		return m, m.onThreadLoaded(msg)
	case imageLoadedMsg:
		return m, m.onImageLoaded(msg)
	case imageRenderedMsg:
		return m, m.onImageRendered(msg)
	case externalOpenedMsg:
		return m, m.onExternalOpened(msg)
	case inlineThumbLoadedMsg:
		return m, m.onInlineLoaded(msg)
	case inlineThumbRenderedMsg:
		return m, m.onInlineRendered(msg)
	case configSavedMsg:
		if msg.err != nil {
			m.setStatus("Could not save config: "+msg.err.Error(), statusErr)
		}
		return m, nil
	case librarySavedMsg:
		if msg.err != nil {
			m.setStatus("Could not save library: "+msg.err.Error(), statusErr)
		}
		return m, nil

	case spinner.TickMsg:
		if !m.loading {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case cursor.BlinkMsg:
		return m, m.forwardBlink()

	case tea.KeyMsg:
		return m.handleKey(msg)

	case tea.MouseMsg:
		return m.handleMouse(msg)
	}
	return m, nil
}

// forwardBlink routes cursor blink messages to whichever text input is
// currently focused.
func (m *Model) forwardBlink() tea.Cmd {
	var cmd tea.Cmd
	switch {
	case m.overlay == overlayPalette:
		m.paletteInput, cmd = m.paletteInput.Update(cursor.BlinkMsg{})
	case m.overlay == overlaySettings && m.settingsEditing:
		m.settingsInput, cmd = m.settingsInput.Update(cursor.BlinkMsg{})
	case m.overlay == overlayPrompt:
		m.promptInput, cmd = m.promptInput.Update(cursor.BlinkMsg{})
	case m.overlay == overlayNone && m.view == viewBoards && m.boards.searching:
		m.boards.input, cmd = m.boards.input.Update(cursor.BlinkMsg{})
	case m.overlay == overlayNone && m.view == viewCatalog && m.catalog.searching:
		m.catalog.input, cmd = m.catalog.input.Update(cursor.BlinkMsg{})
	case m.overlay == overlayNone && m.view == viewThread && m.thread.searching:
		m.thread.searchInput, cmd = m.thread.searchInput.Update(cursor.BlinkMsg{})
	}
	return cmd
}

// ---- Async result handlers -------------------------------------------------

func (m *Model) onBoardsLoaded(msg boardsLoadedMsg) tea.Cmd {
	m.boards.loading = false
	if msg.err != nil {
		m.boards.err = msg.err
		if !m.boards.loaded {
			m.setStatus(errorStatus("Failed to load boards: ", msg.err), statusErr)
			m.renderBoards()
		}
		m.syncLoading()
		return nil
	}
	m.boards.err = nil
	m.boards.all = msg.boards
	m.boards.loaded = true
	m.rebuildBoards()

	// --board without a valid cache: the board list has now arrived, so the
	// NSFW check can run and the catalog can be requested (one limiter slot
	// later, but safely on the UI goroutine).
	if m.autoBoard != "" {
		board := m.autoBoard
		m.autoBoard = ""
		if m.isHiddenNSFWBoard(board) {
			m.catalog.board = ""
			m.thread.board = ""
			m.view = viewBoards
			m.setStatus("NSFW boards are hidden — press n on the board picker to show them", statusInfo)
			m.rebuildBoards()
			m.syncLoading()
			return nil
		}
		return m.startCatalog(board)
	}

	// Safety net: if the current catalog board is hidden NSFW, drop back to
	// the picker instead of showing it.
	if m.catalog.board != "" && m.isHiddenNSFWBoard(m.catalog.board) {
		m.catalog.board = ""
		m.catalog.loading = false
		m.catalog.loaded = false
		m.catalog.threads = nil
		m.catalog.visible = nil
		m.thread.board = ""
		m.view = viewBoards
		m.setStatus("NSFW boards are hidden — press n on the board picker to show them", statusInfo)
		m.rebuildBoards()
	}
	if m.overlay == overlayPalette {
		m.rebuildPalette()
	}
	return m.startLoading()
}

// scheduleBoardRefresh starts the background boards.json refresh that follows
// a fast --board startup using the on-disk cache.
func (m *Model) scheduleBoardRefresh() tea.Cmd {
	if !m.refreshBoardsAfterCatalog {
		return nil
	}
	m.refreshBoardsAfterCatalog = false
	if m.boards.loading || m.boards.loaded == false {
		return nil
	}
	m.boards.loading = true
	return m.loadBoardsCmd()
}

func (m *Model) onCatalogLoaded(msg catalogLoadedMsg) tea.Cmd {
	if msg.board != m.catalog.board {
		// Stale response for a board we already left.
		return nil
	}
	c := &m.catalog
	wasLoaded := c.loaded
	c.loading = false
	if msg.err != nil {
		c.err = msg.err
		if !wasLoaded {
			c.threads = nil
			c.visible = nil
		}
		m.setStatus(errorStatus("Failed to load catalog: ", msg.err), statusErr)
		m.renderCatalog()
		return m.startLoading(m.scheduleBoardRefresh())
	}
	c.err = nil
	c.threads = msg.threads
	c.loaded = true
	m.rebuildCatalog()
	m.renderCatalog()
	m.scrollCatalogCursorIntoView()
	if wasLoaded {
		m.setStatus(fmt.Sprintf("Catalog refreshed · %d threads", len(c.threads)), statusOK)
	} else {
		m.setStatus(fmt.Sprintf("Loaded %d threads from /%s/", len(c.threads), c.board), statusOK)
	}
	return m.startLoading(m.scheduleBoardRefresh())
}

func (m *Model) onThreadLoaded(msg threadLoadedMsg) tea.Cmd {
	t := &m.thread
	if msg.board != t.board || msg.no != t.no {
		return nil // stale response from a thread we already left
	}
	// The user backed out while the request was in flight.
	if m.view != viewThread {
		t.loading = false
		t.refreshing = false
		m.syncLoading()
		return nil
	}
	t.loading = false
	t.refreshing = false

	noLabel := fmt.Sprintf("No.%d", t.no)
	if msg.err != nil {
		if errors.Is(msg.err, api.ErrNotFound) {
			t.notFound = true
			t.err = nil
			if !msg.refresh {
				t.posts = nil
				t.loaded = false
			}
			m.setStatus(noLabel+" is gone — 404 Not Found (pruned or archived)", statusErr)
		} else {
			t.err = msg.err
			if !msg.refresh {
				t.posts = nil
				t.loaded = false
			}
			m.setStatus(errorStatus("Failed to load thread: ", msg.err), statusErr)
		}
		m.renderThread()
		m.scrollThreadToSelected(false)
		m.syncLoading()
		return nil
	}

	th := msg.thread
	if th == nil || len(th.Posts) == 0 {
		t.notFound = true
		t.err = nil
		m.setStatus(noLabel+" returned no posts (pruned or archived)", statusErr)
		m.renderThread()
		m.syncLoading()
		return nil
	}
	t.notFound = false
	t.err = nil
	if sub := th.Subject(); sub != "" && sub != "No subject" {
		t.subject = sub
	}

	if !msg.refresh || !t.loaded {
		// Initial load.
		prevRead := m.lib.LastRead(t.board, t.no)
		t.posts = th.Posts
		t.loaded = true
		t.newPosts = make(map[int]bool)
		if prevRead > 0 {
			for _, p := range t.posts {
				if p.No > prevRead {
					t.newPosts[p.No] = true
				}
			}
		}
		t.selected = 0
		m.recomputeThreadSearch()
		m.renderThread()
		m.scrollThreadToSelected(true)
		m.setStatus(fmt.Sprintf("Loaded %s · %d posts", noLabel, len(t.posts)), statusOK)
	} else {
		// Refresh: merge fresh posts, remember which ones are new to us.
		existing := make(map[int]bool, len(t.posts))
		for _, p := range t.posts {
			existing[p.No] = true
		}
		selectedNo := 0
		if t.selected >= 0 && t.selected < len(t.posts) {
			selectedNo = t.posts[t.selected].No
		}
		newCount := 0
		for _, p := range th.Posts {
			if !existing[p.No] {
				t.newPosts[p.No] = true
				newCount++
			}
		}
		t.posts = th.Posts
		m.pruneInlinePosts()
		// Keep the cursor on the same post when possible.
		t.selected = 0
		for i, p := range t.posts {
			if p.No == selectedNo {
				t.selected = i
				break
			}
		}
		m.recomputeThreadSearch()
		m.renderThread()
		m.scrollThreadToSelected(false)
		if newCount > 0 {
			m.setStatus(fmt.Sprintf("Loaded %d new post%s", newCount, plural(newCount)), statusOK)
		} else {
			m.setStatus("No new posts — thread is up to date", statusInfo)
		}
		// Persist how far the user has now seen.
		if cmd := m.commitThreadRead(); cmd != nil {
			m.syncLoading()
			return cmd
		}
	}
	m.syncLoading()
	return nil
}

func (m *Model) onExternalOpened(msg externalOpenedMsg) tea.Cmd {
	if msg.err != nil {
		m.setStatus("Could not open "+msg.label+": "+msg.err.Error(), statusErr)
		return nil
	}
	// Browser actions pass the canonical URL as both label and path so the
	// footer shows a concise "Opened https://…" confirmation. Media/external
	// link opens keep their descriptive "Opened <label> externally" wording.
	if msg.label == msg.path && (strings.HasPrefix(msg.path, "https://") || strings.HasPrefix(msg.path, "http://")) {
		m.setStatus("Opened "+msg.path, statusOK)
		return nil
	}
	m.setStatus("Opened "+msg.label+" externally", statusOK)
	return nil
}

// errorStatus formats a rate-limit error as the standalone footer message
// requested for 429/Retry-After responses, and prefixes other errors.
func errorStatus(prefix string, err error) string {
	if _, ok := api.AsRateLimitError(err); ok {
		return userError(err)
	}
	return prefix + userError(err)
}

func userError(err error) string {
	if rl, ok := api.AsRateLimitError(err); ok {
		return "Rate limited — retry in " + api.FormatRetryAfter(rl.RetryAfter)
	}
	switch {
	case errors.Is(err, api.ErrNotFound):
		return "404 Not Found (thread pruned or archived)"
	case errors.Is(err, api.ErrRateLimited):
		return "Rate limited — wait a moment, then retry"
	case errors.Is(err, context.DeadlineExceeded):
		return "request timed out"
	case errors.Is(err, context.Canceled):
		return "request canceled"
	default:
		return err.Error()
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}

// ---- Key and mouse dispatch --------------------------------------------------

func (m *Model) handleKey(msg tea.KeyMsg) (tea.Model, tea.Cmd) {
	if msg.String() == "ctrl+c" {
		return m, m.quitCmd()
	}
	if m.overlay != overlayNone {
		return m, m.handleOverlayKey(msg)
	}

	// A focused search box owns every key except the global quit shortcut.
	switch {
	case m.view == viewBoards && m.boards.searching:
		return m, m.updateBoardsSearchKey(msg)
	case m.view == viewCatalog && m.catalog.searching:
		return m, m.updateCatalogSearchKey(msg)
	case m.view == viewThread && m.thread.searching:
		return m, m.updateThreadSearchKey(msg)
	}

	// Global shortcuts.
	switch {
	case key.Matches(msg, m.keys.Quit):
		return m, m.quitCmd()
	case key.Matches(msg, m.keys.Help):
		return m, m.openHelp()
	case key.Matches(msg, m.keys.Palette):
		return m, m.openPalette()
	case key.Matches(msg, m.keys.Settings):
		return m, m.openSettings()
	case key.Matches(msg, m.keys.Bookmarks):
		return m, m.openBookmarks()
	}

	switch m.view {
	case viewBoards:
		return m, m.updateBoardsKey(msg)
	case viewCatalog:
		return m, m.updateCatalogKey(msg)
	case viewThread:
		return m, m.updateThreadKey(msg)
	}
	return m, nil
}

// quitCmd commits read state and exits. If an image overlay with a visible
// Kitty placement, iTerm2 image or sixel graphic is open, the overlay is first
// closed so the cleanup escape (Kitty delete / ClearScreen) is carried by one
// final rendered frame; the actual quit follows a few milliseconds later.
func (m *Model) quitCmd() tea.Cmd {
	m.quitting = true
	var cmds []tea.Cmd
	if cmd := m.commitThreadRead(); cmd != nil {
		cmds = append(cmds, cmd)
	}
	imageCleanup := m.image != nil && m.imageNeedsCleanup()
	inlineCleanup := m.view == viewThread && m.inlineHasActiveKitty()
	if imageCleanup || inlineCleanup {
		if m.overlay != overlayNone {
			m.closeOverlay() // queues Kitty delete / ClearScreen for the overlay
		}
		if inlineCleanup {
			m.cleanupInlineBeforeQuit()
		}
		cmds = append(cmds, tea.Tick(40*time.Millisecond, func(time.Time) tea.Msg { return quitAfterCleanupMsg{} }))
		return tea.Batch(cmds...)
	}
	cmds = append(cmds, tea.Quit)
	return tea.Batch(cmds...)
}

func (m *Model) handleMouse(msg tea.MouseMsg) (tea.Model, tea.Cmd) {
	if m.overlay != overlayNone {
		return m, nil
	}
	if msg.Action != tea.MouseActionPress {
		return m, nil
	}
	switch msg.Button {
	case tea.MouseButtonWheelUp:
		return m, m.wheel(-1)
	case tea.MouseButtonWheelDown:
		return m, m.wheel(1)
	case tea.MouseButtonLeft:
		if msg.Y < 1 || msg.Y > m.bodyHeight {
			return m, nil
		}
		return m, m.click(msg.Y - 1)
	}
	return m, nil
}

// wheel scrolls the active view by one step (one item for lists, three lines
// for threads). Positive delta scrolls down.
func (m *Model) wheel(delta int) tea.Cmd {
	switch m.view {
	case viewBoards:
		m.moveBoardCursor(delta)
	case viewCatalog:
		m.moveCatalogCursor(delta)
	case viewThread:
		m.scrollThreadLines(delta * 3)
	}
	return nil
}

// click handles a left click on a body row (0-based within the body area).
func (m *Model) click(row int) tea.Cmd {
	switch m.view {
	case viewBoards:
		return m.clickBoards(row)
	case viewCatalog:
		return m.clickCatalog(row)
	case viewThread:
		return m.clickThread(row)
	}
	return nil
}

// ---- Layout & rendering ------------------------------------------------------

func (m *Model) resize(w, h int) tea.Cmd {
	m.width, m.height = w, h
	m.bodyHeight = h - 2
	if m.bodyHeight < 1 {
		m.bodyHeight = 1
	}

	m.boards.vp.Width = w
	m.boards.vp.Height = m.bodyHeight
	m.catalog.vp.Width = w
	m.catalog.vp.Height = m.bodyHeight
	m.thread.vp.Width = w
	m.thread.vp.Height = m.bodyHeight

	inputWidth := w - 8
	if inputWidth < 10 {
		inputWidth = 10
	}
	m.boards.input.Width = inputWidth
	m.catalog.input.Width = inputWidth
	m.thread.searchInput.Width = inputWidth
	m.paletteInput.Width = clampInt(w-30, 10, 80)
	m.settingsInput.Width = clampInt(w-40, 10, 60)
	m.promptInput.Width = clampInt(w-30, 10, 60)

	m.helpVP.Width = clampInt(w-8, 10, 110)
	m.helpVP.Height = clampInt(m.bodyHeight-2, 3, 40)

	var cmds []tea.Cmd
	// Re-render every view that has content so wrapped lines follow the new
	// width; only the active view is strictly required, but keeping the
	// others fresh avoids stale layouts when switching back.
	if m.boards.loaded || len(m.boards.all) > 0 {
		m.renderBoards()
		m.scrollBoardCursorIntoView()
	}
	if m.catalog.board != "" {
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	if m.thread.loaded || len(m.thread.posts) > 0 || m.thread.notFound {
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
	switch m.overlay {
	case overlayHelp:
		m.renderHelp()
	case overlayPalette:
		m.rebuildPalette()
	case overlayLinkPicker:
		// Link items keep their targets; nothing to recompute on resize.
	case overlayImage:
		if cmd := m.rerenderImage(); cmd != nil {
			cmds = append(cmds, cmd)
		}
	}
	return tea.Batch(cmds...)
}

// View implements tea.Model.
func (m *Model) View() string {
	if m.width <= 0 || m.height <= 0 {
		return "Loading chantty…"
	}
	if m.width < minWidth || m.height < minHeight {
		msg := fmt.Sprintf("Terminal too small (%dx%d).\nchantty needs at least %dx%d.\nPlease resize or press q to quit.", m.width, m.height, minWidth, minHeight)
		return lipgloss.Place(m.width, m.height, lipgloss.Center, lipgloss.Center, msg)
	}
	header := m.renderHeader()
	body := m.renderBody()
	footer := m.renderFooter()
	return header + "\n" + body + "\n" + footer
}

// queueControl writes zero-width terminal protocol sequences (Kitty
// transmit/delete, OSC 52 clipboard) immediately through the shared output
// writer. Writing them directly instead of embedding them in View() output
// guarantees they are not lost when Bubble Tea's renderer coalesces or
// overwrites an unflushed frame. The writer passed by main is mutex-guarded
// against renderer flushes; kitty transmit precedes the next rendered frame
// that carries its placeholder cells because queueControl runs during Update,
// before Bubble Tea calls View.
func (m *Model) queueControl(seq string) {
	if seq == "" || m.rawOut == nil {
		return
	}
	_, _ = io.WriteString(m.rawOut, seq)
}

func (m *Model) isHiddenNSFWBoard(board string) bool {
	if m.cfg.ShowNSFW {
		return false
	}
	b := m.lookupBoard(board)
	return b != nil && b.NSFW()
}

func (m *Model) lookupBoard(slug string) *models.Board {
	for i := range m.boards.all {
		if m.boards.all[i].Board == slug {
			return &m.boards.all[i]
		}
	}
	return nil
}

func (m *Model) renderHeader() string {
	p := m.styles.Panel
	parts := []rowPart{{Text: " chantty", Style: p.accentBold()}}
	switch m.view {
	case viewBoards:
		parts = append(parts, rowPart{"  Boards", p.bold()})
	case viewCatalog:
		parts = append(parts,
			rowPart{"  /" + m.catalog.board + "/", p.bold()},
			rowPart{"  Catalog", p.muted()},
		)
	case viewThread:
		parts = append(parts,
			rowPart{"  /" + m.thread.board + "/", p.bold()},
			rowPart{"  Thread", p.muted()},
			rowPart{"  No." + strconv.Itoa(m.thread.no), p.accentBold()},
		)
		if m.thread.notFound {
			parts = append(parts, rowPart{"  [404 PRUNED/ARCHIVED]", p.redBold()})
		} else if m.thread.loaded && len(m.thread.posts) > 0 {
			op := m.thread.posts[0]
			if op.Sticky {
				parts = append(parts, rowPart{"  [PINNED]", p.accent2().Bold(true)})
			}
			if op.Closed {
				parts = append(parts, rowPart{"  [LOCKED]", p.yellowBold()})
			}
			if op.Archived {
				parts = append(parts, rowPart{"  [ARCHIVED]", p.redBold()})
			}
		}
	}
	if m.provider.IsDemo() {
		parts = append(parts, rowPart{"  [DEMO]", p.accent2().Bold(true)})
	} else {
		parts = append(parts, rowPart{"  [LIVE]", p.green().Bold(true)})
	}
	board := m.catalog.board
	if m.view == viewThread {
		board = m.thread.board
	}
	if b := m.lookupBoard(board); b != nil && b.NSFW() {
		parts = append(parts, rowPart{"  [NSFW]", p.redBold()})
	}
	if m.loading {
		parts = append(parts, rowPart{"  " + m.spinner.View(), p.accent()})
	}

	var right []rowPart
	if m.provider.IsDemo() {
		right = append(right, rowPart{"offline · no network ", p.muted()})
	} else {
		right = append(right, rowPart{"live · 1 req/s · a.4cdn.org ", p.muted()})
	}
	return renderRowLR(m.width, p.plain(), parts, right)
}

type helpItem struct {
	Key  string
	Desc string
}

func (m *Model) footerHelpItems() []helpItem {
	if m.overlay != overlayNone {
		switch m.overlay {
		case overlayHelp:
			return []helpItem{{"Tab", "view"}, {"j/k", "scroll"}, {"Esc", "close"}}
		case overlayPalette:
			return []helpItem{{"type", "filter"}, {"↑/↓", "select"}, {"enter", "run"}, {"esc", "close"}}
		case overlaySettings:
			if m.settingsEditing {
				return []helpItem{{"enter", "apply"}, {"esc", "cancel"}}
			}
			return []helpItem{{"j/k", "select"}, {"←/→", "change"}, {"enter", "edit/cycle"}, {"esc", "close"}}
		case overlayLinkPicker:
			return []helpItem{{"j/k", "select"}, {"1-9/enter", "jump"}, {"esc", "close"}}
		case overlayImage:
			return []helpItem{{"t", "thumb/full"}, {"o", "open externally"}, {"y", "copy URL"}, {"esc", "close"}}
		case overlayPrompt:
			return []helpItem{{"enter", "submit"}, {"esc", "cancel"}}
		case overlayBookmarks:
			return []helpItem{{"j/k", "select"}, {"enter", "open"}, {"x", "remove"}, {"esc", "close"}}
		case overlayFilters:
			return []helpItem{{"j/k", "select"}, {"enter", "add/toggle"}, {"x", "remove"}, {"esc", "close"}}
		}
	}
	switch m.view {
	case viewBoards:
		if m.boards.searching {
			return []helpItem{{"type", "filter"}, {"enter", "apply"}, {"esc", "clear"}}
		}
		return []helpItem{{"enter", "open"}, {"/", "search"}, {"f", "favorite"}, {"n", "NSFW"}, {"?", "help"}, {"q", "quit"}}
	case viewCatalog:
		if m.catalog.searching {
			return []helpItem{{"type", "filter"}, {"enter", "apply"}, {"esc", "clear"}}
		}
		return []helpItem{{"enter", "open"}, {"/", "search"}, {"s", "sort"}, {"b", "bookmark"}, {"o", "browser"}, {"r", "refresh"}, {"?", "help"}}
	case viewThread:
		if m.thread.searching {
			return []helpItem{{"type", "search"}, {"enter", "keep"}, {"esc", "clear"}}
		}
		// Ordered by priority so "i image" and "I thumbs" stay visible on
		// narrower terminals or when a long status message takes footer space.
		return []helpItem{
			{"enter", "links"}, {"i", "image"}, {"I", "thumbs"}, {"R", "replies"}, {"u", "back"},
			{"b", "bookmark"}, {"x", "spoilers"}, {"y", "copy URL"}, {"o", "browser"}, {"r", "refresh"},
		}
	}
	return nil
}

func (m *Model) footerHelp(avail int) string {
	p := m.styles.Panel
	var sb strings.Builder
	used := 0
	for _, it := range m.footerHelpItems() {
		segW := runewidth.StringWidth(it.Key) + 1 + runewidth.StringWidth(it.Desc)
		sepW := 0
		if used > 0 {
			sepW = 3
		}
		if used+sepW+segW > avail {
			break
		}
		if used > 0 {
			sb.WriteString(p.muted().Render(" · "))
			used += 3
		}
		sb.WriteString(p.accentBold().Render(it.Key))
		sb.WriteString(p.plain().Render(" " + it.Desc))
		used += segW
	}
	return sb.String() + p.plain().Render(strings.Repeat(" ", maxInt(0, avail-used)))
}

// footerLeft renders the left side of the footer. The thread view swaps its
// key hints for a live search line while an in-thread search is active.
func (m *Model) footerLeft(avail int) string {
	if m.overlay == overlayNone && m.view == viewThread && (m.thread.searching || m.thread.searchQuery != "") {
		return m.threadSearchFooter(avail)
	}
	return m.footerHelp(avail)
}

// threadSearchFooter shows the thread search input (or committed query), the
// match counter ("2/7") and short hints, fitted into avail cells.
func (m *Model) threadSearchFooter(avail int) string {
	p := m.styles.Panel
	t := &m.thread
	if avail <= 0 {
		return ""
	}
	counter := fmt.Sprintf("%d/%d", 0, len(t.searchMatches))
	if len(t.searchMatches) > 0 {
		counter = fmt.Sprintf("%d/%d", t.searchCur+1, len(t.searchMatches))
	}
	counterW := runewidth.StringWidth(counter)
	left := ""
	if t.searching {
		// textinput pads its view to Width; trim the padding so the hints can
		// follow the placeholder/query on the footer line.
		left = strings.TrimRight(t.searchInput.View(), " ")
	} else {
		left = p.accentBold().Render("/") + p.plain().Render(truncate(t.searchQuery, maxInt(1, avail-12)))
	}
	// Reserve room for the counter and separators; truncate the input view if
	// the footer is very narrow.
	maxLeft := maxInt(4, avail-counterW-2)
	if lipgloss.Width(left) > maxLeft {
		left = p.plain().Render(truncate(stripANSI(left), maxLeft))
	}
	var sb strings.Builder
	used := 0
	sb.WriteString(left)
	used += lipgloss.Width(left)
	sb.WriteString(p.muted().Render("  "))
	used += 2
	sb.WriteString(p.accentBold().Render(counter))
	used += counterW
	hints := "  n/N next/prev · Esc clear"
	if used+runewidth.StringWidth(hints) <= avail {
		sb.WriteString(p.muted().Render(hints))
		used += runewidth.StringWidth(hints)
	}
	if used < avail {
		sb.WriteString(p.plain().Render(strings.Repeat(" ", avail-used)))
	}
	return sb.String()
}

// inlineErrorFooterLines returns the wrapped footer lines that show the full
// inline thumbnail load error for the selected post (or after pressing i).
// nil means the normal single-line footer applies.
func (m *Model) inlineErrorFooterLines() []string {
	if m.width <= 0 || m.statusK != statusErr || m.inlineErrStatus == "" || m.status != m.inlineErrStatus {
		return nil
	}
	p := m.styles.Panel
	st := p.redBold()
	wrapped := wrapPlainLines(m.status, maxInt(8, m.width-2))
	lines := make([]string, 0, len(wrapped)+1)
	for _, l := range wrapped {
		lines = append(lines, padTo(" "+st.Render(l), m.width, p.plain()))
	}
	// Keep a minimal actionable hint at the end of the error block so the
	// full transport error and the way out stay visible together.
	hint := " " + p.accentBold().Render("I") + p.plain().Render(" hide thumbs") + p.muted().Render(" · ") +
		p.accentBold().Render("i") + p.plain().Render(" viewer")
	lines = append(lines, padTo(hint, m.width, p.plain()))
	return lines
}

// footerLineCount reports how many terminal rows the footer currently needs.
func (m *Model) footerLineCount() int {
	if lines := m.inlineErrorFooterLines(); len(lines) > 0 {
		return len(lines)
	}
	return 1
}

// syncBodyHeight keeps bodyHeight in sync with the header (1 row) and the
// footer (normally 1 row; more when a full inline error is wrapped). It
// returns a command only when an open image overlay had to be re-rendered for
// the new body height.
func (m *Model) syncBodyHeight() tea.Cmd {
	if m.width <= 0 || m.height <= 0 {
		return nil
	}
	h := m.height - 1 - m.footerLineCount()
	if h < 1 {
		h = 1
	}
	if h == m.bodyHeight {
		return nil
	}
	m.bodyHeight = h
	m.boards.vp.Height = h
	m.catalog.vp.Height = h
	m.thread.vp.Height = h
	m.helpVP.Height = clampInt(h-2, 3, 40)
	if m.boards.loaded || len(m.boards.all) > 0 {
		m.renderBoards()
		m.scrollBoardCursorIntoView()
	}
	if m.catalog.board != "" {
		m.renderCatalog()
		m.scrollCatalogCursorIntoView()
	}
	if m.thread.loaded || len(m.thread.posts) > 0 || m.thread.notFound {
		m.renderThread()
		m.scrollThreadToSelected(false)
	}
	if m.overlay == overlayImage {
		if cmd := m.rerenderImage(); cmd != nil {
			return cmd
		}
	}
	return nil
}

func (m *Model) renderFooter() string {
	p := m.styles.Panel
	if m.width <= 0 {
		return ""
	}
	if lines := m.inlineErrorFooterLines(); len(lines) > 0 {
		return strings.Join(lines, "\n")
	}
	if m.status == "" {
		return " " + m.footerLeft(maxInt(0, m.width-2)) + p.plain().Render(" ")
	}
	status := m.status
	statusW := runewidth.StringWidth(status) + 2
	// Long error messages (for example full media transport errors) may use
	// the full footer width and hide the key hints instead of being cut at
	// width-14, so the underlying cause stays readable.
	limit := m.width - 12
	maxText := m.width - 14
	if m.statusK == statusErr {
		limit = m.width - 1
		maxText = m.width - 3
	}
	if statusW > limit {
		status = truncate(status, maxInt(0, maxText))
		statusW = runewidth.StringWidth(status) + 2
	}
	var st lipgloss.Style
	switch m.statusK {
	case statusOK:
		st = p.green().Bold(true)
	case statusErr:
		st = p.redBold()
	default:
		st = p.yellow()
	}
	helpW := m.width - statusW - 1
	var sb strings.Builder
	sb.WriteString(" ")
	if helpW > 0 {
		sb.WriteString(m.footerLeft(helpW - 1))
		sb.WriteString(" ")
	}
	sb.WriteString(st.Render(" " + status + " "))
	return padTo(sb.String(), m.width, p.plain())
}

// renderBody renders the active view or overlay into exactly bodyHeight
// lines, each spanning the full terminal width.
func (m *Model) renderBody() string {
	if m.overlay != overlayNone {
		return m.renderOverlay()
	}
	switch m.view {
	case viewBoards:
		return m.fitBody(m.boards.vp.View())
	case viewCatalog:
		return m.fitBody(m.catalog.vp.View())
	case viewThread:
		return m.fitBody(m.thread.vp.View())
	}
	return m.fitBody("")
}

func (m *Model) fitBody(content string) string {
	return m.fitLines(strings.Split(content, "\n"))
}

// fitLines forces lines into an exact bodyHeight x width block, filling with
// the theme background.
func (m *Model) fitLines(lines []string) string {
	if len(lines) > m.bodyHeight {
		lines = lines[:m.bodyHeight]
	}
	out := make([]string, m.bodyHeight)
	fill := m.styles.Body.plain()
	blank := fill.Render(strings.Repeat(" ", m.width))
	for i := 0; i < m.bodyHeight; i++ {
		var ln string
		if i < len(lines) {
			ln = lines[i]
		}
		// Viewports pad short content with plain unstyled spaces. Re-fill
		// whitespace-only rows with the theme's Body background so trailing
		// rows match populated rows (important on semi-transparent terminals).
		// Raw graphics lines (sixel/iTerm2) contain ESC bytes and never match
		// this check, so they are kept verbatim.
		if strings.TrimSpace(ln) == "" {
			out[i] = blank
			continue
		}
		if lipgloss.Width(ln) > m.width {
			ln = truncateStyled(ln, m.width)
		}
		out[i] = padTo(ln, m.width, fill)
	}
	return strings.Join(out, "\n")
}

// truncateStyled is only a safety net; layout code truncates plain text
// before styling so this is practically never hit.
func truncateStyled(s string, width int) string {
	if width <= 0 {
		return ""
	}
	if lipgloss.Width(s) <= width {
		return s
	}
	// Fall back to plain truncation of the visible text.
	return truncate(stripANSI(s), width)
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
