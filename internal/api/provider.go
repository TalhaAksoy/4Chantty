// Package api implements chantty's read-only view of the 4chan JSON API.
//
// Two interchangeable providers implement Provider:
//
//   - LiveProvider talks to https://a.4cdn.org with a strict one-request-per-
//     second limiter, conditional requests (If-Modified-Since) and graceful
//     304/404 handling.
//   - DemoProvider serves embedded, offline fixtures with zero network use.
//
// Only GET requests exist in this package; chantty never posts or replies.
package api

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"time"

	"chantty/internal/models"
)

// Sentinel errors that the UI maps to friendly status messages.
var (
	// ErrNotFound is returned when 4chan answers 404, meaning the thread was
	// pruned or archived.
	ErrNotFound = errors.New("not found (404): thread may have been pruned or archived")
	// ErrRateLimited is returned when 4chan answers 429 Too Many Requests.
	ErrRateLimited = errors.New("rate limited by 4chan (429)")
	// ErrInvalidBoard is returned for board slugs that could not be valid.
	ErrInvalidBoard = errors.New("invalid board slug")
)

var boardSlugRe = regexp.MustCompile(`^[a-z0-9]{1,8}$`)

// ValidateBoard rejects anything that is not a short lowercase alphanumeric
// board slug, which also prevents path traversal in request URLs.
func ValidateBoard(board string) error {
	if !boardSlugRe.MatchString(board) {
		return fmt.Errorf("%w: %q", ErrInvalidBoard, board)
	}
	return nil
}

// CooldownReporter is implemented by providers that enforce a server-requested
// Retry-After cooldown (see LiveProvider). RetryAfter returns the remaining
// cooldown, or zero when requests may be attempted immediately.
type CooldownReporter interface {
	RetryAfter() time.Duration
}

// Provider is the read-only data source used by the TUI. Implementations
// must be safe for concurrent use.
type Provider interface {
	// Name returns "live" or "demo".
	Name() string
	// IsDemo reports whether the provider is fully offline.
	IsDemo() bool
	// Boards returns every board from /boards.json.
	Boards(ctx context.Context) ([]models.Board, error)
	// Catalog returns all threads of a board's catalog, flattened across
	// pages, with OP comments parsed.
	Catalog(ctx context.Context, board string) ([]models.CatalogThread, error)
	// Thread returns a full thread with parsed comments and backlinks.
	// A missing or pruned thread yields an error wrapping ErrNotFound.
	Thread(ctx context.Context, board string, no int) (*models.Thread, error)
	// ImageURLs returns the thumbnail and full-size URLs for a post's file,
	// or two empty strings when the post has no attachment.
	ImageURLs(board string, post models.Post) (thumbURL, fullURL string)
}
