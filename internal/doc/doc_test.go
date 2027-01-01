package doc_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"sync"
	"testing"
	"unicode/utf8"

	"github.com/mikomiel/lorecite/internal/doc"
)

const contract = "../../tests/contract"

type goldenFile struct {
	Path      string `json:"path"`
	BodyStart int    `json:"body_start"`
	Reason    string `json:"reason"`
	Sections  []struct {
		Level     int      `json:"level"`
		Title     string   `json:"title"`
		Hierarchy []string `json:"hierarchy"`
		Locator   string   `json:"locator"`
		Start     int      `json:"start"`
		OwnEnd    int      `json:"own_end"`
		End       int      `json:"end"`
	} `json:"sections"`
}

func loadGolden(t *testing.T) (golden struct{ Documents, Unreadable []goldenFile }) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(contract, "golden", "sections.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(data, &golden); err != nil {
		t.Fatal(err)
	}
	if len(golden.Documents) == 0 || len(golden.Unreadable) == 0 {
		t.Fatal("the golden data is empty")
	}
	return golden
}

func parseFile(t *testing.T, path string) (*doc.Document, error) {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(contract, "corpus", filepath.FromSlash(path)))
	if err != nil {
		t.Fatal(err)
	}
	if strings.HasSuffix(path, ".txt") {
		return defaults.ParseText(raw)
	}
	return defaults.ParseMarkdown(raw)
}

func TestGoldenSections(t *testing.T) {
	golden := loadGolden(t)
	for _, f := range golden.Documents {
		t.Run(f.Path, func(t *testing.T) {
			got, err := parseFile(t, f.Path)
			if err != nil {
				t.Fatal(err)
			}
			if got.BodyStart != f.BodyStart {
				t.Errorf("BodyStart = %d, want %d", got.BodyStart, f.BodyStart)
			}
			if len(got.Sections) != len(f.Sections) {
				t.Fatalf("%d sections, want %d: %+v", len(got.Sections), len(f.Sections), got.Sections)
			}
			for i, want := range f.Sections {
				if !reflect.DeepEqual(got.Sections[i], doc.Section(want)) {
					t.Errorf("section %d = %+v, want %+v", i, got.Sections[i], want)
				}
			}
		})
	}
	reasons := map[string]error{"malformed front matter": doc.ErrFrontMatter, "invalid UTF-8": doc.ErrEncoding}
	for _, f := range golden.Unreadable {
		t.Run(f.Path, func(t *testing.T) {
			want := reasons[f.Reason]
			if want == nil {
				t.Fatalf("unknown reason %q", f.Reason)
			}
			if got, err := parseFile(t, f.Path); got != nil || !errors.Is(err, want) {
				t.Errorf("document %+v, error %v, want %v", got, err, want)
			}
		})
	}
}

