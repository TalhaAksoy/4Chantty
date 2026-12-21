package api

import (
	"encoding/json"
	"io/fs"
	"strings"
	"testing"
)

// ---- 4chan wire schema: integer flags (1/0/omitted), never JSON booleans ----

func TestDecodeBoardsNumericFlags(t *testing.T) {
	raw := []byte(`{"boards":[
		{"board":"g","title":"Technology","ws_board":1,"per_page":15,"pages":11,
		 "max_filesize":4194304,"max_webm_filesize":3145728,"max_comment_chars":10000,
		 "max_webm_duration":120,"bump_limit":310,"image_limit":150,
		 "cooldowns":{"threads":600,"replies":60,"images":60},
		 "meta_description":"Technology","spoilers":1,"custom_spoilers":7,"is_archived":1,
		 "country_flags":1,"user_ids":0,"oekaki":0,"sjis_tags":0,"code_tags":1,"math_tags":0,
		 "text_only":0,"forced_anon":1,"webm_audio":1,"require_subject":0,
		 "min_image_width":100,"min_image_height":100},
		{"board":"b","title":"Random","ws_board":0,"per_page":15,"pages":10}
	]}`)
	boards, err := decodeBoards(raw)
	if err != nil {
		t.Fatalf("decodeBoards: %v", err)
	}
	if len(boards) != 2 {
		t.Fatalf("boards = %d, want 2", len(boards))
	}
	g := boards[0]
	if g.WSBoard != 1 || g.NSFW() || !g.Spoilers || g.CustomSpoilers != 7 || !g.IsArchived ||
		!g.CountryFlags || g.UserIDs || g.Oekaki || g.SjisTags || !g.CodeTags || g.MathTags ||
		g.TextOnly || !g.ForcedAnon || !g.WebmAudio || g.RequireSubject || g.MinImageWidth != 100 || g.MinImageHeight != 100 {
		t.Fatalf("g board flags wrong: %+v", g)
	}
	b := boards[1]
	// Omitted flags default to false; ws_board 0 means NSFW.
	if b.WSBoard != 0 || !b.NSFW() || b.Spoilers || b.IsArchived || b.CountryFlags || b.UserIDs {
		t.Fatalf("b board flags wrong: %+v", b)
	}

	// A bare array is accepted too.
	bare, err := decodeBoards([]byte(`[{"board":"g","title":"Technology","ws_board":1}]`))
	if err != nil || len(bare) != 1 || bare[0].WSBoard != 1 {
		t.Fatalf("bare array decode = %+v, %v", bare, err)
	}
}

func TestDecodeRejectsJSONBooleansAndInvalidFlags(t *testing.T) {
	cases := []struct {
		name string
		data string
		want string
	}{
		{"bool ws_board", `{"boards":[{"board":"g","ws_board":true}]}`, "flag must be integer 0 or 1"},
		{"string ws_board", `{"boards":[{"board":"g","ws_board":"1"}]}`, "flag must be integer 0 or 1"},
		{"int 2 ws_board", `{"boards":[{"board":"g","ws_board":2}]}`, "flag must be integer 0 or 1"},
		{"bool spoilers", `{"boards":[{"board":"g","ws_board":1,"spoilers":true}]}`, "flag must be integer 0 or 1"},
		{"negative is_archived", `{"boards":[{"board":"g","ws_board":1,"is_archived":-1}]}`, "flag must be integer 0 or 1"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := decodeBoards([]byte(tc.data))
			if err == nil {
				t.Fatalf("expected decode error for %s", tc.data)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want substring %q", err, tc.want)
			}
		})
	}
	// null is accepted as false.
	boards, err := decodeBoards([]byte(`{"boards":[{"board":"g","ws_board":1,"spoilers":null}]}`))
	if err != nil || boards[0].Spoilers {
		t.Fatalf("null flag: %+v, %v", boards, err)
	}
}

func TestDecodeCatalogNumericFlagsAndLargeIntegers(t *testing.T) {
	raw := []byte(`[{"page":1,"threads":[
		{"no":54100001,"now":"12/21/26(Mon)08:12:00","name":"Anonymous","com":"OP",
		 "time":1797840720,"resto":0,"sticky":1,"closed":1,"archived":1,
		 "bumplimit":1,"imagelimit":1,"replies":7,"images":1,
		 "tim":1797840720123,"fsize":9876543210,"w":640,"h":360,"tn_w":250,"tn_h":140,
		 "filename":"pic","ext":".png","md5":"abc","sub":"Subject","semantic_url":"subject",
		 "last_modified":1797846438,
		 "last_replies":[{"no":54100201,"now":"12/21/26(Mon)08:19:41","name":"Anon","com":"reply","time":1797841181,"resto":54100001,"spoiler":1,"filedeleted":1,"m_img":1}]},
		{"no":54100002,"now":"12/21/26(Mon)08:12:00","name":"Anonymous","com":"minimal","time":1797840720,"resto":0}
	]}]`)
	threads, err := decodeCatalog(raw)
	if err != nil {
		t.Fatalf("decodeCatalog: %v", err)
	}
	if len(threads) != 2 {
		t.Fatalf("threads = %d, want 2", len(threads))
	}
	th := threads[0]
	if !th.Sticky || !th.Closed || !th.Archived || !th.BumpLimit || !th.ImageLimit {
		t.Fatalf("numeric catalog flags not decoded: %+v", th.Post)
	}
	if th.Tim != 1797840720123 || th.Time != 1797840720 || th.Fsize != 9876543210 || th.LastModified != 1797846438 {
		t.Fatalf("int64 fields wrong: tim=%d time=%d fsize=%d last_modified=%d", th.Tim, th.Time, th.Fsize, th.LastModified)
	}
	if len(th.LastReplies) != 1 || !th.LastReplies[0].Spoiler || !th.LastReplies[0].FileDeleted || !th.LastReplies[0].MImg {
		t.Fatalf("last_replies flags not decoded: %+v", th.LastReplies)
	}
	// Omitted flags are false.
	minimal := threads[1]
	if minimal.Sticky || minimal.Closed || minimal.Archived || minimal.BumpLimit || minimal.ImageLimit || minimal.Spoiler || minimal.FileDeleted || minimal.MImg {
		t.Fatalf("omitted flags should be false: %+v", minimal.Post)
	}

	// JSON booleans are not valid 4chan wire types.
	bad := []byte(`[{"page":1,"threads":[{"no":1,"sticky":true}]}]`)
	if _, err := decodeCatalog(bad); err == nil || !strings.Contains(err.Error(), "flag must be integer 0 or 1") {
		t.Fatalf("boolean sticky error = %v", err)
	}
	bad = []byte(`[{"page":1,"threads":[{"no":1,"spoiler":true}]}]`)
	if _, err := decodeCatalog(bad); err == nil {
		t.Fatal("boolean spoiler accepted")
	}
}

