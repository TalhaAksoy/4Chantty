package models

// Cooldowns mirrors the per-board cooldown block in /boards.json. chantty is
// read-only and never posts, but the values are kept for completeness.
type Cooldowns struct {
	Threads int `json:"threads"`
	Replies int `json:"replies"`
	Images  int `json:"images"`
}

// Board is a single board entry from https://a.4cdn.org/boards.json.
// Integer flags (0/1 in the JSON API) are exposed as bools in the domain
// model; the API layer decodes the wire format through strict DTOs.
type Board struct {
	Board           string            `json:"board"`
	Title           string            `json:"title"`
	WSBoard         int               `json:"ws_board"`
	PerPage         int               `json:"per_page"`
	Pages           int               `json:"pages"`
	MaxFileSize     int64             `json:"max_filesize"`
	MaxWebmFilesize int64             `json:"max_webm_filesize"`
	MaxCommentChars int               `json:"max_comment_chars"`
	MaxWebmDuration int               `json:"max_webm_duration"`
	BumpLimit       int               `json:"bump_limit"`
	ImageLimit      int               `json:"image_limit"`
	Cooldowns       Cooldowns         `json:"cooldowns"`
	MetaDescription string            `json:"meta_description"`
	IsArchived      bool              `json:"is_archived"`
	Spoilers        bool              `json:"spoilers"`
	CustomSpoilers  int               `json:"custom_spoilers"`
	BoardFlags      map[string]string `json:"board_flags,omitempty"`
	CountryFlags    bool              `json:"country_flags"`
	UserIDs         bool              `json:"user_ids"`
	Oekaki          bool              `json:"oekaki"`
	SjisTags        bool              `json:"sjis_tags"`
	CodeTags        bool              `json:"code_tags"`
	MathTags        bool              `json:"math_tags"`
	TextOnly        bool              `json:"text_only"`
	ForcedAnon      bool              `json:"forced_anon"`
	WebmAudio       bool              `json:"webm_audio"`
	RequireSubject  bool              `json:"require_subject"`
	MinImageWidth   int               `json:"min_image_width"`
	MinImageHeight  int               `json:"min_image_height"`
}

// NSFW reports whether the board is flagged as not safe for work
// (ws_board == 0). Such boards are hidden in the board picker unless the
// user explicitly enables them in settings.
func (b Board) NSFW() bool { return b.WSBoard == 0 }

// Description returns the best available human readable description.
func (b Board) Description() string {
	if b.MetaDescription != "" {
		return b.MetaDescription
	}
	return b.Title
}

// DisplayName returns "/g/ — Technology" style labels.
func (b Board) DisplayName() string {
	return "/" + b.Board + "/ — " + b.Title
}
