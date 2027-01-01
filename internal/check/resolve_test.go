package check_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/read"
	"github.com/mikomiel/lorecite/internal/source"
)

const hidden = "---\nid: pay\nstatus: draft\naliases: [Payroll]\n---\n# Pay\n\nx ^p1\n"

func write(t *testing.T, dir string, files map[string]string) {
	t.Helper()
	for name, text := range files {
		path := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func symlink(t *testing.T, target, path string) {
	t.Helper()
	if err := os.Symlink(target, path); err != nil {
		t.Skip(err)
	}
}

// rulesFor hides each document whose status is not active.
func rulesFor(t *testing.T, sources []config.Source) policy.Rules {
	t.Helper()
	rules := policy.Rules{}
	for _, s := range sources {
		p, err := policy.New(policy.Config{Status: policy.Filter{Allow: []string{"active"}}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		rules[s.Name] = p
	}
	return rules
}

func readCorpus(t *testing.T, sources ...config.Source) *check.Corpus {
	t.Helper()
	c, err := check.Read(t.Context(), &config.Config{Sources: sources}, rulesFor(t, sources))
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func document(t *testing.T, c *check.Corpus, source, path string) *check.Document {
	t.Helper()
	at := slices.IndexFunc(c.Documents, func(d *check.Document) bool { return d.Source == source && d.Path == path })
	if at < 0 {
		t.Fatalf("no document %s:%s", source, path)
	}
	return c.Documents[at]
}

// show writes a target as "STATE PATH", or as "SOURCE:PATH" for a document, with
// "no anchor" at the end.
func show(got check.Target) string {
	names := map[check.State]string{check.Resolved: "file", check.External: "external", check.Unchecked: "unchecked",
		check.Missing: "missing", check.Ambiguous: "ambiguous"}
	text := strings.TrimSpace(names[got.State] + " " + got.Path)
	if d := got.Document; d != nil && got.State == check.Resolved {
		text = d.Source + ":" + d.Path
	}
	if got.NoAnchor {
		text += " no anchor"
	}
	return text
}

type row struct {
	form         doc.LinkForm
	target, want string
}

func checkRows(t *testing.T, c *check.Corpus, from *check.Document, rows []row) {
	t.Helper()
	for _, r := range rows {
		target := c.Resolve(from, doc.Link{Form: r.form, Target: r.target})
		if got := show(target); got != r.want {
			t.Errorf("%s:%s: form %d %.80q: %q, want %q", from.Source, from.Path, r.form, r.target, got, r.want)
		}
		if d := target.Document; d != nil && target.Path != d.Path {
			t.Errorf("%s:%s: form %d %.80q: path %q, but the document has %q", from.Source, from.Path, r.form, r.target, target.Path, d.Path)
		}
	}
}

// corpus has a plain source with another one in it, and a vault next to them.
func corpus(t *testing.T) *check.Corpus {
	t.Helper()
	dir := t.TempDir()
	long := strings.Repeat("Tide ", 300)
	write(t, dir, map[string]string{
		"book/docs/a.md":          "---\nid: doc.a\ntitle: Title of a\naliases: [First]\n---\n# One\n\n# One\n\n## Two: b\n\n<a name=Mark></a>\n\nx ^b1\n",
		"book/docs/za\u017c b.md": "",
		"book/docs/100%.md":       "",
		"book/docs/cafe\u0301.md": "",
		"book/docs/plain.txt":     "# One\n",
		"book/docs/img/x y.png":   "x",
		"book/draft/a.md":         hidden,
		"book/skipped/a.md":       "",
		"book/top.md":             "",
		"book/inner/in.md":        "",
		"book/inner/in.png":       "x",
		"book/inner/no.md":        hidden,
		"vault/Home.md":           "# Part [x|y]\n\n## Berth: one\n\nx ^b1\n\n# " + long + "\n\n# " + long + "two\n\n<a id=Spot></a>\n",
		"vault/deep/Note.md":      "---\naliases: [Roster, Both]\n---\n",
		"vault/deep/Pic.PNG":      "x",
		"vault/x/Twin.md":         "---\naliases: [Both]\n---\n",
		"vault/y/Twin.md":         "",
		"outside.md":              "",
	})
	return readCorpus(t,
		config.Source{Name: "book", Path: filepath.Join(dir, "book"), Exclude: []string{"skipped/**", "inner/**"}},
		config.Source{Name: "inner", Path: filepath.Join(dir, "book", "inner")},
		config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true},
	)
}

func TestResolvePaths(t *testing.T) {
	t.Parallel()
	c := corpus(t)
	if c.Incomplete {
		t.Error("the corpus is incomplete")
	}
	rows := []row{
		{target: " https://example.com ", want: "external"},
		{target: "mailto:a@example.com", want: "external"},
		{target: "//example.com/a.md", want: "external"},
		{target: "{{ url }}", want: "external"},
		{target: "a/{{ url }}.md", want: "external"},
		{target: "a/{% url %}", want: "external"},
		{target: "${base}/a.md", want: "external"},
		{target: "{base}/a.md", want: "external"},
		{target: "c:/x.md", want: "missing docs/c:/x.md"},

		{target: "", want: "book:docs/a.md"},
		{target: "?raw=1", want: "book:docs/a.md"},
		{target: " a.md ", want: "book:docs/a.md"},
		{target: "a.md?raw=1#one", want: "book:docs/a.md"},
		{target: "gone.md?raw=1#one", want: "missing docs/gone.md"},
		{target: "A.md", want: "missing docs/A.md"},
		{target: "za%C5%BC%20b.md", want: "book:docs/za\u017c b.md"},
		{target: "za%C5%BC%20c.md", want: "missing docs/za\u017c c.md"},
		{target: "caf\u00e9.md", want: "book:docs/cafe\u0301.md"},
		{target: "100%.md", want: "book:docs/100%.md"},
		{target: "100%25.md", want: "book:docs/100%.md"},
		{target: "100%2525.md", want: "missing docs/100%25.md"},

		{target: "/top.md", want: "book:top.md"},
		{target: "/a.md", want: "missing a.md"},
		{target: "../top.md", want: "book:top.md"},
		{target: "./x/../a.md", want: "book:docs/a.md"},
		{target: "a.md/", want: "book:docs/a.md"},
		{target: "../../outside.md", want: "unchecked"},
		{target: "../../../../../../../../../../../a.md", want: "unchecked"},
		{target: "../..", want: "unchecked"},
		{target: "../../vault/Home.md", want: "vault:Home.md"},
		{target: "../../vault/home.md", want: "missing home.md"},
		{target: "../../vault/deep/Pic.PNG", want: "file deep/Pic.PNG"},
		{target: "../inner/in.md", want: "inner:in.md"},
		{target: "../inner/in.png", want: "file inner/in.png"},
		{target: "../inner/gone.md", want: "missing inner/gone.md"},
		{target: "../inner", want: "file inner"},

		{target: "../draft/a.md", want: "missing draft/a.md"},
		{target: "../draft", want: "missing draft"},
		{target: "../skipped/a.md", want: "missing skipped/a.md"},
		{target: "../skipped/", want: "missing skipped"},
		{target: "../docs", want: "file docs"},
		{target: "..", want: "file ."},
		{target: "img/", want: "file docs/img"},
		{target: "img/x%20y.png", want: "file docs/img/x y.png"},
		{target: "img/gone.png", want: "missing docs/img/gone.png"},
		{target: "Title of a", want: "missing docs/Title of a"},
		{target: "First", want: "missing docs/First"},
	}
	a := document(t, c, "book", "docs/a.md")
	for _, form := range []doc.LinkForm{doc.Markdown, doc.Image, doc.HTML} {
		for i := range rows {
			rows[i].form = form
		}
		checkRows(t, c, a, rows)
	}

	// The own source comes first, then the order of the configuration.
	in := document(t, c, "inner", "in.md")
	checkRows(t, c, in, []row{
		{target: "in.md", want: "inner:in.md"},
		{target: "../top.md", want: "book:top.md"},
		{target: "../inner/gone.md", want: "missing gone.md"},
		{target: "/top.md", want: "missing top.md"},
	})
}

func TestResolvePlaceholders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "# a\n", "{{date}}.md": "# {{b}}\n", "x/{{c}}.md": "", "y/{{c}}.md": ""})
	c := readCorpus(t, config.Source{Name: "vault", Path: dir, Obsidian: true})
	checkRows(t, c, document(t, c, "vault", "a.md"), []row{
		{doc.Wikilink, "[[{{title}}]]", "external"},
		{doc.Wikilink, "[[{{title}}#x|y]]", "external"},
		{doc.Embed, "[[daily/${day}]]", "external"},
		{doc.Wikilink, "[[https://example.com]]", "external"},
		{doc.Wikilink, "[[a#{{title}}]]", "vault:a.md"},
		{doc.Wikilink, "[[a#a#${title}]]", "vault:a.md"},
		{doc.Wikilink, "[[#{title}]]", "vault:a.md"},
		{doc.Wikilink, "[[gone#{{title}}]]", "external"},
		{doc.Wikilink, "[[a#gone|{{title}}]]", "vault:a.md no anchor"},
		{doc.Wikilink, "[[{{date}}]]", "vault:{{date}}.md"},
		{doc.Wikilink, "[[{{date}}#{{b}}]]", "vault:{{date}}.md"},
		{doc.Wikilink, "[[{{date}}#gone]]", "vault:{{date}}.md no anchor"},
		{doc.Wikilink, "[[{{c}}]]", "ambiguous {{c}}"},
		{doc.Wikilink, "[[//example.com]]", "external"},
		{doc.Wikilink, "[[ADR: gone]]", "missing ADR: gone"},
	})
}

func TestResolveAnchors(t *testing.T) {
	t.Parallel()
	c := corpus(t)
	accepted := []row{}
	for _, anchor := range []string{"", "top", "Top", "L1", "L10-L20", "L1C2-L3C4", "L1-3", "user-content-one", "User-Content-Mark", ":~:text=x", ":~:text=100%",
		"one", "One", "one-1", "two-b", "mark", "MARK", "%6Fne", "one:~:text=x"} {
		accepted = append(accepted, row{target: "a.md#" + anchor, want: "book:docs/a.md"})
	}
	for _, anchor := range []string{"one-2", "Two: b", "^b1", "x", "L", "Lx", "user-content-", "user-content-x", "x:~:text=y"} {
		accepted = append(accepted, row{target: "a.md#" + anchor, want: "book:docs/a.md no anchor"})
	}
	a := document(t, c, "book", "docs/a.md")
	checkRows(t, c, a, append(accepted,
		row{target: "#one", want: "book:docs/a.md"},
		row{target: "#gone", want: "book:docs/a.md no anchor"},
		row{target: "plain.txt#gone", want: "book:docs/plain.txt"},
		row{target: "img#gone", want: "file docs/img"},
		row{target: "gone.md#one", want: "missing docs/gone.md"},
		// The syntax of the vault counts, not that of the book.
		row{target: "../../vault/Home.md#Berth:%20one", want: "vault:Home.md"},
		row{target: "../../vault/Home.md#Part%20%5Bx%7Cy%5D#Berth one", want: "vault:Home.md"},
		row{target: "../../vault/Home.md#^b1", want: "vault:Home.md"},
		row{target: "../../vault/Home.md#berth-one", want: "vault:Home.md"},
		row{target: "../../vault/Home.md#spot", want: "vault:Home.md"},
		row{target: "../../vault/Home.md#^b2", want: "vault:Home.md no anchor"},
		row{target: "../../vault/Home.md#Berth%20two", want: "vault:Home.md no anchor"},
	))
}

func TestResolveInVault(t *testing.T) {
	t.Parallel()
	c := corpus(t)
	long := strings.Repeat("Tide ", 300)
	checkRows(t, c, document(t, c, "vault", "Home.md"), []row{
		{doc.Wikilink, "[[Note]]", "vault:deep/Note.md"},
		{doc.Wikilink, "[[roster|text]]", "vault:deep/Note.md"},
		{doc.Embed, "[[deep/note.md]]", "vault:deep/Note.md"},
		{doc.Wikilink, "[[doc.a#two b]]", "book:docs/a.md"},
		{doc.Wikilink, "[[doc.a#One#Two: b]]", "book:docs/a.md"},
		{doc.Wikilink, "[[doc.a#^b1]]", "book:docs/a.md"},
		{doc.Wikilink, "[[doc.a#one-1]]", "book:docs/a.md no anchor"},
		{doc.Wikilink, "[[plain.txt#gone]]", "book:docs/plain.txt"},
		{doc.Wikilink, "[[Title of a]]", "missing Title of a"},
		{doc.Wikilink, "[[/gone/Note]]", "missing gone/Note"},
		{doc.Wikilink, "[[Twin]]", "ambiguous Twin"},
		{doc.Wikilink, "[[Both]]", "ambiguous Both"},
		{doc.Wikilink, "[[x/Twin]]", "vault:x/Twin.md"},
		{doc.Wikilink, "[[pay]]", "missing pay"},
		{doc.Wikilink, "[[|x]]", "missing"},
		{doc.Embed, "[[pic.png|100]]", "file pic.png"},
		{doc.Embed, "[[Deep/pic.png]]", "file Deep/pic.png"},
		{doc.Embed, "[[/pic.png]]", "missing pic.png"},
		{doc.Embed, "[[in.png]]", "missing in.png"}, // It is in another source.

		{doc.Wikilink, "[[#Berth one]]", "vault:Home.md"},
		{doc.Wikilink, "[[#^b1]]", "vault:Home.md"},
		{doc.Wikilink, "[[#None]]", "vault:Home.md no anchor"},
		{doc.Wikilink, "[[Home#spot]]", "vault:Home.md no anchor"},
		{doc.Wikilink, "[[#" + long + "two]]", "vault:Home.md"},
		{doc.Wikilink, "[[#" + long + "three]]", "vault:Home.md no anchor"},
		{doc.Wikilink, "[[#" + long[:997] + "...]]", "vault:Home.md no anchor"}, // get accepts a cut heading.

		{doc.Markdown, "Note.md#x", "vault:deep/Note.md no anchor"},
		{doc.Markdown, "note", "vault:deep/Note.md"},
		{doc.Markdown, "Twin.md", "ambiguous Twin.md"},
		{doc.Image, "Pic.PNG", "file Pic.PNG"},
		{doc.HTML, "Pic.PNG", "missing Pic.PNG"},
		{doc.HTML, "Note.md", "missing Note.md"},
		{doc.Markdown, "gone.md", "missing gone.md"},
	})
}

func TestResolveFromFolder(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"vault/Alfa.md":             "# One\n\nx ^b1\n",
		"vault/Pay.md":              hidden,
		"vault/files/plan.png":      "x",
		"vault/sub/Both.md":         "",
		"vault/caf\u00e9.md":        "",
		"vault/n/Note.md":           "---\nid: ../by-id\naliases: [../Roster, ./Roster, n/Roster]\n---\n",
		"vault/n/Beta.md":           "",
		"vault/n/files/own.png":     "x",
		"vault/n/sub/Gamma.md":      "",
		"vault/n/sub/Both.md":       "",
		"vault/n/sub/Pay.md":        hidden,
		"vault/n/cafe\u0301/Dot.md": "",
		"vault/far/Gone.md":         "",
		"book/Alfa.md":              "",
		"book/Other.md":             "",
		"book/sub/Book.md":          "",
		"book/n/sub/Page.md":        "",
	})
	vault := config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true}
	book := config.Source{Name: "book", Path: filepath.Join(dir, "book")}
	up := strings.Repeat("../", 1000)
	for _, sources := range [][]config.Source{{vault, book}, {book, vault}} {
		c := readCorpus(t, sources...)
		checkRows(t, c, document(t, c, "vault", "n/Note.md"), []row{
			{doc.Wikilink, "[[../Alfa]]", "vault:Alfa.md"}, // The book has this path too.
			{doc.Wikilink, "[[../aLFA.MD|text]]", "vault:Alfa.md"},
			{doc.Wikilink, "[[../Alfa#One]]", "vault:Alfa.md"},
			{doc.Wikilink, "[[../Alfa#^b1]]", "vault:Alfa.md"},
			{doc.Wikilink, "[[../Alfa#Two]]", "vault:Alfa.md no anchor"},
			{doc.Wikilink, "[[./Beta]]", "vault:n/Beta.md"},
			{doc.Embed, "[[./sub/../beta]]", "vault:n/Beta.md"},
			{doc.Wikilink, "[[../cafe\u0301]]", "vault:caf\u00e9.md"},
			{doc.Wikilink, "[[./caf\u00e9/Dot]]", "vault:n/cafe\u0301/Dot.md"},
			{doc.Embed, "[[../files/PLAN.png|100]]", "file files/PLAN.png"},
			{doc.Embed, "[[../files/plan]]", "missing files/plan"},

			{doc.Wikilink, "[[../Gone]]", "missing Gone"},
			{doc.Wikilink, "[[./Alfa]]", "missing n/Alfa"},
			{doc.Wikilink, "[[../Other]]", "missing Other"},
			{doc.Wikilink, "[[../Pay]]", "missing Pay"},
			{doc.Wikilink, "[[../by-id]]", "missing by-id"},
			{doc.Wikilink, "[[../Roster]]", "missing Roster"},
			{doc.Wikilink, "[[./Roster]]", "missing n/Roster"},
			{doc.Wikilink, "[[../Alfa/]]", "missing Alfa/"},
			{doc.Wikilink, "[[../n/Beta/.]]", "missing n/Beta/"},
			{doc.Wikilink, "[[../../Alfa]]", "missing ../../Alfa"},
			{doc.Wikilink, "[[../../vault/Alfa]]", "missing ../../vault/Alfa"},
			{doc.Wikilink, "[[" + up + "Alfa]]", "missing " + up + "Alfa"},

			{doc.Wikilink, "[[sub/gamma]]", "vault:n/sub/Gamma.md"},
			{doc.Wikilink, "[[sub/Both]]", "vault:sub/Both.md"},
			{doc.Wikilink, "[[sub/Book]]", "book:sub/Book.md"},
			{doc.Wikilink, "[[sub/Page]]", "missing sub/Page"},
			{doc.Wikilink, "[[sub/Pay]]", "missing sub/Pay"},
			{doc.Wikilink, "[[n/Roster]]", "vault:n/Note.md"},
			{doc.Wikilink, "[[/sub/Gamma]]", "missing sub/Gamma"},
			{doc.Wikilink, "[[sub/../../../Alfa]]", "missing sub/../../../Alfa"},
			{doc.Embed, "[[files/own.png]]", "file n/files/own.png"},

			{doc.Markdown, "../Alfa#One", "vault:Alfa.md"},
			{doc.Markdown, "sub/Gamma", "vault:n/sub/Gamma.md"},
			{doc.Markdown, "../Roster", "missing Roster"},
			{doc.Markdown, "../Pay", "missing Pay"},
			{doc.HTML, "../Alfa", "missing Alfa"},
		})
	}
}

