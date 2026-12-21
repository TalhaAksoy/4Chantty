// Package version holds the single source of truth for chantty's version
// string. It is used by the CLI (--version) and by the API client's
// User-Agent header.
//
// Version, Commit and Date are plain variables so release builds can stamp
// them without code changes:
//
//	go build -trimpath \
//	  -ldflags "-s -w -X chantty/internal/version.Version=0.1.0 \
//	            -X chantty/internal/version.Commit=$(git rev-parse --short HEAD) \
//	            -X chantty/internal/version.Date=$(date -u +%Y-%m-%dT%H:%M:%SZ)" \
//	  -o chantty ./cmd/chantty
//
// Untagged development builds keep the source defaults ("0.1.0", no commit or
// date), so `chantty --version` prints simply "chantty 0.1.0".
package version

import "strings"

// Name is the application (and released binary) name.
const Name = "chantty"

// Version is the semantic version. Override with -ldflags -X at build time.
var Version = "0.1.0"

// Commit is the short VCS revision, if stamped at build time.
var Commit = ""

// Date is the UTC build timestamp (RFC 3339), if stamped at build time.
var Date = ""

// String returns the user-facing version line. Optional commit/date metadata
// is appended in parentheses when present.
func String() string {
	out := Name + " " + Version
	var extra []string
	if c := strings.TrimSpace(Commit); c != "" {
		extra = append(extra, "commit "+c)
	}
	if d := strings.TrimSpace(Date); d != "" {
		extra = append(extra, "built "+d)
	}
	if len(extra) > 0 {
		out += " (" + strings.Join(extra, ", ") + ")"
	}
	return out
}

// UserAgent returns the descriptive User-Agent required by the 4chan API.
func UserAgent() string {
	return Name + "/" + Version
}
