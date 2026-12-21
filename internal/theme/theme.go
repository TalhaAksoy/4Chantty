// Package theme defines chantty's eight built-in color themes. A theme is a
// flat palette of hex colors (empty strings for the monochrome theme, which
// relies on the terminal's own colors plus bold/underline/reverse).
package theme

// Theme is a named color palette.
type Theme struct {
	Name  string
	Light bool // true when the background is light (affects contrast choices)
	Mono  bool // true when no colors should be emitted at all

	BG      string // main background
	Panel   string // header / footer / bars
	Surface string // overlays and modal boxes
	FG      string // default text
	Muted   string // secondary text

	Accent  string // primary highlight
	Accent2 string // secondary highlight
	Green   string // success / NSFW-safe accents
	Quote   string // greentext
	Red     string // errors, NSFW badges
	Yellow  string // warnings, bookmarks, new-post badges
	Blue    string
	Magenta string
	Cyan    string

	Border      string
	BorderFocus string
	SelectBG    string
	SelectFG    string
	Link        string
	Bookmark    string
	Spoiler     string
}

var themes = []Theme{
	{
		Name:        "dark",
		BG:          "#0e1116",
		Panel:       "#161b22",
		Surface:     "#131820",
		FG:          "#e6edf3",
		Muted:       "#8b949e",
		Accent:      "#58a6ff",
		Accent2:     "#bc8cff",
		Green:       "#3fb950",
		Quote:       "#8bbf5a",
		Red:         "#f85149",
		Yellow:      "#e3b341",
		Blue:        "#79c0ff",
		Magenta:     "#d2a8ff",
		Cyan:        "#56d4dd",
		Border:      "#30363d",
		BorderFocus: "#58a6ff",
		SelectBG:    "#1f3b57",
		SelectFG:    "#ffffff",
		Link:        "#79c0ff",
		Bookmark:    "#e3b341",
		Spoiler:     "#3d4852",
	},
	{
		Name:        "light",
		Light:       true,
		BG:          "#fbfbfa",
		Panel:       "#eef1f4",
		Surface:     "#ffffff",
		FG:          "#1f2328",
		Muted:       "#656d76",
		Accent:      "#0969da",
		Accent2:     "#8250df",
		Green:       "#1a7f37",
		Quote:       "#3d7a1c",
		Red:         "#cf222e",
		Yellow:      "#9a6700",
		Blue:        "#0969da",
		Magenta:     "#8250df",
		Cyan:        "#1b7c83",
		Border:      "#d0d7de",
		BorderFocus: "#0969da",
		SelectBG:    "#d7e7fb",
		SelectFG:    "#0a2540",
		Link:        "#0969da",
		Bookmark:    "#9a6700",
		Spoiler:     "#b3bac2",
	},
	{
		Name:        "latte",
		Light:       true,
		BG:          "#eff1f5",
		Panel:       "#e6e9ef",
		Surface:     "#dce0e8",
		FG:          "#4c4f69",
		Muted:       "#6c6f85",
		Accent:      "#1e66f5",
		Accent2:     "#8839ef",
		Green:       "#40a02b",
		Quote:       "#40a02b",
		Red:         "#d20f39",
		Yellow:      "#df8e1d",
		Blue:        "#1e66f5",
		Magenta:     "#ea76cb",
		Cyan:        "#179299",
		Border:      "#bcc0cc",
		BorderFocus: "#1e66f5",
		SelectBG:    "#ccd0da",
		SelectFG:    "#1e1e2e",
		Link:        "#1e66f5",
		Bookmark:    "#df8e1d",
		Spoiler:     "#9ca0b0",
	},
	{
		Name:        "frappe",
		BG:          "#303446",
		Panel:       "#292c3c",
		Surface:     "#232634",
		FG:          "#c6d0f5",
		Muted:       "#949cbb",
		Accent:      "#8caaee",
		Accent2:     "#ca9ee6",
		Green:       "#a6d189",
		Quote:       "#a6d189",
		Red:         "#e78284",
		Yellow:      "#e5c890",
		Blue:        "#8caaee",
		Magenta:     "#f4b8e4",
		Cyan:        "#81c8be",
		Border:      "#51576d",
		BorderFocus: "#8caaee",
		SelectBG:    "#454a66",
		SelectFG:    "#ffffff",
		Link:        "#8caaee",
		Bookmark:    "#e5c890",
		Spoiler:     "#626880",
	},
	{
		Name:        "macchiato",
		BG:          "#24273a",
		Panel:       "#1e2030",
		Surface:     "#181926",
		FG:          "#cad3f5",
		Muted:       "#939ab7",
		Accent:      "#8aadf4",
		Accent2:     "#c6a0f6",
		Green:       "#a6da95",
		Quote:       "#a6da95",
		Red:         "#ed8796",
		Yellow:      "#eed49f",
		Blue:        "#8aadf4",
		Magenta:     "#f5bde6",
		Cyan:        "#8bd5ca",
		Border:      "#494d64",
		BorderFocus: "#8aadf4",
		SelectBG:    "#3d4263",
		SelectFG:    "#ffffff",
		Link:        "#8aadf4",
		Bookmark:    "#eed49f",
		Spoiler:     "#5b6078",
	},
	{
		Name:        "mocha",
		BG:          "#1e1e2e",
		Panel:       "#181825",
		Surface:     "#11111b",
		FG:          "#cdd6f4",
		Muted:       "#9399b2",
		Accent:      "#89b4fa",
		Accent2:     "#cba6f7",
		Green:       "#a6e3a1",
		Quote:       "#a6e3a1",
		Red:         "#f38ba8",
		Yellow:      "#f9e2af",
		Blue:        "#89b4fa",
		Magenta:     "#f5c2e7",
		Cyan:        "#94e2d5",
		Border:      "#45475a",
		BorderFocus: "#89b4fa",
		SelectBG:    "#3b3e5e",
		SelectFG:    "#ffffff",
		Link:        "#89b4fa",
		Bookmark:    "#f9e2af",
		Spoiler:     "#585b70",
	},
	{
		Name:        "high-contrast",
		BG:          "#000000",
		Panel:       "#0b0b0b",
		Surface:     "#000000",
		FG:          "#ffffff",
		Muted:       "#c8c8c8",
		Accent:      "#ffff00",
		Accent2:     "#00ffff",
		Green:       "#00ff00",
		Quote:       "#00ff00",
		Red:         "#ff5555",
		Yellow:      "#ffff00",
		Blue:        "#66b3ff",
		Magenta:     "#ff66ff",
		Cyan:        "#00ffff",
		Border:      "#ffffff",
		BorderFocus: "#ffff00",
		SelectBG:    "#2e2e00",
		SelectFG:    "#ffffff",
		Link:        "#66ccff",
		Bookmark:    "#ffff00",
		Spoiler:     "#a8a8a8",
	},
	{
		Name: "mono",
		Mono: true,
	},
}

