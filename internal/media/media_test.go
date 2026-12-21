package media

import (
	"bytes"
	"context"
	"encoding/base64"
	"errors"
	"image"
	"image/color"
	"image/gif"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/mattn/go-runewidth"
)

// ---- helpers ----------------------------------------------------------------

func fillRGBA(w, h int, fn func(x, y int) color.RGBA) *image.RGBA {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			img.SetRGBA(x, y, fn(x, y))
		}
	}
	return img
}

func encodePNG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeJPEG(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := jpeg.Encode(&buf, img, &jpeg.Options{Quality: 80}); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func encodeGIF(t *testing.T, img image.Image) []byte {
	t.Helper()
	var buf bytes.Buffer
	if err := gif.Encode(&buf, img, nil); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// tinyWebP is a known 1x1 white lossy WebP file.
var tinyWebP, _ = base64.StdEncoding.DecodeString("UklGRiIAAABXRUJQVlA4IBYAAAAwAQCdASoBAAEADsD+JaQAA3AAAAAA")

func testImage(t *testing.T, rawURL string, data []byte) *Image {
	t.Helper()
	img, err := imageFromData(rawURL, data, false)
	if err != nil {
		t.Fatalf("imageFromData(%s): %v", rawURL, err)
	}
	return img
}

var ansiRe = regexp.MustCompile(`\x1b\[[0-9;]*m`)

func stripANSI(s string) string { return ansiRe.ReplaceAllString(s, "") }

// ---- protocol detection -------------------------------------------------------

func envLookup(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

func TestDetectProtocol(t *testing.T) {
	cases := []struct {
		name string
		env  map[string]string
		want Protocol
	}{
		{"kitty window id", map[string]string{"KITTY_WINDOW_ID": "1", "TERM": "xterm-kitty"}, Kitty},
		{"kitty term only", map[string]string{"TERM": "xterm-kitty"}, Kitty},
		{"ghostty term program", map[string]string{"TERM_PROGRAM": "ghostty", "TERM": "xterm-ghostty"}, Kitty},
		{"wezterm", map[string]string{"TERM_PROGRAM": "WezTerm"}, Kitty},
		{"wezterm executable", map[string]string{"WEZTERM_EXECUTABLE": "/usr/bin/wezterm"}, Kitty},
		{"iterm app", map[string]string{"TERM_PROGRAM": "iTerm.app", "TERM": "xterm-256color"}, ITerm2},
		{"lc terminal iterm2", map[string]string{"LC_TERMINAL": "iTerm2"}, ITerm2},
		{"iterm session id", map[string]string{"ITERM_SESSION_ID": "w0t0p0"}, ITerm2},
		{"foot", map[string]string{"TERM": "foot"}, Sixel},
		{"foot extra", map[string]string{"TERM": "foot-extra"}, Sixel},
		{"mlterm", map[string]string{"TERM": "mlterm-256color"}, Sixel},
		{"yaft", map[string]string{"TERM": "yaft-256color"}, Sixel},
		{"sixel in term", map[string]string{"TERM": "xterm-sixel"}, Sixel},
		{"mintty", map[string]string{"TERM_PROGRAM": "mintty", "TERM": "xterm"}, Sixel},
		{"plain xterm", map[string]string{"TERM": "xterm-256color"}, Halfblocks},
		{"apple terminal", map[string]string{"TERM_PROGRAM": "Apple_Terminal", "TERM": "xterm-256color"}, Halfblocks},
		{"empty env", map[string]string{}, Halfblocks},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if got := DetectProtocol(envLookup(tc.env)); got != tc.want {
				t.Errorf("DetectProtocol(%v) = %q, want %q", tc.env, got, tc.want)
			}
		})
	}
}

func TestParseAndResolveProtocol(t *testing.T) {
	for _, name := range ProtocolNames {
		p, ok := ParseProtocol(name)
		if !ok || string(p) != name {
			t.Errorf("ParseProtocol(%q) = %q, %v", name, p, ok)
		}
	}
	if p, ok := ParseProtocol("  KITTY "); !ok || p != Kitty {
		t.Errorf("ParseProtocol case/space handling failed: %q %v", p, ok)
	}
	if _, ok := ParseProtocol("gopher"); ok {
		t.Error("unknown protocol accepted")
	}

	kittyEnv := envLookup(map[string]string{"TERM": "xterm-kitty"})
	if got := ResolveProtocol("auto", kittyEnv); got != Kitty {
		t.Errorf("auto did not detect kitty: %q", got)
	}
	if got := ResolveProtocol("", kittyEnv); got != Kitty {
		t.Errorf("empty setting should behave like auto: %q", got)
	}
	if got := ResolveProtocol("sixel", kittyEnv); got != Sixel {
		t.Errorf("explicit setting ignored: %q", got)
	}
	if got := ResolveProtocol("disabled", kittyEnv); got != Disabled {
		t.Errorf("disabled setting ignored: %q", got)
	}
	if got := ResolveProtocol("bogus", kittyEnv); got != Kitty {
		t.Errorf("invalid setting should fall back to auto detection: %q", got)
	}
}

// ---- half blocks ----------------------------------------------------------------

func TestHalfblocksPixelMapping(t *testing.T) {
	img := fillRGBA(2, 2, func(x, y int) color.RGBA {
		switch {
		case x == 0 && y == 0:
			return color.RGBA{255, 0, 0, 255}
		case x == 1 && y == 0:
			return color.RGBA{0, 255, 0, 255}
		case x == 0 && y == 1:
			return color.RGBA{0, 0, 255, 255}
		default:
			return color.RGBA{255, 255, 255, 255}
		}
	})
	out, err := RendererFor(Halfblocks).Render(testImage(t, "mem://2x2", encodePNG(t, img)), 2, 1)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(out, "\n")
	if len(lines) != 1 {
		t.Fatalf("expected 1 line for 1 row, got %d", len(lines))
	}
	if got := stripANSI(out); got != "▀▀" {
		t.Fatalf("visible glyphs = %q, want ▀▀", got)
	}
	// Cell 0: fg red (top), bg blue (bottom). Cell 1: fg green, bg white.
	for _, want := range []string{
		"38;2;255;0;0m", "48;2;0;0;255m",
		"38;2;0;255;0m", "48;2;255;255;255m",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("missing ANSI sequence %q in %q", want, out)
		}
	}
	if !strings.HasSuffix(lines[0], "\x1b[0m") {
		t.Error("line should end with a reset")
	}
}

