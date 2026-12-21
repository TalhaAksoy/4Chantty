package api

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"chantty/internal/atomicfile"
	"chantty/internal/models"
)

// BoardsCacheTTL is how long a cached boards.json is considered fresh.
const BoardsCacheTTL = 24 * time.Hour

// CachedBoardsProvider is implemented by providers that can hand the TUI a
// pre-loaded board list synchronously (from an in-memory copy of a disk
// cache) so --board <slug> can be validated without waiting a full rate-limit
// interval for /boards.json to arrive.
type CachedBoardsProvider interface {
	CachedBoards() ([]models.Board, bool)
}

// DefaultBoardsCachePath returns <os.UserCacheDir()>/chantty/boards.json, or
// "" when the OS cache directory cannot be resolved.
func DefaultBoardsCachePath() string {
	base, err := os.UserCacheDir()
	if err != nil {
		return ""
	}
	return filepath.Join(base, "chantty", "boards.json")
}

// boardCacheFile is the on-disk envelope. Boards are stored in the real wire
// DTO shape (integer flags), so loading goes through the same strict decoder
// as live responses.
type boardCacheFile struct {
	FetchedAt int64      `json:"fetched_at"`
	Boards    []boardDTO `json:"boards"`
}

// BoardCache persists the board list on disk with a TTL.
type BoardCache struct {
	Path string
	TTL  time.Duration
	Now  func() time.Time
}

func (c *BoardCache) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}

// Store atomically writes boards with the current timestamp. The parent
// directory is created when missing.
func (c *BoardCache) Store(boards []models.Board, fetchedAt time.Time) error {
	if c == nil || c.Path == "" {
		return errors.New("boards cache: no path configured")
	}
	wire := make([]boardDTO, len(boards))
	for i, b := range boards {
		wire[i] = boardToDTO(b)
	}
	data, err := json.Marshal(boardCacheFile{FetchedAt: fetchedAt.Unix(), Boards: wire})
	if err != nil {
		return fmt.Errorf("boards cache: encode: %w", err)
	}
	if err := atomicfile.Write(c.Path, data); err != nil {
		return fmt.Errorf("boards cache: write: %w", err)
	}
	return nil
}

// Load reads and strictly decodes the cache file. It returns the boards and
// their fetch time. ok is false for a missing, unreadable, corrupt or
// future-dated cache; callers decide whether the age is within TTL.
func (c *BoardCache) Load() (boards []models.Board, fetchedAt time.Time, ok bool) {
	if c == nil || c.Path == "" {
		return nil, time.Time{}, false
	}
	data, err := os.ReadFile(c.Path)
	if err != nil {
		return nil, time.Time{}, false
	}
	var file boardCacheFile
	if err := json.Unmarshal(data, &file); err != nil || file.FetchedAt <= 0 || len(file.Boards) == 0 {
		return nil, time.Time{}, false
	}
	fetchedAt = time.Unix(file.FetchedAt, 0)
	if fetchedAt.After(c.now().Add(time.Minute)) {
		// A clock jump or hand-edited future timestamp: do not trust it.
		return nil, time.Time{}, false
	}
	boards = make([]models.Board, len(file.Boards))
	for i, b := range file.Boards {
		boards[i] = b.toModel()
	}
	return boards, fetchedAt, true
}

// boardToDTO maps the domain Board back to the 4chan wire DTO (integer flags).
func boardToDTO(b models.Board) boardDTO {
	return boardDTO{
		Board:           b.Board,
		Title:           b.Title,
		WSBoard:         intBool(b.WSBoard != 0),
		PerPage:         b.PerPage,
		Pages:           b.Pages,
		MaxFileSize:     b.MaxFileSize,
		MaxWebmFilesize: b.MaxWebmFilesize,
		MaxCommentChars: b.MaxCommentChars,
		MaxWebmDuration: b.MaxWebmDuration,
		BumpLimit:       b.BumpLimit,
		ImageLimit:      b.ImageLimit,
		Cooldowns:       b.Cooldowns,
		MetaDescription: b.MetaDescription,
		Spoilers:        intBool(b.Spoilers),
		CustomSpoilers:  b.CustomSpoilers,
		IsArchived:      intBool(b.IsArchived),
		BoardFlags:      b.BoardFlags,
		CountryFlags:    intBool(b.CountryFlags),
		UserIDs:         intBool(b.UserIDs),
		Oekaki:          intBool(b.Oekaki),
		SjisTags:        intBool(b.SjisTags),
		CodeTags:        intBool(b.CodeTags),
		MathTags:        intBool(b.MathTags),
		TextOnly:        intBool(b.TextOnly),
		ForcedAnon:      intBool(b.ForcedAnon),
		WebmAudio:       intBool(b.WebmAudio),
		RequireSubject:  intBool(b.RequireSubject),
		MinImageWidth:   b.MinImageWidth,
		MinImageHeight:  b.MinImageHeight,
	}
}
