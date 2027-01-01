package doc_test

import (
	"fmt"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/doc"
)

func links(t *testing.T, name, raw string, obsidian bool) doc.Links {
	t.Helper()
	file, err := defaults.ParseFile(name, []byte(raw), obsidian)
	if err != nil {
		t.Fatalf("%.80q: %v", raw, err)
	}
	return file.Links(obsidian)
}

// list writes each link as "form line target".
func list(found []doc.Link) string {
	names := map[doc.LinkForm]string{doc.Markdown: "link", doc.Image: "image", doc.HTML: "html", doc.Wikilink: "wiki", doc.Embed: "embed"}
	var out []string
	for _, l := range found {
		out = append(out, fmt.Sprint(names[l.Form], " ", l.Line, " ", l.Target))
	}
	return strings.Join(out, ", ")
}

func TestLinkForms(t *testing.T) {
	t.Parallel()
	for link, want := range map[string]string{
		"[a](b.md)":              "link %d b.md",
		"[a](<b c.md> 'd')":      "link %d b c.md",
		"[a][ref]":               "link %d r.md",
		"[ref][]":                "link %d r.md",
		"[ref]":                  "link %d r.md",
		"![a](b.png)":            "image %d b.png",
		"![ref]":                 "image %d r.md",
		"x <a href='b?c&amp;d'>": "html %d b?c&d",
		"x <IMG SRC=b.png />":    "html %d b.png",
		"[[a b#c|d]]":            "wiki %d [[a b#c|d]]",
		"![[a.png]]":             "embed %d [[a.png]]",
	} {
		definition := "\n\n[ref]: r.md\n"
		for _, tc := range []struct {
			raw  string
			line int // 0 when the link is not found
		}{
			{link, 1},
			{"text\n" + link + " text", 2},
			{"- a\n\n  > " + link, 3},
			{"| a |\n|---|\n| " + link + " |", 3},
			{"---\nid: a\n---\n\n" + link, 5},
			{"a\r\n\rb\r\n" + link, 4},
			{"`" + link + "`", 0},
			{"```\n" + link + "\n```", 0},
			{"``` " + link + "\n```", 0},
			{"    " + link, 0},
			{"a <!-- " + link + " -->", 0},
			{"<!--\n" + link + "\n-->", 0},
		} {
			expected := ""
			if tc.line > 0 {
				expected = fmt.Sprintf(want, tc.line)
			}
			if got := list(links(t, "a.md", tc.raw+definition, true).Links); got != expected {
				t.Errorf("%q: %q, want %q", tc.raw, got, expected)
			}
		}
	}
}