func TestHalfblocksAspectRatioAndBounds(t *testing.T) {
	cases := []struct {
		name        string
		w, h        int
		cols, rows  int
		wantLines   int
		maxLineCols int
	}{
		{"square in 10x10 cells uses 10x10 px", 100, 100, 10, 10, 5, 10},
		{"wide image", 200, 100, 10, 10, 3, 10},
		{"tall image", 100, 200, 10, 10, 10, 10},
		{"tiny box", 640, 360, 1, 1, 1, 1},
		{"odd pixel height", 3, 3, 3, 2, 2, 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			img := fillRGBA(tc.w, tc.h, func(x, y int) color.RGBA {
				return color.RGBA{uint8(x * 7), uint8(y * 5), 128, 255}
			})
			out, err := RendererFor(Halfblocks).Render(testImage(t, "mem://img", encodePNG(t, img)), tc.cols, tc.rows)
			if err != nil {
				t.Fatal(err)
			}
			lines := strings.Split(out, "\n")
			if len(lines) != tc.wantLines {
				t.Errorf("lines = %d, want %d", len(lines), tc.wantLines)
			}
			for i, line := range lines {
				plain := stripANSI(line)
				if len([]rune(plain)) > tc.maxLineCols {
					t.Errorf("line %d has %d cells, want <= %d", i, len([]rune(plain)), tc.maxLineCols)
				}
				if plain == "" {
					t.Errorf("line %d is empty", i)
				}
			}
		})
	}
}

func TestRenderRejectsBadInput(t *testing.T) {
	if _, err := RendererFor(Halfblocks).Render(nil, 10, 10); !errors.Is(err, errNoImage) {
		t.Errorf("nil image error = %v", err)
	}
	img := testImage(t, "mem://x", encodePNG(t, fillRGBA(4, 4, func(x, y int) color.RGBA { return color.RGBA{1, 2, 3, 255} })))
	for _, p := range []Protocol{Halfblocks, Kitty, ITerm2, Sixel} {
		if _, err := RendererFor(p).Render(img, 0, 10); err == nil {
			t.Errorf("%s accepted zero columns", p)
		}
		if _, err := RendererFor(p).Render(img, 10, 0); err == nil {
			t.Errorf("%s accepted zero rows", p)
		}
	}
	if _, err := RendererFor(Halfblocks).Render(&Image{URL: "x"}, 10, 10); !errors.Is(err, errNoImage) {
		t.Errorf("undecoded image error = %v", err)
	}
}

// ---- kitty / iterm2 / sixel / disabled ------------------------------------------