// The same path in another source changes nothing for a note whose own source has
// it, at its root or in the folder of the note.
func TestResolveOwnSourceFirst(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"vault/n/Note.md":     "",
		"vault/n/sub/Near.md": "",
		"vault/n/sub/Id.md":   "",
		"vault/sub/Root.md":   "",
		"vault/n/sub/Root.md": "",
		"vault/n/Dup.md":      "",
		"vault/n/Dup.md.md":   "",
		"b1/sub/Near.md":      "",
		"b1/sub/Root.md":      "",
		"b1/sub/One.md":       "",
		"b1/sub/Two.md":       "",
		"b1/x.md":             "---\nid: sub/Id\naliases: [sub/Alias]\n---\n",
		"b2/sub/Near.md":      "",
		"b2/sub/Root.md":      "",
		"b2/sub/Two.md":       "",
	})
	vault := config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true}
	b1 := config.Source{Name: "b1", Path: filepath.Join(dir, "b1")}
	b2 := config.Source{Name: "b2", Path: filepath.Join(dir, "b2")}
	for _, sources := range [][]config.Source{{vault, b1}, {b1, vault}, {vault, b1, b2}, {b1, b2, vault}} {
		c := readCorpus(t, sources...)
		two := "b1:sub/Two.md"
		if len(sources) == 3 {
			two = "ambiguous sub/Two"
		}
		checkRows(t, c, document(t, c, "vault", "n/Note.md"), []row{
			{doc.Wikilink, "[[sub/near]]", "vault:n/sub/Near.md"},
			{doc.Markdown, "sub/near", "vault:n/sub/Near.md"},
			{doc.Wikilink, "[[sub/Root]]", "vault:sub/Root.md"},
			{doc.Wikilink, "[[/sub/Root]]", "vault:sub/Root.md"},
			{doc.Wikilink, "[[sub/Id]]", "vault:n/sub/Id.md"},
			{doc.Wikilink, "[[sub/Alias]]", "b1:x.md"},
			{doc.Wikilink, "[[sub/One]]", "b1:sub/One.md"},
			{doc.Wikilink, "[[sub/Two]]", two},
			{doc.Wikilink, "[[./Dup.md]]", "ambiguous n/Dup.md"},
			{doc.Wikilink, "[[n/Dup.md]]", "ambiguous n/Dup.md"},
		})
	}
}

func TestResolveSymbolicLinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"far/a.md": "", "far/b.png": "x", "vault/Home.md": "", "vault/sub/a.md": "", "vault/sub/pic.png": "x"})
	for name, target := range map[string]string{
		"sub/Link.md": "a.md", "sub/link.png": "pic.png", "sub/shared": filepath.Join("..", "..", "far"),
	} {
		symlink(t, target, filepath.Join(dir, "vault", filepath.FromSlash(name)))
	}
	c := readCorpus(t, config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true})
	checkRows(t, c, document(t, c, "vault", "Home.md"), []row{
		{doc.HTML, "sub/Link.md", "unchecked sub/Link.md"},
		{doc.HTML, "sub/shared/gone.png", "unchecked sub/shared/gone.png"},
		{doc.HTML, "Link.md", "missing Link.md"},
		{doc.Markdown, "Link.md", "unchecked Link.md"},
		{doc.Wikilink, "[[link]]", "unchecked link"},
		{doc.Wikilink, "[[Sub/Link#x]]", "unchecked Sub/Link"},
		{doc.Embed, "[[Link.png]]", "unchecked Link.png"},
		{doc.Embed, "[[shared]]", "unchecked shared"},
		{doc.Embed, "[[Sub/Shared/b.png]]", "unchecked Sub/Shared/b.png"},
		{doc.Embed, "[[Link.pdf]]", "missing Link.pdf"},
		{doc.Embed, "[[/link.png]]", "missing link.png"},
		{doc.Embed, "[[pic.png]]", "file pic.png"},
	})
	checkRows(t, c, document(t, c, "vault", "sub/a.md"), []row{
		{doc.Wikilink, "[[./link]]", "unchecked sub/link"},
		{doc.Embed, "[[./shared/b.png]]", "unchecked sub/shared/b.png"},
		{doc.Embed, "[[shared/b.png]]", "unchecked sub/shared/b.png"},
		{doc.Wikilink, "[[../Link]]", "missing Link"},
	})
}

