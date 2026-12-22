// Package config loads and saves chantty's user configuration as TOML.
//
// The config file lives at <os.UserConfigDir()>/chantty/config.toml unless a
// custom path is passed via --config. No OS-specific paths are hardcoded:
// everything is derived from os.UserConfigDir().
package config

import (
	"bytes"
	"errors"
	"fmt"
	"net/url"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"

	"chantty/internal/atomicfile"
	"chantty/internal/theme"
)

// Image protocol choices. "auto" lets media.Detect pick at runtime.
const (
	ProtocolAuto       = "auto"
	ProtocolKitty      = "kitty"
	ProtocolITerm2     = "iterm2"
	ProtocolSixel      = "sixel"
	ProtocolHalfblocks = "halfblocks"
	ProtocolDisabled   = "disabled"
)

// Catalog sort modes.
const (
	SortBump    = "bump"
	SortReplies = "replies"
	SortImages  = "images"
	SortNewest  = "newest"
)

// Protocols lists the valid image_protocol values in cycle order.
var Protocols = []string{
	ProtocolAuto, ProtocolKitty, ProtocolITerm2, ProtocolSixel, ProtocolHalfblocks, ProtocolDisabled,
}

// Sorts lists the valid default_sort values in cycle order.
var Sorts = []string{SortBump, SortReplies, SortImages, SortNewest}

// Inline thumbnail row limits for [media] inline_thumb_rows.
const (
	MinInlineThumbRows     = 4
	MaxInlineThumbRows     = 12
	DefaultInlineThumbRows = 6
)

// DefaultImageBaseURL is the 4chan media CDN used when [media] image_base_url
// is empty or invalid.
const DefaultImageBaseURL = "https://i.4cdn.org"

// MediaConfig holds the [media] section of config.toml.
type MediaConfig struct {
	// PreferThumbnail fetches the fast 4chan thumbnail (s.jpg) first when the
	// image viewer opens in live mode; "t" switches to full resolution.
	PreferThumbnail bool `toml:"prefer_thumbnail"`
	// InlineThumbnails renders small thumbnails for visible image posts
	// directly inside the thread view (toggle with I in a thread).
	InlineThumbnails bool `toml:"inline_thumbnails"`
	// InlineThumbRows is the height of the reserved inline thumbnail box in
	// terminal cells, clamped to 4..12.
	InlineThumbRows int `toml:"inline_thumb_rows"`
	// ImageBaseURL is the base URL for 4chan media (thumbnails and full-size
	// files). Empty or invalid values fall back to DefaultImageBaseURL; point
	// it at a local proxy/mirror when i.4cdn.org is unreachable.
	ImageBaseURL string `toml:"image_base_url"`
}

// Config is the persisted user configuration. Fields added after Sprint 1
// (filter_replies, [media].prefer_thumbnail) keep sensible defaults when an
// older config.toml omits them.
type Config struct {
	Theme          string      `toml:"theme"`
	ImageProtocol  string      `toml:"image_protocol"`
	ShowNSFW       bool        `toml:"show_nsfw"`
	RevealSpoilers bool        `toml:"reveal_spoilers"`
	ExternalPlayer string      `toml:"external_player"`
	DefaultSort    string      `toml:"default_sort"`
	FilterReplies  bool        `toml:"filter_replies"`
	Media          MediaConfig `toml:"media"`
}

// Default returns the safe default configuration: NSFW boards hidden,
// spoilers masked, automatic image protocol detection, thumbnails first and
// local filters limited to catalogs.
func Default() Config {
	return Config{
		Theme:          theme.DefaultThemeName,
		ImageProtocol:  ProtocolAuto,
		ShowNSFW:       false,
		RevealSpoilers: false,
		ExternalPlayer: "",
		DefaultSort:    SortBump,
		FilterReplies:  false,
		Media: MediaConfig{
			PreferThumbnail:  true,
			InlineThumbnails: true,
			InlineThumbRows:  DefaultInlineThumbRows,
			ImageBaseURL:     DefaultImageBaseURL,
		},
	}
}

// ValidProtocol reports whether s is a known image protocol setting.
func ValidProtocol(s string) bool {
	for _, p := range Protocols {
		if p == s {
			return true
		}
	}
	return false
}

// ValidSort reports whether s is a known catalog sort mode.
func ValidSort(s string) bool {
	for _, m := range Sorts {
		if m == s {
			return true
		}
	}
	return false
}

// Normalize trims and repairs invalid values in place.
func (c *Config) Normalize() {
	c.Theme = strings.TrimSpace(c.Theme)
	if !theme.Exists(c.Theme) {
		c.Theme = theme.DefaultThemeName
	}
	c.ImageProtocol = strings.ToLower(strings.TrimSpace(c.ImageProtocol))
	if !ValidProtocol(c.ImageProtocol) {
		c.ImageProtocol = ProtocolAuto
	}
	c.DefaultSort = strings.ToLower(strings.TrimSpace(c.DefaultSort))
	if !ValidSort(c.DefaultSort) {
		c.DefaultSort = SortBump
	}
	c.ExternalPlayer = strings.TrimSpace(c.ExternalPlayer)
	if c.Media.InlineThumbRows == 0 {
		c.Media.InlineThumbRows = DefaultInlineThumbRows
	}
	if c.Media.InlineThumbRows < MinInlineThumbRows {
		c.Media.InlineThumbRows = MinInlineThumbRows
	}
	if c.Media.InlineThumbRows > MaxInlineThumbRows {
		c.Media.InlineThumbRows = MaxInlineThumbRows
	}
	c.Media.ImageBaseURL = normalizeImageBaseURL(c.Media.ImageBaseURL)
}

// normalizeImageBaseURL trims whitespace/trailing slashes and requires a plain
// http(s) base URL; anything else falls back to the public 4chan CDN.
func normalizeImageBaseURL(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return DefaultImageBaseURL
	}
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.RawQuery != "" || u.Fragment != "" {
		return DefaultImageBaseURL
	}
	return strings.TrimRight(s, "/")
}

// Dir returns the OS-appropriate chantty config directory
// (<UserConfigDir>/chantty).
func Dir() (string, error) {
	base, err := os.UserConfigDir()
	if err != nil {
		return "", fmt.Errorf("resolve user config dir: %w", err)
	}
	return filepath.Join(base, "chantty"), nil
}

// DefaultPath returns the default config.toml location.
func DefaultPath() (string, error) {
	dir, err := Dir()
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, "config.toml"), nil
}

// LibraryPath returns the library.toml location that sits next to the given
// config file.
func LibraryPath(configPath string) string {
	return filepath.Join(filepath.Dir(configPath), "library.toml")
}

// Load reads and decodes the TOML file at path. A missing file is not an
// error: defaults are returned. Keys absent from the file keep their default
// values; invalid values are normalised.
func Load(path string) (Config, error) {
	cfg := Default()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read config %s: %w", path, err)
	}
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return Default(), fmt.Errorf("parse config %s: %w", path, err)
	}
	cfg.Normalize()
	return cfg, nil
}

// Save normalises cfg, creates parent directories and atomically writes the
// TOML file at path.
func Save(path string, cfg Config) error {
	cfg.Normalize()
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(cfg); err != nil {
		return fmt.Errorf("encode config: %w", err)
	}
	return atomicfile.Write(path, buf.Bytes())
}