func TestFrontMatter(t *testing.T) {
	tests := []struct {
		name, front, body string
		want              doc.Document
	}{
		{"all fields", "---\nid: a.b\ntitle: ' T '\naliases: [X-1, x y]\naudience: [crew, Board ]\nstatus: active\nsensitivity: public\nsource_class: curated\n---\n", "x\n",
			doc.Document{ID: "a.b", Title: "T", Aliases: []string{"X-1", "x y"}, Audience: []string{"crew", "Board"}, Status: "active", Sensitivity: "public", SourceClass: "curated"}},
		{"single strings", "---\naliases: X\naudience: crew\n---\n", "x\n", doc.Document{Aliases: []string{"X"}, Audience: []string{"crew"}}},
		{"source text of scalars", "---\nid: 1.10\ntitle: 2026-01-02\naliases: [2026, true]\n---\n", "x\n",
			doc.Document{ID: "1.10", Title: "2026-01-02", Aliases: []string{"2026", "true"}}},
		{"an alias twice", "---\nx: &a one\naliases: [*a, b, *a, one, B]\n---\n", "x\n", doc.Document{Aliases: []string{"one", "b", "B"}}},
		{"no value in id, title and aliases", "---\nid:\ntitle: ~\naliases:\n---\n", "x\n", doc.Document{}},
		{"unknown keys of any type", "---\nx: {a: [1]}\n? [k]\n: 1\naudiences: 3\n---\n", "x\n", doc.Document{}},
		{"YAML alias", "---\nx: &a crew\naudience: *a\n---\n", "x\n", doc.Document{Audience: []string{"crew"}}},
		{"line separator of YAML after a comment", "---\n# x\u2028audience: crew\n---\n", "x\n", doc.Document{Audience: []string{"crew"}}},
		{"byte order mark, CRLF and spaces", "\ufeff--- \t\r\nid: a\r\n... \r\n", "x\n", doc.Document{ID: "a"}},
		{"lone CR", "---\rid: a\r---\r", "x", doc.Document{ID: "a"}},
		{"empty", "---\n---\n", "x\n", doc.Document{}},
		{"white space", "---\n \n\t\n---\n", "x\n", doc.Document{}},
		{"comments", "---\n# a\n  # b\n---", "", doc.Document{}},
		{"not at the first line", "", "\nx\n\n---\nid: a\n---\n", doc.Document{}},
		{"other thematic breaks", "", "***\nx\n\n----\n", doc.Document{}},
		{"list", "", "- --all\n", doc.Document{}},
		{"nested list", "", "- - - x\n", doc.Document{}},
		{"empty list item", "", "-\n", doc.Document{}},
		{"byte order mark only", "\ufeff", "x", doc.Document{}},
		{"empty file", "", "", doc.Document{}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := defaults.ParseMarkdown([]byte(tc.front + tc.body))
			if err != nil {
				t.Fatal(err)
			}
			got.Sections = nil
			tc.want.BodyStart = len(tc.front)
			got.Properties = nil // TestProperties checks them.
			if !reflect.DeepEqual(*got, tc.want) {
				t.Errorf("got %+v, want %+v", *got, tc.want)
			}
		})
	}
}

