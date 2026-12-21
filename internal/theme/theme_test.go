package theme

import "testing"

func TestBuiltinThemes(t *testing.T) {
	want := []string{"dark", "light", "latte", "frappe", "macchiato", "mocha", "high-contrast", "mono"}
	got := Names()
	if len(got) != len(want) {
		t.Fatalf("Names() = %v, want %v", got, want)
	}
	seen := map[string]bool{}
	for i, name := range want {
		if got[i] != name {
			t.Errorf("Names()[%d] = %q, want %q", i, got[i], name)
		}
		th := Get(name)
		if th.Name != name {
			t.Errorf("Get(%q).Name = %q", name, th.Name)
		}
		if seen[th.Name] {
			t.Errorf("duplicate theme %q", th.Name)
		}
		seen[th.Name] = true
		if !th.Mono {
			for field, v := range map[string]string{
				"BG": th.BG, "Panel": th.Panel, "Surface": th.Surface, "FG": th.FG,
				"Muted": th.Muted, "Accent": th.Accent, "Quote": th.Quote,
				"Red": th.Red, "Yellow": th.Yellow, "Border": th.Border,
				"SelectBG": th.SelectBG, "SelectFG": th.SelectFG, "Spoiler": th.Spoiler,
			} {
				if len(v) != 7 || v[0] != '#' {
					t.Errorf("theme %s field %s = %q, want #rrggbb", name, field, v)
				}
			}
		}
	}
}

func TestFallbackAndCycling(t *testing.T) {
	if th := Get("does-not-exist"); th.Name != DefaultThemeName {
		t.Fatalf("Get(unknown) = %q, want default", th.Name)
	}
	if Exists("nope") || !Exists("mocha") {
		t.Fatal("Exists misbehaves")
	}
	if Next("dark") != "light" || Prev("dark") != "mono" {
		t.Fatalf("cycle mismatch: next=%q prev=%q", Next("dark"), Prev("dark"))
	}
	if Next("mono") != "dark" || Prev("light") != "dark" {
		t.Fatal("cycle wrap mismatch")
	}
	if Next("unknown") != DefaultThemeName {
		t.Fatal("Next(unknown) should return default")
	}
	if Index("mocha") != 5 || Index("nope") != -1 {
		t.Fatal("Index misbehaves")
	}
	if len(All()) != len(Names()) {
		t.Fatal("All and Names disagree")
	}
}