// Another source knows what is behind a symbolic link or a submodule only when it
// has its root there.
func TestResolveOverlappingSources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "---\nid: a\n---\n", "sub/b.md": "", "sub/c.md": hidden})
	c := readCorpus(t, config.Source{Name: "sub", Path: filepath.Join(dir, "sub")},
		config.Source{Name: "all", Path: dir, Exclude: []string{"a.md"}},
		config.Source{Name: "again", Path: dir})
	checkRows(t, c, document(t, c, "again", "sub/b.md"), []row{
		{target: "b.md", want: "again:sub/b.md"},
		{target: "c.md", want: "missing sub/c.md"},
	})
	checkRows(t, c, document(t, c, "all", "sub/b.md"), []row{
		{target: "../a.md", want: "again:a.md"}, // Its own source leaves it out.
		{target: "b.md", want: "all:sub/b.md"},
		{doc.Wikilink, "[[../a]]", "again:a.md"},
		{doc.Wikilink, "[[./b]]", "all:sub/b.md"},
		{doc.Wikilink, "[[./c]]", "missing sub/c"},
	})
	checkRows(t, c, document(t, c, "sub", "b.md"), []row{{target: "b.md", want: "sub:b.md"}})

	// The commit of the outer source has no entry for a link that the inner one has.
	dir = t.TempDir()
	write(t, dir, map[string]string{"note.md": "", "inner/old.png": "x"})
	for _, args := range [][]string{{"init", "-q"}, {"add", "."}, {"commit", "-q", "-m", "test"}} {
		cmd := exec.CommandContext(t.Context(), "git", append([]string{"-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
		cmd.Dir = dir
		cmd.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") })
		cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
			// A commit can start a maintenance process that still writes when the test removes the directory.
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, output)
		}
	}
	write(t, dir, map[string]string{"far/b.md": "", "inner/in.md": "", "inner/new.png": "x", "other/a.md": ""})
	if err := os.Remove(filepath.Join(dir, "inner", "old.png")); err != nil {
		t.Fatal(err)
	}
	symlink(t, filepath.Join("..", "far"), filepath.Join(dir, "inner", "link"))
	inner := config.Source{Name: "inner", Path: filepath.Join(dir, "inner")}
	outer := config.Source{Name: "outer", Path: dir, Git: true}
	other := config.Source{Name: "other", Path: filepath.Join(dir, "other")}
	for _, sources := range [][]config.Source{{outer, inner, other}, {inner, outer, other}} {
		c = readCorpus(t, sources...)
		checkRows(t, c, document(t, c, "inner", "in.md"), []row{
			{target: "link/b.md", want: "unchecked link/b.md"},
			{target: "link/p.png", want: "unchecked link/p.png"},
			{target: "link", want: "unchecked link"},
			{target: "gone.md", want: "missing gone.md"},
			{doc.Wikilink, "[[./old.png]]", "file old.png"},
		})
		checkRows(t, c, document(t, c, "outer", "note.md"), []row{
			{doc.Wikilink, "[[./inner/link/p.png]]", "unchecked inner/link/p.png"},
			{doc.Wikilink, "[[inner/link/b]]", "unchecked inner/link/b"},
			{doc.Wikilink, "[[./inner/new.png]]", "file inner/new.png"},
			{doc.Wikilink, "[[./inner/old.png]]", "file inner/old.png"},
			{doc.Wikilink, "[[./inner/gone.png]]", "missing inner/gone.png"},
			{doc.Wikilink, "[[./inner/]]", "missing inner/"},
			{doc.Wikilink, "[[./inner/in]]", "inner:in.md"},
		})
	}
	checkRows(t, c, document(t, c, "other", "a.md"), []row{{target: "../inner/link/b.md", want: "unchecked link/b.md"}})
}

