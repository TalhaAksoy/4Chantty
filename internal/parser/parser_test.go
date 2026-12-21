package parser

import (
	"strings"
	"testing"

	"chantty/internal/models"
)

func findKinds(segs []models.Segment, kind models.SegmentKind) []models.Segment {
	var out []models.Segment
	for _, s := range segs {
		if s.Kind == kind {
			out = append(out, s)
		}
	}
	return out
}

func TestParseCommentEmpty(t *testing.T) {
	c := ParseComment("")
	if len(c.Segments) != 0 || len(c.Quotes) != 0 {
		t.Fatalf("expected empty comment, got %+v", c)
	}
	if c.HasText() {
		t.Fatal("empty comment should not have text")
	}
}

func TestGreentextAndLineBreaks(t *testing.T) {
	raw := `hello<br><span class="quote">&gt;be me</span><br><span class="quote">&gt;write a parser</span><br>goodbye`
	c := ParseComment(raw)

	var green []string
	for _, s := range findKinds(c.Segments, models.SegGreentext) {
		if !s.Green {
			t.Fatalf("greentext segment missing Green flag: %+v", s)
		}
		green = append(green, s.Text)
	}
	if len(green) != 2 || green[0] != ">be me" || green[1] != ">write a parser" {
		t.Fatalf("greentext segments = %q", green)
	}
	if got, want := c.Text(true), "hello\n>be me\n>write a parser\ngoodbye"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	if strings.Contains(c.Text(true), "<br") || strings.Contains(c.Text(true), "<span") {
		t.Fatalf("raw markup leaked: %q", c.Text(true))
	}
}

func TestLineBreakInsideGreentextSpan(t *testing.T) {
	// Unusual but possible: a <br> nested inside the quote span.
	c := ParseComment(`<span class="quote">&gt;first<br>&gt;second</span>`)
	if got, want := c.Text(true), ">first\n>second"; got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
}

func TestEntitiesAreDecoded(t *testing.T) {
	raw := `&gt;implying &amp; &#039;quoted&#039; &quot;stuff&quot; &lt;tag&gt; 2 &lt; 3`
	c := ParseComment(raw)
	want := `>implying & 'quoted' "stuff" <tag> 2 < 3`
	if got := c.Text(true); got != want {
		t.Fatalf("text = %q, want %q", got, want)
	}
	for _, s := range c.Segments {
		for _, banned := range []string{"&gt;", "&amp;", "&#039;", "&quot;", "&lt;"} {
			if strings.Contains(s.Text, banned) {
				t.Fatalf("entity %q leaked in %q", banned, s.Text)
			}
		}
	}
}

func TestQuoteLinks(t *testing.T) {
	raw := `<a href="#p123456" class="quotelink">&gt;&gt;123456</a><br>` +
		`<a href="#p123457" class="quotelink">&gt;&gt;123457 (OP)</a><br>` +
		`<a href="//boards.4chan.org/g/thread/7654321#p7654321" class="quotelink">&gt;&gt;&gt;/g/7654321</a><br>` +
		`<a href="/g/thread/55555#p55555" class="quotelink">&gt;&gt;55555</a>`
	c := ParseComment(raw)

	links := findKinds(c.Segments, models.SegQuoteLink)
	if len(links) != 4 {
		t.Fatalf("expected 4 quotelinks, got %d: %+v", len(links), links)
	}
	checks := []struct {
		no    int
		board string
		text  string
	}{
		{123456, "", ">>123456"},
		{123457, "", ">>123457 (OP)"},
		{7654321, "g", ">>>/g/7654321"},
		{55555, "g", ">>55555"},
	}
	for i, want := range checks {
		got := links[i]
		if got.RefNo != want.no || got.Board != want.board || got.Text != want.text {
			t.Errorf("link %d = {no:%d board:%q text:%q}, want %+v", i, got.RefNo, got.Board, got.Text, want)
		}
	}

	// Quotes are unique and in order of appearance.
	if len(c.Quotes) != 4 {
		t.Fatalf("quotes = %+v", c.Quotes)
	}
	if c.Quotes[2] != (models.QuoteRef{No: 7654321, Board: "g"}) {
		t.Fatalf("unexpected quote ref: %+v", c.Quotes[2])
	}
}

func TestQuoteLinkHrefFallback(t *testing.T) {
	// Text that cannot be parsed falls back to the href.
	raw := `<a href="/sci/thread/999#p999" class="quotelink">here</a>`
	c := ParseComment(raw)
	links := findKinds(c.Segments, models.SegQuoteLink)
	if len(links) != 1 || links[0].RefNo != 999 || links[0].Board != "sci" {
		t.Fatalf("unexpected links: %+v", links)
	}
	// Completely unparseable quotelink degrades to plain text, never markup.
	c2 := ParseComment(`<a href="javascript:void(0)" class="quotelink">oops</a>`)
	if len(c2.Segments) != 1 || c2.Segments[0].Kind != models.SegText || c2.Segments[0].Text != "oops" {
		t.Fatalf("unexpected fallback segments: %+v", c2.Segments)
	}
}

