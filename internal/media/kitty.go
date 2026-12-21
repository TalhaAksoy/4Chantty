package media

import (
	"encoding/base64"
	"fmt"
	"strings"
)

// KittyDefaultImageID is the explicit image ID used by the simple
// kittyRenderer.Render helper. The TUI assigns its own IDs for overlays.
const KittyDefaultImageID = 0x434800

// KittyPlaceholderRune is the Unicode placeholder character (U+10EEEE)
// defined by Kitty's Unicode placeholder protocol.
const KittyPlaceholderRune = '\U0010EEEE'

// KittyDelete returns the graphics-protocol command that deletes image id
// (including its virtual placement). It must be emitted when closing or
// switching a kitty image.
func KittyDelete(id int) string {
	return fmt.Sprintf("\x1b_Ga=d,d=i,i=%d%s", id, escapeST)
}

// kittyTransmit builds the chunked graphics command that transmits a PNG and
// creates a virtual placement (U=1) for Unicode placeholders. It does not
// display the image directly: the cells are painted later by printing
// U+10EEEE placeholder characters. c and r define the target cell rectangle.
func kittyTransmit(id int, png []byte, cols, rows int) string {
	payload := base64.StdEncoding.EncodeToString(png)
	const chunkSize = 4096
	var b strings.Builder
	first := true
	for len(payload) > 0 {
		n := chunkSize
		if n > len(payload) {
			n = len(payload)
		}
		part := payload[:n]
		payload = payload[n:]
		more := 0
		if len(payload) > 0 {
			more = 1
		}
		if first {
			fmt.Fprintf(&b, "\x1b_Ga=T,f=100,t=d,U=1,i=%d,c=%d,r=%d,q=2,m=%d;%s%s", id, cols, rows, more, part, escapeST)
			first = false
		} else {
			fmt.Fprintf(&b, "\x1b_Gm=%d;%s%s", more, part, escapeST)
		}
	}
	return b.String()
}

// kittyPlaceholderGrid builds the cells that display a virtual kitty
// placement: cols x rows of U+10EEEE, each followed by its row and column
// diacritic, with the image ID encoded in the 24-bit foreground color.
func kittyPlaceholderGrid(id, cols, rows int) string {
	r := (id >> 16) & 0xFF
	g := (id >> 8) & 0xFF
	b := id & 0xFF
	sgr := fmt.Sprintf("\x1b[38;2;%d;%d;%dm", r, g, b)
	var sb strings.Builder
	// Each cell is: ESC[38;2;r;g;bm + U+10EEEE + rowMark + colMark (once per
	// line, followed by ESC[39m). Rough size: 5 runes per cell + SGR.
	sb.Grow(cols*rows*8 + rows*24)
	for row := 0; row < rows; row++ {
		if row > 0 {
			sb.WriteByte('\n')
		}
		sb.WriteString(sgr)
		rowMark := kittyRowColDiacritics[row]
		for col := 0; col < cols; col++ {
			sb.WriteRune(KittyPlaceholderRune)
			sb.WriteRune(rowMark)
			sb.WriteRune(kittyRowColDiacritics[col])
		}
		sb.WriteString("\x1b[39m")
	}
	return sb.String()
}

// RenderKittyPlaceholders prepares an image for display through Kitty's
// Unicode placeholder protocol. transmit is a zero-width control sequence to
// emit before the frame; cells is the U+10EEEE grid that Bubble Tea lays out
// like ordinary text. id must be in 1..0xFFFFFF (24-bit foreground color),
// and cols/rows must be within the diacritic table.
func RenderKittyPlaceholders(img *Image, id, cols, rows int) (transmit, cells string, err error) {
	if img == nil {
		return "", "", errNoImage
	}
	if id < 1 || id > 0xFFFFFF {
		return "", "", fmt.Errorf("media: kitty image id %d out of 24-bit range", id)
	}
	if cols < 1 || rows < 1 {
		return "", "", fmt.Errorf("media: invalid render area %dx%d", cols, rows)
	}
	if cols > len(kittyRowColDiacritics) || rows > len(kittyRowColDiacritics) {
		return "", "", fmt.Errorf("media: render area %dx%d exceeds kitty placeholder limit %d", cols, rows, len(kittyRowColDiacritics))
	}
	data, err := pngBytes(img)
	if err != nil {
		return "", "", err
	}
	return kittyTransmit(id, data, cols, rows), kittyPlaceholderGrid(id, cols, rows), nil
}

// kittyRenderer implements Renderer for callers that only need a printable
// string. It returns the transmit command, a newline, and the placeholder
// grid (using KittyDefaultImageID). The TUI uses Manager.RenderOverlay so the
// transmit control is emitted separately from the cell content.
type kittyRenderer struct{}

func (kittyRenderer) Protocol() Protocol { return Kitty }

// Render implements Renderer.
func (kittyRenderer) Render(img *Image, cols, rows int) (string, error) {
	transmit, cells, err := RenderKittyPlaceholders(img, KittyDefaultImageID, cols, rows)
	if err != nil {
		return "", err
	}
	return transmit + "\n" + cells, nil
}
