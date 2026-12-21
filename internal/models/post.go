package models

import (
	"fmt"
	"strings"
)

// Post is a single post as returned by the 4chan JSON API, plus the parsed
// comment representation that is never serialized back to JSON. The API's
// integer flags (1/0) are exposed as bools in this domain model.
type Post struct {
	No            int    `json:"no"`
	Now           string `json:"now"`
	Name          string `json:"name"`
	Com           string `json:"com"`
	Filename      string `json:"filename"`
	Ext           string `json:"ext"`
	W             int    `json:"w"`
	H             int    `json:"h"`
	TN_W          int    `json:"tn_w"`
	TN_H          int    `json:"tn_h"`
	Tim           int64  `json:"tim"`
	Time          int64  `json:"time"`
	MD5           string `json:"md5"`
	Fsize         int64  `json:"fsize"`
	Resto         int    `json:"resto"`
	Capcode       string `json:"capcode"`
	SemanticURL   string `json:"semantic_url"`
	Sub           string `json:"sub"`
	Country       string `json:"country"`
	CountryName   string `json:"country_name"`
	Trip          string `json:"trip"`
	ID            string `json:"id"`
	BoardFlag     string `json:"board_flag"`
	FlagName      string `json:"flag_name"`
	Tag           string `json:"tag"`
	Archived      bool   `json:"archived"`
	ArchivedOn    int64  `json:"archived_on"`
	Closed        bool   `json:"closed"`
	Sticky        bool   `json:"sticky"`
	Replies       int    `json:"replies"`
	Images        int    `json:"images"`
	OmittedPosts  int    `json:"omitted_posts"`
	OmittedImages int    `json:"omitted_images"`
	UniqueIPs     int    `json:"unique_ips"`
	Since4Pass    int    `json:"since4pass"`
	BumpLimit     bool   `json:"bumplimit"`
	ImageLimit    bool   `json:"imagelimit"`
	FileDeleted   bool   `json:"filedeleted"`
	Spoiler       bool   `json:"spoiler"`
	CustomSpoiler int    `json:"custom_spoiler"`
	MImg          bool   `json:"m_img"`

	// Parsed is the structured comment built from Com by internal/parser.
	Parsed Comment `json:"-"`
	// DemoImage names an embedded image used by the offline demo provider.
	// It is absent from real 4chan responses.
	DemoImage string `json:"demo_image,omitempty"`
}

// HasImage reports whether the post carries a file attachment.
func (p Post) HasImage() bool { return p.Tim != 0 && p.Ext != "" }

// IsVideo reports whether the attachment is a video (webm/mp4).
func (p Post) IsVideo() bool { return p.Ext == ".webm" || p.Ext == ".mp4" }

// FileName returns the original filename with its extension.
func (p Post) FileName() string {
	if !p.HasImage() {
		return ""
	}
	name := p.Filename
	if name == "" {
		name = "file"
	}
	return name + p.Ext
}

// Dimensions returns "1920x1080" or "" when unknown.
func (p Post) Dimensions() string {
	if p.W > 0 && p.H > 0 {
		return fmt.Sprintf("%dx%d", p.W, p.H)
	}
	return ""
}

// FileSize returns a compact human readable size such as "1.4 MB".
func (p Post) FileSize() string {
	if p.Fsize <= 0 {
		return ""
	}
	const unit = 1024
	if p.Fsize < unit {
		return fmt.Sprintf("%d B", p.Fsize)
	}
	div, exp := int64(unit), 0
	for n := p.Fsize / unit; n >= unit; n /= unit {
		div *= unit
		exp++
	}
	return fmt.Sprintf("%.1f %cB", float64(p.Fsize)/float64(div), "KMGTPE"[exp])
}

// DisplayName returns the poster's name, or "Anonymous" when absent.
func (p Post) DisplayName() string {
	if strings.TrimSpace(p.Name) == "" {
		return "Anonymous"
	}
	return p.Name
}

// TimestampLabel returns the API-provided "now" string, falling back to the
// raw unix time when it is missing.
func (p Post) TimestampLabel() string {
	if p.Now != "" {
		return p.Now
	}
	return fmt.Sprintf("t=%d", p.Time)
}

// Snippet returns a single-line, whitespace-collapsed excerpt of at most max
// runes. Spoilers are masked unless reveal is true.
func (p Post) Snippet(max int, reveal bool) string {
	text := strings.Join(strings.Fields(p.Parsed.Text(reveal)), " ")
	if max <= 0 {
		return text
	}
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	if max == 1 {
		return "…"
	}
	return strings.TrimRight(string(runes[:max-1]), " ") + "…"
}
