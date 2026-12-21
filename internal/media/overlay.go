package media

import "fmt"

// OverlayOutput is the result of rendering an image for the TUI image
// overlay. Content is cell-based text (half blocks, Kitty Unicode
// placeholders, disabled placeholder) unless Raw is true, in which case
// Content is a terminal graphics escape sequence (iTerm2, sixel) that must be
// emitted verbatim. Control holds zero-width protocol commands (currently the
// Kitty transmit command) that must be written before the frame.
type OverlayOutput struct {
	Protocol Protocol
	Content  string
	Control  string
	Raw      bool
}

// RenderOverlay renders img for the image overlay using the configured
// protocol setting. imageID is used as the Kitty image ID for placeholder
// placements and must be explicit and unique per open image.
func (m *Manager) RenderOverlay(img *Image, setting string, imageID, cols, rows int) (OverlayOutput, error) {
	if img == nil {
		return OverlayOutput{}, errNoImage
	}
	p := m.Protocol(setting)
	switch p {
	case Kitty:
		transmit, cells, err := RenderKittyPlaceholders(img, imageID, cols, rows)
		if err != nil {
			return OverlayOutput{Protocol: p}, err
		}
		return OverlayOutput{Protocol: p, Content: cells, Control: transmit}, nil
	case ITerm2, Sixel:
		content, err := RendererFor(p).Render(img, cols, rows)
		if err != nil {
			return OverlayOutput{Protocol: p}, err
		}
		return OverlayOutput{Protocol: p, Content: content, Raw: true}, nil
	case Disabled:
		content, err := RendererFor(p).Render(img, cols, rows)
		return OverlayOutput{Protocol: p, Content: content}, err
	case Halfblocks:
		content, err := RendererFor(p).Render(img, cols, rows)
		return OverlayOutput{Protocol: p, Content: content}, err
	default:
		return OverlayOutput{}, fmt.Errorf("media: unsupported overlay protocol %q", p)
	}
}
