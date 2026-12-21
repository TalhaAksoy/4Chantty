package api

import (
	"context"
	"errors"
	"fmt"
	"math"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"golang.org/x/time/rate"

	"chantty/internal/models"
	"chantty/internal/version"
)

const (
	testBoardsJSON = `{"boards":[
		{"board":"g","title":"Technology","ws_board":1,"meta_description":"Technology"},
		{"board":"b","title":"Random","ws_board":0,"meta_description":"NSFW test board"}
	]}`
	// Deliberately includes an image post whose comment mixes greentext, an
	// entity and a quote.
	testCatalogJSON = `[{"page":1,"threads":[
		{"no":54100002,"now":"12/21/26(Mon)08:12:00","name":"Anonymous",
		 "com":"<span class=\"quote\">&gt;hi</span> there &amp; welcome",
		 "time":1797840720,"sub":"Which distro?","semantic_url":"which_distro",
		 "filename":"distro_choices","ext":".png","w":640,"h":360,"tim":1797840720000,
		 "fsize":2048,"replies":7,"images":1},
		{"no":54100003,"now":"12/21/26(Mon)07:05:00","name":"Anonymous",
		 "com":"plain OP","time":1797836700,"sub":"Second","replies":0,"images":0}
	]}]`
	testThreadJSON = `{"posts":[
		{"no":54100002,"now":"12/21/26(Mon)08:12:00","name":"Anonymous","com":"OP text","time":1797840720,"resto":0,
		 "filename":"distro_choices","ext":".png","w":640,"h":360,"tim":1797840720000,"fsize":2048},
		{"no":54100201,"now":"12/21/26(Mon)08:19:41","name":"Anonymous",
		 "com":"<a href=\"#p54100002\" class=\"quotelink\">&gt;&gt;54100002</a> reply","time":1797841181,"resto":54100002}
	]}`
)

type recordedRequest struct {
	Method string
	Path   string
	IMS    string
	INM    string
	UA     string
	Accept string
	At     time.Time
}

// fakeAPI is a tiny in-memory 4chan API server that supports Last-Modified /
// If-Modified-Since and records every request it receives.
type fakeAPI struct {
	mu      sync.Mutex
	reqs    []recordedRequest
	bodies  map[string]string
	lm      map[string]string
	etags   map[string]string
	retry   map[string]string // Retry-After for 429 responses
	srv     *httptest.Server
	handler func(w http.ResponseWriter, r *http.Request) bool // optional override
}