// A hidden, an excluded and a missing document must give the same results.
func TestHiddenIsLikeMissing(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"Home.md": "", "other/Tide.md": "---\naliases: [Shared]\n---\n", "img/tide.png": "x", "img/pay": "x", "img/chart.png": "x",
	})
	secret := map[string]string{
		"hr/Pay.md":     hidden,
		"hr/chart.md":   "---\nstatus: draft\n---\n",
		"hr/Tide.md":    "---\nstatus: draft\naliases: [Shared]\n---\n# Gone\n",
		"hr/Unclear.md": "---\nstatus: draft\n---\na %%x\n",
	}
	var links []doc.Link
	for _, target := range []string{"hr", "hr/", "hr/Pay.md", "hr/Pay.md#pay", "hr/Pay.md#none", "/hr/Pay.md", "Pay.md", "Pay", "pay", "hr/Pay", "hr/chart.md",
		"chart.md", "chart", "hr/Tide.md", "hr/Tide.md#gone", "Tide.md", "Tide.md#gone", "hr/Unclear.md", "hr/Pay.md/x.png", "Payroll", "Shared",
		"./hr/Pay", "./hr/pay.md#^p1", "./hr/", "./hr/Unclear"} {
		for _, form := range []doc.LinkForm{doc.Markdown, doc.Image, doc.HTML} {
			links = append(links, doc.Link{Form: form, Target: target})
		}
		for _, form := range []doc.LinkForm{doc.Wikilink, doc.Embed} {
			links = append(links, doc.Link{Form: form, Target: "[[" + target + "]]"})
		}
	}
	links = append(links, doc.Link{Form: doc.Wikilink, Target: "[[Pay#^p1]]"})

	for _, obsidian := range []bool{false, true} {
		results := func(exclude ...string) (list []check.Target) {
			c := readCorpus(t, config.Source{Name: "vault", Path: dir, Obsidian: obsidian, Exclude: exclude})
			if c.Incomplete {
				t.Error("a document that nobody may see makes the corpus incomplete")
			}
			from := document(t, c, "vault", "Home.md")
			for _, link := range links {
				list = append(list, c.Resolve(from, link))
			}
			return list
		}
		if err := os.RemoveAll(filepath.Join(dir, "hr")); err != nil {
			t.Fatal(err)
		}
		missing := results()
		write(t, dir, secret)
		for name, got := range map[string][]check.Target{"hidden": results(), "excluded": results("hr/**")} {
			for i, link := range links {
				if !reflect.DeepEqual(got[i], missing[i]) {
					t.Errorf("obsidian %t: %+v: %s gives %q, missing gives %q", obsidian, link, name, show(got[i]), show(missing[i]))
				}
			}
		}
		at := slices.Index(links, doc.Link{Form: doc.Wikilink, Target: "[[Shared]]"})
		if got := show(missing[at]); got != "vault:other/Tide.md" {
			t.Errorf("[[Shared]] = %q, want the visible document", got)
		}
	}
}