func TestFrontMatterErrors(t *testing.T) {
	tests := []struct{ name, raw string }{
		{"no closing line", "---\naudience: crew\n\n# T\n"},
		{"only the opening line", "---"},
		{"blank line before the opening line", "\n---\naudience: crew\n---\n"},
		{"opening line with an indentation", " ---\naudience: crew\n---\n"},
		{"no-break space in the opening line", "---\u00a0\naudience: crew\n---\n"},
		{"zero width space before the opening line", "\u200b---\naudience: crew\n---\n"},
		{"comment in the opening line", "--- # metadata\naudience: [board]\n---\n# Fare review\n"},
		{"four dashes in the opening line", "----\naudience: crew\n---\n"},
		{"one long dash as the opening line", "\u2014\n\nx: 1\n\"Audience\" : crew\n---\n"},
		{"flow mapping", "--- # metadata\n{audience: [board]}\n---\n# Fare review\n"},
		{"flow mapping with other fields", "----\n{title: Fare review,\n \"sensitivity\": secret}\n---\n"},
		{"explicit key", "----\n? audience\n: crew\n---\n"},
		{"policy field in a header that is not YAML", "----\ntitle: a: b\nstatus: draft\n---\n"},
		{"field in the opening line", "--- {audience: [board]}\n---\n# Fare review\n"},
		{"line like the closing line in a value", "--- # metadata\ndescription: |\n  ---\naudience: [board]\n---\n# Fare review\n"},
		{"longer line without a policy field", "----\nx\n"},
		{"thematic break with spaces", "- - -\nx\n"},
		{"language in the opening line", "---yaml\nstatus: draft\n---\n"},
		{"TOML front matter", "+++\naudience = [\"crew\"]\n+++\n"},
		{"grapheme joiner in the opening line", "--\u034f-\naudience: crew\n---\n"},
		{"two byte order marks", "\ufeff\ufeff---\naudience: crew\n---\n"},
		{"no-break space before a policy key", "---\n\u00a0audience: crew\n---\n"},
		{"grapheme joiner in a policy key", "---\naudi\u034fence: crew\n---\n"},
		{"variation selector in a policy key", "---\nstatus\ufe0f: draft\n---\n"},
		{"zero width space in a policy key", "---\nsource\u200b_class: x\n---\n"},
		{"policy key in another case", "---\nAudience: crew\n---\n"},
		{"closing line with an indentation", "---\naudience: crew\n ---\n"},
		{"list", "---\n- a\n---\n"},
		{"scalar", "---\ntext\n---\n"},
		{"duplicate key", "---\nx: 1\n\"x\": 2\n---\n"},
		{"merge key", "---\nx: &a {audience: crew}\n<<: *a\n---\n"},
		{"two documents", "---\nx: 1\n--- {audience: crew}\n---\n"},
		{"list as id", "---\nid: [a]\n---\n"},
		{"mapping as title", "---\ntitle: {a: b}\n---\n"},
		{"list in aliases", "---\naliases: [[a]]\n---\n"},
		{"null audience", "---\naudience:\n---\n"},
		{"empty audience", "---\naudience: ' '\n---\n"},
		{"empty audience list", "---\naudience: []\n---\n"},
		{"empty entry in the audience", "---\naudience: [crew, '']\n---\n"},
		{"null entry in the audience", "---\naudience:\n  - crew\n  -\n---\n"},
		{"number as audience", "---\naudience: 7\n---\n"},
		{"mapping as audience", "---\naudience: {crew: true}\n---\n"},
		{"own tag", "---\naudience: !x crew\n---\n"},
		{"null status", "---\nstatus:\n---\n"},
		{"empty sensitivity", "---\nsensitivity: ''\n---\n"},
		{"list as source class", "---\nsource_class: [curated]\n---\n"},
		{"boolean as status", "---\nstatus: true\n---\n"},
		{"over the limit", "---\n#" + strings.Repeat("x", 64<<10) + "\n---\n"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			for name, parse := range map[string]func([]byte) (*doc.Document, error){"Markdown": defaults.ParseMarkdown, "text": defaults.ParseText} {
				if got, err := parse([]byte(tc.raw)); got != nil || !errors.Is(err, doc.ErrFrontMatter) {
					t.Errorf("%s: document %+v, error %v, want ErrFrontMatter", name, got, err)
				}
			}
		})
	}
}

// The error goes to the record of the build, so it must not repeat a value.
func TestFrontMatterErrorsWithoutValues(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"title: *hunter2":     "line 2: write a value that starts with * in quotes",
		"title: !hunter2 a":   "write a value that starts with ! in quotes",
		"status: !!hunter2 a": "write a value that starts with ! in quotes",
		"status: 7":           "a value of type !!int is not a string",
		"status:":             `line 2: "status": empty value: write a value, or remove the empty key or entry`,
		"audience: ['']":      `line 2: "audience": empty value: write a value, or remove the empty key or entry`,
		"title: {a: hunter2}": "a value of type !!map is not allowed",
	} {
		_, err := defaults.ParseMarkdown([]byte("---\n" + text + "\n---\n"))
		if err == nil || !strings.HasSuffix(err.Error(), want) || strings.Contains(err.Error(), "hunter2") {
			t.Errorf("%s: error %v, want %q", text, err, want)
		}
	}
}

func TestFrontMatterErrorsNameTheLineOfTheFile(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"field":           "---\ntitle: a\nstatus: []\n---\n",
		"byte order mark": "\ufeff---\ntitle: a\nstatus: []\n---\n",
		"CRLF":            "---\r\ntitle: a\r\nstatus: []\r\n---\r\n",
		"YAML syntax":     "---\ntitle: a\n\tstatus: b\n---\n",
	} {
		if _, err := defaults.ParseMarkdown([]byte(raw)); err == nil || !regexp.MustCompile(`\b(line |L)3\b`).MatchString(err.Error()) {
			t.Errorf("%s: error %v, want line 3", name, err)
		}
	}
}