func newFakeAPI(t *testing.T) *fakeAPI {
	t.Helper()
	f := &fakeAPI{
		bodies: map[string]string{
			"/boards.json":              testBoardsJSON,
			"/g/catalog.json":           testCatalogJSON,
			"/g/thread/54100002.json":   testThreadJSON,
			"/g/thread/54100003.json":   `{"posts":[{"no":54100003,"com":"only OP","time":1797836700}]}`,
			"/sci/catalog.json":         `[{"page":1,"threads":[]}]`,
			"/g/thread/54100004.json":   `{"posts":[]}`,
			"/empty-lm/catalog.json":    `[{"page":1,"threads":[]}]`,
			"/g/thread/99999999.json":   ``,
			"/g/thread/429.json":        ``,
			"/g/thread/500.json":        ``,
			"/g/thread/no-lastmod.json": `{"posts":[{"no":1,"com":"x","time":1}]}`,
		},
		lm: map[string]string{
			"/boards.json":              "Mon, 21 Dec 2026 08:00:00 GMT",
			"/g/catalog.json":           "Mon, 21 Dec 2026 08:30:00 GMT",
			"/g/thread/54100002.json":   "Mon, 21 Dec 2026 09:00:00 GMT",
			"/g/thread/54100003.json":   "Mon, 21 Dec 2026 09:05:00 GMT",
			"/sci/catalog.json":         "Mon, 21 Dec 2026 07:00:00 GMT",
			"/g/thread/no-lastmod.json": "",
		},
		etags: map[string]string{},
		retry: map[string]string{"/g/thread/429.json": "30"},
	}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func (f *fakeAPI) serve(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	f.reqs = append(f.reqs, recordedRequest{
		Method: r.Method,
		Path:   r.URL.Path,
		IMS:    r.Header.Get("If-Modified-Since"),
		INM:    r.Header.Get("If-None-Match"),
		UA:     r.Header.Get("User-Agent"),
		Accept: r.Header.Get("Accept"),
		At:     time.Now(),
	})
	handler := f.handler
	body, ok := f.bodies[r.URL.Path]
	lm := f.lm[r.URL.Path]
	etag := f.etags[r.URL.Path]
	retry := f.retry[r.URL.Path]
	f.mu.Unlock()

	if r.Method != http.MethodGet {
		http.Error(w, "read-only test server", http.StatusMethodNotAllowed)
		return
	}
	if handler != nil && handler(w, r) {
		return
	}
	switch r.URL.Path {
	case "/g/thread/99999999.json":
		http.NotFound(w, r)
		return
	case "/g/thread/429.json":
		w.Header().Set("Retry-After", retry)
		w.WriteHeader(http.StatusTooManyRequests)
		return
	case "/g/thread/500.json":
		http.Error(w, "boom", http.StatusInternalServerError)
		return
	}
	if !ok {
		http.NotFound(w, r)
		return
	}
	if lm != "" {
		w.Header().Set("Last-Modified", lm)
	}
	if etag != "" {
		w.Header().Set("ETag", etag)
	}
	if (lm != "" && r.Header.Get("If-Modified-Since") == lm) || (etag != "" && r.Header.Get("If-None-Match") == etag) {
		w.WriteHeader(http.StatusNotModified)
		return
	}
	_, _ = w.Write([]byte(body))
}

func (f *fakeAPI) requests() []recordedRequest {
	f.mu.Lock()
	defer f.mu.Unlock()
	out := make([]recordedRequest, len(f.reqs))
	copy(out, f.reqs)
	return out
}

func (f *fakeAPI) setBody(path, body string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.bodies[path] = body
}

func newTestProvider(t *testing.T, f *fakeAPI, limiter RateLimiter) *LiveProvider {
	t.Helper()
	if limiter == nil {
		limiter = NewRateLimiter(time.Millisecond)
	}
	return NewLiveProvider(LiveOptions{
		BaseURL:         f.srv.URL,
		Client:          f.srv.Client(),
		Limiter:         limiter,
		UserAgent:       version.UserAgent(),
		BoardsCachePath: filepath.Join(t.TempDir(), "boards.json"),
	})
}

func TestLiveProviderEndToEnd(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	if p.Name() != "live" || p.IsDemo() {
		t.Fatalf("provider identity wrong: %s / demo=%v", p.Name(), p.IsDemo())
	}

	boards, err := p.Boards(ctx)
	if err != nil {
		t.Fatalf("Boards: %v", err)
	}
	if len(boards) != 2 || boards[0].Board != "g" || boards[0].NSFW() || !boards[1].NSFW() {
		t.Fatalf("unexpected boards: %+v", boards)
	}

	catalog, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("Catalog: %v", err)
	}
	if len(catalog) != 2 {
		t.Fatalf("catalog len = %d, want 2", len(catalog))
	}
	if got := catalog[0].Parsed.Text(true); got != ">hi there & welcome" {
		t.Fatalf("catalog OP not parsed: %q", got)
	}
	if catalog[0].Replies != 7 || catalog[0].Images != 1 || catalog[0].Sub != "Which distro?" {
		t.Fatalf("catalog fields lost: %+v", catalog[0])
	}

	th, err := p.Thread(ctx, "g", 54100002)
	if err != nil {
		t.Fatalf("Thread: %v", err)
	}
	if th.Board != "g" || th.No != 54100002 || len(th.Posts) != 2 {
		t.Fatalf("unexpected thread: %+v", th)
	}
	if got := th.Posts[0].Parsed.Backlinks; len(got) != 1 || got[0] != 54100201 {
		t.Fatalf("backlinks not computed: %v", got)
	}
	if q := th.Posts[1].Parsed.Quotes; len(q) != 1 || q[0].No != 54100002 || q[0].Board != "" {
		t.Fatalf("quotes not parsed: %+v", q)
	}

	thumb, full := p.ImageURLs("g", th.Posts[0])
	if thumb != "https://i.4cdn.org/g/1797840720000s.jpg" || full != "https://i.4cdn.org/g/1797840720000.png" {
		t.Fatalf("image URLs = %q, %q", thumb, full)
	}
	if thumb, full := p.ImageURLs("g", th.Posts[1]); thumb != "" || full != "" {
		t.Fatalf("post without image returned URLs %q %q", thumb, full)
	}

	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 HTTP requests, got %d", len(reqs))
	}
	for _, r := range reqs {
		if r.Method != http.MethodGet {
			t.Errorf("non-GET request issued: %s %s", r.Method, r.Path)
		}
		if r.UA != "chantty/0.1.0" {
			t.Errorf("User-Agent = %q, want chantty/0.1.0", r.UA)
		}
		if r.IMS != "" {
			t.Errorf("first request to %s unexpectedly sent If-Modified-Since %q", r.Path, r.IMS)
		}
	}
}