// The root of a source is a directory like the others.
func TestResolveTheRootOfASource(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"docs/a.md": "", "pages/sub/b.md": "", "hidden/pay.md": hidden, "excluded/x.md": "", "images/plan.png": "x",
		"outer/inner/sub/c.md": "",
	})
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	sources := []config.Source{{Name: "inner", Path: filepath.Join(dir, "outer", "inner")}}
	for _, name := range []string{"docs", "pages", "hidden", "excluded", "images", "empty", "outer"} {
		sources = append(sources, config.Source{Name: name, Path: filepath.Join(dir, name), Exclude: []string{"x.md"}})
	}
	c := readCorpus(t, sources...)
	checkRows(t, c, document(t, c, "docs", "a.md"), []row{
		{target: "../docs", want: "file ."},
		{target: "/", want: "file ."},
		{target: "../pages", want: "file ."},
		{target: "../images/", want: "file ."},
		{target: "../outer", want: "file ."},
		{target: "../outer/inner", want: "file ."},
		{target: "../hidden", want: "missing ."},
		{target: "../excluded", want: "missing ."},
		{target: "../empty", want: "missing ."},
	})
}

func TestResolveAgreesWithGet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"vault/Night rota.md":          "---\nid: rota.night\naliases: [Roster, Same id]\n---\nFirst ^top\n\n# Plan\n\n## Berth: one\n\nPara ^b-1\n\n# Other\n\n## Berth: one\n\nEnd ^t2\n",
		"vault/hr/Pay.md":              hidden,
		"vault/a/Same.md":              "a\n",
		"vault/b/Same.md":              "b\n",
		"vault/literal.md":             "---\nid: '[[Roster#None]]'\n---\n",
		"vault/old.md":                 "# A\r\rx ^cr \r\r# B %%c ^no%%\r",
		"vault/signs.md":               "# C\n\n# C++\n\n# !!!\n",
		"vault/\u0141\u00f3d\u017a.md": "",
		"vault/pic.png":                "x",
		"book/guide.md":                "---\ntitle: Harbour guide\naliases: [Same id]\n---\n# One\n\n# One\n\n[[x]] ^g\n",
		"book/list.txt":                "x\n",
	})
	sources := []config.Source{
		{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true},
		{Name: "book", Path: filepath.Join(dir, "book")},
	}
	c, rules := readCorpus(t, sources...), rulesFor(t, sources)
	var indexed []index.Source
	for _, s := range sources {
		commit, files, err := source.Read(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		indexed = append(indexed, index.Source{Name: s.Name, Commit: commit, Files: files, Obsidian: s.Obsidian})
	}
	path := filepath.Join(t.TempDir(), "index.db")
	if _, err := index.Build(t.Context(), path, "one", time.Now(), rules, indexed); err != nil {
		t.Fatal(err)
	}
	reader := read.New(path, "one", rules)
	from := document(t, c, "vault", "signs.md")
	seen := map[string]int{}
	for _, name := range []string{"Night rota", "night ROTA.md", "/Night rota", "x/Night rota", "rota.night", "Roster", "roster ", "Same", "a/Same", "Same id",
		"Pay", "hr/Pay", "pay", "Payroll", "old", "signs", "\u0141o\u0301dz\u0301", "pic.png", "guide", "guide.md", "book/guide", "Harbour guide", "list", "list.txt", "None", "|x"} {
		for _, anchor := range []string{"", "#", "#Plan", "#plan#berth one", "#Other#Berth: one", "#Berth: one|text", "#None", "#^top", "#^b-1", "#^t2", "#^no",
			"#^cr", "#C++", "#C?", "#!!!", "#One", "#one-1", "#^g", "#Pay", "#^p1"} {
			if name == "list.txt" && len(anchor) > 1 {
				continue // An anchor in a text file is not checked.
			}
			link := "[[" + name + anchor + "]]"
			got := c.Resolve(from, doc.Link{Form: doc.Wikilink, Target: link})
			answer, err := reader.Read(t.Context(), read.Request{Document: link})
			var agrees bool
			var result string
			switch {
			case err == nil:
				source, path, _, _ := index.ParseCitation(answer.Citation)
				result = "document"
				agrees = got.State == check.Resolved && got.Document != nil && !got.NoAnchor && got.Document.Source == source && got.Document.Path == path
			case errors.Is(err, read.ErrSection):
				result = "no section"
				agrees = got.State == check.Resolved && got.Document != nil && got.NoAnchor
			case errors.Is(err, read.ErrLink):
				result = "ambiguous"
				agrees = got.State == check.Ambiguous
			case errors.Is(err, policy.ErrNotFound):
				result = "not found"
				agrees = got.State == check.Missing || name == "pic.png" && got.State == check.Resolved && got.Document == nil
			default:
				t.Fatal(err)
			}
			seen[result]++
			if !agrees {
				t.Errorf("%s: %q, but get says %s %s", link, show(got), result, answer.Citation)
			}
		}
	}
	if len(seen) != 4 {
		t.Errorf("results of get: %v, want all four", seen)
	}
}

