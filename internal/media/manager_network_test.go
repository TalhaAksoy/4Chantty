package media

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"image/color"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"

	"chantty/internal/version"
)

func clearProxyEnv(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"HTTP_PROXY", "http_proxy", "HTTPS_PROXY", "https_proxy",
		"ALL_PROXY", "all_proxy", "NO_PROXY", "no_proxy", "REQUEST_METHOD",
	} {
		t.Setenv(k, "")
	}
}

func TestManagerDownloadHeadersAndSingleRetry(t *testing.T) {
	blob := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{10, 20, 30, 255} }))
	var mu sync.Mutex
	hits := 0
	var gotUA, gotAccept, gotReferer string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		n := hits
		if n == 1 {
			gotUA = r.Header.Get("User-Agent")
			gotAccept = r.Header.Get("Accept")
			gotReferer = r.Header.Get("Referer")
		}
		mu.Unlock()
		if n == 1 {
			http.Error(w, "busy", http.StatusServiceUnavailable)
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write(blob)
	}))
	defer srv.Close()

	m := NewManager(Options{CacheDir: t.TempDir()})
	img, err := m.Load(context.Background(), srv.URL+"/g/123s.jpg")
	if err != nil {
		t.Fatalf("Load after transient 503: %v", err)
	}
	if img.Format != "png" || img.Width != 8 || img.Height != 8 {
		t.Fatalf("decoded image = %+v", img)
	}
	mu.Lock()
	got := hits
	ua, accept, referer := gotUA, gotAccept, gotReferer
	mu.Unlock()
	if got != 2 {
		t.Errorf("requests = %d, want 2 (initial + one retry)", got)
	}
	if ua != version.UserAgent() {
		t.Errorf("User-Agent = %q, want %q", ua, version.UserAgent())
	}
	if accept != "image/*,*/*;q=0.8" {
		t.Errorf("Accept = %q, want image/*,*/*;q=0.8", accept)
	}
	if referer != "" {
		t.Errorf("Referer = %q, want empty", referer)
	}
}

func TestManagerFailedLoadsAreNotCachedAndCorruptDiskEntryIsRemoved(t *testing.T) {
	blob := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{40, 50, 60, 255} }))
	var hits atomic.Int32
	var healthy atomic.Bool
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		if !healthy.Load() {
			http.Error(w, "upstream down", http.StatusInternalServerError)
			return
		}
		_, _ = w.Write(blob)
	}))
	defer srv.Close()

	cacheDir := t.TempDir()
	m := NewManager(Options{CacheDir: cacheDir})
	url := srv.URL + "/g/fail.jpg"
	ctx := context.Background()

	// A persistent 500 fails after exactly one retry and caches nothing.
	if _, err := m.Load(ctx, url); err == nil || FailureLabel(err) != "HTTP 500" {
		t.Fatalf("persistent 500 error = %v (label %q)", err, FailureLabel(err))
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("persistent 500 requests = %d, want 2 (initial + one retry)", got)
	}
	if _, ok := m.memo.Get(url); ok {
		t.Fatal("failed load was stored in the memory LRU")
	}
	diskPath := m.diskPath(url)
	if _, statErr := os.Stat(diskPath); !os.IsNotExist(statErr) {
		t.Fatalf("failed load wrote a disk cache entry: %v", statErr)
	}

	// A corrupt pre-existing disk entry is removed, not left behind, and the
	// failed refetch still writes nothing.
	if err := os.WriteFile(diskPath, []byte("corrupted"), 0o644); err != nil {
		t.Fatal(err)
	}
	hits.Store(0)
	if _, err := m.Load(ctx, url); err == nil {
		t.Fatal("Load should fail while upstream is unhealthy")
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("corrupt-entry refetch requests = %d, want 2", got)
	}
	if _, statErr := os.Stat(diskPath); !os.IsNotExist(statErr) {
		t.Fatalf("corrupt disk cache entry was not removed: %v", statErr)
	}

	// Recovery: the next Load retries the network, succeeds, and caches the
	// decoded image normally.
	healthy.Store(true)
	hits.Store(0)
	img, err := m.Load(ctx, url)
	if err != nil {
		t.Fatalf("Load after upstream recovered: %v", err)
	}
	if img.Width != 8 || img.Format != "png" {
		t.Fatalf("recovered image = %+v", img)
	}
	if got := hits.Load(); got != 1 {
		t.Fatalf("recovered Load requests = %d, want 1", got)
	}
	if data, err := os.ReadFile(diskPath); err != nil || len(data) == 0 {
		t.Fatalf("successful load did not populate disk cache: len=%d err=%v", len(data), err)
	}
}