func TestConditionalRequestsAnd304Reuse(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	first, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("first Catalog: %v", err)
	}
	// If the client re-parsed the body on 304, this invalid JSON would fail.
	f.setBody("/g/catalog.json", "{{{ this is not json")

	second, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("second Catalog (304): %v", err)
	}
	if len(second) != len(first) || second[0].Parsed.Text(true) != first[0].Parsed.Text(true) {
		t.Fatalf("304 did not return the cached parsed value")
	}

	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	if reqs[0].IMS != "" {
		t.Errorf("first request sent IMS %q", reqs[0].IMS)
	}
	if want := "Mon, 21 Dec 2026 08:30:00 GMT"; reqs[1].IMS != want {
		t.Errorf("second request IMS = %q, want %q", reqs[1].IMS, want)
	}

	// A changed Last-Modified must reach the server as the new IMS value.
	f.mu.Lock()
	f.lm["/g/catalog.json"] = "Mon, 21 Dec 2026 09:30:00 GMT"
	f.bodies["/g/catalog.json"] = `[{"page":1,"threads":[{"no":1,"com":"fresh","time":1}]}]`
	f.mu.Unlock()
	third, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("third Catalog: %v", err)
	}
	if len(third) != 1 || third[0].Parsed.Text(true) != "fresh" {
		t.Fatalf("refreshed catalog not decoded: %+v", third)
	}
	reqs = f.requests()
	if got := reqs[2].IMS; got != "Mon, 21 Dec 2026 08:30:00 GMT" {
		t.Errorf("third request IMS = %q", got)
	}
}

func TestConditionalRequestsPerEndpoint(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	for i := 0; i < 2; i++ {
		if _, err := p.Boards(ctx); err != nil {
			t.Fatalf("Boards #%d: %v", i, err)
		}
		if _, err := p.Thread(ctx, "g", 54100002); err != nil {
			t.Fatalf("Thread #%d: %v", i, err)
		}
		if _, err := p.Thread(ctx, "g", 54100003); err != nil {
			t.Fatalf("Thread2 #%d: %v", i, err)
		}
	}
	reqs := f.requests()
	if len(reqs) != 6 {
		t.Fatalf("expected 6 requests, got %d", len(reqs))
	}
	want := map[string]string{
		"/boards.json":            "Mon, 21 Dec 2026 08:00:00 GMT",
		"/g/thread/54100002.json": "Mon, 21 Dec 2026 09:00:00 GMT",
		"/g/thread/54100003.json": "Mon, 21 Dec 2026 09:05:00 GMT",
	}
	for _, r := range reqs[3:] {
		if r.IMS != want[r.Path] {
			t.Errorf("second request to %s sent IMS %q, want %q", r.Path, r.IMS, want[r.Path])
		}
	}
	// Thread responses are cloned so UI-side merging cannot corrupt the cache.
	th1, _ := p.Thread(ctx, "g", 54100002)
	th1.Posts[0].Com = "mutated"
	th2, _ := p.Thread(ctx, "g", 54100002)
	if th2.Posts[0].Com == "mutated" {
		t.Fatal("cached thread was mutated through returned slice")
	}
}

func TestNoLastModifiedMeansNoIMS(t *testing.T) {
	f := newFakeAPI(t)
	// Serve the same catalog body under a Last-Modified-free path.
	f.mu.Lock()
	f.bodies["/sci/catalog.json"] = testCatalogJSON
	delete(f.lm, "/sci/catalog.json")
	f.mu.Unlock()

	p := newTestProvider(t, f, nil)
	ctx := context.Background()
	if _, err := p.Catalog(ctx, "sci"); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Catalog(ctx, "sci"); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("expected 2 requests, got %d", len(reqs))
	}
	for i, r := range reqs {
		if r.IMS != "" {
			t.Errorf("request %d sent IMS %q without a cached Last-Modified", i, r.IMS)
		}
	}
}

func TestRateLimiterSpacing(t *testing.T) {
	const interval = 40 * time.Millisecond
	l := NewRateLimiter(interval)
	ctx := context.Background()

	start := time.Now()
	for i := 0; i < 3; i++ {
		if err := l.Wait(ctx); err != nil {
			t.Fatalf("Wait #%d: %v", i, err)
		}
	}
	elapsed := time.Since(start)
	if elapsed < 70*time.Millisecond {
		t.Fatalf("3 waits with %v interval took %v; burst was allowed", interval, elapsed)
	}
	if elapsed > 2*time.Second {
		t.Fatalf("rate limiter waited far too long: %v", elapsed)
	}
}

func TestRateLimiterDefaultsToOnePerSecond(t *testing.T) {
	for _, d := range []time.Duration{0, -time.Second, MinRequestInterval} {
		tb, ok := NewRateLimiter(d).(*tokenBucketLimiter)
		if !ok {
			t.Fatal("unexpected limiter implementation")
		}
		if tb.limiter.Limit() != rate.Limit(1) {
			t.Errorf("NewRateLimiter(%v).Limit() = %v, want 1 req/sec", d, tb.limiter.Limit())
		}
		if tb.limiter.Burst() != 1 {
			t.Errorf("NewRateLimiter(%v).Burst() = %d, want 1", d, tb.limiter.Burst())
		}
		if math.Abs(float64(tb.limiter.TokensAt(time.Now()))-1) > 0.001 {
			// freshly created limiter starts with a single token
			t.Logf("tokens at start: %v", tb.limiter.TokensAt(time.Now()))
		}
	}
	// A custom (shorter) interval is honoured for tests.
	if tb := NewRateLimiter(40 * time.Millisecond).(*tokenBucketLimiter); tb.limiter.Limit() != rate.Limit(25) {
		t.Errorf("Limit = %v, want 25 req/sec for 40ms interval", tb.limiter.Limit())
	}
}