func TestSpoilers(t *testing.T) {
	raw := `visible <s>secret text</s> done`
	c := ParseComment(raw)
	sp := findKinds(c.Segments, models.SegSpoiler)
	if len(sp) != 1 || !sp[0].Spoiler || sp[0].Text != "secret text" {
		t.Fatalf("unexpected spoiler segments: %+v", sp)
	}
	if got := c.Text(true); got != "visible secret text done" {
		t.Fatalf("revealed text = %q", got)
	}
	masked := c.Text(false)
	if strings.Contains(masked, "secret") {
		t.Fatalf("spoiler leaked while hidden: %q", masked)
	}
	if got, want := masked, "visible "+strings.Repeat(models.MaskChar, len("secret"))+" "+strings.Repeat(models.MaskChar, len("text"))+" done"; got != want {
		t.Fatalf("masked text = %q, want %q", got, want)
	}
}

func TestSpoilersPreserveWhitespaceAndNesting(t *testing.T) {
	raw := `<span class="quote">&gt;look <s>at this link <a href="https://example.com" class="nope">https://example.com</a></s></span>`
	c := ParseComment(raw)
	masked := c.Text(false)
	if strings.Contains(masked, "link") || strings.Contains(masked, "example") {
		t.Fatalf("spoiler content leaked: %q", masked)
	}
	if !strings.Contains(masked, " ") {
		t.Fatalf("whitespace inside spoiler should be preserved: %q", masked)
	}
	// The spoiler link inside greentext keeps both flags.
	var found bool
	for _, s := range c.Segments {
		if s.Kind == models.SegLink && s.Spoiler && s.Green {
			found = true
		}
	}
	if !found {
		t.Fatalf("expected a green, spoilered link, got %+v", c.Segments)
	}
	if got := c.Text(true); got != ">look at this link https://example.com" {
		t.Fatalf("revealed text = %q", got)
	}
}

func TestSpoilerInsideGreentext(t *testing.T) {
	c := ParseComment(`<span class="quote">&gt;normal <s>hidden</s></span>`)
	var spoiler models.Segment
	for _, s := range findKinds(c.Segments, models.SegSpoiler) {
		spoiler = s
	}
	if spoiler.Text != "hidden" || !spoiler.Green || !spoiler.Spoiler {
		t.Fatalf("spoiler inside greentext = %+v", spoiler)
	}
}

func TestQuoteLinkInsideGreentext(t *testing.T) {
	raw := `<span class="quote">&gt;implying <a href="#p42" class="quotelink">&gt;&gt;42</a></span>`
	c := ParseComment(raw)
	links := findKinds(c.Segments, models.SegQuoteLink)
	if len(links) != 1 {
		t.Fatalf("links = %+v", links)
	}
	if !links[0].Green || links[0].RefNo != 42 || links[0].Text != ">>42" {
		t.Fatalf("quotelink in greentext = %+v", links[0])
	}
	// Rendering order: greentext text then link, no duplicated content.
	if got := c.Text(true); got != ">implying >>42" {
		t.Fatalf("text = %q", got)
	}
}

func TestExternalLinks(t *testing.T) {
	raw := `see <a href="https://go.dev/doc/" target="_blank" rel="nofollow">the Go docs</a> and <a href="/g/tech">relative</a> and <a href="javascript:alert(1)">bad</a>`
	c := ParseComment(raw)
	links := findKinds(c.Segments, models.SegLink)
	if len(links) != 2 {
		t.Fatalf("expected 2 links, got %+v", links)
	}
	if links[0].URL != "https://go.dev/doc/" || links[0].Text != "the Go docs" {
		t.Fatalf("link 0 = %+v", links[0])
	}
	if links[1].URL != "https://boards.4chan.org/g/tech" || links[1].Text != "relative" {
		t.Fatalf("link 1 = %+v", links[1])
	}
	if strings.Contains(c.Text(true), "javascript") {
		t.Fatalf("javascript link leaked: %q", c.Text(true))
	}
}

func TestLinkWithoutTextUsesHref(t *testing.T) {
	c := ParseComment(`<a href="https://example.org/x"></a>`)
	if got := c.Text(true); got != "https://example.org/x" {
		t.Fatalf("text = %q", got)
	}
}

func TestCodeBlock(t *testing.T) {
	raw := `<pre class="prettyprint">func main() {&#10;    println(&quot;hi&quot;)&#10;}</pre>`
	c := ParseComment(raw)
	code := findKinds(c.Segments, models.SegCode)
	if len(code) == 0 {
		t.Fatalf("expected code segment, got %+v", c.Segments)
	}
	want := "func main() {\n    println(\"hi\")\n}"
	if got := c.Text(true); got != want {
		t.Fatalf("code = %q, want %q", got, want)
	}
}