func TestManagerHardConnectionResetRetriesOnceAndSurfaces(t *testing.T) {
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		hj, ok := w.(http.Hijacker)
		if !ok {
			http.Error(w, "no hijack", http.StatusInternalServerError)
			return
		}
		conn, _, err := hj.Hijack()
		if err != nil {
			return
		}
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetLinger(0) // send RST instead of FIN
		}
		_ = conn.Close()
	}))
	defer srv.Close()

	m := NewManager(Options{CacheDir: t.TempDir()})
	url := srv.URL + "/g/reset.jpg"
	_, err := m.Load(context.Background(), url)
	if err == nil {
		t.Fatal("Load should fail when the server resets every connection")
	}
	if got := hits.Load(); got != 2 {
		t.Fatalf("reset attempts = %d, want 2 (initial + one safe retry, no endless loop)", got)
	}
	if got := FailureLabel(err); got != "conn reset" {
		t.Fatalf("reset error label = %q, want conn reset (err=%v)", got, err)
	}
	if _, statErr := os.Stat(m.diskPath(url)); !os.IsNotExist(statErr) {
		t.Fatalf("reset failure wrote a disk cache entry: %v", statErr)
	}
}

type fakeTimeoutErr struct{}

func (fakeTimeoutErr) Error() string   { return "i/o timeout" }
func (fakeTimeoutErr) Timeout() bool   { return true }
func (fakeTimeoutErr) Temporary() bool { return true }

func TestFailureLabel(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want string
	}{
		{"nil", nil, ""},
		{"http 403", &HTTPStatusError{URL: "https://i.4cdn.org/g/1s.jpg", StatusCode: 403, Status: "403 Forbidden"}, "HTTP 403"},
		{"wrapped http 429", fmt.Errorf("load: %w", &HTTPStatusError{StatusCode: 429, Status: "429 Too Many Requests"}), "HTTP 429"},
		{"reset errno", fmt.Errorf("read tcp: %w", syscall.ECONNRESET), "conn reset"},
		{"reset text", errors.New(`Get "https://i.4cdn.org/xs.jpg": read tcp: recvfrom: connection reset by peer`), "conn reset"},
		{"deadline", context.DeadlineExceeded, "timeout"},
		{"net timeout", fakeTimeoutErr{}, "timeout"},
		{"generic", errors.New("media: decode x: invalid format"), "load err"},
	}
	for _, tc := range cases {
		if got := FailureLabel(tc.err); got != tc.want {
			t.Errorf("%s: FailureLabel(%v) = %q, want %q", tc.name, tc.err, got, tc.want)
		}
	}
}

func TestManagerHTTPProxyFromEnvironment(t *testing.T) {
	clearProxyEnv(t)
	blob := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{70, 80, 90, 255} }))
	var mu sync.Mutex
	hits := 0
	var gotHost, gotUA, gotAccept, gotReferer string
	proxy := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits++
		gotHost = r.URL.Host
		gotUA = r.Header.Get("User-Agent")
		gotAccept = r.Header.Get("Accept")
		gotReferer = r.Header.Get("Referer")
		mu.Unlock()
		if r.URL.Host != "images.invalid" {
			http.Error(w, "unexpected proxy target", http.StatusBadGateway)
			return
		}
		_, _ = w.Write(blob)
	}))
	defer proxy.Close()
	t.Setenv("HTTP_PROXY", proxy.URL)

	m := NewManager(Options{CacheDir: t.TempDir()})
	img, err := m.Load(context.Background(), "http://images.invalid/g/42s.jpg")
	if err != nil {
		t.Fatalf("Load through HTTP_PROXY: %v", err)
	}
	if img.Width != 8 || img.Format != "png" {
		t.Fatalf("proxied image = %+v", img)
	}
	mu.Lock()
	defer mu.Unlock()
	if hits != 1 {
		t.Errorf("proxy hits = %d, want 1", hits)
	}
	if gotHost != "images.invalid" {
		t.Errorf("proxy target host = %q, want images.invalid", gotHost)
	}
	if gotUA != version.UserAgent() || gotAccept != "image/*,*/*;q=0.8" || gotReferer != "" {
		t.Errorf("proxied headers UA=%q Accept=%q Referer=%q", gotUA, gotAccept, gotReferer)
	}
}

