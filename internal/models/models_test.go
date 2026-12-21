package models

import (
	"strings"
	"testing"
)

func TestBoardHelpers(t *testing.T) {
	g := Board{Board: "g", Title: "Technology", WSBoard: 1, MetaDescription: "Technology"}
	if g.NSFW() || g.Description() != "Technology" || g.DisplayName() != "/g/ — Technology" {
		t.Fatalf("unexpected board helpers: %+v", g)
	}
	b := Board{Board: "b", Title: "Random", WSBoard: 0}
	if !b.NSFW() || b.Description() != "Random" {
		t.Fatalf("NSFW/fallback description wrong: %+v", b)
	}
}

func TestPostHelpers(t *testing.T) {
	text := Post{No: 1, Name: "", Now: "12/21/26(Mon)08:12:00", Time: 1797840720}
	if text.HasImage() || text.IsVideo() || text.FileName() != "" || text.Dimensions() != "" || text.FileSize() != "" {
		t.Fatal("post without attachment reports file data")
	}
	if text.DisplayName() != "Anonymous" || text.TimestampLabel() != "12/21/26(Mon)08:12:00" {
		t.Fatalf("display/timestamp = %q / %q", text.DisplayName(), text.TimestampLabel())
	}
	if got := (Post{Now: "", Time: 0}).TimestampLabel(); got != "t=0" {
		t.Errorf("timestamp fallback = %q", got)
	}
	if got := (Post{Name: "  "}).DisplayName(); got != "Anonymous" {
		t.Errorf("blank name = %q", got)
	}
	if got := (Post{Name: "Alice"}).DisplayName(); got != "Alice" {
		t.Errorf("name = %q", got)
	}

	img := Post{Tim: 123, Ext: ".png", Filename: "pic", W: 1920, H: 1080, Fsize: 1536}
	if !img.HasImage() || img.IsVideo() || img.FileName() != "pic.png" || img.Dimensions() != "1920x1080" {
		t.Fatalf("image post helpers wrong: %q %q", img.FileName(), img.Dimensions())
	}
	if got := img.FileSize(); got != "1.5 KB" {
		t.Errorf("FileSize = %q, want 1.5 KB", got)
	}
	if got := (Post{Filename: "", Tim: 1, Ext: ".jpg"}).FileName(); got != "file.jpg" {
		t.Errorf("fallback filename = %q", got)
	}
	if got := (Post{Fsize: 512}).FileSize(); got != "512 B" {
		t.Errorf("FileSize small = %q", got)
	}
	if got := (Post{Fsize: 5 * 1024 * 1024}).FileSize(); got != "5.0 MB" {
		t.Errorf("FileSize MB = %q", got)
	}

	vid := Post{Tim: 9, Ext: ".webm"}
	if !vid.HasImage() || !vid.IsVideo() {
		t.Error("webm should be a video attachment")
	}
	if !(Post{Tim: 9, Ext: ".mp4"}).IsVideo() {
		t.Error("mp4 should be a video attachment")
	}
}

func TestPostSnippet(t *testing.T) {
	p := Post{No: 5, Com: "line one<br>line two <s>secret</s>"}
	p.Parsed = Comment{Segments: []Segment{
		{Kind: SegText, Text: "line one\n"},
		{Kind: SegSpoiler, Text: "secret", Spoiler: true},
		{Kind: SegText, Text: " tail"},
	}}
	wantMasked := "line one " + strings.Repeat(MaskChar, 6) + " tail"
	if got := p.Snippet(80, false); got != wantMasked {
		t.Errorf("masked snippet = %q, want %q", got, wantMasked)
	}
	if got := p.Snippet(80, true); got != "line one secret tail" {
		t.Errorf("revealed snippet = %q", got)
	}
	if got := p.Snippet(8, true); got != "line on…" {
		t.Errorf("truncated snippet = %q", got)
	}
	if got := p.Snippet(1, true); got != "…" {
		t.Errorf("one-rune snippet = %q", got)
	}
	if got := p.Snippet(0, true); got != "line one secret tail" {
		t.Errorf("zero-max snippet = %q", got)
	}
}