func TestReadDocuments(t *testing.T) {
	t.Parallel()
	c := corpus(t)
	var got []string
	for _, d := range c.Documents {
		got = append(got, d.Source+":"+d.Path)
	}
	want := []string{"book:docs/100%.md", "book:docs/a.md", "book:docs/cafe\u0301.md", "book:docs/plain.txt", "book:docs/za\u017c b.md", "book:top.md",
		"inner:in.md", "vault:Home.md", "vault:deep/Note.md", "vault:x/Twin.md", "vault:y/Twin.md"}
	if !slices.Equal(got, want) {
		t.Errorf("documents %q, want %q", got, want)
	}
	if a := document(t, c, "book", "docs/a.md"); a.ID != "doc.a" || a.Title != "Title of a" || !slices.Equal(a.Aliases, []string{"First"}) {
		t.Errorf("document %+v", a)
	}
}

func TestIncomplete(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text string
		want bool
	}{
		"complete":           {"[a](b.md)\n", false},
		"unclear":            {"a %%x\n", true},
		"unclear and hidden": {"---\nstatus: draft\n---\na %%x\n", false},
		"cut":                {strings.Repeat("x", 64<<10) + "\n[a](b.md)\n", true},
	} {
		dir := t.TempDir()
		write(t, dir, map[string]string{"a.md": tc.text})
		if got := readCorpus(t, config.Source{Name: "vault", Path: dir, Obsidian: true}).Incomplete; got != tc.want {
			t.Errorf("%s: incomplete %t, want %t", name, got, tc.want)
		}
	}
}

