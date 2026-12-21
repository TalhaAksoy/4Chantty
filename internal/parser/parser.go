// Package parser turns the raw HTML found in 4chan's post "com" field into
// structured, styled segments and computes the per-thread backlink graph.
//
// Only a deliberately small, whitelisted subset of HTML is interpreted:
//
//	<br>                              -> newline
//	<span class="quote">...</span>    -> greentext
//	<a class="quotelink">...</a>      -> quote link (>>123 / >>>/g/123)
//	<s>...</s>                        -> spoiler
//	<a href="...">...</a>             -> external link
//	<pre class="prettyprint">...</pre>-> code
//
// Every other tag is unwrapped (its text is kept) and never reaches the UI.
package parser

import (
	"regexp"
	"sort"
	"strconv"
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"

	"chantty/internal/models"
)

var (
	// reQuoteText matches ">>123456" and ">>>/g/123456" (optionally followed
	// by " (OP)" and similar suffixes).
	reQuoteText = regexp.MustCompile(`^>{2,3}\s*(?:/([A-Za-z0-9]+)/)?(\d+)`)
	// reHrefBoardThread matches "/g/thread/123456#p123456" style hrefs.
	reHrefBoardThread = regexp.MustCompile(`/([A-Za-z0-9]+)/thread/(\d+)`)
	// reHrefPost matches "#p123456" style hrefs.
	reHrefPost = regexp.MustCompile(`#p(\d+)`)
	// reTag is only used by the defensive fallback path.
	reTag = regexp.MustCompile(`<[^>]*>`)
)

// ParseComment parses a raw 4chan "com" HTML fragment into segments, unique
// quote references and plain-text helpers. It never returns raw markup.
func ParseComment(raw string) models.Comment {
	if raw == "" {
		return models.Comment{}
	}
	ctx := &html.Node{Type: html.ElementNode, Data: "body", DataAtom: atom.Body}
	nodes, err := html.ParseFragment(strings.NewReader(raw), ctx)
	if err != nil {
		return fallback(raw)
	}
	w := &walker{}
	for _, n := range nodes {
		w.walk(n, state{})
	}
	return w.finish()
}

// ParseThread parses every post's comment, normalises same-board references
// and computes backlinks: Backlinks on post X lists every post in the thread
// that quotes X, in ascending post order.
func ParseThread(board string, posts []models.Post) {
	board = strings.ToLower(strings.TrimSpace(board))
	for i := range posts {
		c := ParseComment(posts[i].Com)
		for j := range c.Quotes {
			if strings.EqualFold(c.Quotes[j].Board, board) {
				c.Quotes[j].Board = ""
			}
		}
		for j := range c.Segments {
			if c.Segments[j].Board != "" && strings.EqualFold(c.Segments[j].Board, board) {
				c.Segments[j].Board = ""
			}
		}
		c.Backlinks = nil
		posts[i].Parsed = c
	}

	index := make(map[int]int, len(posts))
	for i := range posts {
		index[posts[i].No] = i
	}
	for i := range posts {
		seen := make(map[int]bool)
		for _, q := range posts[i].Parsed.Quotes {
			// Cross-board references point outside this thread.
			if q.Board != "" || q.No <= 0 || q.No == posts[i].No || seen[q.No] {
				continue
			}
			target, ok := index[q.No]
			if !ok {
				continue
			}
			seen[q.No] = true
			posts[target].Parsed.Backlinks = append(posts[target].Parsed.Backlinks, posts[i].No)
		}
	}
	for i := range posts {
		sort.Ints(posts[i].Parsed.Backlinks)
	}
}

// ParseCatalogOPSegments fills the parsed comment of each catalog thread's
// opening post so the UI can render snippets without touching HTML.
func ParseCatalogOPSegments(threads []models.CatalogThread) {
	for i := range threads {
		threads[i].Post.Parsed = ParseComment(threads[i].Post.Com)
	}
}

type state struct {
	green   bool
	spoiler bool
	code    bool
}