func TestRateLimiterHonoursContextCancellation(t *testing.T) {
	l := NewRateLimiter(30 * time.Millisecond)
	ctx := context.Background()
	if err := l.Wait(ctx); err != nil { // consume the immediate token
		t.Fatal(err)
	}
	canceled, cancel := context.WithCancel(context.Background())
	cancel()
	if err := l.Wait(canceled); err == nil {
		t.Fatal("Wait should fail for a canceled context")
	}
	deadline, cancel2 := context.WithTimeout(context.Background(), 5*time.Millisecond)
	defer cancel2()
	if err := l.Wait(deadline); err == nil {
		t.Fatal("Wait should fail when the context deadline is shorter than the wait")
	}
}

type countingLimiter struct {
	inner RateLimiter
	mu    sync.Mutex
	n     int
}

func (c *countingLimiter) Wait(ctx context.Context) error {
	c.mu.Lock()
	c.n++
	c.mu.Unlock()
	return c.inner.Wait(ctx)
}

func (c *countingLimiter) count() int {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.n
}

func TestEveryRequestPassesThroughLimiter(t *testing.T) {
	f := newFakeAPI(t)
	lim := &countingLimiter{inner: NewRateLimiter(time.Millisecond)}
	p := newTestProvider(t, f, lim)
	ctx := context.Background()

	_, _ = p.Boards(ctx)
	if got := lim.count(); got != 1 {
		t.Fatalf("after Boards limiter count = %d, want 1", got)
	}
	_, _ = p.Catalog(ctx, "g")
	if got := lim.count(); got != 2 {
		t.Fatalf("after Catalog limiter count = %d, want 2", got)
	}
	_, _ = p.Thread(ctx, "g", 54100002)
	if got := lim.count(); got != 3 {
		t.Fatalf("after Thread limiter count = %d, want 3", got)
	}
	// Invalid input must not issue (or gate) requests.
	_, _ = p.Catalog(ctx, "../etc")
	_, _ = p.Thread(ctx, "g", 0)
	if got := lim.count(); got != 3 {
		t.Fatalf("invalid input consumed limiter tokens: count = %d", got)
	}
	if got := len(f.requests()); got != 3 {
		t.Fatalf("server saw %d requests, want 3", got)
	}
}

func TestRequestsAreSerializedEvenWhenCalledConcurrently(t *testing.T) {
	f := newFakeAPI(t)
	// Make the server handler slow so that any parallelism would show up as
	// overlapping request start times.
	const interval = 45 * time.Millisecond
	p := newTestProvider(t, f, NewRateLimiter(interval))
	ctx := context.Background()

	var wg sync.WaitGroup
	errs := make(chan error, 3)
	for _, call := range []func() error{
		func() error { _, err := p.Boards(ctx); return err },
		func() error { _, err := p.Catalog(ctx, "g"); return err },
		func() error { _, err := p.Thread(ctx, "g", 54100002); return err },
	} {
		wg.Add(1)
		go func(fn func() error) {
			defer wg.Done()
			if err := fn(); err != nil {
				errs <- err
			}
		}(call)
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Fatalf("concurrent call failed: %v", err)
	}

	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("expected 3 requests, got %d", len(reqs))
	}
	// Requests are appended in arrival order, which is already chronological.
	for i := 1; i < len(reqs); i++ {
		gap := reqs[i].At.Sub(reqs[i-1].At)
		if gap < interval-10*time.Millisecond {
			t.Errorf("requests %d and %d arrived only %v apart (interval %v): limiter bypassed", i-1, i, gap, interval)
		}
	}
}

func TestNotFoundIsMappedToSentinel(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	_, err := p.Thread(ctx, "g", 99999999)
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Thread 404 error = %v, want ErrNotFound", err)
	}
	if !strings.Contains(err.Error(), "404") {
		t.Errorf("error should mention 404: %v", err)
	}
	_, err = p.Catalog(ctx, "nosuch")
	if !errors.Is(err, ErrNotFound) {
		t.Fatalf("Catalog 404 error = %v, want ErrNotFound", err)
	}
}

func TestEmptyThreadIsNotFound(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	if _, err := p.Thread(context.Background(), "g", 54100004); !errors.Is(err, ErrNotFound) {
		t.Fatalf("empty posts thread error = %v, want ErrNotFound", err)
	}
}

