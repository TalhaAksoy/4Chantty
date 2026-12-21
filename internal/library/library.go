// Package library manages chantty's local, read-only-friendly persistence:
// favorite boards, bookmarked threads, per-thread read state (last read post
// ID) and local word/subject filters. It is stored as library.toml next to
// config.toml.
package library

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/BurntSushi/toml"

	"chantty/internal/atomicfile"
)

// Bookmark identifies a bookmarked thread and caches a little display data.
type Bookmark struct {
	Board    string `toml:"board"`
	ThreadNo int    `toml:"thread_no"`
	Subject  string `toml:"subject,omitempty"`
	AddedAt  int64  `toml:"added_at,omitempty"`
}

// Key returns the stable "board/no" identifier used by Key().
func (b Bookmark) Key() string { return Key(b.Board, b.ThreadNo) }

// Library is the in-memory representation of library.toml.
type Library struct {
	FavoriteBoards []string       `toml:"favorite_boards"`
	Bookmarks      []Bookmark     `toml:"bookmarks"`
	ReadState      map[string]int `toml:"read_state"`
	WordFilters    []string       `toml:"word_filters"`
	SubjectFilters []string       `toml:"subject_filters"`
}

// Key builds the canonical "<board>/<no>" identifier.
func Key(board string, no int) string {
	return strings.ToLower(strings.TrimSpace(board)) + "/" + fmt.Sprintf("%d", no)
}

// New returns an empty, initialized library.
func New() *Library {
	return &Library{
		FavoriteBoards: []string{},
		Bookmarks:      []Bookmark{},
		ReadState:      map[string]int{},
		WordFilters:    []string{},
		SubjectFilters: []string{},
	}
}

// Normalize cleans and deduplicates every list in place. It never drops a
// bookmark or read-state entry.
func (l *Library) Normalize() {
	if l.ReadState == nil {
		l.ReadState = map[string]int{}
	}
	l.FavoriteBoards = cleanList(l.FavoriteBoards, true)
	l.WordFilters = cleanList(l.WordFilters, true)
	l.SubjectFilters = cleanList(l.SubjectFilters, true)

	seenBookmarks := make(map[string]bool, len(l.Bookmarks))
	bookmarks := make([]Bookmark, 0, len(l.Bookmarks))
	for _, b := range l.Bookmarks {
		b.Board = strings.ToLower(strings.TrimSpace(b.Board))
		b.Subject = strings.TrimSpace(b.Subject)
		if b.Board == "" || b.ThreadNo <= 0 || seenBookmarks[b.Key()] {
			continue
		}
		seenBookmarks[b.Key()] = true
		bookmarks = append(bookmarks, b)
	}
	l.Bookmarks = bookmarks

	for k, v := range l.ReadState {
		norm := strings.ToLower(strings.TrimSpace(k))
		if v <= 0 || norm == "" {
			delete(l.ReadState, k)
			continue
		}
		if norm != k {
			delete(l.ReadState, k)
			if v > l.ReadState[norm] {
				l.ReadState[norm] = v
			}
		}
	}
}

func cleanList(in []string, lower bool) []string {
	out := make([]string, 0, len(in))
	seen := make(map[string]bool, len(in))
	for _, s := range in {
		s = strings.TrimSpace(s)
		if lower {
			s = strings.ToLower(s)
		}
		if s == "" || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
	}
	return out
}

// Load reads library.toml from path. A missing file yields an empty library.
func Load(path string) (*Library, error) {
	lib := New()
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return lib, nil
	}
	if err != nil {
		return New(), fmt.Errorf("read library %s: %w", path, err)
	}
	if _, err := toml.Decode(string(data), lib); err != nil {
		return New(), fmt.Errorf("parse library %s: %w", path, err)
	}
	lib.Normalize()
	return lib, nil
}

// Save writes the library atomically as TOML.
func Save(path string, lib *Library) error {
	if lib == nil {
		lib = New()
	}
	lib.Normalize()
	var buf bytes.Buffer
	if err := toml.NewEncoder(&buf).Encode(lib); err != nil {
		return fmt.Errorf("encode library: %w", err)
	}
	return atomicfile.Write(path, buf.Bytes())
}

// Clone returns a deep copy of the library. The TUI uses it to snapshot
// state for asynchronous saves while continuing to mutate the original.
func (l *Library) Clone() *Library {
	if l == nil {
		return New()
	}
	c := &Library{
		FavoriteBoards: append([]string{}, l.FavoriteBoards...),
		Bookmarks:      append([]Bookmark{}, l.Bookmarks...),
		ReadState:      make(map[string]int, len(l.ReadState)),
		WordFilters:    append([]string{}, l.WordFilters...),
		SubjectFilters: append([]string{}, l.SubjectFilters...),
	}
	for k, v := range l.ReadState {
		c.ReadState[k] = v
	}
	return c
}

// ---- Favorite boards -------------------------------------------------------

// IsFavorite reports whether board is pinned to the top of the board picker.
func (l *Library) IsFavorite(board string) bool {
	board = strings.ToLower(board)
	for _, b := range l.FavoriteBoards {
		if b == board {
			return true
		}
	}
	return false
}