// DefaultThemeName is used when no theme is configured.
const DefaultThemeName = "dark"

// All returns a copy of every built-in theme in display order.
func All() []Theme {
	out := make([]Theme, len(themes))
	copy(out, themes)
	return out
}

// Names returns the built-in theme names in display order.
func Names() []string {
	out := make([]string, len(themes))
	for i, t := range themes {
		out[i] = t.Name
	}
	return out
}

// Exists reports whether name is a built-in theme.
func Exists(name string) bool {
	for _, t := range themes {
		if t.Name == name {
			return true
		}
	}
	return false
}

// Get returns the named theme, falling back to the default theme.
func Get(name string) Theme {
	for _, t := range themes {
		if t.Name == name {
			return t
		}
	}
	return themes[0]
}

// Next returns the name of the theme after name, wrapping around. Unknown
// names yield the default theme name.
func Next(name string) string {
	for i, t := range themes {
		if t.Name == name {
			return themes[(i+1)%len(themes)].Name
		}
	}
	return DefaultThemeName
}

// Prev returns the name of the theme before name, wrapping around.
func Prev(name string) string {
	for i, t := range themes {
		if t.Name == name {
			return themes[(i-1+len(themes))%len(themes)].Name
		}
	}
	return DefaultThemeName
}

// Index returns the position of name in Names(), or -1.
func Index(name string) int {
	for i, t := range themes {
		if t.Name == name {
			return i
		}
	}
	return -1
}