func TestRateLimitedAndServerErrors(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	_, err := p.Thread(ctx, "g", 429)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("429 error = %v, want ErrRateLimited", err)
	}
	rl, ok := AsRateLimitError(err)
	if !ok || rl.RetryAfter != 30*time.Second {
		t.Fatalf("429 error = %#v, want RateLimitError{RetryAfter: 30s}", err)
	}
	if !strings.Contains(err.Error(), "30s") {
		t.Errorf("429 error should include Retry-After: %v", err)
	}

	// Use a fresh provider so the 30s Retry-After cooldown does not slow the
	// unrelated 500 test down.
	p = newTestProvider(t, f, nil)
	_, err = p.Thread(ctx, "g", 500)
	if err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("500 error = %v, want status in message", err)
	}
}

func TestInvalidInputRejectedBeforeNetwork(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx := context.Background()

	for _, board := range []string{"", "G", "../etc", "g/", "toolongslug", "g?x=1", "g h"} {
		if _, err := p.Catalog(ctx, board); !errors.Is(err, ErrInvalidBoard) {
			t.Errorf("Catalog(%q) error = %v, want ErrInvalidBoard", board, err)
		}
		if _, err := p.Thread(ctx, board, 1); !errors.Is(err, ErrInvalidBoard) {
			t.Errorf("Thread(%q) error = %v, want ErrInvalidBoard", board, err)
		}
	}
	if _, err := p.Thread(ctx, "g", 0); err == nil {
		t.Error("Thread(no=0) should fail")
	}
	if reqs := f.requests(); len(reqs) != 0 {
		t.Fatalf("invalid input caused %d HTTP requests", len(reqs))
	}
}

func TestContextCancellationStopsRequest(t *testing.T) {
	f := newFakeAPI(t)
	p := newTestProvider(t, f, nil)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := p.Boards(ctx); err == nil {
		t.Fatal("canceled context should fail")
	}
	if reqs := f.requests(); len(reqs) != 0 {
		t.Fatalf("canceled request still reached server: %+v", reqs)
	}
}

func TestDecodeHelpers(t *testing.T) {
	boards, err := decodeBoards([]byte(`[{"board":"g","title":"Technology","ws_board":1}]`))
	if err != nil || len(boards) != 1 || boards[0].Board != "g" {
		t.Fatalf("bare array boards = %+v, %v", boards, err)
	}
	if _, err := decodeBoards([]byte(`{"nope":[]}`)); err == nil {
		t.Error("missing boards field should error")
	}
	if _, err := decodeBoards([]byte(`{}`)); err == nil {
		t.Error("empty object should error")
	}
	if _, err := decodeBoards([]byte(``)); err == nil {
		t.Error("empty data should error")
	}
	if _, err := decodeBoards([]byte(`not json`)); err == nil {
		t.Error("invalid json should error")
	}
	if _, err := decodeCatalog([]byte(`{"wrong":true}`)); err == nil {
		t.Error("invalid catalog shape should error")
	}
	empty, err := decodeCatalog([]byte(`[]`))
	if err != nil || len(empty) != 0 {
		t.Fatalf("empty catalog = %v, %v", empty, err)
	}
	if _, err := decodeThread("g", 1, []byte(`{"posts":[]}`)); !errors.Is(err, ErrNotFound) {
		t.Errorf("empty thread error = %v", err)
	}
}

func TestDefaultOptions(t *testing.T) {
	p := NewLiveProvider(LiveOptions{BoardsCachePath: "-"})
	if p.baseURL != DefaultBaseURL || p.imageBaseURL != DefaultImageBaseURL {
		t.Fatalf("defaults not applied: %q %q", p.baseURL, p.imageBaseURL)
	}
	if p.userAgent != "chantty/"+version.Version {
		t.Fatalf("user agent = %q", p.userAgent)
	}
	if p.client.Timeout != defaultTimeout {
		t.Fatalf("client timeout = %v", p.client.Timeout)
	}
	if p.limiter == nil {
		t.Fatal("default limiter missing")
	}
	if got := fmt.Sprint(p.Name()); got != "live" {
		t.Fatalf("Name = %q", got)
	}
	// Trailing slashes are trimmed so joins cannot produce double slashes.
	p2 := NewLiveProvider(LiveOptions{BaseURL: "https://example.test/", ImageBaseURL: "https://img.test/", BoardsCachePath: "-"})
	if p2.baseURL != "https://example.test" || p2.imageBaseURL != "https://img.test" {
		t.Fatalf("trailing slash not trimmed: %q %q", p2.baseURL, p2.imageBaseURL)
	}
}

// ---- Sprint 2: ETag, 429 backoff and board cache ---------------------------------

