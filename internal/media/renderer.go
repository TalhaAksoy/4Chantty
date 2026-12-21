// Package media handles asynchronous image/video fetching, memory + disk
// caching, terminal image protocol detection and rendering, and opening
// attachments in external programs.
//
// Everything here is pure Go (CGO_ENABLED=0 friendly): PNG/JPEG/GIF come from
// the standard library and WebP from golang.org/x/image/webp. The half-blocks
// renderer is the always-available fallback that works in any terminal.
package media

import (
	"errors"
	"fmt"
	"image"
	stddraw "image/draw"
	"math"
	"strings"

	xdraw "golang.org/x/image/draw"
)

// Renderer renders a decoded image for one terminal protocol.
type Renderer interface {
	// Protocol returns the concrete protocol this renderer implements.
	Protocol() Protocol
	// Render returns the escape sequence / text to print for the image.
	// cols and rows are the available area in terminal cells.
	Render(img *Image, cols, rows int) (string, error)
}

// RendererFor returns the renderer for a concrete protocol. Auto and unknown
// protocols fall back to half blocks.
func RendererFor(p Protocol) Renderer {
	switch p {
	case Kitty:
		return kittyRenderer{}
	case ITerm2:
		return itermRenderer{}
	case Sixel:
		return sixelRenderer{}
	case Disabled:
		return disabledRenderer{}
	default:
		return halfblockRenderer{}
	}
}

var errNoImage = errors.New("media: image has not been decoded")

// fitSize scales srcW x srcH to fit inside maxW x maxH while preserving the
// aspect ratio. The result is always at least 1x1 and never exceeds the box.
func fitSize(srcW, srcH, maxW, maxH int) (int, int) {
	if srcW <= 0 || srcH <= 0 || maxW <= 0 || maxH <= 0 {
		return 0, 0
	}
	w := maxW
	h := int(math.Round(float64(maxW) * float64(srcH) / float64(srcW)))
	if h > maxH {
		h = maxH
		w = int(math.Round(float64(maxH) * float64(srcW) / float64(srcH)))
	}
	if w < 1 {
		w = 1
	}
	if h < 1 {
		h = 1
	}
	if w > maxW {
		w = maxW
	}
	if h > maxH {
		h = maxH
	}
	return w, h
}

// scaleTo scales src to exactly w x h pixels using Catmull-Rom interpolation
// (or a straight copy when the size already matches).
func scaleTo(src image.Image, w, h int) *image.RGBA {
	dst := image.NewRGBA(image.Rect(0, 0, w, h))
	b := src.Bounds()
	if b.Dx() == w && b.Dy() == h {
		stddraw.Draw(dst, dst.Bounds(), src, b.Min, stddraw.Src)
		return dst
	}
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), src, b, xdraw.Src, nil)
	return dst
}

// ---- Half blocks (default, works everywhere) --------------------------------

type halfblockRenderer struct{}

func (halfblockRenderer) Protocol() Protocol { return Halfblocks }

// Render draws the image with Unicode upper half blocks: each character cell
// carries two vertical pixels (foreground = top, background = bottom) using
// 24-bit ANSI colors.
func (halfblockRenderer) Render(img *Image, cols, rows int) (string, error) {
	if img == nil || img.Decoded == nil {
		return "", errNoImage
	}
	if cols < 1 || rows < 1 {
		return "", fmt.Errorf("media: invalid render area %dx%d", cols, rows)
	}
	b := img.Decoded.Bounds()
	tw, th := fitSize(b.Dx(), b.Dy(), cols, rows*2)
	if tw == 0 || th == 0 {
		return "", fmt.Errorf("media: image has empty bounds %v", b)
	}
	scaled := scaleTo(img.Decoded, tw, th)

	cellRows := (th + 1) / 2
	var sb strings.Builder
	// Rough capacity: 3 color sequences per cell.
	sb.Grow(tw * cellRows * 44)
	for cy := 0; cy < cellRows; cy++ {
		for x := 0; x < tw; x++ {
			top := scaled.RGBAAt(x, cy*2)
			bottom := top
			if y := cy*2 + 1; y < th {
				bottom = scaled.RGBAAt(x, y)
			}
			fmt.Fprintf(&sb, "\x1b[38;2;%d;%d;%dm\x1b[48;2;%d;%d;%dm▀",
				top.R, top.G, top.B, bottom.R, bottom.G, bottom.B)
		}
		sb.WriteString("\x1b[0m")
		if cy < cellRows-1 {
			sb.WriteByte('\n')
		}
	}
	return sb.String(), nil
}

// ---- Disabled ---------------------------------------------------------------

type disabledRenderer struct{}

func (disabledRenderer) Protocol() Protocol { return Disabled }

// Render returns an explanatory placeholder instead of an image.
func (disabledRenderer) Render(img *Image, cols, rows int) (string, error) {
	return "(inline image rendering is disabled)\n" +
		"Press o to open this file externally, or pick another\n" +
		"image protocol in Settings (S).", nil
}
