package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"time"

	_ "golang.org/x/image/webp" // register the WebP decoder

	"chantty/internal/version"
)

// demoImages embeds the offline demo pictures referenced by the demo
// provider as embedded://<name> URLs.
//
//go:embed demoimg/*
var demoImages embed.FS

// Options configures a Manager. Zero values pick sensible defaults.
type Options struct {
	// CacheDir is the disk cache directory. Empty means
	// <os.UserCacheDir()>/chantty/images (or a temp fallback).
	CacheDir string
	Client   *http.Client
	// UserAgent is sent with image downloads.
	UserAgent string
	// MaxBytes caps a single download. Default 32 MiB.
	MaxBytes int64
	// MemoryItems is the number of decoded images kept in the LRU. Default 24.
	MemoryItems int
	// LookupEnv is used for protocol auto-detection. Default os.Getenv.
	LookupEnv func(string) string
	// Opener opens files in external programs. Default exec-based.
	Opener ExternalOpener
	// GOOS is the target OS for opener selection. Default runtime.GOOS.
	GOOS string
	// DownloadTimeout bounds each download. Default 45s.
	DownloadTimeout time.Duration
}

// Image is a downloaded, decoded image (or video thumbnail) plus the raw
// bytes needed by the kitty/iTerm2 protocols.
type Image struct {
	URL      string
	Name     string
	Mime     string
	Format   string
	Raw      []byte
	Decoded  image.Image
	Width    int
	Height   int
	Embedded bool
}

// Manager fetches, decodes, caches and renders media. All methods are safe
// for concurrent use; the TUI calls them from tea.Cmd goroutines only.
type Manager struct {
	cacheDir        string
	client          *http.Client
	userAgent       string
	maxBytes        int64
	downloadTimeout time.Duration
	lookupEnv       func(string) string
	opener          ExternalOpener
	memo            *imageLRU

	mu       sync.Mutex
	inflight map[string]*loadCall
}

// loadCall deduplicates concurrent downloads of the same URL.
type loadCall struct {
	done chan struct{}
	img  *Image
	err  error
}

// NewManager builds a Manager with defaults filled in.
func NewManager(opts Options) *Manager {
	m := &Manager{
		cacheDir:        opts.CacheDir,
		client:          opts.Client,
		userAgent:       opts.UserAgent,
		maxBytes:        opts.MaxBytes,
		downloadTimeout: opts.DownloadTimeout,
		lookupEnv:       opts.LookupEnv,
		opener:          opts.Opener,
		memo:            newImageLRU(opts.MemoryItems),
		inflight:        make(map[string]*loadCall),
	}
	if m.cacheDir == "" {
		if base, err := os.UserCacheDir(); err == nil {
			m.cacheDir = filepath.Join(base, "chantty", "images")
		} else {
			m.cacheDir = filepath.Join(os.TempDir(), "chantty", "images")
		}
	}
	if m.client == nil {
		m.client = &http.Client{Timeout: 60 * time.Second}
	}
	if m.userAgent == "" {
		m.userAgent = version.UserAgent()
	}
	if m.maxBytes <= 0 {
		m.maxBytes = 32 << 20 // 32 MiB
	}
	if m.downloadTimeout <= 0 {
		m.downloadTimeout = 45 * time.Second
	}
	if m.lookupEnv == nil {
		m.lookupEnv = os.Getenv
	}
	if m.opener == nil {
		goos := opts.GOOS
		if goos == "" {
			goos = runtime.GOOS
		}
		m.opener = NewExecOpener(goos)
	}
	return m
}

// CacheDir returns the directory used for the disk cache.
func (m *Manager) CacheDir() string { return m.cacheDir }

// Protocol resolves an image protocol setting ("auto" or a concrete one)
// using the manager's environment.
func (m *Manager) Protocol(setting string) Protocol {
	return ResolveProtocol(setting, m.lookupEnv)
}

// Render renders an already-loaded image for the given protocol setting.
func (m *Manager) Render(img *Image, setting string, cols, rows int) (string, error) {
	return RendererFor(m.Protocol(setting)).Render(img, cols, rows)
}