type walker struct {
	segs []models.Segment
}

func (w *walker) emit(seg models.Segment) {
	if seg.Text == "" && seg.Kind != models.SegLink && seg.Kind != models.SegQuoteLink {
		return
	}
	// Merge adjacent text-like segments that share the same rendering state.
	mergeable := func(k models.SegmentKind) bool {
		switch k {
		case models.SegText, models.SegGreentext, models.SegSpoiler, models.SegCode:
			return true
		}
		return false
	}
	if n := len(w.segs); n > 0 {
		last := &w.segs[n-1]
		if last.Kind == seg.Kind && last.Green == seg.Green && last.Spoiler == seg.Spoiler &&
			last.URL == seg.URL && last.RefNo == seg.RefNo && last.Board == seg.Board &&
			mergeable(seg.Kind) {
			last.Text += seg.Text
			return
		}
	}
	w.segs = append(w.segs, seg)
}

func (w *walker) finish() models.Comment {
	c := models.Comment{Segments: w.segs}
	seen := make(map[string]bool)
	for _, s := range w.segs {
		if s.Kind != models.SegQuoteLink || s.RefNo <= 0 {
			continue
		}
		key := s.Board + "/" + strconv.Itoa(s.RefNo)
		if seen[key] {
			continue
		}
		seen[key] = true
		c.Quotes = append(c.Quotes, models.QuoteRef{No: s.RefNo, Board: s.Board})
	}
	return c
}

func (w *walker) walk(n *html.Node, st state) {
	switch n.Type {
	case html.TextNode:
		if n.Data == "" {
			return
		}
		kind := models.SegText
		switch {
		case st.code:
			kind = models.SegCode
		case st.spoiler:
			kind = models.SegSpoiler
		case st.green:
			kind = models.SegGreentext
		}
		w.emit(models.Segment{Kind: kind, Text: n.Data, Green: st.green, Spoiler: st.spoiler})
		return
	case html.ElementNode:
		// handled below
	default:
		return // comments, doctypes, ...
	}

	switch n.DataAtom {
	case atom.Br:
		// Inside <pre> a <br> is a line break of the code block itself, so it
		// stays part of the code run instead of becoming a paragraph break.
		kind := models.SegText
		if st.code {
			kind = models.SegCode
		}
		w.emit(models.Segment{Kind: kind, Text: "\n", Green: st.green, Spoiler: st.spoiler})
	case atom.Script, atom.Style, atom.Noscript, atom.Wbr:
		// Drop scripts/styles entirely; <wbr> is a soft break hint.
	case atom.Span:
		if hasClass(n, "quote") {
			child := st
			child.green = true
			w.walkChildren(n, child)
		} else {
			w.walkChildren(n, st)
		}
	case atom.A:
		if hasClass(n, "quotelink") {
			text := strings.TrimSpace(textContent(n))
			href := attr(n, "href")
			no, board := extractQuoteRef(text, href)
			if no > 0 {
				if text == "" {
					text = ">>" + strconv.Itoa(no)
				}
				w.emit(models.Segment{
					Kind:    models.SegQuoteLink,
					Text:    text,
					RefNo:   no,
					Board:   board,
					Green:   st.green,
					Spoiler: st.spoiler,
				})
				return
			}
			// A quotelink whose target cannot be parsed degrades to text.
			w.emit(models.Segment{Kind: plainKind(st), Text: text, Green: st.green, Spoiler: st.spoiler})
			return
		}
		href := strings.TrimSpace(attr(n, "href"))
		if url, ok := resolveLink(href); ok {
			text := strings.Join(strings.Fields(textContent(n)), " ")
			w.emit(models.Segment{
				Kind:    models.SegLink,
				Text:    text,
				URL:     url,
				Green:   st.green,
				Spoiler: st.spoiler,
			})
			return
		}
		// Non-http links (anchors, javascript:, ...) keep only their text.
		w.walkChildren(n, st)
	case atom.S:
		child := st
		child.spoiler = true
		w.walkChildren(n, child)
	case atom.Pre:
		child := st
		child.code = true
		w.walkChildren(n, child)
	default:
		// Formatting tags (<b>, <i>, <em>, <strong>, <p>, <div>, ...) are
		// unwrapped: their text content is preserved, markup is not.
		w.walkChildren(n, st)
	}
}

