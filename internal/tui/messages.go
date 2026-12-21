package tui

import (
	"chantty/internal/media"
	"chantty/internal/models"
)

// Async Bubble Tea messages. Every network/model/media operation is executed
// inside a tea.Cmd goroutine and reports back with one of these typed values,
// so the UI goroutine never blocks.

type boardsLoadedMsg struct {
	boards []models.Board
	err    error
}

type catalogLoadedMsg struct {
	board   string
	threads []models.CatalogThread
	err     error
}

type threadLoadedMsg struct {
	board   string
	no      int
	thread  *models.Thread
	refresh bool
	err     error
}

type configSavedMsg struct {
	err error
}

type librarySavedMsg struct {
	err error
}

type imageLoadedMsg struct {
	url string
	img *media.Image
	err error
}

type imageRenderedMsg struct {
	url      string
	seq      int
	protocol media.Protocol
	content  string // cell content, or raw escape sequence when raw is true
	control  string // zero-width protocol control (kitty transmit)
	raw      bool   // content is a raw graphics escape (iterm2/sixel)
	err      error
}

// quitAfterCleanupMsg asks the model to exit after a frame carrying the Kitty
// delete command (or another cleanup escape) has been rendered.
type quitAfterCleanupMsg struct{}

// inlineThumbLoadedMsg reports the decoded (or failed) thumbnail for a post
// in the current thread's inline thumbnail pipeline.
type inlineThumbLoadedMsg struct {
	gen    int
	postNo int
	url    string
	img    *media.Image
	err    error
}

// inlineThumbRenderedMsg reports cell content (and, for Kitty, the one-shot
// transmit control) rendered for an inline thumbnail box.
type inlineThumbRenderedMsg struct {
	gen      int
	postNo   int
	url      string
	protocol media.Protocol
	cols     int
	rows     int
	content  string
	control  string
	err      error
}

type externalOpenedMsg struct {
	label string
	path  string
	err   error
}
