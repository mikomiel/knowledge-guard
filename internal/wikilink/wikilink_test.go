package wikilink_test

import (
	"errors"
	"path"
	"slices"
	"strings"
	"testing"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/wikilink"
)

func TestParse(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]wikilink.Link{
		"![[ Rota |the rota]]":  {Name: "Rota"},
		"[[Ło\u0301dz\u0301]]":  {Name: "Łódź"},
		"[[Rota#Week#Night]]":   {Name: "Rota", Headings: []string{"Week", "Night"}},
		"[[Rota#^b-1\\|text]]":  {Name: "Rota", Block: "^b-1"},
		"[[#Night shift]]":      {Headings: []string{"Night shift"}},
		"[[#^b1]]":              {Block: "^b1"},
		"[[Rota# not ^ block]]": {Name: "Rota", Headings: []string{"not ^ block"}},
	} {
		got, ok := wikilink.Parse(text)
		if !ok || got.Name != want.Name || got.Block != want.Block || !slices.Equal(got.Headings, want.Headings) {
			t.Errorf("%q: %+v, %t, want %+v", text, got, ok, want)
		}
	}
	for _, text := range []string{"[[]]", "[[#]]", "[[|text]]", "Rota", "[[Rota", "[[a]] [[b]]"} {
		if got, ok := wikilink.Parse(text); ok {
			t.Errorf("%q: %+v, want no link", text, got)
		}
	}
}

func TestFind(t *testing.T) {
	t.Parallel()
	paths := []string{"Łódź.md", "notes/Upper.MD", "a/Same.md", "b/Same.md", "rel/v1.2.md", "\u212Ailn.md", "Roster.md"}
	ids := map[string][]string{"roster": {"by-id.md"}, "night desk": {"by-id.md"}, "twin": {"one.md", "two.md"}}
	byFile := func(key string) ([]string, error) {
		var found []string
		for _, p := range paths {
			if slices.Contains(wikilink.Names(p), key) {
				found = append(found, p)
			}
		}
		return found, nil
	}
	byID := func(key string) ([]string, error) { return ids[key], nil }
	for text, want := range map[string]struct {
		path string
		err  error
	}{
		"[[łódź]]":             {path: "Łódź.md"},
		"[[Ło\u0301dz\u0301]]": {path: "Łódź.md"},
		"[[upper]]":            {path: "notes/Upper.MD"},
		"[[upper.md]]":         {path: "notes/Upper.MD"},
		"[[a/same]]":           {path: "a/Same.md"},
		"[[/b/Same.md]]":       {path: "b/Same.md"},
		"[[v1.2]]":             {path: "rel/v1.2.md"},
		"[[kiln]]":             {path: "\u212Ailn.md"},
		"[[Roster]]":           {path: "Roster.md"}, // The name of a file comes before an id.
		"[[Night  Desk]]":      {path: "by-id.md"},
		"[[Same]]":             {err: wikilink.ErrAmbiguous},
		"[[Twin]]":             {err: wikilink.ErrAmbiguous},
		"[[v1]]":               {err: wikilink.ErrNotFound},
		"[[/Same]]":            {err: wikilink.ErrNotFound},
	} {
		l, ok := wikilink.Parse(text)
		if !ok {
			t.Fatalf("%q: no link", text)
		}
		if got, err := wikilink.Find(l, byFile, byID); got != want.path || err != want.err {
			t.Errorf("%q: %q, %v, want %q, %v", text, got, err, want.path, want.err)
		}
	}
	broken := errors.New("broken")
	fails := func(string) ([]string, error) { return nil, broken }
	if _, err := wikilink.Find(wikilink.Link{Name: "none"}, byFile, fails); err != broken {
		t.Errorf("error %v, want %v", err, broken)
	}
	if _, err := wikilink.Find(wikilink.Link{Name: "none"}, fails, byID); err != broken {
		t.Errorf("error %v, want %v", err, broken)
	}
}

// The keys must give the answer of a comparison of the name with each path.
func TestNamesAndFile(t *testing.T) {
	t.Parallel()
	compare := func(name, file string) bool {
		hasFolder := strings.Contains(name, "/")
		name, file = strings.TrimPrefix(name, "/"), norm.NFC.String(file)
		if !hasFolder {
			file = path.Base(file)
		}
		stem := file
		if ending := path.Ext(file); strings.EqualFold(ending, ".md") {
			stem = strings.TrimSuffix(file, ending)
		}
		return strings.EqualFold(name, file) || strings.EqualFold(name, stem)
	}
	paths := []string{
		"a", "a.md", "a.MD", "a.txt", "a.md.md", "b/a.md", "c/b/a.md", ".md", "b/.md", "v1.2", "v1.2.md",
		"\u212A.md", "ſ/σ.md", "ς.md", "İ.md", "ǅ.md", "ß.md", "Ło\u0301dz\u0301.md", "b/Łódź.md", "\xff.md",
	}
	names := append([]string{
		"", "/", "A", "/A.MD", "b/a", "B/A.md", "/c/b/a", "c/a", "b", "b/", ".md", "v1", "V1.2", "k", "K.md",
		"S/Σ", "σ", "i", "ǆ", "ẞ", "ss", "łódź", "b/łódź.md", "\ufffd",
	}, paths...)
	for _, name := range names {
		l := wikilink.Link{Name: norm.NFC.String(name)}
		for _, file := range paths {
			if got, want := slices.Contains(wikilink.Names(file), l.File()), compare(l.Name, file); got != want {
				t.Errorf("name %q, path %q: match %t, want %t", name, file, got, want)
			}
		}
	}
}

func TestSection(t *testing.T) {
	t.Parallel()
	sections := []wikilink.Section{
		{Blocks: wikilink.Blocks("First ^top\r\nnot^this\n2^9 x\n")},
		{Hierarchy: []string{"C"}},
		{Hierarchy: []string{"C++"}},
		{Hierarchy: []string{"C++", "Night: shift"}, Blocks: wikilink.Blocks("## Night: shift\r^b-1 \t\r")},
	}
	for text, want := range map[string]int{
		"[[#C]]": 1, "[[#c++]]": 2, "[[#Night shift]]": 3, "[[#C++#Night shift]]": 3, "[[#C#Night shift]]": 3,
		"[[#^top]]": 0, "[[#^b-1]]": 3, "[[#^this]]": -1, "[[#^9]]": -1, "[[#^b]]": -1,
		"[[#None]]": -1, "[[#🚀]]": -1, "[[#Night shift#C]]": -1,
	} {
		l, ok := wikilink.Parse(text)
		if got := l.Section(sections); !ok || got != want {
			t.Errorf("%q: section %d, want %d", text, got, want)
		}
	}
}
