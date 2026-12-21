package api

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"chantty/internal/models"
	"chantty/internal/parser"
	"chantty/internal/version"
)

const (
	// DefaultBaseURL is the read-only 4chan JSON API host.
	DefaultBaseURL = "https://a.4cdn.org"
	// DefaultImageBaseURL serves thumbnails and full-size files.
	DefaultImageBaseURL = "https://i.4cdn.org"
	// defaultTimeout bounds every API request so a stalled connection can
	// never wedge the UI in a loading state.
	defaultTimeout = 15 * time.Second
	// maxResponseBytes guards against absurdly large or malicious responses.
	maxResponseBytes = 16 << 20 // 16 MiB
)

// LiveOptions configures a LiveProvider. Zero values select production
// defaults: https://a.4cdn.org, the stock HTTP client, a one-request-per-
// second limiter and the "chantty/<version>" User-Agent.
type LiveOptions struct {
	BaseURL      string
	ImageBaseURL string
	Client       *http.Client
	Limiter      RateLimiter
	UserAgent    string
	// BoardsCachePath is where boards.json is cached on disk (24h TTL).
	// Empty selects <os.UserCacheDir()>/chantty/boards.json; "-" disables it.
	BoardsCachePath string
	// Now is the clock used for cache TTL and Retry-After HTTP-date parsing.
	// Default time.Now.
	Now func() time.Time
}

// LiveProvider is the real 4chan API provider. It only ever issues GET
// requests, all of which pass through the rate limiter first.
type LiveProvider struct {
	baseURL      string
	imageBaseURL string
	userAgent    string
	client       *http.Client
	limiter      RateLimiter
	cache        *responseCache
	now          func() time.Time
	boardsCache  *BoardCache

	cacheMu      sync.Mutex
	cachedBoards []models.Board
	cachedOK     bool

	backoffMu sync.Mutex
	notBefore time.Time
}

// compile-time interface check.
var _ Provider = (*LiveProvider)(nil)

// NewLiveProvider builds a LiveProvider, filling in defaults for empty
// options.
func NewLiveProvider(opts LiveOptions) *LiveProvider {
	p := &LiveProvider{
		baseURL:      strings.TrimRight(opts.BaseURL, "/"),
		imageBaseURL: strings.TrimRight(opts.ImageBaseURL, "/"),
		userAgent:    opts.UserAgent,
		client:       opts.Client,
		limiter:      opts.Limiter,
		cache:        newResponseCache(),
		now:          opts.Now,
	}
	if p.now == nil {
		p.now = time.Now
	}
	boardsCachePath := opts.BoardsCachePath
	if boardsCachePath == "" {
		boardsCachePath = DefaultBoardsCachePath()
	}
	if boardsCachePath != "" && boardsCachePath != "-" {
		p.boardsCache = &BoardCache{Path: boardsCachePath, TTL: BoardsCacheTTL, Now: p.now}
		// Read the cache once at construction (before the TUI starts), never
		// on the UI goroutine. Only a non-expired entry is exposed.
		if boards, fetchedAt, ok := p.boardsCache.Load(); ok && p.now().Sub(fetchedAt) <= BoardsCacheTTL {
			p.cachedBoards = boards
			p.cachedOK = true
		}
	}
	if p.baseURL == "" {
		p.baseURL = DefaultBaseURL
	}
	if p.imageBaseURL == "" {
		p.imageBaseURL = DefaultImageBaseURL
	}
	if p.userAgent == "" {
		p.userAgent = version.UserAgent()
	}
	if p.client == nil {
		p.client = &http.Client{Timeout: defaultTimeout}
	}
	if p.limiter == nil {
		p.limiter = NewRateLimiter(MinRequestInterval)
	}
	return p
}

// Name implements Provider.
func (p *LiveProvider) Name() string { return "live" }

// IsDemo implements Provider.
func (p *LiveProvider) IsDemo() bool { return false }

// Boards fetches /boards.json and refreshes the on-disk/in-memory board
// cache. The disk write happens inside the caller's goroutine (a tea.Cmd in
// the TUI), never on the UI thread.
func (p *LiveProvider) Boards(ctx context.Context) ([]models.Board, error) {
	boards, err := getCached(ctx, p, "/boards.json", decodeBoards)
	if err != nil {
		return nil, err
	}
	if p.boardsCache != nil {
		_ = p.boardsCache.Store(boards, p.now())
	}
	p.cacheMu.Lock()
	p.cachedBoards = append([]models.Board(nil), boards...)
	p.cachedOK = true
	p.cacheMu.Unlock()
	return boards, nil
}