// ToggleFavorite flips the favorite state of board and returns the new state.
func (l *Library) ToggleFavorite(board string) bool {
	board = strings.ToLower(strings.TrimSpace(board))
	if board == "" {
		return false
	}
	if l.IsFavorite(board) {
		out := l.FavoriteBoards[:0]
		for _, b := range l.FavoriteBoards {
			if b != board {
				out = append(out, b)
			}
		}
		l.FavoriteBoards = out
		return false
	}
	l.FavoriteBoards = append(l.FavoriteBoards, board)
	return true
}

// ---- Bookmarks -------------------------------------------------------------

// IsBookmarked reports whether the thread is bookmarked.
func (l *Library) IsBookmarked(board string, no int) bool {
	key := Key(board, no)
	for _, b := range l.Bookmarks {
		if b.Key() == key {
			return true
		}
	}
	return false
}

// Bookmark returns the bookmark entry for a thread, if any.
func (l *Library) Bookmark(board string, no int) (Bookmark, bool) {
	key := Key(board, no)
	for _, b := range l.Bookmarks {
		if b.Key() == key {
			return b, true
		}
	}
	return Bookmark{}, false
}

// ToggleBookmark adds or removes a bookmark and returns the new state. New
// bookmarks are inserted at the front so the overlay shows recent ones first.
func (l *Library) ToggleBookmark(board string, no int, subject string) bool {
	board = strings.ToLower(strings.TrimSpace(board))
	if board == "" || no <= 0 {
		return false
	}
	if l.IsBookmarked(board, no) {
		l.RemoveBookmark(board, no)
		return false
	}
	b := Bookmark{
		Board:    board,
		ThreadNo: no,
		Subject:  strings.TrimSpace(subject),
		AddedAt:  time.Now().Unix(),
	}
	l.Bookmarks = append([]Bookmark{b}, l.Bookmarks...)
	return true
}

// RemoveBookmark deletes a bookmark. It reports whether one was removed.
func (l *Library) RemoveBookmark(board string, no int) bool {
	key := Key(board, no)
	for i, b := range l.Bookmarks {
		if b.Key() == key {
			l.Bookmarks = append(l.Bookmarks[:i], l.Bookmarks[i+1:]...)
			return true
		}
	}
	return false
}

// ---- Read state ------------------------------------------------------------

// LastRead returns the last read post number for a thread (0 if never read).
func (l *Library) LastRead(board string, no int) int {
	if l.ReadState == nil {
		return 0
	}
	return l.ReadState[Key(board, no)]
}

// SetLastRead advances the read cursor for a thread. It never moves backward
// and reports whether the stored value changed.
func (l *Library) SetLastRead(board string, no, postNo int) bool {
	if postNo <= 0 {
		return false
	}
	if l.ReadState == nil {
		l.ReadState = map[string]int{}
	}
	key := Key(board, no)
	if postNo <= l.ReadState[key] {
		return false
	}
	l.ReadState[key] = postNo
	return true
}

// IsRead reports whether the user has read a thread up to latestNo. Threads
// that were never opened are not considered read.
func (l *Library) IsRead(board string, no, latestNo int) bool {
	last := l.LastRead(board, no)
	return last > 0 && last >= latestNo
}

// HasUnread reports whether a previously opened thread has newer posts.
func (l *Library) HasUnread(board string, no, latestNo int) bool {
	last := l.LastRead(board, no)
	return last > 0 && last < latestNo
}

// ---- Local filters ---------------------------------------------------------

// AddWordFilter adds a case-insensitive word filter. It returns false when the
// word is empty or already present.
func (l *Library) AddWordFilter(word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" || contains(l.WordFilters, word) {
		return false
	}
	l.WordFilters = append(l.WordFilters, word)
	return true
}

// AddSubjectFilter adds a case-insensitive subject filter.
func (l *Library) AddSubjectFilter(word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	if word == "" || contains(l.SubjectFilters, word) {
		return false
	}
	l.SubjectFilters = append(l.SubjectFilters, word)
	return true
}

// RemoveWordFilter deletes one word filter (case-insensitive). It reports
// whether a filter was removed.
func (l *Library) RemoveWordFilter(word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	for i, f := range l.WordFilters {
		if f == word {
			l.WordFilters = append(l.WordFilters[:i], l.WordFilters[i+1:]...)
			return true
		}
	}
	return false
}

// RemoveSubjectFilter deletes one subject filter (case-insensitive). It
// reports whether a filter was removed.
func (l *Library) RemoveSubjectFilter(word string) bool {
	word = strings.ToLower(strings.TrimSpace(word))
	for i, f := range l.SubjectFilters {
		if f == word {
			l.SubjectFilters = append(l.SubjectFilters[:i], l.SubjectFilters[i+1:]...)
			return true
		}
	}
	return false
}

// ClearFilters removes every local word and subject filter.
func (l *Library) ClearFilters() {
	l.WordFilters = []string{}
	l.SubjectFilters = []string{}
}

// FilterReason reports the first filter that hides a thread, if any. Subject
// filters are matched against the subject only; word filters are matched
// against both subject and body text (case-insensitively).
func (l *Library) FilterReason(subject, text string) (string, bool) {
	subj := strings.ToLower(subject)
	body := strings.ToLower(text)
	for _, f := range l.SubjectFilters {
		if strings.Contains(subj, f) {
			return f, true
		}
	}
	all := subj + "\n" + body
	for _, f := range l.WordFilters {
		if strings.Contains(all, f) {
			return f, true
		}
	}
	return "", false
}

func contains(list []string, s string) bool {
	for _, v := range list {
		if v == s {
			return true
		}
	}
	return false
}