func TestKittyUnicodePlaceholders(t *testing.T) {
	// Noisy pixels keep the PNG large enough to require multiple 4096-byte
	// protocol chunks.
	img := fillRGBA(120, 80, func(x, y int) color.RGBA {
		h := uint32(x*73856093) ^ uint32(y*19349663) ^ uint32((x+1)*(y+7)*83492791)
		return color.RGBA{uint8(h), uint8(h >> 8), uint8(h >> 16), 255}
	})
	ti := testImage(t, "https://i.4cdn.org/g/1.png", encodePNG(t, img))

	const id = 12345 // 0x003039 -> fg color 0,48,57
	transmit, cells, err := RenderKittyPlaceholders(ti, id, 40, 20)
	if err != nil {
		t.Fatal(err)
	}

	// --- transmit command: a=T, U=1, explicit i=<id>, c/r, chunked base64 ---
	if !strings.HasPrefix(transmit, "\x1b_Ga=T,f=100,t=d,U=1,i=12345,c=40,r=20,q=2,m=1;") {
		t.Fatalf("unexpected kitty transmit header: %q", transmit[:min(100, len(transmit))])
	}
	if !strings.HasSuffix(transmit, "\x1b\\") {
		t.Fatal("kitty transmit must end with ST")
	}
	chunks := strings.Split(transmit, "\x1b\\")
	chunks = chunks[:len(chunks)-1] // drop the empty tail after the final ST
	if len(chunks) < 2 {
		t.Fatalf("expected chunked payload, got %d chunk(s)", len(chunks))
	}
	var payload strings.Builder
	for i, ch := range chunks {
		semi := strings.Index(ch, ";")
		if semi < 0 {
			t.Fatalf("chunk %d has no control/data separator", i)
		}
		ctrl, data := ch[:semi], ch[semi+1:]
		if i > 0 && !strings.HasPrefix(ctrl, "\x1b_Gm=") {
			t.Errorf("continuation chunk %d control = %q", i, ctrl)
		}
		if len(data) > 4096 {
			t.Errorf("chunk %d payload is %d bytes (> 4096)", i, len(data))
		}
		wantMore := "m=1"
		if i == len(chunks)-1 {
			wantMore = "m=0"
		}
		if !strings.Contains(ctrl, wantMore) {
			t.Errorf("chunk %d control %q missing %s", i, ctrl, wantMore)
		}
		payload.WriteString(data)
	}
	decoded, err := base64.StdEncoding.DecodeString(payload.String())
	if err != nil {
		t.Fatalf("payload is not valid base64: %v", err)
	}
	if !bytes.Equal(decoded, ti.Raw) {
		t.Error("kitty payload does not round-trip to the original PNG bytes")
	}

	// --- placeholder grid: rows x cols of U+10EEEE with row/column diacritics ---
	lines := strings.Split(cells, "\n")
	if len(lines) != 20 {
		t.Fatalf("placeholder rows = %d, want 20", len(lines))
	}
	for r, line := range lines {
		if got := strings.Count(line, string(KittyPlaceholderRune)); got != 40 {
			t.Errorf("row %d has %d placeholder cells, want 40", r, got)
		}
		if !strings.Contains(line, "\x1b[38;2;0;48;57m") {
			t.Errorf("row %d missing 24-bit image-ID foreground color: %q", r, line[:min(30, len(line))])
		}
		if !strings.HasSuffix(line, "\x1b[39m") {
			t.Errorf("row %d should reset foreground at end", r)
		}
		if got := runewidth.StringWidth(stripANSI(line)); got != 40 {
			t.Errorf("row %d visible width = %d, want 40", r, got)
		}
	}
	// Row/column diacritic order: cell (0,0)=U+0305,U+0305; (0,1)=U+0305,U+030D;
	// (1,0)=U+030D,U+0305.
	firstCell := string(KittyPlaceholderRune) + "\u0305\u0305"
	secondCell := string(KittyPlaceholderRune) + "\u0305\u030D"
	row1Cell := string(KittyPlaceholderRune) + "\u030D\u0305"
	if !strings.Contains(lines[0], firstCell+secondCell) {
		t.Errorf("row 0 starts with wrong diacritics: %q", lines[0][:min(60, len(lines[0]))])
	}
	if !strings.Contains(lines[1], row1Cell) {
		t.Errorf("row 1 starts with wrong diacritics: %q", lines[1][:min(60, len(lines[1]))])
	}

	// The simple Renderer wrapper returns transmit + newline + grid.
	defTransmit, defCells, err := RenderKittyPlaceholders(ti, KittyDefaultImageID, 40, 20)
	if err != nil {
		t.Fatal(err)
	}
	wrapped, err := RendererFor(Kitty).Render(ti, 40, 20)
	if err != nil {
		t.Fatal(err)
	}
	if wrapped != defTransmit+"\n"+defCells {
		t.Error("kittyRenderer.Render should wrap RenderKittyPlaceholders with KittyDefaultImageID")
	}

	// Delete command uses the explicit image ID.
	if got, want := KittyDelete(id), "\x1b_Ga=d,d=i,i=12345\x1b\\"; got != want {
		t.Errorf("KittyDelete = %q, want %q", got, want)
	}

	// Non-PNG input is transcoded to PNG.
	jpg := testImage(t, "https://i.4cdn.org/g/2.jpg", encodeJPEG(t, fillRGBA(32, 32, func(x, y int) color.RGBA { return color.RGBA{9, 9, 9, 255} })))
	tr, _, err := RenderKittyPlaceholders(jpg, 7, 10, 5)
	if err != nil {
		t.Fatal(err)
	}
	firstChunk := strings.SplitN(tr, "\x1b\\", 2)[0]
	semi := strings.Index(firstChunk, ";")
	decoded, err = base64.StdEncoding.DecodeString(firstChunk[semi+1:])
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(decoded, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("JPEG input was not transcoded to PNG for kitty")
	}

	// Invalid ids/dimensions are rejected instead of producing broken escapes.
	for _, tc := range []struct {
		id, cols, rows int
	}{
		{0, 10, 5}, {-1, 10, 5}, {0x1000000, 10, 5}, {7, 0, 5}, {7, 10, 0},
		{7, len(kittyRowColDiacritics) + 1, 5}, {7, 10, len(kittyRowColDiacritics) + 1},
	} {
		if _, _, err := RenderKittyPlaceholders(ti, tc.id, tc.cols, tc.rows); err == nil {
			t.Errorf("RenderKittyPlaceholders(id=%d, %dx%d) should fail", tc.id, tc.cols, tc.rows)
		}
	}
}

