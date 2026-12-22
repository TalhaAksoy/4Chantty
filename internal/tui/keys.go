package tui

import "github.com/charmbracelet/bubbles/key"

// KeyMap holds the keybindings that are actually handled by the UI. The same
// bindings drive key handling, footer hints and the dynamic help overlay.
type KeyMap struct {
	Up, Down       key.Binding
	Top, Bottom    key.Binding
	HalfPageUp     key.Binding
	HalfPageDown   key.Binding
	Open           key.Binding
	Back           key.Binding
	Search         key.Binding
	Bookmark       key.Binding
	Refresh        key.Binding
	Sort           key.Binding
	ToggleNSFW     key.Binding
	Favorite       key.Binding
	ToggleSpoilers key.Binding
	Settings       key.Binding
	Help           key.Binding
	Palette        key.Binding
	Quit           key.Binding
	Image          key.Binding
	InlineThumbs   key.Binding
	OpenExternal   key.Binding
	OpenInBrowser  key.Binding
	JumpBack       key.Binding
	Backlinks      key.Binding
	NextMatch      key.Binding
	PrevMatch      key.Binding
	Yank           key.Binding
	Bookmarks      key.Binding
	BookmarksOnly  key.Binding
}

func newBinding(helpKey, desc string, keys ...string) key.Binding {
	return key.NewBinding(key.WithKeys(keys...), key.WithHelp(helpKey, desc))
}

// DefaultKeyMap returns the standard vim-flavoured bindings.
func DefaultKeyMap() KeyMap {
	return KeyMap{
		Up:             newBinding("k/↑", "up", "k", "up"),
		Down:           newBinding("j/↓", "down", "j", "down"),
		Top:            newBinding("g", "top", "g", "home"),
		Bottom:         newBinding("G", "bottom", "G", "end"),
		HalfPageUp:     newBinding("ctrl+u", "half page up", "ctrl+u", "pgup"),
		HalfPageDown:   newBinding("ctrl+d", "half page down", "ctrl+d", "pgdown"),
		Open:           newBinding("enter", "open", "enter", "l"),
		Back:           newBinding("esc", "back", "esc", "h"),
		Search:         newBinding("/", "search", "/"),
		Bookmark:       newBinding("b", "bookmark", "b"),
		Refresh:        newBinding("r", "refresh", "r"),
		Sort:           newBinding("s", "sort", "s"),
		ToggleNSFW:     newBinding("n", "NSFW boards", "n"),
		Favorite:       newBinding("f", "favorite", "f"),
		ToggleSpoilers: newBinding("x", "spoilers", "x"),
		Settings:       newBinding("S", "settings", "S"),
		Help:           newBinding("?", "help", "?"),
		Palette:        newBinding(":", "commands", ":", "ctrl+p"),
		Quit:           newBinding("q", "quit", "q", "ctrl+c"),
		Image:          newBinding("i", "image", "i"),
		InlineThumbs:   newBinding("I", "inline thumbs", "I"),
		OpenExternal:   newBinding("o", "open media externally", "o"),
		OpenInBrowser:  newBinding("o", "open in browser", "o", "O"),
		JumpBack:       newBinding("u", "jump back", "u", "backspace"),
		Backlinks:      newBinding("R", "replies (backlinks)", "R"),
		NextMatch:      newBinding("n", "next match", "n"),
		PrevMatch:      newBinding("N", "previous match", "N"),
		Yank:           newBinding("y", "copy URL", "y"),
		Bookmarks:      newBinding("ctrl+b", "bookmarks", "ctrl+b"),
		BookmarksOnly:  newBinding("B", "bookmarks only", "B"),
	}
}
