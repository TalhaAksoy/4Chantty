//go:build live

package api

import (
	"context"
	"errors"
	"net/http"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// liveRecorder captures response status codes and validators so the live
// smoke test can verify conditional-request (304) behavior.
type liveRecorder struct {
	base http.RoundTripper
	mu   sync.Mutex
	got  []liveResponse
}

type liveResponse struct {
	path         string
	status       int
	lastModified string
	etag         string
	sentIMS      string
	sentINM      string
}

func (r *liveRecorder) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := r.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	r.mu.Lock()
	r.got = append(r.got, liveResponse{
		path:         req.URL.Path,
		status:       resp.StatusCode,
		lastModified: resp.Header.Get("Last-Modified"),
		etag:         resp.Header.Get("ETag"),
		sentIMS:      req.Header.Get("If-Modified-Since"),
		sentINM:      req.Header.Get("If-None-Match"),
	})
	r.mu.Unlock()
	return resp, nil
}

func (r *liveRecorder) responses() []liveResponse {
	r.mu.Lock()
	defer r.mu.Unlock()
	return append([]liveResponse(nil), r.got...)
}

// TestLiveAPI performs a minimal, rate-limited read against the real public
// 4chan API. It is opt-in and never runs during `go test ./...`:
//
//	go test -tags=live -v ./internal/api
//
// It requests exactly four endpoints/attempts through chantty's 1 req/sec
// limiter: /boards.json, /g/catalog.json, one /g/thread/<no>.json, and the
// same thread again with If-Modified-Since / If-None-Match to exercise 304
// handling. The whole run takes roughly 4-6 seconds.
func TestLiveAPI(t *testing.T) {
	rec := &liveRecorder{base: http.DefaultTransport}
	client := &http.Client{Timeout: 30 * time.Second, Transport: rec}
	provider := NewLiveProvider(LiveOptions{
		Client:          client,
		Limiter:         NewRateLimiter(MinRequestInterval),
		BoardsCachePath: filepath.Join(t.TempDir(), "boards.json"),
	})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	// 1. boards.json
	t.Log("live: GET /boards.json (request 1 of 4; 1 req/sec limiter active)")
	boards, err := provider.Boards(ctx)
	if err != nil {
		t.Fatalf("live /boards.json failed: %v", err)
	}
	if len(boards) < 50 {
		t.Fatalf("live /boards.json returned only %d boards", len(boards))
	}
	sfw, nsfw := 0, 0
	hasG := false
	for _, b := range boards {
		if b.NSFW() {
			nsfw++
		} else {
			sfw++
		}
		if b.Board == "g" {
			hasG = true
			if b.Title == "" || b.PerPage <= 0 || b.MaxCommentChars <= 0 || b.BumpLimit <= 0 {
				t.Errorf("live /g/ board has incomplete fields: %+v", b)
			}
		}
	}
	if !hasG {
		t.Fatal("live /boards.json has no /g/ board")
	}
	if sfw == 0 || nsfw == 0 {
		t.Errorf("unexpected ws_board split: sfw=%d nsfw=%d", sfw, nsfw)
	}
	t.Logf("live: /boards.json decoded %d boards (%d SFW, %d NSFW)", len(boards), sfw, nsfw)

	// 2. /g/catalog.json
	t.Log("live: GET /g/catalog.json (request 2 of 4)")
	catalog, err := provider.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("live /g/catalog.json failed: %v", err)
	}
	if len(catalog) < 15 {
		t.Fatalf("live /g/catalog.json returned only %d threads", len(catalog))
	}
	var targetNo int
	for i, th := range catalog {
		if th.No <= 0 || th.Time <= 0 {
			t.Errorf("live catalog thread %d has no/time unset: no=%d time=%d", i, th.No, th.Time)
			continue
		}
		if th.Parsed.Text(true) == "" && th.Images == 0 && th.Replies > 0 {
			t.Errorf("live catalog thread %d has no parsed OP text", th.No)
		}
		if targetNo == 0 && th.Replies >= 1 {
			targetNo = th.No
		}
	}
	if targetNo == 0 {
		targetNo = catalog[0].No
	}
	t.Logf("live: /g/catalog.json decoded %d threads; opening thread No.%d", len(catalog), targetNo)

	// 3. one real /g/ thread
	t.Logf("live: GET /g/thread/%d.json (request 3 of 4)", targetNo)
	thread, err := provider.Thread(ctx, "g", targetNo)
	if err != nil {
		if errors.Is(err, ErrNotFound) {
			t.Skipf("live thread No.%d was pruned between catalog and thread fetch (404 handled correctly); rerun the test", targetNo)
		}
		t.Fatalf("live thread No.%d failed: %v", targetNo, err)
	}
	if len(thread.Posts) == 0 || thread.Posts[0].No != targetNo {
		t.Fatalf("live thread payload malformed: %d posts, first No=%d", len(thread.Posts), thread.Posts[0].No)
	}
	quotes, backlinks := 0, 0
	for _, p := range thread.Posts {
		if p.No <= 0 || p.Time <= 0 {
			t.Errorf("live post has invalid no/time: no=%d time=%d", p.No, p.Time)
		}
		if strings.Contains(p.Parsed.Text(true), "<br>") || strings.Contains(p.Parsed.Text(true), "&gt;") {
			t.Errorf("live post %d leaked raw HTML after parsing: %q", p.No, p.Parsed.Text(true))
		}
		for _, q := range p.Parsed.Quotes {
			if q.Board == "" {
				quotes++
			}
		}
		backlinks += len(p.Parsed.Backlinks)
	}
	if quotes != backlinks {
		t.Errorf("live thread backlink graph inconsistent: %d in-thread quotes vs %d backlinks", quotes, backlinks)
	}
	t.Logf("live: thread No.%d decoded %d posts, %d in-thread quotes, %d backlinks", targetNo, len(thread.Posts), quotes, backlinks)

	// 4. conditional re-fetch: must send validators and handle 304.
	t.Logf("live: GET /g/thread/%d.json again with If-Modified-Since / If-None-Match (request 4 of 4)", targetNo)
	again, err := provider.Thread(ctx, "g", targetNo)
	if err != nil {
		t.Fatalf("live conditional thread re-fetch failed: %v", err)
	}
	if len(again.Posts) != len(thread.Posts) {
		t.Errorf("conditional re-fetch returned %d posts, first fetch had %d", len(again.Posts), len(thread.Posts))
	}

	resps := rec.responses()
	if len(resps) != 4 {
		t.Fatalf("expected 4 HTTP requests, got %d: %+v", len(resps), resps)
	}
	for i, r := range resps {
		t.Logf("live: request %d %s -> %d (Last-Modified=%q ETag=%q sentIMS=%q sentINM=%q)",
			i+1, r.path, r.status, r.lastModified, r.etag, r.sentIMS, r.sentINM)
		if i == 0 && r.status != http.StatusOK {
			t.Fatalf("first request status = %d", r.status)
		}
	}
	last := resps[3]
	if last.sentIMS == "" && last.sentINM == "" {
		t.Fatalf("conditional re-fetch sent neither If-Modified-Since nor If-None-Match (server LM=%q ETag=%q)",
			resps[2].lastModified, resps[2].etag)
	}
	if last.status != http.StatusNotModified {
		t.Errorf("conditional re-fetch status = %d, want 304 Not Modified (server may have changed the thread concurrently)", last.status)
	}

	// The in-memory board cache must now be populated for fast --board startup.
	if cached, ok := provider.CachedBoards(); !ok || len(cached) != len(boards) {
		t.Errorf("CachedBoards after live Boards() = %d, %v", len(cached), ok)
	}
}