func TestITerm2Renderer(t *testing.T) {
	img := fillRGBA(64, 32, func(x, y int) color.RGBA { return color.RGBA{uint8(x * 4), 20, 30, 255} })
	raw := encodePNG(t, img)
	ti := testImage(t, "https://i.4cdn.org/g/1797840720000.png", raw)
	out, err := RendererFor(ITerm2).Render(ti, 80, 24)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "\x1b]1337;File=name=") {
		t.Fatalf("unexpected iterm2 prefix: %q", out[:40])
	}
	if !strings.HasSuffix(out, "\x07") {
		t.Fatal("iterm2 sequence must end with BEL")
	}
	for _, want := range []string{"inline=1;width=80;height=24;preserveAspectRatio=1", "size=" + strconv.Itoa(len(raw))} {
		if !strings.Contains(out, want) {
			t.Errorf("missing %q in iterm2 sequence", want)
		}
	}
	idx := strings.LastIndex(out, ":")
	payload := strings.TrimSuffix(out[idx+1:], "\x07")
	decoded, err := base64.StdEncoding.DecodeString(payload)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(decoded, raw) {
		t.Error("iterm2 payload does not match the original PNG bytes")
	}
	nameB64 := strings.TrimPrefix(out, "\x1b]1337;File=name=")
	nameB64 = nameB64[:strings.Index(nameB64, ";")]
	nameBytes, _ := base64.StdEncoding.DecodeString(nameB64)
	if string(nameBytes) != "1797840720000.png" {
		t.Errorf("encoded name = %q", nameBytes)
	}

	// JPEG bytes are passed through unchanged.
	jpgRaw := encodeJPEG(t, fillRGBA(16, 16, func(x, y int) color.RGBA { return color.RGBA{200, 100, 50, 255} }))
	jpg := testImage(t, "https://i.4cdn.org/g/pic.jpg", jpgRaw)
	out, err = RendererFor(ITerm2).Render(jpg, 10, 5)
	if err != nil {
		t.Fatal(err)
	}
	payload = strings.TrimSuffix(out[strings.LastIndex(out, ":")+1:], "\x07")
	decoded, _ = base64.StdEncoding.DecodeString(payload)
	if !bytes.Equal(decoded, jpgRaw) {
		t.Error("iterm2 should pass JPEG through without transcoding")
	}

	// WebP is transcoded to PNG.
	if len(tinyWebP) == 0 {
		t.Fatal("bad embedded webp fixture")
	}
	webpImg, err := imageFromData("https://i.4cdn.org/g/pic.webp", tinyWebP, false)
	if err != nil {
		t.Fatalf("webp decode: %v", err)
	}
	out, err = RendererFor(ITerm2).Render(webpImg, 4, 4)
	if err != nil {
		t.Fatal(err)
	}
	payload = strings.TrimSuffix(out[strings.LastIndex(out, ":")+1:], "\x07")
	decoded, _ = base64.StdEncoding.DecodeString(payload)
	if !bytes.HasPrefix(decoded, []byte("\x89PNG\r\n\x1a\n")) {
		t.Error("webp was not transcoded to PNG for iterm2")
	}
}

func TestSixelRenderer(t *testing.T) {
	img := fillRGBA(120, 60, func(x, y int) color.RGBA {
		switch {
		case x < 40:
			return color.RGBA{255, 0, 0, 255}
		case x < 80:
			return color.RGBA{0, 255, 0, 255}
		default:
			return color.RGBA{0, 0, 255, 255}
		}
	})
	out, err := RendererFor(Sixel).Render(testImage(t, "mem://sixel", encodePNG(t, img)), 12, 3)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "\x1bPq\"1;1;") {
		t.Fatalf("unexpected sixel header: %q", out[:min(30, len(out))])
	}
	if !strings.HasSuffix(out, "\x1b\\") {
		t.Fatal("sixel sequence must end with ST")
	}
	// Raster dimensions must fit the cell box (10x20 px per cell).
	re := regexp.MustCompile(`^"\d+;\d+;(\d+);(\d+)`)
	m := re.FindStringSubmatch(strings.TrimPrefix(out, "\x1bPq"))
	if m == nil {
		t.Fatal("missing raster attributes")
	}
	rw, err1 := strconv.Atoi(m[1])
	rh, err2 := strconv.Atoi(m[2])
	if err1 != nil || err2 != nil {
		t.Fatalf("bad raster attributes: %v %v", err1, err2)
	}
	if rw < 1 || rw > 12*sixelCellW || rh < 1 || rh > 3*sixelCellH {
		t.Errorf("raster %dx%d outside 12x3 cell box", rw, rh)
	}
	// Every referenced color register must be defined.
	defRe := regexp.MustCompile(`#(\d+);2;(\d+);(\d+);(\d+)`)
	defs := map[string]bool{}
	for _, d := range defRe.FindAllStringSubmatch(out, -1) {
		defs[d[1]] = true
		for _, pct := range d[2:5] {
			v, err := strconv.Atoi(pct)
			if err != nil || v < 0 || v > 100 {
				t.Errorf("color percentage out of range: %v", d)
			}
		}
	}
	body := defRe.ReplaceAllString(out, "")
	for _, ref := range regexp.MustCompile(`#(\d+)`).FindAllStringSubmatch(body, -1) {
		if !defs[ref[1]] {
			t.Errorf("sixel references undefined color register #%s", ref[1])
		}
	}
	for _, want := range []string{"$", "-", "@"} {
		if !strings.Contains(out, want) {
			t.Errorf("sixel output missing %q", want)
		}
	}
	// Solid-color image should use run-length encoding.
	solid := fillRGBA(64, 12, func(x, y int) color.RGBA { return color.RGBA{255, 0, 0, 255} })
	out, err = RendererFor(Sixel).Render(testImage(t, "mem://solid", encodePNG(t, solid)), 8, 2)
	if err != nil {
		t.Fatal(err)
	}
	if !regexp.MustCompile(`!\d+[@A-Za-z]`).MatchString(out) {
		t.Errorf("expected sixel RLE in %q", out)
	}
}