// Load returns the decoded image for rawURL, using the memory LRU, the disk
// cache and finally the network (or the embedded demo images for
// embedded:// URLs). Concurrent Load calls for the same URL share one
// download.
func (m *Manager) Load(ctx context.Context, rawURL string) (*Image, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return nil, errors.New("media: empty URL")
	}
	if img, ok := m.memo.Get(rawURL); ok {
		return img, nil
	}

	m.mu.Lock()
	if call, ok := m.inflight[rawURL]; ok {
		m.mu.Unlock()
		select {
		case <-call.done:
			return call.img, call.err
		case <-ctx.Done():
			return nil, ctx.Err()
		}
	}
	call := &loadCall{done: make(chan struct{})}
	m.inflight[rawURL] = call
	m.mu.Unlock()

	// The shared download has its own timeout instead of the initiating
	// caller's context, so one canceled UI action cannot fail other waiters.
	dlCtx, cancel := context.WithTimeout(context.Background(), m.downloadTimeout)
	img, err := m.loadUncached(dlCtx, rawURL)
	cancel()

	call.img, call.err = img, err
	close(call.done)
	m.mu.Lock()
	delete(m.inflight, rawURL)
	m.mu.Unlock()

	if err == nil {
		m.memo.Add(rawURL, img)
	}
	return img, err
}

func (m *Manager) loadUncached(ctx context.Context, rawURL string) (*Image, error) {
	if name, ok := embeddedName(rawURL); ok {
		data, err := readEmbedded(name)
		if err != nil {
			return nil, err
		}
		return imageFromData(rawURL, data, true)
	}
	if _, err := parseHTTPURL(rawURL); err != nil {
		return nil, err
	}

	// Disk cache first.
	diskPath := m.diskPath(rawURL)
	if data, err := os.ReadFile(diskPath); err == nil {
		if img, derr := imageFromData(rawURL, data, false); derr == nil {
			return img, nil
		}
		// Corrupt cache entry: fall through and refetch.
	}

	data, err := m.download(ctx, rawURL, m.maxBytes)
	if err != nil {
		return nil, err
	}
	img, err := imageFromData(rawURL, data, false)
	if err != nil {
		return nil, err
	}
	// Best-effort disk cache: a read-only cache directory must not break
	// viewing, so write errors are deliberately ignored here.
	_ = writeAtomic(diskPath, data)
	return img, nil
}

// Materialize ensures rawURL exists as a local file and returns its path.
// It is used for opening images/videos in external programs. Embedded demo
// media is written to the cache directory; remote media is downloaded.
func (m *Manager) Materialize(ctx context.Context, rawURL string) (string, error) {
	rawURL = strings.TrimSpace(rawURL)
	if rawURL == "" {
		return "", errors.New("media: empty URL")
	}
	if name, ok := embeddedName(rawURL); ok {
		data, err := readEmbedded(name)
		if err != nil {
			return "", err
		}
		local := filepath.Join(m.cacheDir, "demo-"+filepath.Base(name))
		if _, err := os.Stat(local); err == nil {
			return local, nil
		}
		if err := writeAtomic(local, data); err != nil {
			return "", fmt.Errorf("media: cache embedded image: %w", err)
		}
		return local, nil
	}
	if _, err := parseHTTPURL(rawURL); err != nil {
		return "", err
	}
	local := m.diskPath(rawURL)
	if _, err := os.Stat(local); err == nil {
		return local, nil
	}
	dlCtx, cancel := context.WithTimeout(ctx, m.downloadTimeout)
	defer cancel()
	data, err := m.download(dlCtx, rawURL, m.maxBytes)
	if err != nil {
		return "", err
	}
	if err := writeAtomic(local, data); err != nil {
		return "", fmt.Errorf("media: cache %s: %w", rawURL, err)
	}
	return local, nil
}

