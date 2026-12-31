package check_test

import (
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
)

func runCheck(t *testing.T, sources ...config.Source) check.Report {
	t.Helper()
	c := &config.Config{Sources: sources}
	rules := rulesFor(t, sources)
	corpus, err := check.Read(t.Context(), c, rules)
	if err != nil {
		t.Fatal(err)
	}
	report, err := check.Run(corpus, c, rules)
	if err != nil {
		t.Fatal(err)
	}
	return report
}

// lines writes each finding as "SOURCE:PATH:LINE RULE SUBJECT".
func lines(report check.Report) []string {
	var list []string
	for _, f := range report.Findings {
		list = append(list, fmt.Sprintf("%s:%s:%d %s %s", f.Source, f.Path, f.Line, f.Rule, f.Subject))
	}
	return list
}

func expect(t *testing.T, report check.Report, documents, unchecked int, want ...string) {
	t.Helper()
	if got := lines(report); !slices.Equal(got, want) {
		t.Errorf("findings\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
	if report.Documents != documents || report.Unchecked != unchecked || report.Incomplete {
		t.Errorf("documents %d, unchecked %d, incomplete %t, want %d and %d", report.Documents, report.Unchecked, report.Incomplete, documents, unchecked)
	}
}

func TestRunLinks(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{
		"book/good.md":   "# One\n\n[a](bad.md#two) ![b](a.png) <a href='#one'>c</a> [d](https://example.com/gone.md)\n",
		"book/a.png":     "x",
		"book/hidden.md": hidden,
		"book/bad.md": "# Two\n\n[z](gone.md) and [a](gone.md)\n[a](gone.md) ![b](gone.png)\n\n<a href='good.md#none'>c</a> [d](%67one.md?x#y)\n\n" +
			"`[a](gone.md)`\n\n```\n[a](gone.md)\n```\n\n<!-- [a](gone.md) -->\n\n[[Gone]] [e](hidden.md) [f](../../outside.md)\n",
		"vault/Home.md":   "# One\n\n[[Note]] [[Pic.png]] [[#One]]\n\n[[Gone]] ![[Gone.png]]\n[[Twin]] [[Note#None]] [[Home#^b]]\n",
		"vault/Note.md":   "[a](Twin.md)",
		"vault/Pic.png":   "x",
		"vault/x/Twin.md": "", "vault/y/Twin.md": "",
	})
	book := config.Source{Name: "book", Path: filepath.Join(dir, "book")}
	vault := config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true}
	report := runCheck(t, book, vault)
	expect(t, report, 6, 1,
		"book:bad.md:3 link-target gone.md",
		"book:bad.md:3 link-target gone.md",
		"book:bad.md:4 link-target gone.md",
		"book:bad.md:4 link-target gone.png",
		"book:bad.md:6 link-anchor good.md#none",
		"book:bad.md:6 link-target %67one.md?x#y",
		"book:bad.md:16 link-target hidden.md",
		"vault:Home.md:5 wikilink-target [[Gone.png]]",
		"vault:Home.md:5 wikilink-target [[Gone]]",
		"vault:Home.md:6 link-ambiguous [[Twin]]",
		"vault:Home.md:6 link-anchor [[Home#^b]]",
		"vault:Home.md:6 link-anchor [[Note#None]]",
		"vault:Note.md:1 link-ambiguous Twin.md",
	)
	messages := map[string]string{}
	for _, f := range report.Findings {
		messages[f.Rule] = f.Message
	}
	for rule, want := range map[string]string{
		"link-target":     "no visible document or file has this path",
		"link-anchor":     "the target has no such heading or anchor",
		"link-ambiguous":  "more than one document has this name",
		"wikilink-target": "no visible document has this name",
	} {
		if messages[rule] != want {
			t.Errorf("%s: %q, want %q", rule, messages[rule], want)
		}
	}

	// The settings are those of the source of the document with the link.
	book.Check.Off = map[string]bool{"link-target": true}
	book.Check.IgnoreLinks = []string{"good.md", "*"}
	vault.Check.IgnoreLinks = []string{"Gone", "Twin", "Note.md"}
	expect(t, runCheck(t, book, vault), 6, 1,
		"vault:Home.md:5 wikilink-target [[Gone.png]]",
		"vault:Home.md:6 link-anchor [[Home#^b]]",
		"vault:Note.md:1 link-ambiguous Twin.md",
	)
}

// The parent of the source has a name that nobody may see in a report.
func TestRunWithoutAFileBelowTheCurrentDirectory(t *testing.T) {
	dir := t.TempDir()
	write(t, dir, map[string]string{"book/docs/a.md": "[a](gone.md)", "book/b.md": "[a](gone.md)", "other/c.md": ""})
	source := config.Source{Name: "book", Path: filepath.Join(dir, "book")}
	for current, want := range map[string][]string{
		".":         {"book/b.md", "book/docs/a.md"},
		"book":      {"b.md", "docs/a.md"},
		"book/docs": {"", "a.md"},
		"other":     {"", ""},
	} {
		t.Chdir(filepath.Join(dir, filepath.FromSlash(current)))
		var got []string
		for _, f := range runCheck(t, source).Findings {
			got = append(got, f.File)
		}
		if !slices.Equal(got, want) {
			t.Errorf("in %s: files %q, want %q", current, got, want)
		}
	}
}

// Many references can name one long target. This test is not parallel, as TestResolveTime.
func TestRunTimeOfOneLongTarget(t *testing.T) {
	const paragraphs = 500
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "[a]: " + strings.Repeat("x/", 25_000) + "\n\n" + strings.Repeat(strings.Repeat("[a] ", 100)+"\n\n", paragraphs)})
	start := time.Now()
	report := runCheck(t, config.Source{Name: "book", Path: dir})
	took := time.Since(start)
	t.Logf("%d findings in %s", len(report.Findings), took)
	if len(report.Findings) != paragraphs*100 {
		t.Fatalf("%d findings, want %d", len(report.Findings), paragraphs*100)
	}
	if took > timeLimit/4 {
		t.Errorf("more than %s: %s", timeLimit/4, took)
	}
}