func TestEncoding(t *testing.T) {
	for _, raw := range []string{"\xff", "---\nid: \xf3\n---\n", "# a\n\ntext \xc5"} {
		if _, err := defaults.ParseMarkdown([]byte(raw)); !errors.Is(err, doc.ErrEncoding) {
			t.Errorf("ParseMarkdown(%q): error %v, want ErrEncoding", raw, err)
		}
		if _, err := defaults.ParseText([]byte(raw)); !errors.Is(err, doc.ErrEncoding) {
			t.Errorf("ParseText(%q): error %v, want ErrEncoding", raw, err)
		}
	}
	if _, err := defaults.ParseMarkdown([]byte("# a\x00b\n")); err != nil {
		t.Errorf("NUL byte: %v", err)
	}
}

func TestParseText(t *testing.T) {
	for raw, want := range map[string]doc.Document{
		"\ufeff# T\n": {BodyStart: 3},
		"\ufeff---\nid: a\naudience: [board]\n---\n# T\n": {ID: "a", Audience: []string{"board"}, BodyStart: 35},
	} {
		got, err := defaults.ParseText([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		got.Properties = nil // TestProperties checks them.
		if !reflect.DeepEqual(*got, want) {
			t.Errorf("got %+v, want %+v", *got, want)
		}
	}
}

func TestHeadings(t *testing.T) {
	type heading struct {
		level          int
		title, locator string
		start          int
	}
	tests := []struct {
		name, raw string
		want      []heading
	}{
		{"indentation", "x\n   # a\n    # code\n", []heading{{1, "a", "a", 2}}},
		{"Setext with two lines", "  a\nb  \n---\n", []heading{{2, "a b", "a-b", 0}}},
		{"Setext after a link definition", "[a]: /u\n T\n===\n", []heading{{1, "T", "t", 8}}},
		{"lone CR", "x\r# a\rb\r===", []heading{{1, "a", "a", 2}, {1, "b", "b", 6}}},
		{"CRLF", "x\r\n\r\n# a\r\nb\\\r\nc\r\n===\r# d\r\n", []heading{{1, "a", "a", 5}, {1, "b c", "b-c", 10}, {1, "d", "d", 21}}},
		{"empty list markers before CRLF", "# A\r\n\r\n-\r\n  ## in item\r\n\r\n1.\r\n   # in item\r\n\r\n# B\r\n",
			[]heading{{1, "A", "a", 0}, {1, "B", "b", 46}}},
		{"empty list marker above an underline", "text\r\n\r\n-\r\n===\r\n", nil},
		{"quote, list and HTML", "> # a\n\n- # b\n\n<div>\n# c\n</div>\n\n<!--\n\n# d\n-->\n", nil},
		{"emphasis and code", "# *a **b*** `c  &amp;`", []heading{{1, "a b c &amp;", "a-b-c-amp", 0}}},
		{"links", "# [a *b*](/u) [c] ![d *e*](/i) <https://example.com>\n\n[c]: /c",
			[]heading{{1, "a b c d e https://example.com", "a-b-c-d-e-https-example-com", 0}}},
		{"entities and escapes", `# a&nbsp;&lt; \* &#322;`, []heading{{1, "a < * ł", "a-ł", 0}}},
		{"HTML", "# a<br>b <b>c</b><!-- d -->", []heading{{1, "a b c", "a-b-c", 0}}},
		{"line break and tags like it", "# a<BR/>b<br />c<Brand>d</Brand><Breadcrumb/>e", []heading{{1, "a b cde", "a-b-cde", 0}}},
		{"closing sequence", "## a # b ##\n# c\\#\n", []heading{{2, "a # b", "a-b", 0}, {1, "c#", "c", 12}}},
		{"without letters and digits", "#\n## !\n# Section\n", []heading{{1, "", "section", 0}, {2, "!", "section-2", 2}, {1, "Section", "section-3", 7}}},
		{"repeated", "# x\n# x-2\n# X\n# x\n# x-2\n",
			[]heading{{1, "x", "x", 0}, {1, "x-2", "x-2", 4}, {1, "X", "x-3", 10}, {1, "x", "x-4", 14}, {1, "x-2", "x-2-2", 18}}},
		{"Polish", "# ŻÓŁĆ, 5 °C", []heading{{1, "ŻÓŁĆ, 5 °C", "żółć-5-c", 0}}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, err := defaults.ParseMarkdown([]byte(tc.raw))
			if err != nil {
				t.Fatal(err)
			}
			var got []heading
			for _, s := range d.Sections {
				got = append(got, heading{s.Level, s.Title, s.Locator, s.Start})
			}
			if !reflect.DeepEqual(got, tc.want) {
				t.Errorf("got %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestDocumentTitle(t *testing.T) {
	for raw, want := range map[string]string{
		"---\ntitle: A\n---\n# B\n": "A",
		"---\nid: a\n---\n# B\n":    "B",
		"## A\n# B\n# C\n":          "B",
		"## A\n":                    "",
	} {
		d, err := defaults.ParseMarkdown([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if d.Title != want {
			t.Errorf("title of %q = %q, want %q", raw, d.Title, want)
		}
	}
}

// Without the limits in the parser, each of the first inputs takes minutes, so
// the time limit of the test run finds a regression.
func TestHostileInput(t *testing.T) {
	r := strings.Repeat
	tests := []struct{ name, raw string }{
		{"blank lines in deep lists", r("- ", 50_000) + "a\n" + r("\n", 50_000)},
		{"blank lines in deep lists in a quote", "> " + r("- ", 50_000) + "a\n" + r(">\n", 50_000)},
		{"link definitions", r("[a]: b\n", 800_000)},
		{"links in open brackets", "# " + r("[", 500_000) + r("[a](u)", 500_000)},
		{"links in open brackets in a paragraph", r("[", 500_000) + r("[a](u)", 500_000)},
		{"deep quotes", r(">", 1_000_000)},
		{"deep emphasis", "# " + r("*", 500_000) + "a" + r("*", 500_000)},
		{"equal headings", r("# x\n", 100_000)},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			d, err := defaults.ParseMarkdown([]byte(tc.raw + "\n\n# last\n"))
			if err != nil {
				t.Fatal(err)
			}
			if n := len(d.Sections); n == 0 || d.Sections[n-1].Title != "last" {
				t.Errorf("the last of %d headings is missing", n)
			}
		})
	}
}

func TestLongTitleEndsWithWholeCharacter(t *testing.T) {
	long := "x" + strings.Repeat("ł", 40_000)
	for _, raw := range []string{"# " + long + "\n", long + "\n===\n"} {
		d, err := defaults.ParseMarkdown([]byte(raw))
		if err != nil {
			t.Fatal(err)
		}
		if len(d.Sections) != 1 {
			t.Fatalf("%d sections, want 1", len(d.Sections))
		}
		if got := d.Sections[0].Title; len(got) != 64<<10-1 || !strings.HasPrefix(long, got) || !utf8.ValidString(got) {
			t.Errorf("title of %d bytes that ends with %q", len(got), got[len(got)-3:])
		}
	}
}

func TestConcurrentUse(t *testing.T) {
	golden := loadGolden(t)
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for _, f := range golden.Documents {
				raw, err := os.ReadFile(filepath.Join(contract, "corpus", filepath.FromSlash(f.Path)))
				if err != nil {
					t.Error(err)
					return
				}
				if _, err := defaults.ParseMarkdown(raw); err != nil {
					t.Errorf("%s: %v", f.Path, err)
				}
			}
		})
	}
	wg.Wait()
}

func FuzzParseMarkdown(f *testing.F) {
	files, err := filepath.Glob(filepath.Join(contract, "corpus", "*", "*", "*"))
	if err != nil || len(files) == 0 {
		f.Fatalf("%d corpus files, error %v", len(files), err)
	}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			f.Fatal(err)
		}
		f.Add(raw)
	}
	f.Add([]byte("#\r# a-2\r\n> - a\n---\n[a]: <b> 'c\n===\n# [a] ![*x*][a] `y` &amp;\\\n"))
	f.Add([]byte("\ufeff---\nid: &a x\naliases: [*a, 1]\n...\n\t# b\n   c\n ===\n<a\n>\n1. d\n\n\n   # e\n"))
	f.Add([]byte("> <p\r\n> id=a><a\r\n> href=b>\r\n%%\rx\n%%\n![[a]] [[1]](u) <img\nsrc=c> [[1]] \\![[d|`e`]]\n\n[1]: f\n[^1]: [h](i '\n> j')\n``` [[g]]\n"))
	f.Fuzz(func(t *testing.T, raw []byte) {
		before := bytes.Clone(raw)
		for _, obsidian := range []bool{false, true} {
			file, err := defaults.ParseFile("a.md", raw, obsidian)
			if err != nil {
				continue
			}
			previous, last := 1, file.Line(len(file.Text))
			for _, l := range file.Links(obsidian).Links {
				if l.Line < previous || l.Line > last {
					t.Fatalf("obsidian %v: %+v is not between line %d and %d", obsidian, l, previous, last)
				}
				previous = l.Line
			}
		}
		d, err := defaults.ParseMarkdown(raw)
		if !bytes.Equal(raw, before) {
			t.Fatal("the input changed")
		}
		if err != nil {
			if d != nil || !errors.Is(err, doc.ErrEncoding) && !errors.Is(err, doc.ErrFrontMatter) {
				t.Fatalf("document %+v, error %v", d, err)
			}
			return
		}
		again, err := defaults.ParseMarkdown(raw)
		if err != nil || !reflect.DeepEqual(d, again) {
			t.Fatalf("the second result differs: %+v and %+v, error %v", d, again, err)
		}
		if d.BodyStart < 0 || d.BodyStart > len(raw) {
			t.Fatalf("BodyStart %d is outside the file", d.BodyStart)
		}
		var joined []byte
		if len(d.Sections) > 0 {
			joined = append(joined, raw[d.BodyStart:d.Sections[0].Start]...)
		} else {
			joined = append(joined, raw[d.BodyStart:]...)
		}
		locators := map[string]bool{}
		previous := d.BodyStart - 1
		for _, s := range d.Sections {
			if s.Start <= previous || s.OwnEnd <= s.Start || s.End < s.OwnEnd || s.End > len(raw) {
				t.Fatalf("offsets are not in order after %d: %+v", previous, s)
			}
			if s.Start != d.BodyStart && raw[s.Start-1] != '\n' && raw[s.Start-1] != '\r' {
				t.Fatalf("not at the start of a line: %+v", s)
			}
			if s.Locator == "" || locators[s.Locator] {
				t.Fatalf("empty or repeated locator: %+v", s)
			}
			if n := len(s.Hierarchy); n == 0 || n > s.Level || s.Hierarchy[n-1] != s.Title {
				t.Fatalf("wrong hierarchy: %+v", s)
			}
			locators[s.Locator] = true
			previous = s.Start
			joined = append(joined, raw[s.Start:s.OwnEnd]...)
		}
		if !bytes.Equal(joined, raw[d.BodyStart:]) {
			t.Fatal("the parts do not join to the body")
		}
	})
}