func TestLinks(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, raw, want string }{
		{"no links", "<https://example.com> <a@example.com>\n\n[a]: b\n", ""},
		{"empty target", "[a]()\n", "link 1 "},
		{"link around an image", "a\n[![b](c)\n](d)\n", "link 2 d, image 2 c"},
		{"reference in two lines", "\n[a\nb][c]\n\n[c]: d\n", "link 2 d"},
		{"tag over lines in a paragraph", "x\n<a\nhref=b> <img src=c>\n", "html 2 b, html 3 c"},
		{"tag over lines in a block", "<div>\n<p>\n<img\n  alt=x\n  src=b><a href=c>\n<a href=d>\n</div>\n", "html 3 b, html 5 c, html 6 d"},
		{"tag over lines in a quote", "- a\n  > <div\n  > id=x><a\n  > href=b>\n  >\t<a href=c>\n", "html 3 b, html 5 c"},
		{"tag in a script and a comment", "<script>\nx = '<a href=b>'\n</script>\n<div><!--\n<a href=c>\n--><a href=d></div>\n", "html 6 d"},
		{"comment of Obsidian", "%%\na\n%%\n[b](c) %%d%% [[e]]\n%%\nf\n%%\n\n![[g]]\n", "link 4 c, wiki 4 [[e]], embed 9 [[g]]"},
		{"wikilink in a table", "| a |\n|---|\n| [[a\\|b]] |\n", `wiki 3 [[a\|b]]`},
		{"text in brackets", "[[1]](u.md) ![[2]](v.png) [[3]]\n\n[3]: x\n", "link 1 u.md, image 1 v.png, wiki 1 [[3]]"},
		{"three brackets", "[[[a]]]\n", "wiki 1 [[a]]"},
		{"not a wikilink", "[[]] [[a\nb]] [[a] ]\n", ""},
		{"escaped", `\[[a]] !\[[b]] \![[c]] \\[[d]] \\![[e]]`, `wiki 1 [[c]], wiki 1 [[d]], embed 1 [[e]]`},
		{"footnotes", "a[^1] ![^1] [b][^1] [^1][] [^2]\n\n[^1]: word\n[^2]: [c](d) e\n", "link 4 d"},
		{"link as a footnote", "[^1]: [c](d)\n[^2]: ![c](e)\n[^3]: <a href=f>\n[^4]: [[g]]\n[^5]:\n  [h]\n\n[h]: i\n", "link 1 d, image 2 e, html 3 f, wiki 4 [[g]], link 6 i"},
		{"footnote in a quote", "> [^1]: [c](d)\n> 'e [f](g)'\n", "link 1 d, link 2 g"},
		{"code as a footnote", "[^1]: `[[c]]`\n", ""},
		{"footnote after a definition", "[a]: b 'c\nd'\n[^1]: [e](f)\n\n[a][^1] [a]\n", "link 3 f, link 5 b"},
		{"brackets in an autolink", "<https://example.com/[[a]]> [[b]]\n", "wiki 1 [[b]]"},
	} {
		if got := list(links(t, "a.md", tc.raw, true).Links); got != tc.want {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
	if got := list(links(t, "a.md", "[[a]] ![[b]] [[c]]\n\n[c]: d\n", false).Links); got != "link 1 d" {
		t.Errorf("wikilinks in plain Markdown: %q", got)
	}
	if got := links(t, "a.txt", "# a\n[b](c)\n", false); got.Links != nil || got.Anchors != nil || got.Truncated {
		t.Errorf("a text file has %+v", got)
	}
}

func TestAnchors(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		raw  string
		want []string
	}{
		{"# A & B\n", []string{"a--b"}},
		{"# a\n## a\n# a\n", []string{"a", "a-1", "a-2"}},
		{"# a\n# a-1\n# a\n", []string{"a", "a-1", "a-2"}},
		{"# Żółć i ŁĄKA\n", []string{"żółć-i-łąka"}},
		{"# \U0001f680 Start 2.0\n", []string{"-start-20"}},
		{"# snake_case _b_\n", []string{"snake_case-b"}},
		{"# `Get()` [the](x) **word**\n", []string{"get-the-word"}},
		{"# a  b\n# a  b\n", []string{"a--b", "a--b-1", "a-b", "a-b-1"}},
		{"# ![a](x) b\n# b\n", []string{"-b", "a-b", "b", "b-1"}},
		{"# ![a *b*](x)\n", []string{"", "a-b"}},
		{"- > # a\n\n  a\n  ===\n", []string{"a", "a-1"}},
		{"x <a name=Up></a> <b name=no>\n\n<div\nID='Down'>\n", []string{"down", "up"}},
		{"<h1 align=\"center\">\n  My <b>Project</b> &amp; Co\n</h1>\n\n# b\n\n<h2>B</h2>\n", []string{"--my-project--co", "b", "b-1", "my-project--co"}},
		{"<details><summary><h3>Top <code>x</code></h3></summary>\n\ntext\n\n</details>\n", []string{"top-x"}},
		{"<h2>\n\nA *b* `c`\nd\n\n</h2>\n\ntext\n", []string{"a-b-c-d"}},
		{"<h2>a<br>b</h2>\n\n<h2>\n\nc<br/>d <https://e.f/g>\n\n</h2>\n", []string{"a-b", "c-d-httpsefg"}},
		{"<h2>\n\n![a *b*](x) c\n\n</h2>\n\n# ![a *b*](x) c\n", []string{"-c", "-c-1", "a-b-c", "a-b-c-1", "c", "c-1"}},
		{"<h2>never closed\n\ntext\n\n# a\n\n</h2>\n<hr>\n", []string{"a"}},
		{"`<a id=a>`\n\n    # b\n\n<!-- <a id=c> -->\n", nil},
	} {
		if got := slices.Sorted(maps.Keys(links(t, "a.md", tc.raw, false).Anchors)); !slices.Equal(got, tc.want) {
			t.Errorf("%q: %q, want %q", tc.raw, got, tc.want)
		}
	}
}

func TestLinksTruncated(t *testing.T) {
	t.Parallel()
	block := strings.Repeat("x", 64<<10)
	for raw, want := range map[string]bool{
		block + "\n\n[a](b)\n": false,
		block + "\n[a](b)\n":   true,
		"# " + block + "\n":    false,
		"# " + block + "x\n":   true,
	} {
		if got := links(t, "a.md", raw, false).Truncated; got != want {
			t.Errorf("%d bytes that start with %.3q: truncated %v, want %v", len(raw), raw, got, want)
		}
	}
}

// The time must grow with the size and not with its square. Then each input takes a
// small part of the limit, also on a busy machine. race_test.go raises the limit.
var timeLimit = 2 * time.Second

// This test is not parallel, so that no other test of the package takes its time.
func TestLinksTime(t *testing.T) {
	for _, tc := range []struct {
		start, unit string
		units       int
		links       int // in each unit
	}{
		{"", "[a](b) [[c]] " + strings.Repeat("x", 40) + "\r\n\r\n", 70_000, 2}, // 4 MB
		{"", "[", 1 << 20, 0},
		{"", "[[a ", 1 << 18, 0},
		{"", "[^a]: b\n", 1 << 17, 0},
		{"", "<", 1 << 20, 0},
		{"<div>\n", "<", 1 << 20, 0},
		{"<div>\n", "<a href=b ", 100_000, 0},
		{"<div>\n", "<!-- <a href=b>", 75_000, 0},
		{"", "[[a\n\n", 50_000, 0},
		{"", "[[a]]\n\n", 50_000, 1},
		{"<div>\n", "<a href=b>\n", 50_000, 1},
		{"", "x<a href=b>\n\n", 50_000, 1},
		{"[a]: " + strings.Repeat("b", 60_000) + "\n\n", "[a]\n\n", 50_000, 1},
	} {
		file, err := defaults.ParseFile("a.md", []byte(tc.start+strings.Repeat(tc.unit, tc.units)), true)
		if err != nil {
			t.Fatal(err)
		}
		start := time.Now()
		got := len(file.Links(true).Links)
		took := time.Since(start)
		t.Logf("%.9q and %.20q: %s", tc.start, tc.unit, took)
		if want := tc.units * tc.links; got != want {
			t.Errorf("%d links, want %d", got, want)
		}
		if took > timeLimit {
			t.Errorf("more than %s", timeLimit)
		}
	}
}