func TestDisabledRenderer(t *testing.T) {
	out, err := RendererFor(Disabled).Render(nil, 10, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(out, "disabled") || strings.Contains(out, "\x1b[") {
		t.Fatalf("unexpected disabled placeholder: %q", out)
	}
	if RendererFor(Disabled).Protocol() != Disabled || RendererFor(Kitty).Protocol() != Kitty ||
		RendererFor(ITerm2).Protocol() != ITerm2 || RendererFor(Sixel).Protocol() != Sixel ||
		RendererFor(Halfblocks).Protocol() != Halfblocks || RendererFor(Auto).Protocol() != Halfblocks {
		t.Error("renderer protocol identities wrong")
	}
}

func TestFitSize(t *testing.T) {
	cases := []struct{ sw, sh, mw, mh, w, h int }{
		{200, 100, 100, 100, 100, 50},
		{100, 200, 100, 100, 50, 100},
		{10, 10, 0, 10, 0, 0},
		{1, 1000, 10, 10, 1, 10},
		{1000, 1, 10, 10, 10, 1},
	}
	for _, c := range cases {
		w, h := fitSize(c.sw, c.sh, c.mw, c.mh)
		if w != c.w || h != c.h {
			t.Errorf("fitSize(%d,%d,%d,%d) = %d,%d want %d,%d", c.sw, c.sh, c.mw, c.mh, w, h, c.w, c.h)
		}
	}
}

// ---- LRU cache ----------------------------------------------------------------------

func TestImageLRU(t *testing.T) {
	lru := newImageLRU(2)
	a, b, c := &Image{URL: "a"}, &Image{URL: "b"}, &Image{URL: "c"}
	lru.Add("a", a)
	lru.Add("b", b)
	if _, ok := lru.Get("a"); !ok { // a becomes most recent
		t.Fatal("a should be cached")
	}
	lru.Add("c", c) // evicts b
	if _, ok := lru.Get("b"); ok {
		t.Fatal("b should have been evicted")
	}
	if got, ok := lru.Get("a"); !ok || got != a {
		t.Fatal("a should still be cached")
	}
	if keys := lru.Keys(); len(keys) != 2 || keys[0] != "a" || keys[1] != "c" {
		t.Fatalf("keys = %v, want [a c]", keys)
	}
	lru.Add("a", c) // update in place
	if lru.Len() != 2 {
		t.Fatalf("len = %d", lru.Len())
	}
	lru.Add("d", a)
	lru.Add("e", b)
	if lru.Len() != 2 {
		t.Fatalf("capacity exceeded: %v", lru.Keys())
	}
	if keys := lru.Keys(); keys[0] != "e" || keys[1] != "d" {
		t.Fatalf("keys after eviction = %v", keys)
	}
}

// ---- opener -------------------------------------------------------------------------

func TestBuildOpenCommand(t *testing.T) {
	cases := []struct {
		goos, target, player string
		name                 string
		args                 []string
		wantErr              bool
	}{
		{"darwin", "/tmp/a b.png", "", "open", []string{"/tmp/a b.png"}, false},
		{"linux", "/tmp/a.png", "", "xdg-open", []string{"/tmp/a.png"}, false},
		{"freebsd", "/tmp/a.png", "", "xdg-open", []string{"/tmp/a.png"}, false},
		{"windows", `C:\tmp\a.png`, "", "rundll32", []string{"url.dll,FileProtocolHandler", `C:\tmp\a.png`}, false},
		{"darwin", "/tmp/v.webm", "mpv --fs --hwdec=auto", "mpv", []string{"--fs", "--hwdec=auto", "/tmp/v.webm"}, false},
		{"linux", "/tmp/v.mp4", "  vlc  ", "vlc", []string{"/tmp/v.mp4"}, false},
		{"darwin", "", "", "", nil, true},
		{"darwin", "   ", "mpv", "", nil, true},
	}
	for _, tc := range cases {
		name, args, err := BuildOpenCommand(tc.goos, tc.target, tc.player)
		if tc.wantErr {
			if err == nil {
				t.Errorf("BuildOpenCommand(%q,%q,%q) should fail", tc.goos, tc.target, tc.player)
			}
			continue
		}
		if err != nil {
			t.Errorf("BuildOpenCommand(%q,%q,%q): %v", tc.goos, tc.target, tc.player, err)
			continue
		}
		if name != tc.name || strings.Join(args, "\x00") != strings.Join(tc.args, "\x00") {
			t.Errorf("BuildOpenCommand(%q,%q,%q) = %s %v, want %s %v", tc.goos, tc.target, tc.player, name, args, tc.name, tc.args)
		}
	}
}

type fakeOpener struct {
	mu      sync.Mutex
	targets []string
	players []string
	err     error
}

func (f *fakeOpener) Open(target, player string) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.targets = append(f.targets, target)
	f.players = append(f.players, player)
	return f.err
}

// ---- Manager ------------------------------------------------------------------------

func TestEmbeddedDemoImages(t *testing.T) {
	m := NewManager(Options{CacheDir: t.TempDir()})
	ctx := context.Background()
	for _, name := range []string{"demo1.png", "demo2.png", "demo3.png", "demo4.png"} {
		img, err := m.Load(ctx, "embedded://"+name)
		if err != nil {
			t.Fatalf("Load(%s): %v", name, err)
		}
		if !img.Embedded || img.Format != "png" || img.Mime != "image/png" {
			t.Errorf("%s metadata wrong: %+v", name, img)
		}
		if img.Width != 640 || img.Height != 360 {
			t.Errorf("%s size = %dx%d, want 640x360", name, img.Width, img.Height)
		}
		out, err := m.Render(img, "halfblocks", 30, 8)
		if err != nil {
			t.Fatalf("Render(%s): %v", name, err)
		}
		lines := strings.Split(out, "\n")
		if len(lines) == 0 || len(lines) > 8 {
			t.Errorf("%s rendered to %d lines, want <= 8", name, len(lines))
		}
	}
	// Path traversal and unknown names are rejected.
	for _, bad := range []string{"embedded://../config.toml", "embedded://nope.png", "embedded://"} {
		if _, err := m.Load(ctx, bad); err == nil {
			t.Errorf("Load(%q) should fail", bad)
		}
	}
}

