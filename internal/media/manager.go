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
	"net"
	"net/http"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	_ "golang.org/x/image/webp" // register the WebP decoder
	"golang.org/x/net/http/httpproxy"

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
		m.client = &http.Client{Timeout: 60 * time.Second, Transport: defaultTransport()}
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

// defaultTransport returns a clone of Go's default transport that resolves
// proxies per request. proxyFromEnvironment mirrors http.ProxyFromEnvironment
// (HTTP_PROXY/HTTPS_PROXY plus NO_PROXY and loopback bypass) and adds the
// ALL_PROXY/all_proxy fallback used by many CLI tools, including socks5://.
func defaultTransport() *http.Transport {
	var tr *http.Transport
	if base, ok := http.DefaultTransport.(*http.Transport); ok {
		tr = base.Clone()
	} else {
		tr = &http.Transport{}
	}
	tr.Proxy = proxyFromEnvironment
	return tr
}

func firstEnv(names ...string) string {
	for _, name := range names {
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			return v
		}
	}
	return ""
}

func proxyFromEnvironment(req *http.Request) (*url.URL, error) {
	httpProxy := firstEnv("HTTP_PROXY", "http_proxy")
	httpsProxy := firstEnv("HTTPS_PROXY", "https_proxy")
	if allProxy := firstEnv("ALL_PROXY", "all_proxy"); allProxy != "" {
		if httpProxy == "" {
			httpProxy = allProxy
		}
		if httpsProxy == "" {
			httpsProxy = allProxy
		}
	}
	cfg := httpproxy.Config{
		HTTPProxy:  httpProxy,
		HTTPSProxy: httpsProxy,
		NoProxy:    firstEnv("NO_PROXY", "no_proxy"),
		CGI:        os.Getenv("REQUEST_METHOD") != "",
	}
	return cfg.ProxyFunc()(req.URL)
}

// HTTPStatusError reports a non-200 media response (for example HTTP 403 or
// 404 from the image CDN). It is exported so the TUI can show a compact label
// such as "HTTP 403" while the full error stays available for the footer.
type HTTPStatusError struct {
	URL        string
	StatusCode int
	Status     string
}

func (e *HTTPStatusError) Error() string {
	return fmt.Sprintf("media: GET %s: unexpected status %s", e.URL, e.Status)
}

// FailureLabel classifies a media load error into the short label shown in an
// inline thumbnail box: "conn reset", "timeout", "HTTP <code>" or "load err".
func FailureLabel(err error) string {
	if err == nil {
		return ""
	}
	var statusErr *HTTPStatusError
	if errors.As(err, &statusErr) && statusErr.StatusCode > 0 {
		return "HTTP " + strconv.Itoa(statusErr.StatusCode)
	}
	msg := strings.ToLower(err.Error())
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) ||
		strings.Contains(msg, "connection reset") || strings.Contains(msg, "broken pipe") {
		return "conn reset"
	}
	var netErr net.Error
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "timeout"
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, os.ErrDeadlineExceeded) ||
		strings.Contains(msg, "timeout") || strings.Contains(msg, "timed out") {
		return "timeout"
	}
	return "load err"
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
		// Corrupt cache entry: remove it and fall through to refetch. Failed
		// downloads are never written, so a bad file cannot mask future tries.
		_ = os.Remove(diskPath)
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

// download fetches rawURL with the chantty User-Agent, a clean Accept header
// (never a Referer) and a hard size cap. Transient GET failures are retried at
// most once; persistent resets/timeouts surface the final error immediately.
func (m *Manager) download(ctx context.Context, rawURL string, maxBytes int64) ([]byte, error) {
	const maxAttempts = 2
	const retryDelay = 100 * time.Millisecond
	var lastErr error
	for attempt := 1; attempt <= maxAttempts; attempt++ {
		data, retryable, err := m.downloadOnce(ctx, rawURL, maxBytes)
		if err == nil {
			return data, nil
		}
		lastErr = err
		if !retryable || attempt == maxAttempts || ctx.Err() != nil {
			break
		}
		timer := time.NewTimer(retryDelay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, lastErr
		case <-timer.C:
		}
	}
	return nil, lastErr
}

func (m *Manager) downloadOnce(ctx context.Context, rawURL string, maxBytes int64) ([]byte, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, false, fmt.Errorf("media: build request %s: %w", rawURL, err)
	}
	req.Header.Set("User-Agent", m.userAgent)
	req.Header.Set("Accept", "image/*,*/*;q=0.8")
	req.Header.Del("Referer")
	resp, err := m.client.Do(req)
	if err != nil {
		retryable := isRetryableDownloadError(err)
		// Unwrap *url.Error so the error text does not repeat the URL twice
		// (keeping the full transport error readable in the footer/overlay).
		var ue *url.Error
		if errors.As(err, &ue) && ue.Err != nil {
			err = ue.Err
		}
		return nil, retryable, fmt.Errorf("media: GET %s: %w", rawURL, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
		return nil, isRetryableStatus(resp.StatusCode), &HTTPStatusError{
			URL:        rawURL,
			StatusCode: resp.StatusCode,
			Status:     resp.Status,
		}
	}
	data, err := io.ReadAll(io.LimitReader(resp.Body, maxBytes+1))
	if err != nil {
		return nil, isRetryableDownloadError(err), fmt.Errorf("media: read %s: %w", rawURL, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, false, fmt.Errorf("media: %s exceeds the %d byte limit", rawURL, maxBytes)
	}
	if len(data) == 0 {
		return nil, false, fmt.Errorf("media: %s is empty", rawURL)
	}
	return data, false, nil
}

// isRetryableDownloadError reports whether a failed media GET is worth one
// safe retry. Context cancellation is never retried; resets/timeouts and
// temporary network errors get exactly one retry (see download).
func isRetryableDownloadError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	if errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNABORTED) || errors.Is(err, syscall.EPIPE) ||
		errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var netErr net.Error
	if errors.As(err, &netErr) && (netErr.Timeout() || netErr.Temporary()) {
		return true
	}
	return false
}

// isRetryableStatus reports transient media CDN status codes that are safe to
// retry once for an idempotent GET. Client errors such as 403/404 are final.
func isRetryableStatus(code int) bool {
	switch code {
	case http.StatusRequestTimeout, http.StatusTooEarly, http.StatusTooManyRequests,
		http.StatusInternalServerError, http.StatusBadGateway, http.StatusServiceUnavailable, http.StatusGatewayTimeout:
		return true
	}
	return false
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