func TestReadErrors(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": ""})
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, tc := range []struct {
		ctx  context.Context
		path string
		want error
	}{
		{t.Context(), filepath.Join(dir, "gone"), os.ErrNotExist},
		{stopped, dir, context.Canceled},
	} {
		sources := []config.Source{{Name: "vault", Path: tc.path}}
		_, err := check.Read(tc.ctx, &config.Config{Sources: sources}, rulesFor(t, sources))
		if !errors.Is(err, tc.want) || !strings.HasPrefix(err.Error(), "source vault: ") {
			t.Errorf("error %v, want %v of the source vault", err, tc.want)
		}
	}
}

// race_test.go raises the limit.
var timeLimit = 20 * time.Second

// This test is not parallel, so that no other test of the package takes its time.
func TestResolveTime(t *testing.T) {
	if testing.Short() {
		t.Skip("5000 documents")
	}
	const documents = 5000
	dir := t.TempDir()
	files := map[string]string{}
	for i := range documents {
		var b strings.Builder
		fmt.Fprintf(&b, "# Note %d\n\n", i)
		for n := range 10 {
			to := (i*7 + n) % documents
			fmt.Fprintf(&b, "[a](n%d.md#note-%d) and [[n%d#Note %d]]\n", to, to, to, to)
		}
		files[fmt.Sprintf("n%d.md", i)] = b.String()
	}
	write(t, dir, files)
	start := time.Now()
	c := readCorpus(t, config.Source{Name: "vault", Path: dir, Obsidian: true})
	links := 0
	for _, d := range c.Documents {
		for _, link := range d.Links {
			links++
			if got := c.Resolve(d, link); got.Document == nil || got.NoAnchor {
				t.Fatalf("%s: %+v: %s", d.Path, link, show(got))
			}
		}
	}
	took := time.Since(start)
	t.Logf("%d links in %s", links, took)
	if links != documents*20 {
		t.Errorf("%d links, want %d", links, documents*20)
	}
	if took > timeLimit {
		t.Errorf("more than %s: %s", timeLimit, took)
	}
}

// The time for the links to the headings of one note must not be the number of the
// links times the number of the headings.
func TestResolveTimeOfLargeNote(t *testing.T) {
	if testing.Short() {
		t.Skip("32000 headings")
	}
	const parts = 16000
	var b strings.Builder
	for i := range parts {
		fmt.Fprintf(&b, "# Part %d\n\n## Steps\n\n[[#Part %d#Steps]] and [[#Steps!]]\n\n", i, i)
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": b.String()})
	start := time.Now()
	c := readCorpus(t, config.Source{Name: "vault", Path: dir, Obsidian: true})
	d := document(t, c, "vault", "a.md")
	if len(d.Links) != parts*2 {
		t.Fatalf("%d links, want %d", len(d.Links), parts*2)
	}
	for _, link := range d.Links {
		if got := c.Resolve(d, link); got.Document != d || got.NoAnchor {
			t.Fatalf("%+v: %s", link, show(got))
		}
	}
	if took := time.Since(start); took > timeLimit {
		t.Errorf("more than %s: %s", timeLimit, took)
	}
}