func TestImageDecoders(t *testing.T) {
	pngData := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{uint8(x * 30), 40, 50, 255} }))
	jpgData := encodeJPEG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{200, uint8(y * 30), 50, 255} }))
	gifData := encodeGIF(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{10, 220, 30, 255} }))
	cases := []struct {
		name, mime, format string
		data               []byte
	}{
		{"png", "image/png", "png", pngData},
		{"jpeg", "image/jpeg", "jpeg", jpgData},
		{"gif", "image/gif", "gif", gifData},
		{"webp", "image/webp", "webp", tinyWebP},
	}
	for _, tc := range cases {
		img, err := imageFromData("mem://"+tc.name, tc.data, false)
		if err != nil {
			t.Errorf("%s decode: %v", tc.name, err)
			continue
		}
		if img.Mime != tc.mime || img.Format != tc.format {
			t.Errorf("%s metadata = %s/%s", tc.name, img.Mime, img.Format)
		}
		if img.Width < 1 || img.Height < 1 {
			t.Errorf("%s bounds = %dx%d", tc.name, img.Width, img.Height)
		}
		if _, err := RendererFor(Halfblocks).Render(img, 4, 2); err != nil {
			t.Errorf("%s halfblocks render: %v", tc.name, err)
		}
	}
	if _, err := imageFromData("mem://junk", []byte("not an image"), false); err == nil {
		t.Error("junk data should fail to decode")
	}
}

// countingImageServer serves PNG images for paths and counts requests.
type countingImageServer struct {
	srv   *httptest.Server
	mu    sync.Mutex
	hits  map[string]int
	uas   []string
	blob  []byte
	block chan struct{} // when non-nil, handlers wait for it to close
	total atomic.Int32
}

func newCountingImageServer(t *testing.T, blob []byte) *countingImageServer {
	t.Helper()
	c := &countingImageServer{hits: map[string]int{}, blob: blob}
	c.srv = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		c.mu.Lock()
		c.hits[r.URL.Path]++
		c.uas = append(c.uas, r.Header.Get("User-Agent"))
		block := c.block
		c.mu.Unlock()
		c.total.Add(1)
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if block != nil {
			<-block
		}
		switch {
		case strings.HasPrefix(r.URL.Path, "/404"):
			http.NotFound(w, r)
		case strings.HasPrefix(r.URL.Path, "/junk"):
			_, _ = w.Write([]byte("this is definitely not a png"))
		case strings.HasPrefix(r.URL.Path, "/big"):
			_, _ = w.Write(bytes.Repeat([]byte{0x89}, 4096))
		default:
			_, _ = w.Write(c.blob)
		}
	}))
	t.Cleanup(c.srv.Close)
	return c
}

func (c *countingImageServer) hitCount(path string) int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.hits[path]
}

func TestManagerLoadCachesInMemoryAndOnDisk(t *testing.T) {
	src := fillRGBA(40, 20, func(x, y int) color.RGBA { return color.RGBA{uint8(x * 6), uint8(y * 12), 200, 255} })
	blob := encodePNG(t, src)
	srv := newCountingImageServer(t, blob)
	cacheDir := t.TempDir()

	m := NewManager(Options{CacheDir: cacheDir, Client: srv.srv.Client(), MemoryItems: 4})
	ctx := context.Background()
	url := srv.srv.URL + "/img/pic.png"

	img, err := m.Load(ctx, url)
	if err != nil {
		t.Fatalf("first Load: %v", err)
	}
	if img.Width != 40 || img.Height != 20 || img.Format != "png" || img.Embedded {
		t.Fatalf("unexpected image: %+v", img)
	}
	if got := srv.hitCount("/img/pic.png"); got != 1 {
		t.Fatalf("hits after first load = %d, want 1", got)
	}
	srv.mu.Lock()
	ua := srv.uas[0]
	srv.mu.Unlock()
	if ua != "chantty/0.1.0" {
		t.Errorf("image download User-Agent = %q", ua)
	}

	// Second load is served from the memory LRU.
	if _, err := m.Load(ctx, url); err != nil {
		t.Fatal(err)
	}
	if got := srv.hitCount("/img/pic.png"); got != 1 {
		t.Fatalf("hits after memory-cache load = %d, want 1", got)
	}

	// A fresh manager (empty memory cache) reuses the disk cache.
	m2 := NewManager(Options{CacheDir: cacheDir, Client: srv.srv.Client()})
	img2, err := m2.Load(ctx, url)
	if err != nil {
		t.Fatalf("Load from disk cache: %v", err)
	}
	if img2.Width != 40 || srv.hitCount("/img/pic.png") != 1 {
		t.Fatalf("disk cache miss: hits=%d", srv.hitCount("/img/pic.png"))
	}

	// A corrupt disk cache entry is refetched transparently.
	diskPath := m2.diskPath(url)
	if err := os.WriteFile(diskPath, []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	m3 := NewManager(Options{CacheDir: cacheDir, Client: srv.srv.Client()})
	if _, err := m3.Load(ctx, url); err != nil {
		t.Fatalf("Load with corrupt cache: %v", err)
	}
	if got := srv.hitCount("/img/pic.png"); got != 2 {
		t.Fatalf("hits after corrupt cache = %d, want 2", got)
	}
}

func TestManagerErrors(t *testing.T) {
	blob := encodePNG(t, fillRGBA(4, 4, func(x, y int) color.RGBA { return color.RGBA{1, 1, 1, 255} }))
	srv := newCountingImageServer(t, blob)
	m := NewManager(Options{CacheDir: t.TempDir(), Client: srv.srv.Client(), MaxBytes: 1024})
	ctx := context.Background()

	if _, err := m.Load(ctx, srv.srv.URL+"/404/x.png"); err == nil || !strings.Contains(err.Error(), "404") {
		t.Errorf("404 error = %v", err)
	}
	if _, err := m.Load(ctx, srv.srv.URL+"/junk/x.png"); err == nil || !strings.Contains(err.Error(), "decode") {
		t.Errorf("junk error = %v", err)
	}
	if _, err := m.Load(ctx, srv.srv.URL+"/big/x.png"); err == nil || !strings.Contains(err.Error(), "exceeds") {
		t.Errorf("size limit error = %v", err)
	}
	if _, err := m.Load(ctx, ""); err == nil {
		t.Error("empty URL should fail")
	}
	if _, err := m.Load(ctx, "ftp://example.test/x.png"); err == nil || !strings.Contains(err.Error(), "unsupported") {
		t.Errorf("unsupported scheme error = %v", err)
	}
	// Connection failures surface as errors.
	dead := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {}))
	deadURL := dead.URL
	dead.Close()
	if _, err := m.Load(ctx, deadURL+"/x.png"); err == nil {
		t.Error("request to a closed server should fail")
	}
}

