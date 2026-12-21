package media

import (
	"os"
	"strings"
)

// Protocol identifies a terminal image rendering protocol.
type Protocol string

// Supported protocols. Auto is resolved at runtime by DetectProtocol.
const (
	Auto       Protocol = "auto"
	Kitty      Protocol = "kitty"
	ITerm2     Protocol = "iterm2"
	Sixel      Protocol = "sixel"
	Halfblocks Protocol = "halfblocks"
	Disabled   Protocol = "disabled"
)

// ProtocolNames lists every accepted setting in cycle order (used by the
// settings overlay).
var ProtocolNames = []string{
	string(Auto), string(Kitty), string(ITerm2), string(Sixel), string(Halfblocks), string(Disabled),
}

// ParseProtocol converts a setting string into a Protocol.
func ParseProtocol(s string) (Protocol, bool) {
	switch strings.ToLower(strings.TrimSpace(s)) {
	case string(Auto), "":
		return Auto, true
	case string(Kitty):
		return Kitty, true
	case string(ITerm2):
		return ITerm2, true
	case string(Sixel):
		return Sixel, true
	case string(Halfblocks):
		return Halfblocks, true
	case string(Disabled):
		return Disabled, true
	default:
		return "", false
	}
}

// DetectProtocol inspects the environment and picks the best supported
// inline image protocol. Anything unrecognised falls back to pure-Go Unicode
// half blocks, which work in every terminal.
//
// lookup is normally os.Getenv; tests inject a fake environment.
func DetectProtocol(lookup func(string) string) Protocol {
	if lookup == nil {
		lookup = os.Getenv
	}
	term := strings.ToLower(lookup("TERM"))
	termProgram := strings.ToLower(lookup("TERM_PROGRAM"))

	// Kitty graphics protocol: kitty itself, Ghostty, WezTerm and anything
	// advertising itself through TERM=xterm-kitty.
	if lookup("KITTY_WINDOW_ID") != "" || strings.Contains(term, "kitty") || strings.Contains(term, "ghostty") ||
		termProgram == "ghostty" || termProgram == "wezterm" || lookup("WEZTERM_EXECUTABLE") != "" {
		return Kitty
	}
	// iTerm2 inline images: iTerm2 and anything that mimics its OSC 1337
	// protocol (e.g. VS Code's integrated terminal is not assumed).
	if termProgram == "iterm.app" || strings.EqualFold(lookup("LC_TERMINAL"), "iTerm2") || lookup("ITERM_SESSION_ID") != "" {
		return ITerm2
	}
	// Sixel-capable terminals that identify themselves.
	if strings.Contains(term, "sixel") || strings.HasPrefix(term, "foot") || strings.HasPrefix(term, "mlterm") ||
		strings.HasPrefix(term, "yaft") || strings.HasPrefix(term, "contour") || termProgram == "mintty" {
		return Sixel
	}
	return Halfblocks
}

// ResolveProtocol turns a configured setting ("auto" or a concrete protocol)
// into the protocol that will actually be used.
func ResolveProtocol(setting string, lookup func(string) string) Protocol {
	p, ok := ParseProtocol(setting)
	if !ok || p == Auto {
		return DetectProtocol(lookup)
	}
	return p
}
