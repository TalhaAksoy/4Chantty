//go:build live

package media

import (
	"context"
	"errors"
	"strings"
	"syscall"
	"testing"
	"time"

	"chantty/internal/api"
)

// TestLiveMediaThumbnail fetches and decodes one real 4chan s.jpg thumbnail
// through the same media.Manager used by the TUI. It is opt-in and never runs
// during `go test ./...` or CI:
//
//	go test -tags=live -v ./internal/media
//
// The catalog lookup goes through the live provider's 1 req/sec limiter; the
// image itself is fetched from i.4cdn.org. If the network resets the TLS
// connection (ECONNRESET), the test fails with an explicit network/upstream
// reset message instead of faking a pass.
func TestLiveMediaThumbnail(t *testing.T) {
	provider := api.NewLiveProvider(api.LiveOptions{BoardsCachePath: "-"})
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()

	t.Log("live media: GET /g/catalog.json to locate a real s.jpg thumbnail")
	catalog, err := provider.Catalog(ctx, "g")
	if err != nil {
		t.Fatalf("live media: catalog lookup failed: %v", err)
	}
	var thumbURL string
	for _, th := range catalog {
		if th.HasImage() && !th.IsVideo() {
			if thumb, _ := provider.ImageURLs("g", th.Post); thumb != "" {
				thumbURL = thumb
				break
			}
		}
	}
	if thumbURL == "" {
		// Some catalogs have no OP images; scan the first few threads.
		for i, th := range catalog {
			if i >= 5 {
				break
			}
			thread, terr := provider.Thread(ctx, "g", th.No)
			if terr != nil {
				continue
			}
			for _, p := range thread.Posts {
				if p.HasImage() && !p.IsVideo() {
					if thumb, _ := provider.ImageURLs("g", p); thumb != "" {
						thumbURL = thumb
						break
					}
				}
			}
			if thumbURL != "" {
				break
			}
		}
	}
	if thumbURL == "" {
		t.Skip("live media: no non-video image post found in /g/")
	}

	t.Logf("live media: GET %s", thumbURL)
	mgr := NewManager(Options{CacheDir: t.TempDir()})
	img, err := mgr.Load(ctx, thumbURL)
	if err != nil {
		lower := strings.ToLower(err.Error())
		if FailureLabel(err) == "conn reset" || errors.Is(err, syscall.ECONNRESET) || strings.Contains(lower, "connection reset") {
			t.Fatalf("live media: NETWORK/UPSTREAM RESET from i.4cdn.org (ECONNRESET) while fetching a real s.jpg — transport reset outside chantty, not a silent pass: %v", err)
		}
		t.Fatalf("live media: fetch/decode real s.jpg %s failed: %v", thumbURL, err)
	}
	if img == nil || img.Format != "jpeg" || img.Width <= 0 || img.Height <= 0 || len(img.Raw) == 0 {
		t.Fatalf("live media: decoded thumbnail is invalid: %+v", img)
	}
	t.Logf("live media: decoded real s.jpg %s (%s, %dx%d, %d bytes)", img.Name, img.Format, img.Width, img.Height, len(img.Raw))
}
