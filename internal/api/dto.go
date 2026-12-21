package api

import (
	"bytes"
	"fmt"

	"chantty/internal/models"
)

// intBool is the 4chan API's wire representation of a boolean flag: the
// integer 1 (true), 0 or an omitted field (false), or null for absent values.
// The public 4chan API never emits JSON booleans for these flags, so anything
// else is rejected instead of being silently misread.
type intBool bool

// UnmarshalJSON implements json.Unmarshaler.
func (b *intBool) UnmarshalJSON(data []byte) error {
	d := bytes.TrimSpace(data)
	if bytes.Equal(d, []byte("null")) {
		*b = false
		return nil
	}
	switch string(d) {
	case "1":
		*b = true
		return nil
	case "0":
		*b = false
		return nil
	default:
		return fmt.Errorf("4chan flag must be integer 0 or 1, got %s", d)
	}
}

// MarshalJSON implements json.Marshaler so cached/serialized copies also use
// the real wire types.
func (b intBool) MarshalJSON() ([]byte, error) {
	if b {
		return []byte("1"), nil
	}
	return []byte("0"), nil
}

// boardDTO mirrors one entry of https://a.4cdn.org/boards.json exactly as the
// API documents it (see github.com/4chan/4chan-API pages/Boards.md).
type boardDTO struct {
	Board           string            `json:"board"`
	Title           string            `json:"title"`
	WSBoard         intBool           `json:"ws_board"`
	PerPage         int               `json:"per_page"`
	Pages           int               `json:"pages"`
	MaxFileSize     int64             `json:"max_filesize"`
	MaxWebmFilesize int64             `json:"max_webm_filesize"`
	MaxCommentChars int               `json:"max_comment_chars"`
	MaxWebmDuration int               `json:"max_webm_duration"`
	BumpLimit       int               `json:"bump_limit"`
	ImageLimit      int               `json:"image_limit"`
	Cooldowns       models.Cooldowns  `json:"cooldowns"`
	MetaDescription string            `json:"meta_description"`
	Spoilers        intBool           `json:"spoilers"`
	CustomSpoilers  int               `json:"custom_spoilers"`
	IsArchived      intBool           `json:"is_archived"`
	BoardFlags      map[string]string `json:"board_flags"`
	CountryFlags    intBool           `json:"country_flags"`
	UserIDs         intBool           `json:"user_ids"`
	Oekaki          intBool           `json:"oekaki"`
	SjisTags        intBool           `json:"sjis_tags"`
	CodeTags        intBool           `json:"code_tags"`
	MathTags        intBool           `json:"math_tags"`
	TextOnly        intBool           `json:"text_only"`
	ForcedAnon      intBool           `json:"forced_anon"`
	WebmAudio       intBool           `json:"webm_audio"`
	RequireSubject  intBool           `json:"require_subject"`
	MinImageWidth   int               `json:"min_image_width"`
	MinImageHeight  int               `json:"min_image_height"`
}

func (d boardDTO) toModel() models.Board {
	ws := 0
	if d.WSBoard {
		ws = 1
	}
	return models.Board{
		Board:           d.Board,
		Title:           d.Title,
		WSBoard:         ws,
		PerPage:         d.PerPage,
		Pages:           d.Pages,
		MaxFileSize:     d.MaxFileSize,
		MaxWebmFilesize: d.MaxWebmFilesize,
		MaxCommentChars: d.MaxCommentChars,
		MaxWebmDuration: d.MaxWebmDuration,
		BumpLimit:       d.BumpLimit,
		ImageLimit:      d.ImageLimit,
		Cooldowns:       d.Cooldowns,
		MetaDescription: d.MetaDescription,
		Spoilers:        bool(d.Spoilers),
		CustomSpoilers:  d.CustomSpoilers,
		IsArchived:      bool(d.IsArchived),
		BoardFlags:      d.BoardFlags,
		CountryFlags:    bool(d.CountryFlags),
		UserIDs:         bool(d.UserIDs),
		Oekaki:          bool(d.Oekaki),
		SjisTags:        bool(d.SjisTags),
		CodeTags:        bool(d.CodeTags),
		MathTags:        bool(d.MathTags),
		TextOnly:        bool(d.TextOnly),
		ForcedAnon:      bool(d.ForcedAnon),
		WebmAudio:       bool(d.WebmAudio),
		RequireSubject:  bool(d.RequireSubject),
		MinImageWidth:   d.MinImageWidth,
		MinImageHeight:  d.MinImageHeight,
	}
}