func TestFormattingAndScripts(t *testing.T) {
	raw := `<b>bold</b> <i>italic</i><script>alert("xss")</script><style>p{}</style><wbr>end`
	c := ParseComment(raw)
	got := c.Text(true)
	if strings.Contains(got, "alert") || strings.Contains(got, "p{}") {
		t.Fatalf("script/style content leaked: %q", got)
	}
	if got != "bold italicend" {
		t.Fatalf("text = %q", got)
	}
}

func TestQuotesAreUnique(t *testing.T) {
	raw := `<a href="#p1" class="quotelink">&gt;&gt;1</a> <a href="#p1" class="quotelink">&gt;&gt;1</a> <a href="#p2" class="quotelink">&gt;&gt;2</a>`
	c := ParseComment(raw)
	if len(c.Quotes) != 2 || c.Quotes[0].No != 1 || c.Quotes[1].No != 2 {
		t.Fatalf("quotes = %+v", c.Quotes)
	}
	if nos := c.QuoteNos(); len(nos) != 2 {
		t.Fatalf("quote nos = %v", nos)
	}
}

func TestRawNewlinesPreserved(t *testing.T) {
	c := ParseComment("line1\nline2")
	if got := c.Text(true); got != "line1\nline2" {
		t.Fatalf("text = %q", got)
	}
}

func TestParseThreadBacklinks(t *testing.T) {
	posts := []models.Post{
		{No: 100, Com: `OP text`},
		{No: 101, Resto: 100, Com: `<a href="#p100" class="quotelink">&gt;&gt;100</a> first reply`},
		{No: 102, Resto: 100, Com: `<a href="#p100" class="quotelink">&gt;&gt;100</a> and <a href="#p101" class="quotelink">&gt;&gt;101</a> and again <a href="#p101" class="quotelink">&gt;&gt;101</a>`},
		{No: 103, Resto: 100, Com: `<a href="/g/thread/101#p101" class="quotelink">&gt;&gt;101</a> cross-board <a href="#p999" class="quotelink">&gt;&gt;999</a> <a href="#p103" class="quotelink">&gt;&gt;103</a>`},
		{No: 104, Resto: 100, Com: `<a href="#p100" class="quotelink">&gt;&gt;100</a> back to OP`},
	}
	ParseThread("g", posts)

	want := map[int][]int{
		100: {101, 102, 104},
		101: {102, 103}, // post 103 links to post 101 using a /g/thread/... href
		102: nil,
		103: nil, // self-quotes and missing targets never create backlinks
		104: nil,
	}
	for _, p := range posts {
		got := p.Parsed.Backlinks
		exp := want[p.No]
		if len(got) != len(exp) {
			t.Errorf("post %d backlinks = %v, want %v", p.No, got, exp)
			continue
		}
		for i := range exp {
			if got[i] != exp[i] {
				t.Errorf("post %d backlinks = %v, want %v", p.No, got, exp)
				break
			}
		}
	}
	// Same-board href board should be normalised to "".
	if q := posts[3].Parsed.Quotes[0]; q.Board != "" || q.No != 101 {
		t.Errorf("same-board quote not normalised: %+v", q)
	}
}

func TestParseThreadCrossBoardQuotesIgnored(t *testing.T) {
	posts := []models.Post{
		{No: 100},
		{No: 101, Com: `<a href="//boards.4chan.org/v/thread/999#p999" class="quotelink">&gt;&gt;&gt;/v/999</a>`},
	}
	ParseThread("g", posts)
	if len(posts[0].Parsed.Backlinks) != 0 || len(posts[1].Parsed.Backlinks) != 0 {
		t.Fatalf("cross-board quote created backlink: %+v", posts)
	}
	if q := posts[1].Parsed.Quotes[0]; q.Board != "v" || q.No != 999 {
		t.Fatalf("quote = %+v", q)
	}
}

func TestParseCatalogOPSegments(t *testing.T) {
	threads := []models.CatalogThread{
		{Post: models.Post{No: 1, Com: `<span class="quote">&gt;hello</span> world`}},
	}
	ParseCatalogOPSegments(threads)
	if got := threads[0].Post.Parsed.Text(true); got != ">hello world" {
		t.Fatalf("text = %q", got)
	}
}

func TestSnippetMasksSpoilers(t *testing.T) {
	p := models.Post{No: 5, Com: `open <s>hidden</s> words`}
	p.Parsed = ParseComment(p.Com)
	if got := p.Snippet(60, false); strings.Contains(got, "hidden") {
		t.Fatalf("snippet leaked spoiler: %q", got)
	}
	if got := p.Snippet(60, true); got != "open hidden words" {
		t.Fatalf("revealed snippet = %q", got)
	}
	if got := p.Snippet(6, true); got != "open…" {
		t.Fatalf("short snippet = %q", got)
	}
}
