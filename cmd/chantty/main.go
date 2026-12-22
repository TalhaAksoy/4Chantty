// Command chantty is a keyboard-first, read-only 4chan terminal client.
//
// It never posts, replies or touches CAPTCHAs. By default it talks to the
// public 4chan JSON API (https://a.4cdn.org) through a strict one-request-
// per-second limiter; with --demo it runs entirely from embedded offline
// fixtures and makes zero network calls.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/api"
	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
	"chantty/internal/tui"
	"chantty/internal/version"
)

// syncWriter serializes writes so zero-width protocol sequences (Kitty
// transmit/delete, OSC 52) emitted by the TUI and Bubble Tea's renderer
// flushes never interleave inside one write.
type syncWriter struct {
	mu sync.Mutex
	w  io.Writer
}

func (s *syncWriter) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.w.Write(p)
}

// Fd exposes the underlying terminal file descriptor so Bubble Tea treats the
// writer as a terminal (initial WindowSizeMsg, size queries, state restore).
func (s *syncWriter) Fd() uintptr {
	if f, ok := s.w.(interface{ Fd() uintptr }); ok {
		return f.Fd()
	}
	return ^uintptr(0)
}

// Read and Close complete the io.ReadWriteCloser half of term.File; Bubble
// Tea only uses Fd() on its output, never reads from it.
func (s *syncWriter) Read(p []byte) (int, error) {
	if r, ok := s.w.(io.Reader); ok {
		return r.Read(p)
	}
	return 0, io.EOF
}

func (s *syncWriter) Close() error { return nil }

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	fs := flag.NewFlagSet(version.Name, flag.ContinueOnError)
	fs.SetOutput(os.Stderr)
	demo := fs.Bool("demo", false, "use embedded offline fixtures (zero network calls)")
	board := fs.String("board", "", "open this board first, e.g. --board g")
	configFlag := fs.String("config", "", "path to config.toml (default: <UserConfigDir>/chantty/config.toml)")
	showVersion := fs.Bool("version", false, "print version and exit")
	fs.Usage = func() {
		fmt.Fprintf(fs.Output(), "Usage: %s [flags]\n\n", version.Name)
		fmt.Fprintf(fs.Output(), "%s — a keyboard-first, read-only 4chan terminal client.\n\n", version.String())
		fmt.Fprintln(fs.Output(), "Flags:")
		fmt.Fprintln(fs.Output(), "  --demo             use embedded offline fixtures (zero network calls)")
		fmt.Fprintln(fs.Output(), "  --board string     open this board first, e.g. --board g")
		fmt.Fprintln(fs.Output(), "  --config string    path to config.toml (default: <UserConfigDir>/chantty/config.toml)")
		fmt.Fprintln(fs.Output(), "  --version          print version and exit")
		fmt.Fprintln(fs.Output(), "  -h, --help         show this help")
		fmt.Fprintln(fs.Output(), "\nKeys: j/k move · Enter open · / search · b bookmark · r refresh · i image · x spoilers · S settings · ? help · q quit")
	}
	if err := fs.Parse(args); err != nil {
		if err == flag.ErrHelp {
			return 0
		}
		return 2
	}
	if *showVersion {
		fmt.Println(version.String())
		return 0
	}
	if fs.NArg() > 0 {
		fmt.Fprintf(os.Stderr, "%s: unexpected argument %q\n", version.Name, fs.Arg(0))
		fs.Usage()
		return 2
	}

	boardSlug := strings.ToLower(strings.TrimSpace(*board))
	if boardSlug != "" {
		if err := api.ValidateBoard(boardSlug); err != nil {
			fmt.Fprintf(os.Stderr, "%s: %v\n", version.Name, err)
			return 2
		}
	}

	// Config path: --config wins, otherwise the OS-appropriate user config dir.
	cfgPath := strings.TrimSpace(*configFlag)
	if cfgPath == "" {
		p, err := config.DefaultPath()
		if err != nil {
			fmt.Fprintf(os.Stderr, "%s: cannot resolve config directory: %v\n", version.Name, err)
			return 1
		}
		cfgPath = p
	}
	if abs, err := filepath.Abs(cfgPath); err == nil {
		cfgPath = abs
	}

	cfg, err := config.Load(cfgPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: warning: %v — using defaults\n", version.Name, err)
		cfg = config.Default()
	}

	libPath := config.LibraryPath(cfgPath)
	lib, err := library.Load(libPath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: warning: %v — starting with an empty library\n", version.Name, err)
		lib = library.New()
	}

	// Data source: embedded fixtures in demo mode, live API otherwise.
	var provider api.Provider
	if *demo {
		provider = api.NewDemoProvider()
	} else {
		provider = api.NewLiveProvider(api.LiveOptions{ImageBaseURL: cfg.Media.ImageBaseURL})
	}

	// Media cache lives under the OS cache directory.
	cacheDir := ""
	if base, err := os.UserCacheDir(); err == nil {
		cacheDir = filepath.Join(base, "chantty", "images")
	}
	mgr := media.NewManager(media.Options{CacheDir: cacheDir})

	// Raw Kitty/OSC 52 sequences and Bubble Tea's frame renderer share one
	// mutex-guarded stdout writer.
	out := &syncWriter{w: os.Stdout}
	model := tui.NewModel(tui.Options{
		Config:       cfg,
		ConfigPath:   cfgPath,
		Library:      lib,
		LibraryPath:  libPath,
		Provider:     provider,
		Media:        mgr,
		InitialBoard: boardSlug,
		RawOutput:    out,
	})

	program := tea.NewProgram(model, tea.WithAltScreen(), tea.WithMouseCellMotion(), tea.WithOutput(out))
	if _, err := program.Run(); err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", version.Name, err)
		return 1
	}
	return 0
}
