package tui

import (
	"context"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"chantty/internal/config"
	"chantty/internal/library"
	"chantty/internal/media"
)

// Every tea.Cmd in this file runs on its own goroutine. None of them touch
// model state; they only return typed messages (or errors) to Update.

func (m *Model) loadBoardsCmd() tea.Cmd {
	p := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		boards, err := p.Boards(ctx)
		return boardsLoadedMsg{boards: boards, err: err}
	}
}

func (m *Model) loadCatalogCmd(board string) tea.Cmd {
	p := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		threads, err := p.Catalog(ctx, board)
		return catalogLoadedMsg{board: board, threads: threads, err: err}
	}
}

func (m *Model) loadThreadCmd(board string, no int, refresh bool) tea.Cmd {
	p := m.provider
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), requestTimeout)
		defer cancel()
		th, err := p.Thread(ctx, board, no)
		return threadLoadedMsg{board: board, no: no, thread: th, refresh: refresh, err: err}
	}
}

// persistConfig snapshots the config and writes it asynchronously.
func (m *Model) persistConfig() tea.Cmd {
	if m.cfgPath == "" {
		return nil
	}
	cfg, path := m.cfg, m.cfgPath
	return func() tea.Msg {
		return configSavedMsg{err: config.Save(path, cfg)}
	}
}

// persistLibrary snapshots the library and writes it asynchronously.
func (m *Model) persistLibrary() tea.Cmd {
	if m.libPath == "" {
		return nil
	}
	snap, path := m.lib.Clone(), m.libPath
	return func() tea.Msg {
		return librarySavedMsg{err: library.Save(path, snap)}
	}
}

// imageLoadCmd fetches and decodes an image (memory LRU → disk → network or
// embedded demo image).
func (m *Model) imageLoadCmd(url string) tea.Cmd {
	mgr := m.media
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		img, err := mgr.Load(ctx, url)
		return imageLoadedMsg{url: url, img: img, err: err}
	}
}

// imageRenderCmd renders a decoded image for the image overlay: cell-based
// content for half blocks and Kitty Unicode placeholders (plus the one-shot
// Kitty transmit control), or a raw escape for iTerm2/sixel.
func (m *Model) imageRenderCmd(img *media.Image, url string, seq, imageID, cols, rows int, protocolSetting string) tea.Cmd {
	mgr := m.media
	return func() tea.Msg {
		out, err := mgr.RenderOverlay(img, protocolSetting, imageID, cols, rows)
		return imageRenderedMsg{
			url:      url,
			seq:      seq,
			protocol: out.Protocol,
			content:  out.Content,
			control:  out.Control,
			raw:      out.Raw,
			err:      err,
		}
	}
}

// openExternalCmd materialises media in the cache and launches the external
// player / OS handler without blocking the UI.
func (m *Model) openExternalCmd(url, player, label string) tea.Cmd {
	mgr := m.media
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
		defer cancel()
		path, err := mgr.OpenExternal(ctx, url, player)
		return externalOpenedMsg{label: label, path: path, err: err}
	}
}

// openLinkCmd opens an external URL from a post via the existing
// ExternalOpener (no download: the URL itself is handed to the OS handler).
func (m *Model) openLinkCmd(url, label string) tea.Cmd {
	mgr := m.media
	return func() tea.Msg {
		err := mgr.OpenTarget(url, "")
		return externalOpenedMsg{label: label, path: url, err: err}
	}
}