func TestManagerDeduplicatesInflightRequests(t *testing.T) {
	blob := encodePNG(t, fillRGBA(16, 16, func(x, y int) color.RGBA { return color.RGBA{90, 90, 90, 255} }))
	srv := newCountingImageServer(t, blob)
	release := make(chan struct{})
	srv.mu.Lock()
	srv.block = release
	srv.mu.Unlock()

	m := NewManager(Options{CacheDir: t.TempDir(), Client: srv.srv.Client()})
	url := srv.srv.URL + "/slow/pic.png"
	ctx := context.Background()

	const callers = 4
	var wg sync.WaitGroup
	results := make([]*Image, callers)
	errs := make([]error, callers)
	for i := 0; i < callers; i++ {
		wg.Add(1)
		go func(i int) {
			defer wg.Done()
			results[i], errs[i] = m.Load(ctx, url)
		}(i)
	}
	// Give the goroutines time to pile up on the in-flight call.
	deadline := time.Now().Add(2 * time.Second)
	for srv.total.Load() == 0 && time.Now().Before(deadline) {
		time.Sleep(2 * time.Millisecond)
	}
	time.Sleep(20 * time.Millisecond)
	close(release)
	wg.Wait()

	for i := 0; i < callers; i++ {
		if errs[i] != nil {
			t.Fatalf("caller %d: %v", i, errs[i])
		}
		if results[i] == nil || results[i].Width != 16 {
			t.Fatalf("caller %d got %+v", i, results[i])
		}
	}
	if got := srv.total.Load(); got != 1 {
		t.Fatalf("server received %d requests for %d concurrent Load calls, want 1", got, callers)
	}
}

func TestManagerLRUEvictionUsesDiskCache(t *testing.T) {
	blob := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{5, 6, 7, 255} }))
	srv := newCountingImageServer(t, blob)
	m := NewManager(Options{CacheDir: t.TempDir(), Client: srv.srv.Client(), MemoryItems: 2})
	ctx := context.Background()
	a, b, c := srv.srv.URL+"/a.png", srv.srv.URL+"/b.png", srv.srv.URL+"/c.png"
	for _, u := range []string{a, b, a, c} {
		if _, err := m.Load(ctx, u); err != nil {
			t.Fatal(err)
		}
	}
	keys := m.memo.Keys()
	if len(keys) != 2 || keys[0] != c || keys[1] != a {
		t.Fatalf("LRU keys = %v, want [c a]", keys)
	}
	if _, ok := m.memo.Get(b); ok {
		t.Fatal("b should have been evicted from the memory LRU")
	}
	hitsBefore := srv.total.Load()
	if _, err := m.Load(ctx, b); err != nil {
		t.Fatal(err)
	}
	// b was evicted from memory but is still on disk: no new network request,
	// and it is back in the memory LRU (evicting the least recent entry a).
	if got := srv.total.Load(); got != hitsBefore {
		t.Errorf("reloading an evicted image hit the network (%d -> %d); disk cache not used", hitsBefore, got)
	}
	if keys := m.memo.Keys(); len(keys) != 2 || keys[0] != b || keys[1] != c {
		t.Errorf("LRU keys after reload = %v, want [b c]", keys)
	}
}

func TestManagerMaterializeAndOpenExternal(t *testing.T) {
	blob := encodePNG(t, fillRGBA(10, 10, func(x, y int) color.RGBA { return color.RGBA{50, 60, 70, 255} }))
	srv := newCountingImageServer(t, blob)
	opener := &fakeOpener{}
	cacheDir := t.TempDir()
	m := NewManager(Options{CacheDir: cacheDir, Client: srv.srv.Client(), Opener: opener})
	ctx := context.Background()

	// Embedded image: written to the cache dir, no network.
	path, err := m.OpenExternal(ctx, "embedded://demo1.png", "")
	if err != nil {
		t.Fatalf("OpenExternal embedded: %v", err)
	}
	data, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(data, mustReadEmbedded(t, "demo1.png")) {
		t.Fatalf("materialized embedded file wrong: %v", err)
	}
	if filepath.Dir(path) != cacheDir {
		t.Errorf("embedded file written outside cache dir: %s", path)
	}
	// Same file is reused on the second call without an extra opener target change.
	if _, err := m.Materialize(ctx, "embedded://demo1.png"); err != nil || path != filepath.Join(cacheDir, "demo-demo1.png") {
		t.Fatalf("Materialize = %q, %v", path, err)
	}

	// Remote image with a custom player.
	url := srv.srv.URL + "/img/remote.png"
	path2, err := m.OpenExternal(ctx, url, "mpv --fs")
	if err != nil {
		t.Fatalf("OpenExternal remote: %v", err)
	}
	if got, _ := os.ReadFile(path2); !bytes.Equal(got, blob) {
		t.Error("remote file content mismatch")
	}
	// Second open reuses the cached file and issues no new request.
	if _, err := m.OpenExternal(ctx, url, "mpv --fs"); err != nil {
		t.Fatal(err)
	}
	if srv.hitCount("/img/remote.png") != 1 {
		t.Errorf("remote file downloaded more than once")
	}

	opener.mu.Lock()
	if len(opener.targets) != 3 || opener.targets[1] != path2 || opener.players[1] != "mpv --fs" || opener.players[0] != "" {
		opener.mu.Unlock()
		t.Fatalf("opener calls = %v / %v", opener.targets, opener.players)
	}
	if opener.players[2] != "mpv --fs" {
		t.Errorf("player not forwarded on second open: %v", opener.players)
	}
	opener.mu.Unlock()

	// Opener failures are surfaced.
	opener.mu.Lock()
	opener.err = errors.New("no player installed")
	opener.mu.Unlock()
	if _, err := m.OpenExternal(ctx, "embedded://demo2.png", "mpv"); err == nil || !strings.Contains(err.Error(), "no player") {
		t.Errorf("opener error not surfaced: %v", err)
	}
}

