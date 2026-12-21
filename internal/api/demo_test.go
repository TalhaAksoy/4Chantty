package api

import (
	"context"
	"errors"
	"strings"
	"testing"

	"chantty/internal/models"
)

func TestDemoBoards(t *testing.T) {
	p := NewDemoProvider()
	if p.Name() != "demo" || !p.IsDemo() {
		t.Fatalf("provider identity wrong: %s / demo=%v", p.Name(), p.IsDemo())
	}
	boards, err := p.Boards(context.Background())
	if err != nil {
		t.Fatalf("Boards: %v", err)
	}
	if len(boards) < 30 {
		t.Fatalf("expected a realistic board list, got %d boards", len(boards))
	}
	var g, b *models.Board
	for i := range boards {
		switch boards[i].Board {
		case "g":
			g = &boards[i]
		case "b":
			b = &boards[i]
		}
	}
	if g == nil || g.Title != "Technology" || g.NSFW() {
		t.Fatalf("/g/ board wrong: %+v", g)
	}
	if b == nil || !b.NSFW() {
		t.Fatalf("/b/ should be flagged NSFW: %+v", b)
	}
}

func TestDemoCatalog(t *testing.T) {
	p := NewDemoProvider()
	ctx := context.Background()
	threads, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(threads) != 12 {
		t.Fatalf("catalog len = %d, want 12", len(threads))
	}
	stickies := 0
	for i, th := range threads {
		if th.No == 0 || th.Sub == "" {
			t.Errorf("thread %d missing basic fields: %+v", i, th)
		}
		if th.Parsed.Text(true) == "" {
			t.Errorf("thread %d OP comment not parsed", th.No)
		}
		if strings.Contains(th.Parsed.Text(true), "<span") || strings.Contains(th.Parsed.Text(true), "&gt;") {
			t.Errorf("thread %d OP contains raw markup: %q", th.No, th.Parsed.Text(true))
		}
		if th.LatestReplyNo() < th.No {
			t.Errorf("thread %d latest reply no = %d", th.No, th.LatestReplyNo())
		}
		if th.Sticky {
			stickies++
			if i != 0 {
				t.Errorf("sticky thread %d should be first", th.No)
			}
		}
		if th.Replies != len(th.LastReplies) && len(th.LastReplies) > 3 {
			t.Errorf("thread %d has too many last replies", th.No)
		}
	}
	if stickies != 1 {
		t.Fatalf("expected exactly one sticky, got %d", stickies)
	}

	// An existing board without a fixture catalog yields an empty list, not
	// an error, so browsing other boards in demo mode is graceful.
	empty, err := p.Catalog(ctx, "sci")
	if err != nil || len(empty) != 0 {
		t.Fatalf("Catalog(sci) = %v, %v; want empty, nil", empty, err)
	}
	if _, err := p.Catalog(ctx, "BAD!"); !errors.Is(err, ErrInvalidBoard) {
		t.Fatalf("invalid board error = %v", err)
	}
}

func TestDemoThreadsMatchCatalog(t *testing.T) {
	p := NewDemoProvider()
	ctx := context.Background()
	threads, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatal(err)
	}
	for _, ct := range threads {
		th, err := p.Thread(ctx, "g", ct.No)
		if err != nil {
			t.Fatalf("Thread(%d): %v", ct.No, err)
		}
		if len(th.Posts) != ct.Replies+1 {
			t.Errorf("thread %d: %d posts, catalog says %d replies", ct.No, len(th.Posts), ct.Replies)
		}
		if th.Posts[0].No != ct.No {
			t.Errorf("thread %d: first post is %d", ct.No, th.Posts[0].No)
		}
		if th.Subject() != ct.Sub {
			t.Errorf("thread %d subject = %q, catalog %q", ct.No, th.Subject(), ct.Sub)
		}
		imagePosts := 0
		quotes := 0
		backlinks := 0
		crossBoard := 0
		for _, post := range th.Posts {
			if post.HasImage() {
				imagePosts++
			}
			for _, q := range post.Parsed.Quotes {
				if q.Board == "" {
					quotes++
				} else {
					crossBoard++
				}
			}
			backlinks += len(post.Parsed.Backlinks)
		}
		if imagePosts != ct.Images {
			t.Errorf("thread %d: %d image posts, catalog says %d", ct.No, imagePosts, ct.Images)
		}
		if quotes != backlinks {
			t.Errorf("thread %d: %d in-thread quotes but %d backlinks (graph inconsistent)", ct.No, quotes, backlinks)
		}
		if crossBoard != 0 {
			t.Errorf("thread %d: fixtures unexpectedly contain %d cross-board quotes", ct.No, crossBoard)
		}
		// Every non-OP post belongs to the thread.
		for _, post := range th.Posts[1:] {
			if post.Resto != ct.No {
				t.Errorf("thread %d: post %d has resto %d", ct.No, post.No, post.Resto)
			}
		}
	}
}

