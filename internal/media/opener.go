package media

import (
	"errors"
	"fmt"
	"strings"
)

// BuildOpenCommand returns the executable and arguments used to open target
// (a URL or local file) externally. When player is non-empty it is split on
// whitespace and used as the command (e.g. "mpv --fs"); otherwise the OS
// default handler is used.
func BuildOpenCommand(goos, target, player string) (name string, args []string, err error) {
	if strings.TrimSpace(target) == "" {
		return "", nil, errors.New("media: empty external target")
	}
	if fields := strings.Fields(player); len(fields) > 0 {
		args = append([]string{}, fields[1:]...)
		args = append(args, target)
		return fields[0], args, nil
	}
	switch goos {
	case "darwin":
		return "open", []string{target}, nil
	case "windows":
		return "rundll32", []string{"url.dll,FileProtocolHandler", target}, nil
	default:
		return "xdg-open", []string{target}, nil
	}
}

// ExternalOpener opens media files with an external program. It exists so the
// TUI can inject a no-op implementation in tests.
type ExternalOpener interface {
	Open(target, player string) error
}

// execOpener runs commands detached from the TUI process.
type execOpener struct {
	goos string
	run  func(name string, args ...string) error
}

// NewExecOpener returns an ExternalOpener that uses exec.Command(...).Start().
func NewExecOpener(goos string) ExternalOpener {
	return &execOpener{
		goos: goos,
		run: func(name string, args ...string) error {
			return startDetached(name, args...)
		},
	}
}

// Open implements ExternalOpener.
func (o *execOpener) Open(target, player string) error {
	name, args, err := BuildOpenCommand(o.goos, target, player)
	if err != nil {
		return err
	}
	if err := o.run(name, args...); err != nil {
		return fmt.Errorf("media: launch %s: %w", name, err)
	}
	return nil
}
