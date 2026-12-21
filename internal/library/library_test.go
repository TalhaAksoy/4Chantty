package library

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestEmptyLibrary(t *testing.T) {
	lib := New()
	if len(lib.FavoriteBoards) != 0 || len(lib.Bookmarks) != 0 || len(lib.ReadState) != 0 {
		t.Fatalf("new library not empty: %+v", lib)
	}
	if lib.LastRead("g", 1) != 0 || lib.IsBookmarked("g", 1) || lib.IsFavorite("g") {
		t.Fatal("empty library reports state")
	}
	if lib.IsRead("g", 1, 1) || lib.HasUnread("g", 1, 1) {
		t.Fatal("never-opened thread must be neither read nor unread")
	}
}

func TestLoadMissingFile(t *testing.T) {
	lib, err := Load(filepath.Join(t.TempDir(), "nope", "library.toml"))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lib, New()) {
		t.Fatalf("got %+v, want empty", lib)
	}
}

func TestRoundTrip(t *testing.T) {
	path := filepath.Join(t.TempDir(), "sub", "library.toml")
	lib := New()
	lib.ToggleFavorite("g")
	lib.ToggleFavorite("sci")
	lib.ToggleBookmark("g", 54100002, "Which Linux distro should I install?")
	lib.SetLastRead("g", 54100002, 54100204)
	lib.AddWordFilter("Homework")
	lib.AddSubjectFilter("Sticky")

	if err := Save(path, lib); err != nil {
		t.Fatalf("Save: %v", err)
	}
	loaded, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if !reflect.DeepEqual(loaded, lib) {
		t.Fatalf("round trip mismatch:\n got %+v\nwant %+v", loaded, lib)
	}
	raw, _ := os.ReadFile(path)
	for _, key := range []string{"favorite_boards", "bookmarks", "read_state", "word_filters", "subject_filters"} {
		if !strings.Contains(string(raw), key) {
			t.Errorf("library.toml missing %q:\n%s", key, raw)
		}
	}
}

func TestNormalizeDeduplicates(t *testing.T) {
	lib := &Library{
		FavoriteBoards: []string{" G ", "g", "", "sci"},
		Bookmarks: []Bookmark{
			{Board: "G", ThreadNo: 5, Subject: " first "},
			{Board: "g", ThreadNo: 5},
			{Board: "", ThreadNo: 9},
			{Board: "g", ThreadNo: 0},
		},
		ReadState:      map[string]int{"g/1": 10, "G/1": 12, "g/2": 0},
		WordFilters:    []string{" Spoiler ", "spoiler", ""},
		SubjectFilters: []string{"Sticky", " sticky "},
	}
	lib.Normalize()

	if !reflect.DeepEqual(lib.FavoriteBoards, []string{"g", "sci"}) {
		t.Errorf("favorites = %v", lib.FavoriteBoards)
	}
	if len(lib.Bookmarks) != 1 || lib.Bookmarks[0].Board != "g" || lib.Bookmarks[0].Subject != "first" {
		t.Errorf("bookmarks = %+v", lib.Bookmarks)
	}
	if len(lib.ReadState) != 1 || lib.ReadState["g/1"] != 12 {
		t.Errorf("read state = %v", lib.ReadState)
	}
	if !reflect.DeepEqual(lib.WordFilters, []string{"spoiler"}) {
		t.Errorf("word filters = %v", lib.WordFilters)
	}
	if !reflect.DeepEqual(lib.SubjectFilters, []string{"sticky"}) {
		t.Errorf("subject filters = %v", lib.SubjectFilters)
	}
}