func TestETagConditionalRequestsWithoutLastModified(t *testing.T) {
	f := newFakeAPI(t)
	f.mu.Lock()
	f.etags["/g/catalog.json"] = `"catalog-v1"`
	delete(f.lm, "/g/catalog.json") // only an ETag is available
	f.mu.Unlock()

	p := newTestProvider(t, f, nil)
	ctx := context.Background()
	first, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("first Catalog: %v", err)
	}
	// Any re-parse on the 304 path would fail on this invalid JSON.
	f.setBody("/g/catalog.json", "{{{ not json")
	second, err := p.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("second Catalog (ETag 304): %v", err)
	}
	if len(second) != len(first) {
		t.Fatalf("cached catalog mismatch")
	}

	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("requests = %d, want 2", len(reqs))
	}
	if reqs[0].INM != "" {
		t.Errorf("first request sent If-None-Match %q", reqs[0].INM)
	}
	if reqs[1].INM != `"catalog-v1"` {
		t.Errorf("second request If-None-Match = %q", reqs[1].INM)
	}
	if reqs[1].IMS != "" {
		t.Errorf("second request should not send IMS without Last-Modified: %q", reqs[1].IMS)
	}
}

func TestBothValidatorsAreSentAndUpdatedOn304(t *testing.T) {
	f := newFakeAPI(t)
	f.mu.Lock()
	f.etags["/g/thread/54100002.json"] = `"thread-v1"`
	f.mu.Unlock()

	p := newTestProvider(t, f, nil)
	ctx := context.Background()
	if _, err := p.Thread(ctx, "g", 54100002); err != nil {
		t.Fatal(err)
	}
	// The server rotates the ETag and Last-Modified; the 304 response carries
	// the new validators, which must be stored for the next request.
	f.mu.Lock()
	f.lm["/g/thread/54100002.json"] = "Tue, 22 Dec 2026 09:00:00 GMT"
	f.etags["/g/thread/54100002.json"] = `"thread-v2"`
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/g/thread/54100002.json" {
			return false
		}
		w.Header().Set("Last-Modified", "Tue, 22 Dec 2026 10:00:00 GMT")
		w.Header().Set("ETag", `"thread-v3"`)
		w.WriteHeader(http.StatusNotModified)
		return true
	}
	f.mu.Unlock()
	if _, err := p.Thread(ctx, "g", 54100002); err != nil {
		t.Fatalf("304 with rotated validators: %v", err)
	}
	f.mu.Lock()
	f.handler = nil
	f.mu.Unlock()
	if _, err := p.Thread(ctx, "g", 54100002); err != nil {
		t.Fatal(err)
	}
	reqs := f.requests()
	if len(reqs) != 3 {
		t.Fatalf("requests = %d, want 3", len(reqs))
	}
	if reqs[1].IMS != "Mon, 21 Dec 2026 09:00:00 GMT" || reqs[1].INM != `"thread-v1"` {
		t.Errorf("second request validators = IMS %q INM %q", reqs[1].IMS, reqs[1].INM)
	}
	if reqs[2].IMS != "Tue, 22 Dec 2026 10:00:00 GMT" || reqs[2].INM != `"thread-v3"` {
		t.Errorf("third request validators = IMS %q INM %q (not updated from 304)", reqs[2].IMS, reqs[2].INM)
	}
}

func TestParseRetryAfter(t *testing.T) {
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	cases := []struct {
		in   string
		want time.Duration
		ok   bool
	}{
		{"5", 5 * time.Second, true},
		{" 30 ", 30 * time.Second, true},
		{"0", 0, true},
		{"-4", 0, true},
		{"Mon, 21 Dec 2026 12:00:07 GMT", 7 * time.Second, true},
		{"Mon, 21 Dec 2026 11:59:00 GMT", 0, true}, // past date clamps to zero
		{"", 0, false},
		{"soon", 0, false},
		{"1.5", 0, false},
	}
	for _, tc := range cases {
		got, ok := parseRetryAfter(tc.in, now)
		if ok != tc.ok || got != tc.want {
			t.Errorf("parseRetryAfter(%q) = %v, %v; want %v, %v", tc.in, got, ok, tc.want, tc.ok)
		}
	}
	if got := FormatRetryAfter(1500 * time.Millisecond); got != "2s" {
		t.Errorf("FormatRetryAfter(1.5s) = %q, want 2s", got)
	}
	if got := FormatRetryAfter(0); got != "1s" {
		t.Errorf("FormatRetryAfter(0) = %q, want 1s", got)
	}
}