func TestDecodeThreadNumericFlagsAndOmissions(t *testing.T) {
	raw := []byte(`{"posts":[
		{"no":100,"now":"now","name":"Anonymous","com":"OP","time":1797840720,"resto":0,
		 "sticky":1,"closed":1,"archived":1,"bumplimit":1,"imagelimit":1,
		 "replies":2,"images":1,"unique_ips":2,"semantic_url":"op",
		 "filename":"f","ext":".jpg","tim":1797840720000,"fsize":4294967296,"w":10,"h":10,"filedeleted":1,"spoiler":1,"m_img":1,"archived_on":1797899999},
		{"no":101,"now":"now","name":"Anonymous","com":"reply","time":1797840721,"resto":100}
	]}`)
	th, err := decodeThread("g", 100, raw)
	if err != nil {
		t.Fatalf("decodeThread: %v", err)
	}
	op := th.Posts[0]
	if !op.Sticky || !op.Closed || !op.Archived || !op.BumpLimit || !op.ImageLimit || !op.FileDeleted || !op.Spoiler || !op.MImg {
		t.Fatalf("thread flags wrong: %+v", op)
	}
	if op.Tim != 1797840720000 || op.Fsize != 4294967296 || op.ArchivedOn != 1797899999 {
		t.Fatalf("int64 fields wrong: %+v", op)
	}
	reply := th.Posts[1]
	if reply.Sticky || reply.Closed || reply.Archived || reply.Spoiler || reply.FileDeleted || reply.MImg || reply.BumpLimit || reply.ImageLimit {
		t.Fatalf("omitted reply flags should be false: %+v", reply)
	}
	if _, err := decodeThread("g", 100, []byte(`{"posts":[{"no":1,"sticky":true}]}`)); err == nil {
		t.Fatal("boolean sticky in thread accepted")
	}
	if _, err := decodeThread("g", 100, []byte(`{"posts":[{"no":1,"closed":2}]}`)); err == nil {
		t.Fatal("closed=2 in thread accepted")
	}
}

func TestIntBoolJSON(t *testing.T) {
	for _, tc := range []struct {
		in   string
		want bool
		err  bool
	}{
		{"1", true, false}, {"0", false, false}, {"null", false, false},
		{"true", false, true}, {"false", false, true}, {"2", false, true}, {`"1"`, false, true},
	} {
		var v intBool
		err := json.Unmarshal([]byte(tc.in), &v)
		if (err != nil) != tc.err || (!tc.err && bool(v) != tc.want) {
			t.Errorf("Unmarshal(%s) = %v, %v; want %v, err=%v", tc.in, bool(v), err, tc.want, tc.err)
		}
	}
	if out, _ := json.Marshal(intBool(true)); string(out) != "1" {
		t.Errorf("Marshal(true) = %s, want 1", out)
	}
	if out, _ := json.Marshal(intBool(false)); string(out) != "0" {
		t.Errorf("Marshal(false) = %s, want 0", out)
	}
}

// TestFixturesUseWireTypes guards against the Sprint 1 mistake of writing
// JSON booleans into fixtures: every fixture must use 4chan's integer flags
// (or omit them), so unit tests exercise the same decoder as live data.
func TestFixturesUseWireTypes(t *testing.T) {
	count := 0
	err := fs.WalkDir(fixtureFS, "fixtures", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
			return err
		}
		count++
		data, err := fs.ReadFile(fixtureFS, path)
		if err != nil {
			return err
		}
		var generic any
		if err := json.Unmarshal(data, &generic); err != nil {
			t.Errorf("%s: invalid JSON: %v", path, err)
			return nil
		}
		var walk func(v any, where string)
		walk = func(v any, where string) {
			switch x := v.(type) {
			case bool:
				t.Errorf("%s: JSON boolean at %s (fixtures must use 4chan integer flags 0/1 or omit them)", path, where)
			case map[string]any:
				for k, child := range x {
					walk(child, where+"."+k)
				}
			case []any:
				for _, child := range x {
					walk(child, where+"[]")
				}
			}
		}
		walk(generic, "$")
		return nil
	})
	if err != nil {
		t.Fatalf("walk fixtures: %v", err)
	}
	if count < 15 {
		t.Fatalf("only %d fixture files inspected", count)
	}
}