// postDTO mirrors a post object from catalog.json or thread/<no>.json. Every
// boolean flag is an intBool, and every timestamp/size is int64 so large
// values (tim is Unix milliseconds) never overflow on 32-bit builds.
type postDTO struct {
	No            int     `json:"no"`
	Now           string  `json:"now"`
	Name          string  `json:"name"`
	Com           string  `json:"com"`
	Filename      string  `json:"filename"`
	Ext           string  `json:"ext"`
	W             int     `json:"w"`
	H             int     `json:"h"`
	TN_W          int     `json:"tn_w"`
	TN_H          int     `json:"tn_h"`
	Tim           int64   `json:"tim"`
	Time          int64   `json:"time"`
	MD5           string  `json:"md5"`
	Fsize         int64   `json:"fsize"`
	Resto         int     `json:"resto"`
	Capcode       string  `json:"capcode"`
	SemanticURL   string  `json:"semantic_url"`
	Sub           string  `json:"sub"`
	Country       string  `json:"country"`
	CountryName   string  `json:"country_name"`
	Trip          string  `json:"trip"`
	ID            string  `json:"id"`
	BoardFlag     string  `json:"board_flag"`
	FlagName      string  `json:"flag_name"`
	Tag           string  `json:"tag"`
	Archived      intBool `json:"archived"`
	ArchivedOn    int64   `json:"archived_on"`
	Closed        intBool `json:"closed"`
	Sticky        intBool `json:"sticky"`
	Replies       int     `json:"replies"`
	Images        int     `json:"images"`
	OmittedPosts  int     `json:"omitted_posts"`
	OmittedImages int     `json:"omitted_images"`
	UniqueIPs     int     `json:"unique_ips"`
	Since4Pass    int     `json:"since4pass"`
	BumpLimit     intBool `json:"bumplimit"`
	ImageLimit    intBool `json:"imagelimit"`
	FileDeleted   intBool `json:"filedeleted"`
	Spoiler       intBool `json:"spoiler"`
	CustomSpoiler int     `json:"custom_spoiler"`
	MImg          intBool `json:"m_img"`

	// Demo-only field used by chantty's offline fixtures; never present in
	// real 4chan responses.
	DemoImage string `json:"demo_image,omitempty"`
}

func (d postDTO) toModel() models.Post {
	return models.Post{
		No:            d.No,
		Now:           d.Now,
		Name:          d.Name,
		Com:           d.Com,
		Filename:      d.Filename,
		Ext:           d.Ext,
		W:             d.W,
		H:             d.H,
		TN_W:          d.TN_W,
		TN_H:          d.TN_H,
		Tim:           d.Tim,
		Time:          d.Time,
		MD5:           d.MD5,
		Fsize:         d.Fsize,
		Resto:         d.Resto,
		Capcode:       d.Capcode,
		SemanticURL:   d.SemanticURL,
		Sub:           d.Sub,
		Country:       d.Country,
		CountryName:   d.CountryName,
		Trip:          d.Trip,
		ID:            d.ID,
		BoardFlag:     d.BoardFlag,
		FlagName:      d.FlagName,
		Tag:           d.Tag,
		Archived:      bool(d.Archived),
		ArchivedOn:    d.ArchivedOn,
		Closed:        bool(d.Closed),
		Sticky:        bool(d.Sticky),
		Replies:       d.Replies,
		Images:        d.Images,
		OmittedPosts:  d.OmittedPosts,
		OmittedImages: d.OmittedImages,
		UniqueIPs:     d.UniqueIPs,
		Since4Pass:    d.Since4Pass,
		BumpLimit:     bool(d.BumpLimit),
		ImageLimit:    bool(d.ImageLimit),
		FileDeleted:   bool(d.FileDeleted),
		Spoiler:       bool(d.Spoiler),
		CustomSpoiler: d.CustomSpoiler,
		MImg:          bool(d.MImg),
		DemoImage:     d.DemoImage,
	}
}

func postsFromDTO(in []postDTO) []models.Post {
	out := make([]models.Post, len(in))
	for i, p := range in {
		out[i] = p.toModel()
	}
	return out
}

// catalogThreadDTO is one catalog entry: an inlined OP plus last_replies and
// last_modified.
type catalogThreadDTO struct {
	postDTO
	LastReplies  []postDTO `json:"last_replies,omitempty"`
	LastModified int64     `json:"last_modified,omitempty"`
}

func (d catalogThreadDTO) toModel() models.CatalogThread {
	return models.CatalogThread{
		Post:         d.postDTO.toModel(),
		LastReplies:  postsFromDTO(d.LastReplies),
		LastModified: d.LastModified,
	}
}
