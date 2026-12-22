package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"chantty/internal/theme"
)

func TestDefaults(t *testing.T) {
	cfg := Default()
	if cfg.Theme != theme.DefaultThemeName || cfg.ImageProtocol != ProtocolAuto || cfg.DefaultSort != SortBump {
		t.Fatalf("unexpected defaults: %+v", cfg)
	}
	if cfg.ShowNSFW || cfg.RevealSpoilers || cfg.FilterReplies {
		t.Fatalf("unsafe defaults: %+v", cfg)
	}
	if !cfg.Media.PreferThumbnail || !cfg.Media.InlineThumbnails || cfg.Media.InlineThumbRows != 6 || cfg.Media.ImageBaseURL != DefaultImageBaseURL {
		t.Fatalf("media defaults wrong: %+v", cfg.Media)
	}
}

func TestLoadMissingFileReturnsDefaults(t *testing.T) {
	cfg, err := Load(filepath.Join(t.TempDir(), "nope", "config.toml"))
	if err != nil {
		t.Fatalf("Load missing: %v", err)
	}
	if cfg != Default() {
		t.Fatalf("got %+v, want defaults", cfg)
	}
}

func TestSaveLoadRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "nested", "config.toml")
	want := Config{
		Theme:          "mocha",
		ImageProtocol:  ProtocolKitty,
		ShowNSFW:       true,
		RevealSpoilers: true,
		ExternalPlayer: "mpv --fs",
		DefaultSort:    SortReplies,
		FilterReplies:  true,
		Media:          MediaConfig{PreferThumbnail: false, InlineThumbnails: false, InlineThumbRows: 10, ImageBaseURL: "https://media.example.test/mirror"},
	}
	if err := Save(path, want); err != nil {
		t.Fatalf("Save: %v", err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if got != want {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", got, want)
	}
	// The file must be valid TOML with the documented keys.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	for _, key := range []string{"theme", "image_protocol", "show_nsfw", "reveal_spoilers", "external_player", "default_sort", "filter_replies", "[media]", "prefer_thumbnail", "inline_thumbnails", "inline_thumb_rows", "image_base_url"} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("saved file missing key %q:\n%s", key, raw)
		}
	}
	// No temporary files left behind.
	entries, _ := os.ReadDir(filepath.Dir(path))
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".tmp") {
			t.Errorf("leftover temp file %s", e.Name())
		}
	}
}

func TestPartialFileKeepsDefaults(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("theme = \"latte\"\nshow_nsfw = true\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != "latte" || !cfg.ShowNSFW {
		t.Fatalf("explicit values lost: %+v", cfg)
	}
	if cfg.ImageProtocol != ProtocolAuto || cfg.DefaultSort != SortBump || cfg.RevealSpoilers {
		t.Fatalf("unset values did not keep defaults: %+v", cfg)
	}
	if cfg.FilterReplies || !cfg.Media.PreferThumbnail || !cfg.Media.InlineThumbnails || cfg.Media.InlineThumbRows != 6 || cfg.Media.ImageBaseURL != DefaultImageBaseURL {
		t.Fatalf("Sprint 2/3 defaults missing for legacy file: %+v", cfg)
	}
}

func TestMediaSectionAndFilterReplies(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
filter_replies = true

[media]
prefer_thumbnail = false
inline_thumbnails = false
inline_thumb_rows = 9
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !cfg.FilterReplies || cfg.Media.PreferThumbnail || cfg.Media.InlineThumbnails || cfg.Media.InlineThumbRows != 9 {
		t.Fatalf("explicit values lost: %+v", cfg)
	}
	// Unspecified sections still keep their defaults.
	if cfg.Theme != theme.DefaultThemeName || cfg.ImageProtocol != ProtocolAuto || cfg.ShowNSFW {
		t.Fatalf("defaults lost: %+v", cfg)
	}
}

func TestLegacySprint1ConfigStillLoads(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	legacy := `theme = "dark"
image_protocol = "auto"
show_nsfw = false
reveal_spoilers = false
external_player = ""
default_sort = "bump"
`
	if err := os.WriteFile(path, []byte(legacy), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("legacy config failed to load: %v", err)
	}
	if cfg != Default() {
		t.Fatalf("legacy config did not pick up new defaults: %+v", cfg)
	}
}

func TestInvalidValuesAreNormalized(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	content := `
theme = "vaporwave"
image_protocol = "SIXEL"
show_nsfw = true
external_player = "  mpv  "
default_sort = "bogus"
`
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Theme != theme.DefaultThemeName {
		t.Errorf("theme = %q, want default", cfg.Theme)
	}
	if cfg.ImageProtocol != ProtocolSixel {
		t.Errorf("image_protocol = %q, want sixel", cfg.ImageProtocol)
	}
	if cfg.DefaultSort != SortBump {
		t.Errorf("default_sort = %q, want bump", cfg.DefaultSort)
	}
	if cfg.ExternalPlayer != "mpv" {
		t.Errorf("external_player = %q, want trimmed", cfg.ExternalPlayer)
	}
}

