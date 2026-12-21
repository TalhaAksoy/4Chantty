package tui

import (
	"bytes"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/charmbracelet/bubbles/cursor"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"

	"chantty/internal/api"
	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
	"chantty/internal/models"
	"chantty/internal/parser"
)

// fakeOpener records external-open requests without launching anything.
type fakeOpener struct {
	mu          sync.Mutex
	targets     []string
	players     []string
	playersUsed []string
	err         error
}

func (f *fakeOpener) Open(target, player string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets = append(f.targets, target)
	f.players = append(f.players, player)
	return f.err
}

func (f *fakeOpener) calls() (targets, players []string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]string{}, f.targets...), append([]string{}, f.players...)
}

// rawSink captures zero-width protocol output (Kitty, OSC 52) written by the
// model through Options.RawOutput.
type rawSink struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (r *rawSink) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.Write(p)
}

func (r *rawSink) String() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.buf.String()
}

// take returns everything written since the previous take and resets the sink.
func (r *rawSink) take() string {
	r.mu.Lock()
	defer r.mu.Unlock()
	s := r.buf.String()
	r.buf.Reset()
	return s
}

// harness wraps a Model wired to offline demo data and temp config/library
// files. Tests drive Update directly with typed messages and flattened Cmds.
type harness struct {
	t        *testing.T
	m        *Model
	dir      string
	cfgPath  string
	libPath  string
	provider *api.DemoProvider
	opener   *fakeOpener
	cacheDir string
	raw      *rawSink
}

func newHarness(t *testing.T, initialBoard string) *harness {
	t.Helper()
	return newHarnessWithEnv(t, initialBoard, nil)
}

func newHarnessWithEnv(t *testing.T, initialBoard string, env map[string]string) *harness {
	t.Helper()
	dir := t.TempDir()
	h := &harness{
		t:        t,
		dir:      dir,
		cfgPath:  filepath.Join(dir, "config.toml"),
		libPath:  filepath.Join(dir, "library.toml"),
		opener:   &fakeOpener{},
		cacheDir: filepath.Join(dir, "cache"),
		raw:      &rawSink{},
	}
	lookup := func(k string) string {
		if env == nil {
			return ""
		}
		return env[k]
	}
	mgr := media.NewManager(media.Options{
		CacheDir:    h.cacheDir,
		LookupEnv:   lookup,
		Opener:      h.opener,
		GOOS:        "linux",
		MemoryItems: 4,
	})
	h.provider = api.NewDemoProvider()
	h.m = NewModel(Options{
		Config:       config.Default(),
		ConfigPath:   h.cfgPath,
		Library:      library.New(),
		LibraryPath:  h.libPath,
		Provider:     h.provider,
		Media:        mgr,
		InitialBoard: initialBoard,
		RawOutput:    h.raw,
	})
	// Make cursor blink timers instantaneous so commands settle immediately
	// in tests (production keeps the default 530ms blink).
	for _, ti := range []*textinput.Model{&h.m.boards.input, &h.m.catalog.input, &h.m.thread.searchInput, &h.m.paletteInput, &h.m.settingsInput, &h.m.promptInput} {
		ti.Cursor.BlinkSpeed = time.Nanosecond
	}
	h.send(tea.WindowSizeMsg{Width: 120, Height: 40})
	return h
}

// takeRaw returns and resets the accumulated protocol output (Kitty/OSC 52).
func (h *harness) takeRaw() string { return h.raw.take() }

// send delivers a message to Update and returns the resulting command.
func (h *harness) send(msg tea.Msg) tea.Cmd {
	_, cmd := h.m.Update(msg)
	return cmd
}

// runCmd executes a command and flattens batches/sequences into messages.
func runCmd(cmd tea.Cmd) []tea.Msg {
	var out []tea.Msg
	var walk func(tea.Cmd)
	walk = func(c tea.Cmd) {
		if c == nil {
			return
		}
		msg := c()
		switch v := msg.(type) {
		case nil:
			return
		case tea.BatchMsg:
			for _, sub := range v {
				walk(sub)
			}
		default:
			out = append(out, msg)
		}
	}
	walk(cmd)
	return out
}

// pump executes cmd and feeds every resulting async message back into the
// model until the command chain settles. Spinner ticks, cursor blinks and
// quit messages are not fed back (they would loop or exit).
func (h *harness) pump(cmd tea.Cmd) {
	h.t.Helper()
	queue := runCmd(cmd)
	for i := 0; i < 200 && len(queue) > 0; i++ {
		msg := queue[0]
		queue = queue[1:]
		switch msg.(type) {
		case spinner.TickMsg, cursor.BlinkMsg, tea.QuitMsg:
			continue
		}
		next := h.send(msg)
		queue = append(queue, runCmd(next)...)
	}
}

// press sends a named key and pumps any resulting asynchronous work.
func (h *harness) press(name string) {
	h.t.Helper()
	h.pump(h.send(keyMsg(name)))
}

// pressRaw sends a key without pumping, returning the raw command.
func (h *harness) pressRaw(name string) tea.Cmd {
	h.t.Helper()
	return h.send(keyMsg(name))
}

// typings sends each character as a rune key message (pumping nothing; text
// input cursor blinks are irrelevant to state).
func (h *harness) typing(s string) {
	h.t.Helper()
	for _, r := range s {
		h.pump(h.send(tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune{r}}))
	}
}