func Test429BackoffIsRespectedBySubsequentRequests(t *testing.T) {
	f := newFakeAPI(t)
	var mu sync.Mutex
	hits := 0
	f.mu.Lock()
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/g/thread/54100002.json" {
			return false
		}
		mu.Lock()
		hits++
		n := hits
		mu.Unlock()
		if n == 1 {
			w.Header().Set("Retry-After", "1")
			w.WriteHeader(http.StatusTooManyRequests)
			return true
		}
		_, _ = w.Write([]byte(testThreadJSON))
		return true
	}
	f.mu.Unlock()

	lim := &countingLimiter{inner: NewRateLimiter(time.Millisecond)}
	p := newTestProvider(t, f, lim)
	ctx := context.Background()

	start := time.Now()
	_, err := p.Thread(ctx, "g", 54100002)
	elapsed := time.Since(start)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("first call error = %v, want ErrRateLimited", err)
	}
	rl, ok := AsRateLimitError(err)
	if !ok || rl.RetryAfter != time.Second {
		t.Fatalf("first call error = %#v, want RetryAfter=1s", err)
	}
	if elapsed > 500*time.Millisecond {
		t.Fatalf("429 should surface immediately, took %v", elapsed)
	}
	if got := lim.count(); got != 1 {
		t.Fatalf("limiter waits after first call = %d, want 1", got)
	}

	// The next call must wait out the Retry-After cooldown and still pass
	// through the 1 req/sec limiter, then succeed.
	start = time.Now()
	th, err := p.Thread(ctx, "g", 54100002)
	elapsed = time.Since(start)
	if err != nil {
		t.Fatalf("second call after backoff: %v", err)
	}
	if th == nil || len(th.Posts) != 2 {
		t.Fatalf("second call returned %+v", th)
	}
	if elapsed < 900*time.Millisecond {
		t.Errorf("second call bypassed Retry-After cooldown: took only %v", elapsed)
	}
	if got := lim.count(); got != 2 {
		t.Errorf("limiter waits after second call = %d, want 2 (backoff must not bypass limiter)", got)
	}
	reqs := f.requests()
	if len(reqs) != 2 {
		t.Fatalf("server saw %d requests, want 2", len(reqs))
	}
	if gap := reqs[1].At.Sub(reqs[0].At); gap < 900*time.Millisecond {
		t.Errorf("requests were only %v apart, Retry-After: 1 not respected", gap)
	}
}

func Test429BackoffHTTPDateIsEnforced(t *testing.T) {
	f := newFakeAPI(t)
	f.mu.Lock()
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/g/thread/429.json" {
			return false
		}
		// HTTP-dates have one-second resolution, so allow a two second margin.
		w.Header().Set("Retry-After", time.Now().Add(2*time.Second).UTC().Format(http.TimeFormat))
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}
	f.mu.Unlock()
	p := newTestProvider(t, f, NewRateLimiter(time.Millisecond))
	_, err := p.Thread(context.Background(), "g", 429)
	rl, ok := AsRateLimitError(err)
	if !ok {
		t.Fatalf("error = %v, want RateLimitError", err)
	}
	if rl.RetryAfter < time.Second || rl.RetryAfter > 3500*time.Millisecond {
		t.Fatalf("RetryAfter from HTTP-date = %v, want roughly 1-3s", rl.RetryAfter)
	}
}

