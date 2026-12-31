package wikilink_test

import (
	"errors"
	"math/rand/v2"
	"path"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/doc"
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
		if got := wikilink.NewSections(sections).Find(l); !ok || got != want {
			t.Errorf("%q: section %d, want %d", text, got, want)
		}
	}
}

// compareAll is the rule of Sections.Find without its maps: it compares the link
// with each section.
func compareAll(sections []wikilink.Section, l wikilink.Link) int {
	if l.Block != "" {
		return slices.IndexFunc(sections, func(s wikilink.Section) bool { return slices.Contains(s.Blocks, l.Block) })
	}
	isWord := func(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
	best, most := -1, -1
	for i, s := range sections {
		first := len(s.Hierarchy) - len(l.Headings)
		if first < 0 {
			continue
		}
		equal := 0
		for level, heading := range s.Hierarchy[first:] {
			wanted := l.Headings[level]
			if strings.EqualFold(heading, wanted) {
				equal |= 1 << level
			} else if s.Short != nil && strings.EqualFold(s.Short[first+level], wanted) {
				continue
			} else if !strings.ContainsFunc(wanted, isWord) || !strings.ContainsFunc(heading, isWord) ||
				doc.Locator(heading) != doc.Locator(wanted) {
				equal = -1
				break
			}
		}
		if equal > most {
			best, most = i, equal
		}
	}
	return best
}

func TestSectionsLikeComparison(t *testing.T) {
	t.Parallel()
	random := rand.New(rand.NewPCG(1, 2))
	// Texts that are equal by case, by locator, by only one of the two, or by none.
	texts := []string{
		"a", "A", "a!", "A-", "k", "K", "\u212A", "\u212A!", "s", "ſ", "ſ.", "İ", "i", "i\u0307", "ı", "ι", "Ι!", "\u0345", "x\u0345y", "xιy", "x y",
		"ß", "ẞ", "ss", "Σ", "ς", "ǅ", "ǆ", "Łódź", "ŁÓDŹ?", "🚀", "!", "", "section", "\xff", "\ufffd", "long heading...", "long heading one", "long heading two",
	}
	pick := func(from []string, count int) []string {
		list := make([]string, count)
		for i := range list {
			list[i] = from[random.IntN(len(from))]
		}
		return list
	}
	found := 0
	for range 20_000 {
		some := pick(texts, 1+random.IntN(8)) // Few texts give many repeated headings.
		sections := make([]wikilink.Section, random.IntN(12))
		for i := range sections {
			s := &sections[i]
			if i > 0 && random.IntN(2) == 0 { // the next section below the same headings
				above := sections[i-1].Hierarchy
				s.Hierarchy = slices.Clone(above[:random.IntN(len(above)+1)])
			}
			s.Hierarchy = append(s.Hierarchy, pick(some, random.IntN(5))...)
			if random.IntN(3) == 0 {
				s.Short = slices.Clone(s.Hierarchy)
				for level := range s.Short {
					if random.IntN(3) == 0 {
						s.Short[level] = some[random.IntN(len(some))]
					}
				}
			}
			s.Blocks = pick([]string{"^a", "^A", "^b"}, random.IntN(2))
		}
		x := wikilink.NewSections(sections)
		for range 5 {
			l := wikilink.Link{Headings: pick(some, random.IntN(5))}
			if random.IntN(10) == 0 {
				l.Block = pick([]string{"^a", "^A", "^b"}, 1)[0]
			}
			if random.IntN(5) == 0 {
				l.Headings = pick(some, random.IntN(10))
			}
			got, want := x.Find(l), compareAll(sections, l)
			if got != want {
				t.Fatalf("link %+q in %+q: section %d, want %d", l, sections, got, want)
			}
			if got >= 0 && len(l.Headings) > 0 {
				found++
			}
		}
	}
	if found < 20_000 {
		t.Errorf("only %d links lead to a heading", found)
	}
}

// A link that fits only without its punctuation must not look at each section.
func TestSectionsTimeOfLocators(t *testing.T) {
	if testing.Short() {
		t.Skip("200000 sections")
	}
	t.Parallel()
	const count = 200_000
	marks := []rune("!?.,;:+=")
	for name, hierarchy := range map[string]func(i int) []string{
		"other parents": func(i int) []string { return []string{strconv.Itoa(i), "X"} },
		"other punctuation": func(i int) []string {
			text := []rune{'X'}
			for ; i > 0; i /= len(marks) {
				text = append(text, marks[i%len(marks)])
			}
			return []string{string(text)}
		},
	} {
		sections := make([]wikilink.Section, count)
		for i := range sections {
			sections[i].Hierarchy = hierarchy(i)
		}
		x := wikilink.NewSections(sections)
		start := time.Now()
		for range count {
			if got := x.Find(wikilink.Link{Headings: []string{"X-"}}); got != 0 {
				t.Fatalf("%s: section %d, want 0", name, got)
			}
			if time.Since(start) > 10*time.Second {
				t.Fatalf("%s: more than 10 s for %d links", name, count)
			}
		}
	}
}