// CachedBoards returns the board list loaded from the on-disk cache at
// construction time, if a non-expired cache existed. It never performs I/O,
// so the TUI can validate --board <slug> immediately at startup.
func (p *LiveProvider) CachedBoards() ([]models.Board, bool) {
	p.cacheMu.Lock()
	defer p.cacheMu.Unlock()
	if !p.cachedOK || len(p.cachedBoards) == 0 {
		return nil, false
	}
	return append([]models.Board(nil), p.cachedBoards...), true
}

// Catalog fetches /<board>/catalog.json and flattens its pages.
func (p *LiveProvider) Catalog(ctx context.Context, board string) ([]models.CatalogThread, error) {
	if err := ValidateBoard(board); err != nil {
		return nil, err
	}
	return getCached(ctx, p, "/"+board+"/catalog.json", decodeCatalog)
}

// Thread fetches /<board>/thread/<no>.json. The returned value is safe for
// the caller to keep after later cache updates.
func (p *LiveProvider) Thread(ctx context.Context, board string, no int) (*models.Thread, error) {
	if err := ValidateBoard(board); err != nil {
		return nil, err
	}
	if no <= 0 {
		return nil, fmt.Errorf("%w: invalid thread number %d", ErrNotFound, no)
	}
	path := fmt.Sprintf("/%s/thread/%d.json", board, no)
	th, err := getCached(ctx, p, path, func(data []byte) (*models.Thread, error) {
		return decodeThread(board, no, data)
	})
	if err != nil {
		return nil, err
	}
	// A 304 returns the cached parsed thread; hand out a fresh struct and
	// slice header so the UI can merge posts without touching the cache.
	clone := *th
	clone.Posts = append([]models.Post(nil), th.Posts...)
	return &clone, nil
}

// ImageURLs builds the 4chan CDN URLs for a post attachment.
func (p *LiveProvider) ImageURLs(board string, post models.Post) (thumbURL, fullURL string) {
	if !post.HasImage() || board == "" {
		return "", ""
	}
	base := p.imageBaseURL + "/" + board + "/" + strconv.FormatInt(post.Tim, 10)
	return base + "s.jpg", base + post.Ext
}

// getCached performs one conditional GET through the rate limiter and
// decodes the body once. Both If-Modified-Since (Last-Modified) and
// If-None-Match (ETag) are sent when cached, and a 304 Not Modified for
// either validator returns the previously decoded value straight from the
// cache, without reading or parsing a body.
func getCached[T any](ctx context.Context, p *LiveProvider, path string, decode func([]byte) (T, error)) (T, error) {
	var zero T
	url := p.baseURL + path
	for attempt := 0; attempt < 2; attempt++ {
		entry, hasEntry := p.cache.lookup(path)
		ims, etag := "", ""
		if attempt == 0 && hasEntry {
			ims = entry.lastModified
			etag = entry.etag
		}

		// A Retry-After backoff from an earlier 429 is honoured first; the
		// regular 1 req/sec limiter still gates the request afterwards.
		if err := p.waitBackoff(ctx); err != nil {
			return zero, fmt.Errorf("rate limit backoff: %w", err)
		}
		// Every outgoing request passes the limiter, including retries.
		if err := p.limiter.Wait(ctx); err != nil {
			return zero, fmt.Errorf("rate limiter: %w", err)
		}

		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return zero, fmt.Errorf("build request %s: %w", url, err)
		}
		req.Header.Set("User-Agent", p.userAgent)
		req.Header.Set("Accept", "application/json")
		if ims != "" {
			req.Header.Set("If-Modified-Since", ims)
		}
		if etag != "" {
			req.Header.Set("If-None-Match", etag)
		}

		resp, err := p.client.Do(req)
		if err != nil {
			return zero, fmt.Errorf("GET %s: %w", url, err)
		}
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxResponseBytes+1))
		_ = resp.Body.Close()

		switch resp.StatusCode {
		case http.StatusNotModified:
			if hasEntry {
				changed := false
				if lm := resp.Header.Get("Last-Modified"); lm != "" && lm != entry.lastModified {
					entry.lastModified = lm
					changed = true
				}
				if e := resp.Header.Get("ETag"); e != "" && e != entry.etag {
					entry.etag = e
					changed = true
				}
				if changed {
					p.cache.store(path, entry)
				}
				return entry.value.(T), nil
			}
			// A 304 without anything cached is a protocol violation; retry
			// once without conditional headers.
			continue
		case http.StatusOK:
			if readErr != nil {
				return zero, fmt.Errorf("read %s: %w", url, readErr)
			}
			if len(body) > maxResponseBytes {
				return zero, fmt.Errorf("response from %s exceeds %d bytes", url, maxResponseBytes)
			}
			value, err := decode(body)
			if err != nil {
				return zero, fmt.Errorf("decode %s: %w", url, err)
			}
			p.cache.store(path, cacheEntry{
				lastModified: resp.Header.Get("Last-Modified"),
				etag:         resp.Header.Get("ETag"),
				value:        value,
			})
			return value, nil
		case http.StatusNotFound:
			return zero, fmt.Errorf("%s: %w", path, ErrNotFound)
		case http.StatusTooManyRequests:
			wait, ok := parseRetryAfter(resp.Header.Get("Retry-After"), p.now())
			if !ok || wait <= 0 {
				wait = defaultRateLimitBackoff
			}
			p.setNotBefore(p.now().Add(wait))
			return zero, &RateLimitError{RetryAfter: wait}
		default:
			return zero, fmt.Errorf("GET %s: unexpected status %s", url, resp.Status)
		}
	}
	return zero, fmt.Errorf("GET %s: server answered 304 Not Modified but nothing was cached", url)
}