func TestMalformedFileReturnsError(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("theme = [unterminated"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("expected parse error")
	}
}

func TestSaveNormalizes(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := Save(path, Config{Theme: "nope", ImageProtocol: "nope", DefaultSort: "nope", Media: MediaConfig{PreferThumbnail: true, InlineThumbnails: true}}); err != nil {
		t.Fatal(err)
	}
	got, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if got != Default() {
		t.Fatalf("saved invalid config not normalized: %+v", got)
	}
}

func TestPaths(t *testing.T) {
	lp := LibraryPath(filepath.Join("a", "b", "config.toml"))
	if lp != filepath.Join("a", "b", "library.toml") {
		t.Fatalf("LibraryPath = %q", lp)
	}
	dir, err := Dir()
	if err != nil {
		t.Skipf("no user config dir in this environment: %v", err)
	}
	base, err := os.UserConfigDir()
	if err != nil {
		t.Fatal(err)
	}
	if dir != filepath.Join(base, "chantty") {
		t.Fatalf("Dir = %q, want %q", dir, filepath.Join(base, "chantty"))
	}
	p, err := DefaultPath()
	if err != nil || filepath.Base(p) != "config.toml" {
		t.Fatalf("DefaultPath = %q, %v", p, err)
	}
}

func TestValidators(t *testing.T) {
	for _, p := range Protocols {
		if !ValidProtocol(p) {
			t.Errorf("protocol %q should be valid", p)
		}
	}
	for _, s := range Sorts {
		if !ValidSort(s) {
			t.Errorf("sort %q should be valid", s)
		}
	}
	if ValidProtocol("gopher") || ValidSort("old") {
		t.Fatal("unknown values accepted")
	}
}

func TestInlineThumbRowsClamped(t *testing.T) {
	for _, tc := range []struct {
		in   int
		want int
	}{
		{0, DefaultInlineThumbRows},
		{1, MinInlineThumbRows},
		{4, 4},
		{8, 8},
		{12, 12},
		{99, MaxInlineThumbRows},
		{-3, MinInlineThumbRows},
	} {
		cfg := Default()
		cfg.Media.InlineThumbRows = tc.in
		cfg.Normalize()
		if cfg.Media.InlineThumbRows != tc.want {
			t.Errorf("Normalize(inline_thumb_rows=%d) = %d, want %d", tc.in, cfg.Media.InlineThumbRows, tc.want)
		}
	}
	// An out-of-range value in a config file is repaired on load.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[media]\ninline_thumb_rows = 40\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Media.InlineThumbRows != MaxInlineThumbRows {
		t.Fatalf("loaded inline_thumb_rows = %d, want %d", cfg.Media.InlineThumbRows, MaxInlineThumbRows)
	}
	if !cfg.Media.InlineThumbnails {
		t.Fatal("omitted inline_thumbnails should keep its true default")
	}
}

func TestImageBaseURLConfig(t *testing.T) {
	// Default applies when the key is absent.
	cfg, err := Load(filepath.Join(t.TempDir(), "missing.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Media.ImageBaseURL != DefaultImageBaseURL {
		t.Fatalf("default image_base_url = %q, want %q", cfg.Media.ImageBaseURL, DefaultImageBaseURL)
	}

	// A valid custom mirror/proxy is trimmed of trailing slashes and kept.
	path := filepath.Join(t.TempDir(), "config.toml")
	if err := os.WriteFile(path, []byte("[media]\nimage_base_url = \"  http://127.0.0.1:8080/thumb/  \"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err = Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Media.ImageBaseURL != "http://127.0.0.1:8080/thumb" {
		t.Fatalf("custom image_base_url = %q", cfg.Media.ImageBaseURL)
	}
	if !cfg.Media.InlineThumbnails || !cfg.Media.PreferThumbnail || cfg.Media.InlineThumbRows != DefaultInlineThumbRows {
		t.Fatalf("other media defaults changed: %+v", cfg.Media)
	}

	// Empty, non-http(s), hostless and query-bearing values fall back safely.
	for _, bad := range []string{
		"",
		"   ",
		"ftp://mirror.example.test",
		"not a url",
		"https:///no-host",
		"https://mirror.example.test/?x=1",
	} {
		c := Default()
		c.Media.ImageBaseURL = bad
		c.Normalize()
		if c.Media.ImageBaseURL != DefaultImageBaseURL {
			t.Errorf("Normalize(image_base_url=%q) = %q, want default %q", bad, c.Media.ImageBaseURL, DefaultImageBaseURL)
		}
	}

	// Saving writes the normalized key back out.
	cfg = Default()
	cfg.Media.ImageBaseURL = "https://mirror.example.test/"
	if err := Save(path, cfg); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(raw), `image_base_url = "https://mirror.example.test"`) {
		t.Fatalf("saved config missing normalized image_base_url:\n%s", raw)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if loaded.Media.ImageBaseURL != "https://mirror.example.test" {
		t.Fatalf("reloaded image_base_url = %q", loaded.Media.ImageBaseURL)
	}
}