func TestNullMapsDecode(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.toml")
	if err := os.WriteFile(path, []byte("favorite_boards = [\"g\"]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	lib, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if lib.ReadState == nil || lib.Bookmarks == nil {
		t.Fatalf("nil collections after load: %+v", lib)
	}
	if lib.ToggleBookmark("g", 1, "x") != true {
		t.Fatal("toggle bookmark failed on loaded library")
	}
}

func TestFavorites(t *testing.T) {
	lib := New()
	if !lib.ToggleFavorite("g") || !lib.IsFavorite("g") {
		t.Fatal("add favorite failed")
	}
	if !lib.ToggleFavorite("sci") {
		t.Fatal("add second favorite failed")
	}
	if lib.ToggleFavorite("g") || lib.IsFavorite("g") {
		t.Fatal("remove favorite failed")
	}
	if !reflect.DeepEqual(lib.FavoriteBoards, []string{"sci"}) {
		t.Fatalf("favorites = %v", lib.FavoriteBoards)
	}
	if lib.ToggleFavorite("  ") {
		t.Fatal("blank board must not be favorited")
	}
}

func TestBookmarks(t *testing.T) {
	lib := New()
	if !lib.ToggleBookmark("G", 100, "First") {
		t.Fatal("add failed")
	}
	lib.ToggleBookmark("g", 200, "Second")
	if lib.Bookmarks[0].ThreadNo != 200 {
		t.Fatalf("newest bookmark should be first: %+v", lib.Bookmarks)
	}
	if b, ok := lib.Bookmark("g", 100); !ok || b.Subject != "First" || b.AddedAt <= 0 {
		t.Fatalf("bookmark lookup = %+v, %v", b, ok)
	}
	if !lib.IsBookmarked("g", 100) || lib.IsBookmarked("g", 999) {
		t.Fatal("IsBookmarked misbehaves")
	}
	if !lib.RemoveBookmark("g", 100) || lib.RemoveBookmark("g", 100) {
		t.Fatal("RemoveBookmark misbehaves")
	}
	if lib.ToggleBookmark("g", 200, "Second") || lib.IsBookmarked("g", 200) {
		t.Fatal("toggle off failed")
	}
	if lib.ToggleBookmark("", 1, "x") || lib.ToggleBookmark("g", 0, "x") {
		t.Fatal("invalid bookmarks accepted")
	}
}

func TestReadStateMonotonic(t *testing.T) {
	lib := New()
	if !lib.SetLastRead("g", 10, 100) {
		t.Fatal("first SetLastRead should change state")
	}
	if lib.SetLastRead("g", 10, 90) {
		t.Fatal("read state must never move backwards")
	}
	if lib.SetLastRead("g", 10, 100) {
		t.Fatal("same value should not report change")
	}
	if got := lib.LastRead("g", 10); got != 100 {
		t.Fatalf("LastRead = %d", got)
	}
	if lib.HasUnread("g", 10, 100) || lib.HasUnread("g", 10, 90) {
		t.Fatal("should not be unread")
	}
	if !lib.HasUnread("g", 10, 120) || !lib.IsRead("g", 10, 100) || lib.IsRead("g", 10, 120) {
		t.Fatal("read/unread classification wrong")
	}
	if lib.IsRead("g", 11, 1) || lib.HasUnread("g", 11, 1) {
		t.Fatal("unopened thread classification wrong")
	}
	if lib.SetLastRead("g", 10, 0) {
		t.Fatal("zero postNo must be ignored")
	}
}

func TestFilters(t *testing.T) {
	lib := New()
	if !lib.AddWordFilter("  Spoiler ") || lib.AddWordFilter("spoiler") || lib.AddWordFilter("  ") {
		t.Fatal("AddWordFilter dedupe failed")
	}
	if !lib.AddSubjectFilter("Sticky") || lib.AddSubjectFilter("sticky") {
		t.Fatal("AddSubjectFilter dedupe failed")
	}
	if reason, hidden := lib.FilterReason("Technology Sticky", "nothing"); !hidden || reason != "sticky" {
		t.Fatalf("subject filter = %q, %v", reason, hidden)
	}
	if reason, hidden := lib.FilterReason("Random thread", "this has a SPOILER inside"); !hidden || reason != "spoiler" {
		t.Fatalf("word filter = %q, %v", reason, hidden)
	}
	if _, hidden := lib.FilterReason("Random thread", "harmless words"); hidden {
		t.Fatal("unexpected filter match")
	}
	// A subject filter only looks at the subject, not the body.
	lib2 := New()
	lib2.AddSubjectFilter("spoiler")
	if _, hidden := lib2.FilterReason("Clean subject", "body mentions spoiler"); hidden {
		t.Fatal("subject filter matched body text")
	}
	lib.ClearFilters()
	if len(lib.WordFilters) != 0 || len(lib.SubjectFilters) != 0 {
		t.Fatal("ClearFilters failed")
	}
	if _, hidden := lib.FilterReason("Technology Sticky", "SPOILER"); hidden {
		t.Fatal("filters still active after clear")
	}
}

func TestSaveNilLibrary(t *testing.T) {
	path := filepath.Join(t.TempDir(), "library.toml")
	if err := Save(path, nil); err != nil {
		t.Fatalf("Save(nil): %v", err)
	}
	lib, err := Load(path)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(lib, New()) {
		t.Fatalf("got %+v", lib)
	}
}

func TestRemoveIndividualFilters(t *testing.T) {
	lib := New()
	lib.AddWordFilter("spoiler")
	lib.AddWordFilter("linux")
	lib.AddSubjectFilter("sticky")
	lib.AddSubjectFilter("homework")

	if lib.RemoveWordFilter("missing") || lib.RemoveWordFilter("") {
		t.Fatal("removing an absent/empty word filter should report false")
	}
	if !lib.RemoveWordFilter(" SPOILER ") {
		t.Fatal("RemoveWordFilter should be case-insensitive and trim")
	}
	if !reflect.DeepEqual(lib.WordFilters, []string{"linux"}) {
		t.Fatalf("word filters = %v", lib.WordFilters)
	}
	if lib.RemoveSubjectFilter("spoiler") {
		t.Fatal("subject removal must not touch word filters")
	}
	if !lib.RemoveSubjectFilter("sticky") {
		t.Fatal("RemoveSubjectFilter failed")
	}
	if !reflect.DeepEqual(lib.SubjectFilters, []string{"homework"}) {
		t.Fatalf("subject filters = %v", lib.SubjectFilters)
	}
	// Other subject filters survive removal.
	if _, hidden := lib.FilterReason("Homework thread", "body"); !hidden {
		t.Fatal("remaining subject filter no longer matches")
	}
}