func TestDemoRichContent(t *testing.T) {
	p := NewDemoProvider()
	th, err := p.Thread(context.Background(), "g", 54100002)
	if err != nil {
		t.Fatal(err)
	}
	if th.Subject() != "Which Linux distro should I install?" {
		t.Fatalf("subject = %q", th.Subject())
	}
	if len(th.Posts) != 8 {
		t.Fatalf("expected 8 posts (OP + 7 replies), got %d", len(th.Posts))
	}
	op := th.Posts[0]
	if op.Parsed.Backlinks == nil || len(op.Parsed.Backlinks) < 3 {
		t.Fatalf("OP should have several backlinks, got %v", op.Parsed.Backlinks)
	}
	// The OP has greentext, entities and an embedded demo image.
	if !strings.Contains(op.Parsed.Text(true), ">before you ask: yes, I already backed up my files") {
		t.Errorf("greentext missing from OP text: %q", op.Parsed.Text(true))
	}
	if strings.Contains(op.Parsed.Text(true), "&quot;") || strings.Contains(op.Parsed.Text(true), "&gt;") {
		t.Errorf("entities not decoded in OP: %q", op.Parsed.Text(true))
	}
	thumb, full := p.ImageURLs("g", op)
	if thumb != "embedded://demo1.png" || full != "embedded://demo1.png" {
		t.Errorf("demo image URLs = %q, %q", thumb, full)
	}
	if thumb, full := p.ImageURLs("g", th.Posts[1]); thumb != "" || full != "" {
		t.Errorf("post without image returned %q %q", thumb, full)
	}
	// Spoilers exist and are masked until revealed.
	spoilerPost := th.Posts[3] // No. 54100203: NixOS reply
	if strings.Contains(spoilerPost.Parsed.Text(false), "consume your entire weekend") {
		t.Error("spoiler leaked in hidden mode")
	}
	if !strings.Contains(spoilerPost.Parsed.Text(true), "it will consume your entire weekend") {
		t.Error("spoiler missing in revealed mode")
	}
	// External links are preserved with decoded text.
	linkPost := th.Posts[3] // No. 54100203 links to nixos.org
	foundLink := false
	for _, s := range linkPost.Parsed.Segments {
		if s.Kind == models.SegLink && s.URL == "https://nixos.org/learn/" && s.Text == "https://nixos.org/learn/" {
			foundLink = true
		}
	}
	if !foundLink {
		t.Error("external link from quoted post not found")
	}
}

func TestDemoRefreshAppendsExtrasOnce(t *testing.T) {
	p := NewDemoProvider()
	ctx := context.Background()

	first, err := p.Thread(ctx, "g", 54100002)
	if err != nil {
		t.Fatal(err)
	}
	if len(first.Posts) != 8 {
		t.Fatalf("base thread len = %d, want 8", len(first.Posts))
	}

	second, err := p.Thread(ctx, "g", 54100002)
	if err != nil {
		t.Fatal(err)
	}
	if len(second.Posts) != 10 {
		t.Fatalf("refreshed thread len = %d, want 10", len(second.Posts))
	}
	last := second.Posts[len(second.Posts)-1]
	if last.No != 54100209 {
		t.Fatalf("last post = %d, want 54100209", last.No)
	}
	// New posts are parsed and linked into the backlink graph: the first
	// extra (54100208) is quoted by the second (54100209).
	if second.Posts[8].No != 54100208 || second.Posts[9].No != 54100209 {
		t.Fatalf("unexpected extra posts: %d, %d", second.Posts[8].No, second.Posts[9].No)
	}
	if bl := second.Posts[8].Parsed.Backlinks; len(bl) != 1 || bl[0] != 54100209 {
		t.Fatalf("extras backlink missing: %v", bl)
	}
	if got := second.Posts[0].Parsed.Backlinks; len(got) != len(first.Posts[0].Parsed.Backlinks) {
		t.Fatalf("OP backlinks changed unexpectedly: %v -> %v", first.Posts[0].Parsed.Backlinks, got)
	}
	// The extras' comments are parsed too (greentext + entities).
	if txt := second.Posts[9].Parsed.Text(true); !strings.Contains(txt, ">OP delivers") || strings.Contains(txt, "&#039;") {
		t.Fatalf("extra reply not parsed cleanly: %q", txt)
	}

	third, err := p.Thread(ctx, "g", 54100002)
	if err != nil {
		t.Fatal(err)
	}
	if len(third.Posts) != 10 {
		t.Fatalf("third fetch len = %d; extras should apply only once", len(third.Posts))
	}

	// Threads without extras stay the same size.
	a, _ := p.Thread(ctx, "g", 54100003)
	b, _ := p.Thread(ctx, "g", 54100003)
	if len(a.Posts) != len(b.Posts) {
		t.Fatalf("thread without extras grew from %d to %d", len(a.Posts), len(b.Posts))
	}
}

func TestDemoMissingThread(t *testing.T) {
	p := NewDemoProvider()
	_, err := p.Thread(context.Background(), "g", 123456789)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("missing demo thread error = %v, want ErrNotFound", err)
	}
	_, err = p.Thread(context.Background(), "nope", 54100002)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("unknown board error = %v, want ErrNotFound", err)
	}
	if _, err := p.Thread(context.Background(), "g", 0); !errors.Is(err, ErrNotFound) {
		t.Fatalf("zero thread no error = %v, want ErrNotFound", err)
	}
	if _, err := p.Thread(context.Background(), "G", 54100002); !errors.Is(err, ErrInvalidBoard) {
		t.Fatalf("uppercase board error = %v, want ErrInvalidBoard", err)
	}
}

func TestDemoRespectsCanceledContext(t *testing.T) {
	p := NewDemoProvider()
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Boards(ctx); !errors.Is(err, context.Canceled) {
		t.Errorf("Boards canceled error = %v", err)
	}
	if _, err := p.Catalog(ctx, "g"); !errors.Is(err, context.Canceled) {
		t.Errorf("Catalog canceled error = %v", err)
	}
	if _, err := p.Thread(ctx, "g", 54100002); !errors.Is(err, context.Canceled) {
		t.Errorf("Thread canceled error = %v", err)
	}
}
