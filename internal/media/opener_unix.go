//go:build !windows

package media

import "os/exec"

// startDetached launches a program without waiting for it to exit, so opening
// a video player never blocks the TUI.
func startDetached(name string, args ...string) error {
	cmd := exec.Command(name, args...)
	if err := cmd.Start(); err != nil {
		return err
	}
	// Reap the child when it exits; Start already returned, so this never
	// blocks the caller.
	go func() { _ = cmd.Wait() }()
	return nil
}
