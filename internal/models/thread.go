package models

// CatalogThread is a thread entry from /<board>/catalog.json. The opening
// post fields are inlined via embedding, exactly as the 4chan API returns
// them.
type CatalogThread struct {
	Post
	LastReplies  []Post `json:"last_replies,omitempty"`
	LastModified int64  `json:"last_modified,omitempty"`
}

// LatestReplyNo returns the highest known post number in the thread. It is
// used together with library read-state to mark threads as read/unread.
func (c CatalogThread) LatestReplyNo() int {
	latest := c.No
	for _, r := range c.LastReplies {
		if r.No > latest {
			latest = r.No
		}
	}
	return latest
}

// BumpTime returns the most recent activity time known for the thread.
func (c CatalogThread) BumpTime() int64 {
	if c.LastModified > 0 {
		return c.LastModified
	}
	if n := len(c.LastReplies); n > 0 {
		return c.LastReplies[n-1].Time
	}
	return c.Time
}

// CatalogPage is one page of catalog results. The API returns an array of
// these; chantty flattens them into a single slice.
type CatalogPage struct {
	Page    int             `json:"page"`
	Threads []CatalogThread `json:"threads"`
}

// Thread is a full thread as returned by /<board>/thread/<no>.json.
type Thread struct {
	Board string `json:"-"`
	No    int    `json:"-"`
	Posts []Post `json:"posts"`
}

// OP returns a pointer to the opening post, or nil for an empty thread.
func (t *Thread) OP() *Post {
	if len(t.Posts) == 0 {
		return nil
	}
	return &t.Posts[0]
}

// Subject returns the OP subject, or "No subject".
func (t *Thread) Subject() string {
	if op := t.OP(); op != nil && op.Sub != "" {
		return op.Sub
	}
	return "No subject"
}

// LastPostNo returns the highest post number in the thread.
func (t *Thread) LastPostNo() int {
	last := t.No
	for _, p := range t.Posts {
		if p.No > last {
			last = p.No
		}
	}
	return last
}

// Sticky reports whether the OP is marked sticky.
func (t *Thread) Sticky() bool {
	return t.OP() != nil && t.OP().Sticky
}

// Closed reports whether the OP is marked closed.
func (t *Thread) Closed() bool {
	return t.OP() != nil && t.OP().Closed
}

// Archived reports whether the OP is marked archived.
func (t *Thread) Archived() bool {
	return t.OP() != nil && t.OP().Archived
}