func (w *walker) walkChildren(n *html.Node, st state) {
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c, st)
	}
}

func plainKind(st state) models.SegmentKind {
	switch {
	case st.code:
		return models.SegCode
	case st.spoiler:
		return models.SegSpoiler
	case st.green:
		return models.SegGreentext
	default:
		return models.SegText
	}
}

func hasClass(n *html.Node, class string) bool {
	for _, a := range n.Attr {
		if a.Key != "class" {
			continue
		}
		for _, f := range strings.Fields(a.Val) {
			if strings.EqualFold(f, class) {
				return true
			}
		}
	}
	return false
}

func attr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if strings.EqualFold(a.Key, key) {
			return a.Val
		}
	}
	return ""
}

// textContent flattens the text below n. <br> becomes a newline and nested
// tags contribute their text only.
func textContent(n *html.Node) string {
	var b strings.Builder
	var rec func(*html.Node)
	rec = func(node *html.Node) {
		switch node.Type {
		case html.TextNode:
			b.WriteString(node.Data)
		case html.ElementNode:
			if node.DataAtom == atom.Br {
				b.WriteString("\n")
				return
			}
			for c := node.FirstChild; c != nil; c = c.NextSibling {
				rec(c)
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		rec(c)
	}
	return b.String()
}

// extractQuoteRef derives the target post number (and optional board) from a
// quotelink's visible text first and its href as a fallback. The href also
// contributes the board when the visible text omits it.
func extractQuoteRef(text, href string) (no int, board string) {
	textNo, textBoard := 0, ""
	if m := reQuoteText.FindStringSubmatch(text); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil {
			textNo, textBoard = n, strings.ToLower(m[1])
		}
	}
	hrefNo, hrefBoard := 0, ""
	href = strings.TrimSpace(href)
	if m := reHrefBoardThread.FindStringSubmatch(href); m != nil {
		if n, err := strconv.Atoi(m[2]); err == nil {
			hrefNo, hrefBoard = n, strings.ToLower(m[1])
		}
	}
	if hrefNo == 0 {
		if m := reHrefPost.FindStringSubmatch(href); m != nil {
			if n, err := strconv.Atoi(m[1]); err == nil {
				hrefNo = n
			}
		}
	}
	switch {
	case textNo > 0:
		if textBoard == "" {
			textBoard = hrefBoard
		}
		return textNo, textBoard
	case hrefNo > 0:
		return hrefNo, hrefBoard
	default:
		return 0, ""
	}
}

// resolveLink accepts http(s), mailto, protocol-relative and root-relative
// hrefs, resolving relative ones against boards.4chan.org.
func resolveLink(href string) (string, bool) {
	if href == "" {
		return "", false
	}
	lower := strings.ToLower(href)
	switch {
	case strings.HasPrefix(lower, "http://"), strings.HasPrefix(lower, "https://"), strings.HasPrefix(lower, "mailto:"):
		return href, true
	case strings.HasPrefix(href, "//"):
		return "https:" + href, true
	case strings.HasPrefix(href, "/"):
		return "https://boards.4chan.org" + href, true
	default:
		return "", false
	}
}

// fallback is a last-resort plain-text path if the HTML fragment cannot be
// parsed at all. It still strips tags and decodes entities so no markup leaks.
func fallback(raw string) models.Comment {
	text := html.UnescapeString(reTag.ReplaceAllString(raw, ""))
	text = strings.ReplaceAll(text, "\r\n", "\n")
	return models.Comment{Segments: []models.Segment{{Kind: models.SegText, Text: text}}}
}