func TestManagerRenderUsesDetectedProtocol(t *testing.T) {
	blob := encodePNG(t, fillRGBA(16, 16, func(x, y int) color.RGBA { return color.RGBA{11, 22, 33, 255} }))
	m := NewManager(Options{
		CacheDir:  t.TempDir(),
		LookupEnv: envLookup(map[string]string{"TERM": "xterm-kitty"}),
	})
	img, err := m.Load(context.Background(), "embedded://demo1.png")
	if err != nil {
		t.Fatal(err)
	}
	if got := m.Protocol("auto"); got != Kitty {
		t.Fatalf("Protocol(auto) = %q, want kitty", got)
	}
	out, err := m.Render(img, "auto", 20, 10)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "\x1b_G") {
		t.Errorf("auto render did not pick kitty: %q", out[:min(20, len(out))])
	}
	out, err = m.Render(img, "halfblocks", 20, 10)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(out, "\x1b_G") || !strings.Contains(out, "▀") {
		t.Error("explicit halfblocks override ignored")
	}
	_ = blob
}

func TestManagerRenderOverlayProtocols(t *testing.T) {
	kittyMgr := NewManager(Options{
		CacheDir:  t.TempDir(),
		LookupEnv: envLookup(map[string]string{"TERM": "xterm-kitty"}),
	})
	img, err := kittyMgr.Load(context.Background(), "embedded://demo1.png")
	if err != nil {
		t.Fatal(err)
	}

	// Kitty: cell-based placeholder grid + separate transmit control.
	out, err := kittyMgr.RenderOverlay(img, "auto", 4242, 30, 10)
	if err != nil {
		t.Fatalf("kitty RenderOverlay: %v", err)
	}
	if out.Protocol != Kitty || out.Raw || out.Control == "" {
		t.Fatalf("unexpected kitty OverlayOutput: protocol=%s raw=%v control-len=%d", out.Protocol, out.Raw, len(out.Control))
	}
	if !strings.Contains(out.Control, "U=1,i=4242,c=30,r=10") || !strings.Contains(out.Control, "a=T") {
		t.Errorf("kitty control missing placeholder placement fields: %q", out.Control[:min(80, len(out.Control))])
	}
	if strings.Contains(out.Content, "\x1b_G") {
		t.Error("kitty cell content must not contain the transmit control sequence")
	}
	if got := strings.Count(out.Content, string(KittyPlaceholderRune)); got != 300 {
		t.Errorf("kitty placeholder cells = %d, want 300", got)
	}
	if strings.Contains(out.Content, string(KittyPlaceholderRune)+"\u0305\u0305") == false {
		t.Error("kitty placeholder content missing diacritics")
	}

	// Half blocks: cell content, no control, not raw.
	out, err = kittyMgr.RenderOverlay(img, "halfblocks", 4242, 30, 10)
	if err != nil || out.Protocol != Halfblocks || out.Raw || out.Control != "" || !strings.Contains(out.Content, "▀") {
		t.Fatalf("halfblocks OverlayOutput = %+v, %v", out, err)
	}

	// Disabled: cell content placeholder text.
	out, err = kittyMgr.RenderOverlay(img, "disabled", 1, 30, 10)
	if err != nil || out.Protocol != Disabled || out.Raw || !strings.Contains(out.Content, "disabled") {
		t.Fatalf("disabled OverlayOutput = %+v, %v", out, err)
	}

	// iTerm2 and sixel are raw graphics sequences with no cell content.
	for _, tc := range []struct {
		setting string
		proto   Protocol
		prefix  string
	}{
		{"iterm2", ITerm2, "\x1b]1337;File="},
		{"sixel", Sixel, "\x1bPq"},
	} {
		out, err := kittyMgr.RenderOverlay(img, tc.setting, 1, 30, 10)
		if err != nil || out.Protocol != tc.proto || !out.Raw || out.Control != "" || !strings.HasPrefix(out.Content, tc.prefix) {
			t.Errorf("%s OverlayOutput = proto %s raw=%v control=%q content prefix %q err=%v",
				tc.setting, out.Protocol, out.Raw, out.Control, out.Content[:min(20, len(out.Content))], err)
		}
	}

	if _, err := kittyMgr.RenderOverlay(nil, "halfblocks", 1, 10, 5); !errors.Is(err, errNoImage) {
		t.Errorf("nil image error = %v", err)
	}
}

func mustReadEmbedded(t *testing.T, name string) []byte {
	t.Helper()
	data, err := readEmbedded(name)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