// RetryAfter reports the remaining Retry-After cooldown, or zero when the
// provider is ready to accept a new request. It implements CooldownReporter
// so the TUI can tell the user how long to wait instead of starting a request
// that would only block inside the backoff gate.
func (p *LiveProvider) RetryAfter() time.Duration {
	p.backoffMu.Lock()
	nb := p.notBefore
	p.backoffMu.Unlock()
	if nb.IsZero() {
		return 0
	}
	if d := nb.Sub(p.now()); d > 0 {
		return d
	}
	return 0
}

// setNotBefore records a Retry-After deadline. The furthest deadline wins so
// concurrent 429 responses cannot shorten a cooldown.
func (p *LiveProvider) setNotBefore(t time.Time) {
	p.backoffMu.Lock()
	defer p.backoffMu.Unlock()
	if t.After(p.notBefore) {
		p.notBefore = t
	}
}

// waitBackoff blocks until any Retry-After cooldown has elapsed or ctx is
// done. The 1 req/sec rate limiter is applied separately after this wait.
func (p *LiveProvider) waitBackoff(ctx context.Context) error {
	p.backoffMu.Lock()
	nb := p.notBefore
	p.backoffMu.Unlock()
	if nb.IsZero() {
		return nil
	}
	if d := nb.Sub(p.now()); d > 0 {
		timer := time.NewTimer(d)
		defer timer.Stop()
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer.C:
		}
	}
	p.backoffMu.Lock()
	if p.notBefore.Equal(nb) {
		p.notBefore = time.Time{}
	}
	p.backoffMu.Unlock()
	return nil
}

// decodeBoards accepts both the wrapped {"boards":[...]} form and a bare
// array, decoding through the strict wire DTO.
func decodeBoards(data []byte) ([]models.Board, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return nil, errors.New("empty boards response")
	}
	var wire []boardDTO
	if trimmed[0] == '[' {
		if err := json.Unmarshal(trimmed, &wire); err != nil {
			return nil, err
		}
	} else {
		var wrapper struct {
			Boards []boardDTO `json:"boards"`
		}
		if err := json.Unmarshal(trimmed, &wrapper); err != nil {
			return nil, err
		}
		if wrapper.Boards == nil {
			return nil, errors.New("boards response has no \"boards\" field")
		}
		wire = wrapper.Boards
	}
	boards := make([]models.Board, len(wire))
	for i, b := range wire {
		boards[i] = b.toModel()
	}
	return boards, nil
}

// decodeCatalog flattens catalog pages and parses each opening post.
func decodeCatalog(data []byte) ([]models.CatalogThread, error) {
	var pages []struct {
		Page    int                `json:"page"`
		Threads []catalogThreadDTO `json:"threads"`
	}
	if err := json.Unmarshal(data, &pages); err != nil {
		return nil, err
	}
	threads := make([]models.CatalogThread, 0, len(pages)*15)
	for _, page := range pages {
		for _, t := range page.Threads {
			ct := t.toModel()
			ct.Post.Parsed = parser.ParseComment(ct.Post.Com)
			threads = append(threads, ct)
		}
	}
	return threads, nil
}

// decodePosts decodes a raw {"posts":[...]} payload (used for demo extras and
// live thread responses) through the strict wire DTO.
func decodePosts(data []byte) ([]models.Post, error) {
	var raw struct {
		Posts []postDTO `json:"posts"`
	}
	if err := json.Unmarshal(data, &raw); err != nil {
		return nil, err
	}
	return postsFromDTO(raw.Posts), nil
}

// decodeThread parses a thread response and computes its backlink graph.
func decodeThread(board string, no int, data []byte) (*models.Thread, error) {
	posts, err := decodePosts(data)
	if err != nil {
		return nil, err
	}
	if len(posts) == 0 {
		return nil, fmt.Errorf("thread %s/%d has no posts: %w", board, no, ErrNotFound)
	}
	parser.ParseThread(board, posts)
	return &models.Thread{Board: board, No: no, Posts: posts}, nil
}
