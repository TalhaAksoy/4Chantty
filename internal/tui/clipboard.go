package tui

import (
	"encoding/base64"
	"os"
	"strconv"
	"strings"
)

// OSC52Copy builds the OSC 52 escape sequence that asks the terminal to put
// text on the system clipboard. It is pure Go (no CGO, no clipboard library)
// and works over SSH and in terminals that allow clipboard access.
//
// Inside tmux the sequence is wrapped in a DCS passthrough envelope so it
// reaches the outer terminal (tmux's set-clipboard option must allow it).
func OSC52Copy(text string) string {
	return osc52Copy(text, os.Getenv("TMUX") != "")
}

func osc52Copy(text string, tmux bool) string {
	payload := base64.StdEncoding.EncodeToString([]byte(text))
	seq := "\x1b]52;c;" + payload + "\x07"
	if !tmux {
		return seq
	}
	// tmux passthrough: DCS tmux; <payload with every ESC doubled> ST.
	return "\x1bPtmux;" + strings.ReplaceAll(seq, "\x1b", "\x1b\x1b") + "\x1b\\"
}

// postURL returns the canonical 4chan URL of a post in a thread. The OP
// addresses the thread itself; replies add the #p<postNo> fragment.
func postURL(board string, threadNo, postNo int) string {
	u := "https://boards.4chan.org/" + board + "/thread/" + strconv.Itoa(threadNo)
	if postNo != threadNo {
		u += "#p" + strconv.Itoa(postNo)
	}
	return u
}