// keyMsg maps readable names to Bubble Tea key messages.
func keyMsg(name string) tea.KeyMsg {
	switch name {
	case "enter":
		return tea.KeyMsg{Type: tea.KeyEnter}
	case "esc":
		return tea.KeyMsg{Type: tea.KeyEsc}
	case "up":
		return tea.KeyMsg{Type: tea.KeyUp}
	case "down":
		return tea.KeyMsg{Type: tea.KeyDown}
	case "left":
		return tea.KeyMsg{Type: tea.KeyLeft}
	case "right":
		return tea.KeyMsg{Type: tea.KeyRight}
	case "backspace":
		return tea.KeyMsg{Type: tea.KeyBackspace}
	case "home":
		return tea.KeyMsg{Type: tea.KeyHome}
	case "end":
		return tea.KeyMsg{Type: tea.KeyEnd}
	case "pgdown":
		return tea.KeyMsg{Type: tea.KeyPgDown}
	case "pgup":
		return tea.KeyMsg{Type: tea.KeyPgUp}
	case "space":
		return tea.KeyMsg{Type: tea.KeySpace, Runes: []rune{' '}}
	case "ctrl+c":
		return tea.KeyMsg{Type: tea.KeyCtrlC}
	case "ctrl+d":
		return tea.KeyMsg{Type: tea.KeyCtrlD}
	case "ctrl+u":
		return tea.KeyMsg{Type: tea.KeyCtrlU}
	case "ctrl+p":
		return tea.KeyMsg{Type: tea.KeyCtrlP}
	case "ctrl+b":
		return tea.KeyMsg{Type: tea.KeyCtrlB}
	case "ctrl+k":
		return tea.KeyMsg{Type: tea.KeyCtrlK}
	case "ctrl+n":
		return tea.KeyMsg{Type: tea.KeyCtrlN}
	}
	return tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(name)}
}

// boot loads the initial view (board picker or catalog).
func (h *harness) boot() {
	h.t.Helper()
	h.pump(h.m.Init())
}

// view renders the current frame.
func (h *harness) view() string { return h.m.View() }

// plainView renders the frame with ANSI sequences stripped.
func (h *harness) plainView() string { return stripANSI(h.m.View()) }

// openCatalogG loads the /g/ catalog directly.
func (h *harness) openCatalogG() {
	h.t.Helper()
	if h.m.view != viewCatalog || h.m.catalog.board != "g" {
		h.pump(h.m.startCatalog("g"))
	}
}

// selectBoard moves the board-picker cursor to slug.
func (h *harness) selectBoard(slug string) {
	h.t.Helper()
	for i, b := range h.m.boards.visible {
		if b.Board == slug {
			for h.m.boards.cursor < i {
				h.press("j")
			}
			for h.m.boards.cursor > i {
				h.press("k")
			}
			return
		}
	}
	h.t.Fatalf("board %q not visible in picker", slug)
}

// selectCatalogThread moves the catalog cursor to thread no, searching for
// its number if it is not currently visible.
func (h *harness) selectCatalogThread(no int) {
	h.t.Helper()
	for i, th := range h.m.catalog.visible {
		if th.No == no {
			for h.m.catalog.cursor < i {
				h.press("j")
			}
			for h.m.catalog.cursor > i {
				h.press("k")
			}
			return
		}
	}
	h.t.Fatalf("thread %d not visible in catalog", no)
}

// openThreadViaCatalog opens a thread from the /g/ catalog.
func (h *harness) openThreadViaCatalog(no int) {
	h.t.Helper()
	h.openCatalogG()
	h.selectCatalogThread(no)
	h.press("enter")
	if h.m.view != viewThread || !h.m.thread.loaded || h.m.thread.no != no {
		h.t.Fatalf("thread %d did not open (view=%v loaded=%v no=%d err=%v status=%q)", no, h.m.view, h.m.thread.loaded, h.m.thread.no, h.m.thread.err, h.m.status)
	}
}

// selectThreadPost moves the thread selection to post index idx.
func (h *harness) selectThreadPost(idx int) {
	h.t.Helper()
	for h.m.thread.selected < idx {
		h.press("j")
	}
	for h.m.thread.selected > idx {
		h.press("k")
	}
}

// loadConfig reads config.toml from the temp dir.
func (h *harness) loadConfig() config.Config {
	h.t.Helper()
	cfg, err := config.Load(h.cfgPath)
	if err != nil {
		h.t.Fatalf("load config: %v", err)
	}
	return cfg
}

// loadLibrary reads library.toml from the temp dir.
func (h *harness) loadLibrary() *library.Library {
	h.t.Helper()
	lib, err := library.Load(h.libPath)
	if err != nil {
		h.t.Fatalf("load library: %v", err)
	}
	return lib
}

// assertLayout checks that the rendered frame has exactly height lines and
// every line spans exactly width cells.
func (h *harness) assertLayout() {
	h.t.Helper()
	lines := strings.Split(h.view(), "\n")
	if len(lines) != h.m.height {
		h.t.Fatalf("view has %d lines, want %d", len(lines), h.m.height)
	}
	for i, ln := range lines {
		if w := lipgloss.Width(ln); w != h.m.width {
			h.t.Fatalf("line %d has width %d, want %d: %q", i, w, h.m.width, stripANSI(ln))
		}
	}
}

// deliverThread feeds a threadLoadedMsg for hand-built posts into the model
// after startThread has switched the thread state to board/no. It is used to
// exercise cases that need custom fixtures (videos, cross-board quotes, ...).
func (h *harness) deliverThread(board string, no int, refresh bool, posts []models.Post) {
	h.t.Helper()
	parser.ParseThread(board, posts)
	th := &models.Thread{Board: board, No: no, Posts: posts}
	h.pump(h.send(threadLoadedMsg{board: board, no: no, thread: th, refresh: refresh}))
}
