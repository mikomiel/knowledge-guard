package config

import (
	"fmt"
	"regexp"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"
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
		{"*??.md", "\u65e5.md", false}, {"*??.md", "\u65e5\u672c.md", true}, {"*[^a].md", "a.md", false}, {"*[^a]?.md", "\u65e5.md", false},
		{"[a-cx].md", "x.md", true}, {"[^a-cx].md", "x.md", false}, {"a]", "a]", true}, {"a^b!-", "a^b!-", true},
		{"a*b*c", "axbxbc", true}, {"a*b*c", "axbxb", false},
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

// matchesRegexp is a second way to match one part.
func matchesRegexp(pattern, part string) bool {
	var expression strings.Builder
	class := false
	for at, r := range pattern {
		switch {
		case r == '[' && !class, r == ']' && class:
			class = !class
			expression.WriteRune(r)
		case class && (r == '-' || r == '^' && pattern[at-1] == '['):
			expression.WriteRune(r)
		case r == '*' && !class:
			expression.WriteString(".*")
		case r == '?' && !class:
			expression.WriteString(".")
		default:
			fmt.Fprintf(&expression, `\x{%x}`, r)
		}
	}
	return regexp.MustCompile(`(?s)^(?:` + expression.String() + `)$`).MatchString(part)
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
	return matchesRegexp(pattern[0], parts[0]) && reference(pattern[1:], parts[1:])
}

func FuzzMatch(f *testing.F) {
	f.Add("**/drafts/**", "a/drafts/b.md")
	f.Add("a/**/b/**/c", "a/b/x/b/c")
	f.Add("**/*.md", "a.md")
	f.Add("**/a/?/[b-c]*", "a/a/a/x/bd")
	f.Add("*??[^a-c]*", "\u65e5\u672c.md")
	f.Add("[z-e\u0301]", "x") // a range only in the composed form
	f.Fuzz(func(t *testing.T, pattern, file string) {
		// The program compares both in this form, see Selects.
		pattern, file = norm.NFC.String(pattern), norm.NFC.String(file)
		p, s := strings.Split(pattern, "/"), strings.Split(file, "/")
		if len(p) > 8 || len(s) > 8 || checkPattern(pattern) != nil {
			return
		}
		if got, want := match(p, s), reference(p, s); got != want {
			t.Errorf("match(%q, %q) = %t, want %t", pattern, file, got, want)
		}
	})
}