// OpenTarget hands target (a URL or a local path) straight to the configured
// external opener without downloading anything. It is used for external links
// found in posts.
func (m *Manager) OpenTarget(target, player string) error {
	return m.opener.Open(target, player)
}

// OpenExternal downloads (if necessary) and opens rawURL with player (or the
// OS default handler when player is empty). It returns the local file path.
func (m *Manager) OpenExternal(ctx context.Context, rawURL, player string) (string, error) {
	local, err := m.Materialize(ctx, rawURL)
	if err != nil {
		return "", err
	}
	if err := m.opener.Open(local, player); err != nil {
		return local, err
	}
	return local, nil
}

// download fetches rawURL with the chantty User-Agent and a hard size cap.
func (m *Manager) download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, fmt.Errorf("media: build request %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", m.userAgent)
	req.Header.Set("Accept", "image/*,video/*;q=0.8,*/*;q=0.5")
	resp, err := m.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("media: GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("media: GET %s: unexpected status %s", rawURL, resp.Status)
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("media: read %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("media: %s exceeds the %d byte limit", rawURL, maxBytes)
	}
	if len(data) == 0 {
		return nil, fmt.Errorf("media: %s is empty", rawURL)
	}
	return data, nil
}

// diskPath maps a URL to its cache file name (hash + safe extension).
func (m *Manager) diskPath(rawURL string) string {
	ext := ".img"
	if u, err := url.Parse(rawURL); err == nil {
		if e := strings.ToLower(path.Ext(u.Path)); isSafeExt(e) {
			ext = e
		}
	}
	sum := sha256.Sum256([]byte(rawURL))
	return filepath.Join(m.cacheDir, hex.EncodeToString(sum[:16])+ext)
}

func isSafeExt(ext string) bool {
	switch ext {
	case ".png", ".jpg", ".jpeg", ".gif", ".webp", ".mp4", ".webm", ".img":
		return true
	}
	return false
}

func embeddedName(rawURL string) (string, bool) {
	const prefix = "embedded://"
	if !strings.HasPrefix(rawURL, prefix) {
		return "", false
	}
	return strings.TrimPrefix(rawURL, prefix), true
}

func readEmbedded(name string) ([]byte, error) {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		return nil, fmt.Errorf("media: invalid embedded image name %q", name)
	}
	data, err := fs.ReadFile(demoImages, path.Join("demoimg", name))
	if err != nil {
		return nil, fmt.Errorf("media: embedded image %q: %w", name, err)
	}
	return data, nil
}

func parseHTTPURL(rawURL string) (*url.URL, error) {
	u, err := url.Parse(rawURL)
	if err != nil {
		return nil, fmt.Errorf("media: invalid URL %q: %w", rawURL, err)
	}
	if (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("media: unsupported URL %q (only http, https and embedded:// are supported)", rawURL)
	}
	return u, nil
}

// imageFromData decodes raw image bytes (PNG, JPEG, GIF or WebP).
func imageFromData(rawURL string, data []byte, embedded bool) (*Image, error) {
	decoded, format, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("media: decode %s: %w", rawURL, err)
	}
	b := decoded.Bounds()
	return &Image{
		URL:      rawURL,
		Name:     displayName(rawURL),
		Mime:     mimeForFormat(format),
		Format:   format,
		Raw:      data,
		Decoded:  decoded,
		Width:    b.Dx(),
		Height:   b.Dy(),
		Embedded: embedded,
	}, nil
}

func mimeForFormat(format string) string {
	switch format {
	case "png":
		return "image/png"
	case "jpeg":
		return "image/jpeg"
	case "gif":
		return "image/gif"
	case "webp":
		return "image/webp"
	default:
		return "application/octet-stream"
	}
}

// writeAtomic writes data to path via a temp file + rename, creating parent
// directories as needed.
func writeAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".chantty-media-*.tmp")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := func() {
		_ = tmp.Close()
		_ = os.Remove(tmpName)
	}
	if _, err := tmp.Write(data); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Chmod(0o644); err != nil {
		cleanup()
		return err
	}
	if err := tmp.Close(); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return err
	}
	return nil
}