func TestBoardCacheStoreLoadAndTTL(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "boards.json")
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	boards := []models.Board{
		{Board: "g", Title: "Technology", WSBoard: 1, Spoilers: true, CustomSpoilers: 7, CountryFlags: true, CodeTags: true},
		{Board: "b", Title: "Random", WSBoard: 0, IsArchived: false, UserIDs: true, MathTags: true},
	}
	cache := &BoardCache{Path: path, TTL: BoardsCacheTTL, Now: func() time.Time { return now }}
	if err := cache.Store(boards, now); err != nil {
		t.Fatalf("Store: %v", err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	// The cache stores 4chan wire types (integer flags), never JSON booleans.
	if strings.Contains(string(raw), "true") || !strings.Contains(string(raw), `"ws_board":1`) {
		t.Fatalf("cache file is not in wire format: %s", raw)
	}
	got, fetchedAt, ok := cache.Load()
	if !ok || !fetchedAt.Equal(now) || len(got) != 2 {
		t.Fatalf("Load = %d boards, %v, %v", len(got), fetchedAt, ok)
	}
	if got[0].Board != "g" || got[0].WSBoard != 1 || !got[0].Spoilers || got[0].CustomSpoilers != 7 ||
		!got[0].CountryFlags || !got[0].CodeTags || got[1].WSBoard != 0 || !got[1].UserIDs || !got[1].MathTags {
		t.Fatalf("round-trip lost fields: %+v", got)
	}

	cache.Now = func() time.Time { return now.Add(23 * time.Hour) }
	if _, _, ok := cache.Load(); !ok {
		t.Error("23h old cache should still load")
	}
	// Corrupt cache is ignored.
	if err := os.WriteFile(path, []byte("{broken"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cache.Load(); ok {
		t.Error("corrupt cache should not load")
	}
	// A future-dated cache (clock jump) is ignored.
	clock := now
	cache.Now = func() time.Time { return clock }
	if err := cache.Store(boards, now.Add(2*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, _, ok := cache.Load(); ok {
		t.Error("future-dated cache should not load")
	}
}

func TestLiveProviderUsesAndPopulatesBoardCache(t *testing.T) {
	f := newFakeAPI(t)
	cachePath := filepath.Join(t.TempDir(), "boards.json")
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clock := now

	newProv := func(limiter RateLimiter) *LiveProvider {
		return NewLiveProvider(LiveOptions{
			BaseURL:         f.srv.URL,
			Client:          f.srv.Client(),
			Limiter:         limiter,
			BoardsCachePath: cachePath,
			Now:             func() time.Time { return clock },
		})
	}

	// No cache yet.
	p := newProv(NewRateLimiter(time.Millisecond))
	if _, ok := p.CachedBoards(); ok {
		t.Fatal("cold provider should not report cached boards")
	}
	boards, err := p.Boards(context.Background())
	if err != nil {
		t.Fatalf("Boards: %v", err)
	}
	if len(boards) != 2 {
		t.Fatalf("boards = %d", len(boards))
	}
	if _, err := os.Stat(cachePath); err != nil {
		t.Fatalf("boards cache not written: %v", err)
	}

	// A new provider within the 24h TTL exposes the boards immediately.
	clock = now.Add(23 * time.Hour)
	p2 := newProv(NewRateLimiter(time.Millisecond))
	cached, ok := p2.CachedBoards()
	if !ok || len(cached) != 2 || cached[0].Board != "g" || cached[0].NSFW() || !cached[1].NSFW() {
		t.Fatalf("CachedBoards = %+v, %v", cached, ok)
	}
	// And it can refresh boards.json through the normal (limiter-gated) path.
	if _, err := p2.Boards(context.Background()); err != nil {
		t.Fatalf("refresh Boards: %v", err)
	}

	// After 24h the cache is expired and must not be used for the fast path.
	// (Rewrite the entry with the original timestamp: p2's refresh above
	// legitimately re-stamped the file at now+23h.)
	if err := (&BoardCache{Path: cachePath}).Store(boards, now); err != nil {
		t.Fatal(err)
	}
	clock = now.Add(25 * time.Hour)
	p3 := newProv(NewRateLimiter(time.Millisecond))
	if _, ok := p3.CachedBoards(); ok {
		t.Fatal("expired cache must not be exposed by CachedBoards")
	}
	// The disabled cache path never reads or writes.
	p4 := NewLiveProvider(LiveOptions{BaseURL: f.srv.URL, Client: f.srv.Client(), Limiter: NewRateLimiter(time.Millisecond), BoardsCachePath: "-"})
	if _, ok := p4.CachedBoards(); ok {
		t.Fatal("disabled cache reported boards")
	}
}

func TestBoardCacheSurvivesCorruptFileAtStartup(t *testing.T) {
	path := filepath.Join(t.TempDir(), "boards.json")
	if err := os.WriteFile(path, []byte("not json"), 0o644); err != nil {
		t.Fatal(err)
	}
	p := NewLiveProvider(LiveOptions{BoardsCachePath: path})
	if _, ok := p.CachedBoards(); ok {
		t.Fatal("corrupt cache should be ignored")
	}
}

func TestCooldownReporterTracksRetryAfterWindow(t *testing.T) {
	f := newFakeAPI(t)
	f.mu.Lock()
	f.handler = func(w http.ResponseWriter, r *http.Request) bool {
		if r.URL.Path != "/g/thread/429.json" {
			return false
		}
		w.Header().Set("Retry-After", "5")
		w.WriteHeader(http.StatusTooManyRequests)
		return true
	}
	f.mu.Unlock()
	now := time.Date(2026, 12, 21, 12, 0, 0, 0, time.UTC)
	clock := now
	p := NewLiveProvider(LiveOptions{
		BaseURL: f.srv.URL, Client: f.srv.Client(), Limiter: NewRateLimiter(time.Millisecond),
		BoardsCachePath: "-", Now: func() time.Time { return clock },
	})
	if got := p.RetryAfter(); got != 0 {
		t.Fatalf("RetryAfter before any 429 = %v, want 0", got)
	}
	_, err := p.Thread(context.Background(), "g", 429)
	if !errors.Is(err, ErrRateLimited) {
		t.Fatalf("err = %v", err)
	}
	if got := p.RetryAfter(); got != 5*time.Second {
		t.Fatalf("RetryAfter right after 429 = %v, want 5s", got)
	}
	clock = now.Add(4 * time.Second)
	if got := p.RetryAfter(); got != time.Second {
		t.Fatalf("RetryAfter after 4s = %v, want 1s", got)
	}
	clock = now.Add(5 * time.Second)
	if got := p.RetryAfter(); got != 0 {
		t.Fatalf("RetryAfter after cooldown = %v, want 0", got)
	}
	clock = now.Add(6 * time.Second)
	if got := p.RetryAfter(); got != 0 {
		t.Fatalf("RetryAfter after expired cooldown = %v, want 0", got)
	}
}
