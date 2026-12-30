package config

import (
	"path"
	"strings"
	"testing"
)

func TestSelects(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		pattern, path string
		want          bool
	}{
		{"*.md", "a.md", true}, {"*.md", "d/a.md", false}, {"**/*.md", "a.md", true}, {"**/*.md", "d/e/a.md", true},
		{"templates/**", "templates/a/b.md", true}, {"templates/**", "d/templates/a.md", false},
		{"**/drafts/**", "drafts/a.md", true}, {"**/drafts/**", "d/drafts/e/a.md", true}, {"**/drafts/**", "d/drafts.md", false},
		{"a/**/b", "a/b", true}, {"a/**/b", "a/x/y/b", true}, {"a/**/b", "a/x/b/c", false},
		{"**/a/**/b", "a/a/x/b", true}, {"**", "d/a.md", true}, {"d", "d/a.md", false},
		{"?.md", "ł.md", true}, {"?.md", "ab.md", false}, {"[a-c].md", "b.md", true}, {"[^a-c].md", "b.md", false},
		{"\u017c/**", "z\u0307/a.md", true}, {"z\u0307/**", "\u017c/a.md", true}, {"[\u017c]", "z\u0307", true},
		{"Drafts/**", "drafts/a.md", false}, {"d/*", "d/a/b.md", false},
	} {
		if err := checkPattern(tc.pattern); err != nil {
			t.Errorf("checkPattern(%q) = %v", tc.pattern, err)
		}
		if got := (Source{Include: []string{tc.pattern}}).Selects(tc.path); got != tc.want {
			t.Errorf("include %q selects %q: %t, want %t", tc.pattern, tc.path, got, tc.want)
		}
		if got := (Source{Exclude: []string{tc.pattern}}).Selects(tc.path); got == tc.want {
			t.Errorf("exclude %q selects %q: %t, want %t", tc.pattern, tc.path, got, !tc.want)
		}
	}
	both := Source{Include: []string{"a/**", "b/**"}, Exclude: []string{"**/x.md", "b/**"}}
	for file, want := range map[string]bool{"a/y.md": true, "a/x.md": false, "b/y.md": false, "c/y.md": false} {
		if got := both.Selects(file); got != want {
			t.Errorf("Selects(%q) = %t, want %t", file, got, want)
		}
	}
}

// A search that tries every split for every ** would not end.
func TestSelectsWithManyStars(t *testing.T) {
	t.Parallel()
	s := Source{Include: []string{strings.Repeat("**/a/", 40) + "b"}}
	if s.Selects(strings.Repeat("a/", 400) + "c") {
		t.Error("the pattern selects a path that does not end with b")
	}
}

// reference is the plain meaning of a pattern, in exponential time.
func reference(pattern, parts []string) bool {
	if len(pattern) == 0 {
		return len(parts) == 0
	}
	if pattern[0] == "**" {
		return reference(pattern[1:], parts) || len(parts) > 0 && reference(pattern, parts[1:])
	}
	if len(parts) == 0 {
		return false
	}
	ok, err := path.Match(pattern[0], parts[0])
	return ok && err == nil && reference(pattern[1:], parts[1:])
}

func FuzzMatch(f *testing.F) {
	f.Add("**/drafts/**", "a/drafts/b.md")
	f.Add("a/**/b/**/c", "a/b/x/b/c")
	f.Add("**/*.md", "a.md")
	f.Add("**/a/?/[b-c]*", "a/a/a/x/bd")
	f.Fuzz(func(t *testing.T, pattern, file string) {
		p, s := strings.Split(pattern, "/"), strings.Split(file, "/")
		if len(p) > 8 || len(s) > 8 || checkPattern(pattern) != nil {
			return
		}
		if got, want := match(p, s), reference(p, s); got != want {
			t.Errorf("match(%q, %q) = %t, want %t", pattern, file, got, want)
		}
	})
}