func TestCommentHelpers(t *testing.T) {
	c := Comment{Segments: []Segment{
		{Kind: SegText, Text: "plain "},
		{Kind: SegSpoiler, Text: "hidden words", Spoiler: true},
		{Kind: SegLink, Text: "", URL: "https://example.org"},
		{Kind: SegLink, Text: "docs", URL: "https://example.net"},
		{Kind: SegQuoteLink, Text: ">>5", RefNo: 5, Green: true},
	}}
	if got, want := c.Text(true), "plain hidden wordshttps://example.orgdocs>>5"; got != want {
		t.Errorf("revealed text = %q, want %q", got, want)
	}
	masked := c.Text(false)
	if strings.Contains(masked, "hidden") || !strings.Contains(masked, strings.Repeat(MaskChar, 6)+" "+strings.Repeat(MaskChar, 5)) {
		t.Errorf("masked text = %q", masked)
	}
	if !c.HasText() || (Comment{}).HasText() {
		t.Error("HasText misbehaves")
	}
	c.Quotes = []QuoteRef{{No: 5}, {No: 6, Board: "g"}, {No: 7}}
	if nos := c.QuoteNos(); len(nos) != 2 || nos[0] != 5 || nos[1] != 7 {
		t.Errorf("QuoteNos = %v", nos)
	}
	if !(Segment{Kind: SegSpoiler}).IsSpoiler() || !(Segment{Spoiler: true, Kind: SegText}).IsSpoiler() || (Segment{Kind: SegText}).IsSpoiler() {
		t.Error("IsSpoiler misbehaves")
	}
	if !(Segment{Kind: SegGreentext}).IsGreen() || !(Segment{Green: true, Kind: SegQuoteLink}).IsGreen() || (Segment{Kind: SegText}).IsGreen() {
		t.Error("IsGreen misbehaves")
	}
	wantNames := map[SegmentKind]string{
		SegText: "text", SegGreentext: "greentext", SegQuoteLink: "quotelink",
		SegSpoiler: "spoiler", SegLink: "link", SegCode: "code", SegmentKind(99): "unknown",
	}
	for k, want := range wantNames {
		if got := k.String(); got != want {
			t.Errorf("SegmentKind(%d).String() = %q, want %q", k, got, want)
		}
	}
}

func TestThreadHelpers(t *testing.T) {
	empty := &Thread{}
	if empty.OP() != nil || empty.Subject() != "No subject" || empty.Sticky() || empty.Closed() || empty.Archived() || empty.LastPostNo() != 0 {
		t.Error("empty thread helpers misbehave")
	}
	th := &Thread{Board: "g", No: 100, Posts: []Post{
		{No: 100, Sub: "Hello", Sticky: true},
		{No: 105, Resto: 100},
		{No: 103, Resto: 100},
	}}
	if th.OP().No != 100 || th.Subject() != "Hello" || !th.Sticky() || th.Closed() || th.Archived() {
		t.Error("thread metadata wrong")
	}
	if th.LastPostNo() != 105 {
		t.Errorf("LastPostNo = %d, want 105", th.LastPostNo())
	}
	closed := &Thread{Posts: []Post{{No: 1, Closed: true, Archived: true}}}
	if !closed.Closed() || !closed.Archived() || closed.Subject() != "No subject" {
		t.Error("closed/archived helpers wrong")
	}
}

func TestCatalogThreadHelpers(t *testing.T) {
	ct := CatalogThread{
		Post: Post{No: 100, Time: 50},
		LastReplies: []Post{ // chronological, as the API returns them
			{No: 101, Time: 60},
			{No: 103, Time: 70},
		},
	}
	if ct.LatestReplyNo() != 103 {
		t.Errorf("LatestReplyNo = %d, want 103", ct.LatestReplyNo())
	}
	if ct.BumpTime() != 70 {
		t.Errorf("BumpTime fallback = %d, want 70", ct.BumpTime())
	}
	ct.LastModified = 99
	if ct.BumpTime() != 99 {
		t.Errorf("BumpTime = %d, want 99", ct.BumpTime())
	}
	noReplies := CatalogThread{Post: Post{No: 7, Time: 10}}
	if noReplies.LatestReplyNo() != 7 || noReplies.BumpTime() != 10 {
		t.Error("catalog thread without replies misbehaves")
	}
}