func TestProxyResolutionPrefersSchemeProxyAndFallsBackToALLProxy(t *testing.T) {
	clearProxyEnv(t)
	t.Setenv("HTTP_PROXY", "http://127.0.0.1:1111")
	t.Setenv("ALL_PROXY", "socks5://127.0.0.1:2222")
	httpsReq, _ := http.NewRequest(http.MethodGet, "https://i.4cdn.org/g/1s.jpg", nil)
	u, err := proxyFromEnvironment(httpsReq)
	if err != nil || u == nil || u.String() != "socks5://127.0.0.1:2222" {
		t.Fatalf("https via ALL_PROXY = %v, %v; want socks5://127.0.0.1:2222", u, err)
	}
	httpReq, _ := http.NewRequest(http.MethodGet, "http://i.4cdn.org/g/1s.jpg", nil)
	u, err = proxyFromEnvironment(httpReq)
	if err != nil || u == nil || u.String() != "http://127.0.0.1:1111" {
		t.Fatalf("http via HTTP_PROXY = %v, %v; want http://127.0.0.1:1111", u, err)
	}

	// Scheme-specific HTTPS_PROXY wins over ALL_PROXY, including socks5h.
	t.Setenv("HTTPS_PROXY", "socks5h://127.0.0.1:3333")
	u, err = proxyFromEnvironment(httpsReq)
	if err != nil || u == nil || u.String() != "socks5h://127.0.0.1:3333" {
		t.Fatalf("https via HTTPS_PROXY = %v, %v; want socks5h://127.0.0.1:3333", u, err)
	}

	// NO_PROXY still bypasses both standard and ALL_PROXY settings.
	t.Setenv("NO_PROXY", "i.4cdn.org")
	if u, err = proxyFromEnvironment(httpsReq); err != nil || u != nil {
		t.Fatalf("NO_PROXY https = %v, %v; want nil", u, err)
	}

	// Lowercase all_proxy works when uppercase is unset.
	clearProxyEnv(t)
	t.Setenv("all_proxy", "socks5://127.0.0.1:4444")
	u, err = proxyFromEnvironment(httpsReq)
	if err != nil || u == nil || u.String() != "socks5://127.0.0.1:4444" {
		t.Fatalf("https via all_proxy = %v, %v; want socks5://127.0.0.1:4444", u, err)
	}
}

func TestManagerALLProxySOCKS5(t *testing.T) {
	clearProxyEnv(t)
	blob := encodePNG(t, fillRGBA(8, 8, func(x, y int) color.RGBA { return color.RGBA{1, 2, 255, 255} }))
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Connection", "close")
		_, _ = w.Write(blob)
	}))
	defer target.Close()
	proxyURL, hits := startSOCKS5Proxy(t, strings.TrimPrefix(target.URL, "http://"))
	t.Setenv("ALL_PROXY", proxyURL)

	m := NewManager(Options{CacheDir: t.TempDir()})
	img, err := m.Load(context.Background(), "http://images.invalid/g/7s.jpg")
	if err != nil {
		t.Fatalf("Load through ALL_PROXY socks5: %v", err)
	}
	if img.Width != 8 || img.Format != "png" {
		t.Fatalf("socks5 proxied image = %+v", img)
	}
	if hits.Load() == 0 {
		t.Fatal("SOCKS5 proxy was not used")
	}
}

// startSOCKS5Proxy runs a minimal no-auth SOCKS5 CONNECT proxy that tunnels
// connections to target (the httptest server address), regardless of the
// requested destination host. It lets tests exercise Go's socks5 transport
// path end-to-end against localhost.
func startSOCKS5Proxy(t *testing.T, target string) (string, *atomic.Int32) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatalf("listen socks5 proxy: %v", err)
	}
	var hits atomic.Int32
	go func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				defer c.Close()
				br := bufio.NewReader(c)
				head := make([]byte, 2)
				if _, err := io.ReadFull(br, head); err != nil || head[0] != 0x05 {
					return
				}
				methods := make([]byte, int(head[1]))
				if _, err := io.ReadFull(br, methods); err != nil {
					return
				}
				if _, err := c.Write([]byte{0x05, 0x00}); err != nil {
					return
				}
				req := make([]byte, 4)
				if _, err := io.ReadFull(br, req); err != nil || req[0] != 0x05 || req[1] != 0x01 {
					return
				}
				switch req[3] {
				case 0x01:
					if _, err := io.ReadFull(br, make([]byte, 4)); err != nil {
						return
					}
				case 0x03:
					n, err := br.ReadByte()
					if err != nil {
						return
					}
					if _, err := io.ReadFull(br, make([]byte, int(n))); err != nil {
						return
					}
				case 0x04:
					if _, err := io.ReadFull(br, make([]byte, 16)); err != nil {
						return
					}
				default:
					return
				}
				if _, err := io.ReadFull(br, make([]byte, 2)); err != nil {
					return
				}
				up, err := net.DialTimeout("tcp", target, 2*time.Second)
				if err != nil {
					_, _ = c.Write([]byte{0x05, 0x01, 0x00, 0x01, 0, 0, 0, 0, 0, 0})
					return
				}
				defer up.Close()
				if _, err := c.Write([]byte{0x05, 0x00, 0x00, 0x01, 0, 0, 0, 0, 0, 0}); err != nil {
					return
				}
				hits.Add(1)
				done := make(chan struct{}, 2)
				go func() {
					_, _ = io.Copy(up, br)
					if tc, ok := up.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
					done <- struct{}{}
				}()
				go func() {
					_, _ = io.Copy(c, up)
					if tc, ok := c.(*net.TCPConn); ok {
						_ = tc.CloseWrite()
					}
					done <- struct{}{}
				}()
				<-done
				<-done
			}(conn)
		}
	}()
	t.Cleanup(func() { _ = ln.Close() })
	return "socks5://" + ln.Addr().String(), &hits
}
