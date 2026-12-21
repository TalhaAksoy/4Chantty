package api

import (
	"context"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"sync"

	"chantty/internal/models"
	"chantty/internal/parser"
)

// fixtureFS embeds the offline demo data: board list, /g/ catalog, twelve
// sample threads and the replies that "arrive" when a demo thread is
// refreshed. Everything is static JSON; no network is ever touched.
//
//go:embed fixtures
var fixtureFS embed.FS

// DemoProvider serves chantty --demo entirely from embedded fixtures.
type DemoProvider struct {
	fsys fs.FS

	mu    sync.Mutex
	calls map[int]int // thread number -> number of Thread() calls
}

// compile-time interface check.
var _ Provider = (*DemoProvider)(nil)

// NewDemoProvider returns a provider backed by the embedded fixtures.
func NewDemoProvider() *DemoProvider {
	sub, err := fs.Sub(fixtureFS, "fixtures")
	if err != nil {
		// The embedded tree is fixed at build time; this cannot happen.
		panic(fmt.Sprintf("demo fixtures missing: %v", err))
	}
	return &DemoProvider{
		fsys:  sub,
		calls: make(map[int]int),
	}
}

// Name implements Provider.
func (p *DemoProvider) Name() string { return "demo" }

// IsDemo implements Provider.
func (p *DemoProvider) IsDemo() bool { return true }

// Boards returns the fixture board list.
func (p *DemoProvider) Boards(ctx context.Context) ([]models.Board, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(p.fsys, "boards.json")
	if err != nil {
		return nil, fmt.Errorf("demo boards fixture: %w", err)
	}
	return decodeBoards(data)
}

// Catalog returns the fixture catalog for a board. Boards without a fixture
// catalog (anything except /g/) yield an empty catalog rather than an error.
func (p *DemoProvider) Catalog(ctx context.Context, board string) ([]models.CatalogThread, error) {
	if err := ValidateBoard(board); err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(p.fsys, path.Join("catalogs", board+".json"))
	if errors.Is(err, fs.ErrNotExist) {
		return []models.CatalogThread{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("demo catalog %s: %w", board, err)
	}
	return decodeCatalog(data)
}

// Thread returns a fixture thread with parsed comments and backlinks.
//
// Demo refresh simulation: the first call for a thread returns the base
// fixture. If an extras fixture exists (currently /g/ thread 54100002), every
// later call (a refresh) includes those replies, so unread-post highlighting
// can be exercised entirely offline.
func (p *DemoProvider) Thread(ctx context.Context, board string, no int) (*models.Thread, error) {
	if err := ValidateBoard(board); err != nil {
		return nil, err
	}
	if no <= 0 {
		return nil, fmt.Errorf("%w: invalid thread number %d", ErrNotFound, no)
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	data, err := fs.ReadFile(p.fsys, path.Join("threads", board, fmt.Sprintf("%d.json", no)))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("demo thread %s/%d: %w", board, no, ErrNotFound)
	}
	if err != nil {
		return nil, fmt.Errorf("demo thread %s/%d: %w", board, no, err)
	}
	th, err := decodeThread(board, no, data)
	if err != nil {
		return nil, err
	}

	extraData, extraErr := fs.ReadFile(p.fsys, path.Join("extras", board, fmt.Sprintf("%d.json", no)))
	p.mu.Lock()
	p.calls[no]++
	refresh := p.calls[no] > 1
	p.mu.Unlock()

	if refresh && extraErr == nil {
		if extraPosts, err := decodePosts(extraData); err == nil && len(extraPosts) > 0 {
			seen := make(map[int]bool, len(th.Posts))
			for _, post := range th.Posts {
				seen[post.No] = true
			}
			for _, post := range extraPosts {
				if !seen[post.No] {
					th.Posts = append(th.Posts, post)
				}
			}
			// Recompute parsed comments and backlinks for the grown thread.
			parser.ParseThread(board, th.Posts)
		}
	}
	return th, nil
}

// ImageURLs maps a post's demo image name to an embedded:// URL served by
// internal/media, with no network involved.
func (p *DemoProvider) ImageURLs(board string, post models.Post) (thumbURL, fullURL string) {
	if post.DemoImage == "" {
		return "", ""
	}
	u := "embedded://" + post.DemoImage
	return u, u
}
