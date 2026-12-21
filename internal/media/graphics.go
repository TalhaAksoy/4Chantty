package media

import (
	"bytes"
	"encoding/base64"
	"errors"
	"fmt"
	"image"
	"image/png"
	"path"
	"strings"
)

// escapeST is the String Terminator used by kitty, sixel and friends.
const escapeST = "\x1b\\"

// pngBytes returns PNG data for the image, reusing the original download
// when it already is a PNG.
func pngBytes(img *Image) ([]byte, error) {
	if img.Mime == "image/png" && len(img.Raw) > 0 {
		return img.Raw, nil
	}
	if img.Decoded == nil {
		return nil, errNoImage
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img.Decoded); err != nil {
		return nil, fmt.Errorf("media: encode PNG: %w", err)
	}
	return buf.Bytes(), nil
}

// ---- iTerm2 inline images (OSC 1337) -----------------------------------------

type itermRenderer struct{}

func (itermRenderer) Protocol() Protocol { return ITerm2 }

// Render emits an iTerm2 OSC 1337 inline image sequence. PNG, JPEG and GIF
// bytes are sent as-is; other formats (WebP) are transcoded to PNG first.
func (itermRenderer) Render(img *Image, cols, rows int) (string, error) {
	if img == nil {
		return "", errNoImage
	}
	if cols < 1 || rows < 1 {
		return "", fmt.Errorf("media: invalid render area %dx%d", cols, rows)
	}
	data := img.Raw
	mime := img.Mime
	switch mime {
	case "image/png", "image/jpeg", "image/gif":
		if len(data) == 0 {
			var err error
			data, err = pngBytes(img)
			if err != nil {
				return "", err
			}
			mime = "image/png"
		}
	default:
		var err error
		data, err = pngBytes(img)
		if err != nil {
			return "", err
		}
		mime = "image/png"
	}
	_ = mime
	name := img.Name
	if name == "" {
		name = "image"
	}
	encodedName := base64.StdEncoding.EncodeToString([]byte(name))
	payload := base64.StdEncoding.EncodeToString(data)
	return fmt.Sprintf("\x1b]1337;File=name=%s;inline=1;width=%d;height=%d;preserveAspectRatio=1;size=%d:%s\x07",
		encodedName, cols, rows, len(data), payload), nil
}

// ---- Sixel --------------------------------------------------------------------

type sixelRenderer struct{}

func (sixelRenderer) Protocol() Protocol { return Sixel }

// Sixel cell geometry assumed for sizing: 10x20 pixels per text cell, which
// matches the common 1:2 cell aspect ratio closely enough for previews.
const (
	sixelCellW = 10
	sixelCellH = 20
)

// Render encodes the image as a Sixel DCS sequence. Colors are quantised to a
// 6x6x6 RGB cube (216 registers). Each sixel band is emitted as up to six
// single-row passes separated by "$" (graphics carriage return); runs of the
// same color are collapsed with sixel run-length encoding ("!<n><char>").
func (sixelRenderer) Render(img *Image, cols, rows int) (string, error) {
	if img == nil || img.Decoded == nil {
		return "", errNoImage
	}
	if cols < 1 || rows < 1 {
		return "", fmt.Errorf("media: invalid render area %dx%d", cols, rows)
	}
	b := img.Decoded.Bounds()
	tw, th := fitSize(b.Dx(), b.Dy(), cols*sixelCellW, rows*sixelCellH)
	if tw == 0 || th == 0 {
		return "", errors.New("media: image has empty bounds")
	}
	scaled := scaleTo(img.Decoded, tw, th)
	return encodeSixel(scaled), nil
}

// encodeSixel converts an RGBA image into a sixel string.
func encodeSixel(src *image.RGBA) string {
	w, h := src.Bounds().Dx(), src.Bounds().Dy()
	// Quantise every pixel to the 6x6x6 cube.
	idx := make([]uint8, w*h)
	used := make([]bool, 216)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			p := src.RGBAAt(x, y)
			r := int(float64(p.R)/51.0 + 0.5)
			g := int(float64(p.G)/51.0 + 0.5)
			bl := int(float64(p.B)/51.0 + 0.5)
			ci := r*36 + g*6 + bl
			idx[y*w+x] = uint8(ci)
			used[ci] = true
		}
	}

	var sb strings.Builder
	sb.WriteString("\x1bPq") // DCS introducer, sixel mode
	fmt.Fprintf(&sb, "\"1;1;%d;%d", w, h)
	for ci := 0; ci < 216; ci++ {
		if used[ci] {
			fmt.Fprintf(&sb, "#%d;2;%d;%d;%d", ci, (ci/36)*20, ((ci/6)%6)*20, (ci%6)*20)
		}
	}

	for bandStart := 0; bandStart < h; bandStart += 6 {
		if bandStart > 0 {
			sb.WriteByte('-')
		}
		for r := 0; r < 6; r++ {
			yy := bandStart + r
			if yy >= h {
				break
			}
			if r > 0 {
				sb.WriteByte('$') // back to the left edge of this band
			}
			ch := byte(63 + (1 << r))
			curColor := -1
			run := 0
			flush := func() {
				if run == 0 {
					return
				}
				if run > 3 {
					fmt.Fprintf(&sb, "!%d%c", run, ch)
				} else {
					for i := 0; i < run; i++ {
						sb.WriteByte(ch)
					}
				}
				run = 0
			}
			row := idx[yy*w : (yy+1)*w]
			for x := 0; x < w; x++ {
				ci := int(row[x])
				if ci != curColor {
					flush()
					fmt.Fprintf(&sb, "#%d", ci)
					curColor = ci
				}
				run++
			}
			flush()
		}
	}
	sb.WriteString(escapeST)
	return sb.String()
}

// displayName extracts a friendly file name from a URL or embedded:// path.
func displayName(rawURL string) string {
	s := strings.TrimPrefix(rawURL, "embedded://")
	if i := strings.IndexAny(s, "?#"); i >= 0 {
		s = s[:i]
	}
	base := path.Base(s)
	if base == "." || base == "/" || base == "" {
		return "image"
	}
	return base
}
