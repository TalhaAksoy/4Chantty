package tui

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/api"
	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
	"chantty/internal/models"
	"chantty/internal/parser"
)

// benchmarkThread builds a synthetic 300-post thread (every fifth post has an
// image) for BenchmarkBuildThreadLines.
func benchmarkThread(b *testing.B, withThumbs bool) *Model {
	b.Helper()
	dir := b.TempDir()
	cfg := config.Default()
	cfg.Media.InlineThumbnails = withThumbs
	cfg.Media.InlineThumbRows = config.DefaultInlineThumbRows
	mgr := media.NewManager(media.Options{
		CacheDir:    filepath.Join(dir, "cache"),
		LookupEnv:   func(string) string { return "" }, // deterministic half blocks
		MemoryItems: 4,
	})
	m := NewModel(Options{
		Config:      cfg,
		ConfigPath:  filepath.Join(dir, "config.toml"),
		Library:     library.New(),
		LibraryPath: filepath.Join(dir, "library.toml"),
		Provider:    api.NewDemoProvider(),
		Media:       mgr,
	})
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 40})

	const total = 300
	const base = 990000
	posts := make([]models.Post, 0, total)
	for i := 0; i < total; i++ {
		no := base + i
		raw := fmt.Sprintf(
			`Benchmark post %d. This paragraph exists to exercise word wrapping with a realistic amount of text &amp; punctuation.<br><br>`+
				`<span class="quote">&gt;greentext line %d</span><br>`+
				`<span class="quote">&gt;second greentext line with a few more words</span><br>`+
				`<a href="#p%d" class="quotelink">&gt;&gt;%d</a> reply text that keeps going for a while so the wrapper has to break lines.`,
			no, i, base, base)
		p := models.Post{
			No:     no,
			Time:   int64(no),
			Now:    "12/21/26(Mon)08:00:00",
			Name:   "Anonymous",
			Com:    raw,
			Sub:    "Benchmark thread with 300 posts",
			Parsed: parser.ParseComment(raw),
		}
		if i > 0 {
			p.Resto = base
		}
		if i%5 == 0 {
			p.Tim = int64(no) * 1000
			p.Ext = ".png"
			p.Filename = fmt.Sprintf("image_%d", i)
			p.Fsize = 2048
			p.W = 250
			p.H = 140
			p.DemoImage = "demo1.png"
		}
		posts = append(posts, p)
	}

	m.view = viewThread
	m.overlay = overlayNone
	t := &m.thread
	t.board = "g"
	t.no = base
	t.loaded = true
	t.loading = false
	t.posts = posts
	t.selected = 0
	t.newPosts = map[int]bool{}
	t.inline = make(map[int]*inlineThumb)
	t.wrapCache = make(map[wrapKey]*wrapEntry)
	if withThumbs {
		rows := config.DefaultInlineThumbRows
		cols := rows * 3
		t.inlineSig = m.currentInlineSignature()
		content := strings.TrimSuffix(strings.Repeat(strings.Repeat("▀", cols)+"\n", rows), "\n")
		for _, p := range posts {
			if p.HasImage() {
				t.inline[p.No] = &inlineThumb{
					postNo: p.No, phase: inlineReady, protocol: media.Halfblocks,
					cols: cols, rows: rows, content: content,
				}
			}
		}
	}
	m.renderThread()
	if lines, _ := m.buildThreadLines(); len(lines) < total {
		b.Fatalf("benchmark thread rendered only %d lines", len(lines))
	}
	return m
}

// BenchmarkBuildThreadLines measures a full 300-post thread rebuild:
// "cold" clears the per-post wrap cache on every iteration (all comments are
// re-wrapped), while "cached" reuses cached wrapped bodies as scrolling and
// selection updates do. The thumbnails-on variants include the fixed inline
// thumbnail boxes for the 60 image posts; thumbnails-off renders text-only
// attachment metadata.
func BenchmarkBuildThreadLines(b *testing.B) {
	for _, withThumbs := range []bool{false, true} {
		thumbName := "thumbnails-off"
		if withThumbs {
			thumbName = "thumbnails-on"
		}
		for _, cached := range []bool{false, true} {
			mode := "cold"
			if cached {
				mode = "cached"
			}
			b.Run(thumbName+"/"+mode, func(b *testing.B) {
				m := benchmarkThread(b, withThumbs)
				if cached {
					// Warm the wrap cache before timing.
					m.buildThreadLines()
				}
				b.ReportAllocs()
				b.ResetTimer()
				for i := 0; i < b.N; i++ {
					if !cached {
						m.invalidateWrapCache()
					}
					lines, starts := m.buildThreadLines()
					if len(lines) == 0 || len(starts) != len(m.thread.posts) {
						b.Fatal("buildThreadLines returned incomplete output")
					}
				}
			})
		}
	}
}
