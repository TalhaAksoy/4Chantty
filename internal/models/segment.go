package models

import "strings"

// SegmentKind identifies the semantic role of a run of text inside a post.
type SegmentKind uint8

const (
	// SegText is plain text.
	SegText SegmentKind = iota
	// SegGreentext is text inside <span class="quote"> (rendered green).
	SegGreentext
	// SegQuoteLink is an <a class="quotelink"> (>>123456 / >>>/g/123456).
	SegQuoteLink
	// SegSpoiler is text inside <s> (hidden until revealed).
	SegSpoiler
	// SegLink is a regular hyperlink.
	SegLink
	// SegCode is text inside <pre class="prettyprint">.
	SegCode
)

// String returns a stable, human readable name for the kind (handy in tests).
func (k SegmentKind) String() string {
	switch k {
	case SegText:
		return "text"
	case SegGreentext:
		return "greentext"
	case SegQuoteLink:
		return "quotelink"
	case SegSpoiler:
		return "spoiler"
	case SegLink:
		return "link"
	case SegCode:
		return "code"
	default:
		return "unknown"
	}
}

// Segment is a styled, already-unescaped run of a post comment. Raw HTML
// never reaches the UI: the parser turns every tag into one of these kinds.
type Segment struct {
	Kind    SegmentKind
	Text    string
	URL     string // external link target (SegLink only)
	RefNo   int    // target post number (SegQuoteLink only)
	Board   string // cross-board target, lowercase; "" means the same board
	Green   bool   // segment is part of a greentext line
	Spoiler bool   // segment is hidden behind <s>
}

// IsSpoiler reports whether the segment must be masked until spoilers are
// revealed.
func (s Segment) IsSpoiler() bool { return s.Spoiler || s.Kind == SegSpoiler }

// IsGreen reports whether the segment belongs to a greentext line.
func (s Segment) IsGreen() bool { return s.Green || s.Kind == SegGreentext }

// QuoteRef is a unique reference to a quoted post. Board is empty when the
// reference points at the current board (and, for thread graphs, the current
// thread).
type QuoteRef struct {
	No    int
	Board string
}

// MaskChar replaces every visible character of a hidden spoiler.
const MaskChar = "█"

// Comment is the parsed representation of a post's "com" field.
type Comment struct {
	Segments  []Segment
	Quotes    []QuoteRef // unique quoted posts, in order of appearance
	Backlinks []int      // post numbers that quote this post (filled per thread)
}

// Text flattens the comment into plain text. When revealSpoilers is false,
// spoiler characters are replaced with MaskChar. Whitespace (including
// newlines) inside spoilers is preserved so layout does not shift.
func (c Comment) Text(revealSpoilers bool) string {
	var b strings.Builder
	for _, s := range c.Segments {
		if s.IsSpoiler() && !revealSpoilers {
			for _, r := range s.Text {
				switch r {
				case '\n':
					b.WriteRune('\n')
				case ' ', '\t':
					b.WriteRune(r)
				default:
					b.WriteString(MaskChar)
				}
			}
			continue
		}
		if s.Kind == SegLink {
			if s.Text != "" {
				b.WriteString(s.Text)
			} else {
				b.WriteString(s.URL)
			}
			continue
		}
		b.WriteString(s.Text)
	}
	return b.String()
}

// HasText reports whether the comment contains any visible, non-whitespace
// text.
func (c Comment) HasText() bool {
	return strings.TrimSpace(c.Text(true)) != ""
}

// QuoteNos returns the in-board quoted post numbers (unique, in order).
func (c Comment) QuoteNos() []int {
	out := make([]int, 0, len(c.Quotes))
	for _, q := range c.Quotes {
		if q.Board == "" {
			out = append(out, q.No)
		}
	}
	return out
}
