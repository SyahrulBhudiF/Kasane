package sync

import (
	"errors"
	"testing"
)

func TestRulesEmpty(t *testing.T) {
	m, err := CompileRules(Rules{})
	if err != nil {
		t.Fatal(err)
	}
	if !m.Match("anything.txt", false) {
		t.Error("empty rules must include files")
	}
	if !m.IncludeDir("any/dir") {
		t.Error("empty rules must include directories")
	}
	if m.Excluded("anything.txt") {
		t.Error("empty rules must not exclude")
	}
}

func TestRulesValidate(t *testing.T) {
	invalid := []string{"", "/absolute", "../parent", "docs/../secret", "!", "[", "docs//../x"}
	for _, pattern := range invalid {
		if err := (Rules{Exclude: []string{pattern}}).Validate(); !errors.Is(err, ErrInvalidRules) {
			t.Errorf("pattern %q: error = %v, want ErrInvalidRules", pattern, err)
		}
	}
	valid := []string{"docs", "docs/", "**/*.tmp", "photos/2026/*.jpg", "日本語/*.txt"}
	for _, pattern := range valid {
		if err := (Rules{Include: []string{pattern}}).Validate(); err != nil {
			t.Errorf("pattern %q: unexpected error %v", pattern, err)
		}
	}
}

func TestMatcherMatch(t *testing.T) {
	m, err := CompileRules(Rules{
		Include: []string{"docs", "**/*.md"},
		Exclude: []string{"docs/private/**", "**/*.tmp"},
	})
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		rel  string
		want bool
	}{
		{"docs", true},
		{"docs/readme.txt", true},
		{"docs/private/secret.txt", false},
		{"other/guide.md", true},
		{"other/guide.txt", false},
		{"docs/a.tmp", false},
		{"a.tmp", false},
	}
	for _, tc := range cases {
		if got := m.Match(tc.rel, false); got != tc.want {
			t.Errorf("Match(%q) = %v, want %v", tc.rel, got, tc.want)
		}
	}
	if m.IncludeDir("other") != true {
		t.Error("a directory that may contain a ** include must be scanned")
	}
}

func TestMatcherIncludeDirContainer(t *testing.T) {
	m, err := CompileRules(Rules{Include: []string{"docs/readme.txt"}})
	if err != nil {
		t.Fatal(err)
	}
	if m.Match("docs", true) {
		t.Error("docs itself is not included")
	}
	if !m.IncludeDir("docs") {
		t.Error("docs is a container for an included file")
	}
	if m.IncludeDir("other") {
		t.Error("other cannot contain the included file")
	}
	if m.IncludeDir("docs/sub") {
		t.Error("docs/sub cannot contain docs/readme.txt")
	}
	if !m.Match("docs/readme.txt", false) {
		t.Error("the included file must match")
	}
}

func TestMatcherLiteralExclude(t *testing.T) {
	m, err := CompileRules(Rules{Exclude: []string{
		LiteralExclude("Photos [raw]"),
		LiteralExclude("notes/today?.txt"),
	}})
	if err != nil {
		t.Fatal(err)
	}
	for _, rel := range []string{"Photos [raw]", "Photos [raw]/shot.jpg", "notes/today?.txt"} {
		if !m.Excluded(rel) {
			t.Errorf("literal exclude did not cover %q", rel)
		}
	}
	for _, rel := range []string{"Photos r", "Photos [raw] 2/shot.jpg", "notes/today1.txt"} {
		if m.Excluded(rel) {
			t.Errorf("literal exclude covered unrelated %q", rel)
		}
	}
	if !m.Match("other.txt", false) {
		t.Error("literal exclude must not remove unrelated files")
	}
}

func TestMatcherExcludeWins(t *testing.T) {
	m, err := CompileRules(Rules{
		Include: []string{"docs"},
		Exclude: []string{"docs/private"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if m.Match("docs/private/a.txt", false) {
		t.Error("exclude must win over include")
	}
	if !m.Match("docs/public/a.txt", false) {
		t.Error("non-excluded docs content must match")
	}
}

func TestNormalizeRel(t *testing.T) {
	valid := map[string]string{
		"a":         "a",
		"a/b":       "a/b",
		"a//b":      "a/b",
		"a/":        "a",
		"日本語.txt":   "日本語.txt",
		"dir/a.txt": "dir/a.txt",
	}
	for in, want := range valid {
		got, err := NormalizeRel(in)
		if err != nil {
			t.Errorf("NormalizeRel(%q): %v", in, err)
			continue
		}
		if got != want {
			t.Errorf("NormalizeRel(%q) = %q, want %q", in, got, want)
		}
	}
	invalid := []string{"", ".", "/a", "../a", "a/../b", "a\x00b"}
	for _, in := range invalid {
		if _, err := NormalizeRel(in); !errors.Is(err, ErrInvalidPath) {
			t.Errorf("NormalizeRel(%q): error = %v, want ErrInvalidPath", in, err)
		}
	}
}
