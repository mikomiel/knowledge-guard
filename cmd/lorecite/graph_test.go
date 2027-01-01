package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	graphSettings = `index: index.db
sources:
  - {name: docs, path: docs}
  - {name: vault, path: vault, syntax: obsidian}
policy:
  status: {allow: [active]}
`
	cutNote        = "lorecite: book:a.md: a block, such as a table, has more than 64 KiB of text, and the rest of it was not read\n"
	incompleteNote = "lorecite: not all documents could be read as a whole, so this graph is incomplete. The command index names those that it skips\n"
)

func graphOf(t *testing.T, dir string) (stdout, stderr string) {
	t.Helper()
	var out, errs strings.Builder
	args := []string{"--config", filepath.Join(dir, "lorecite.yaml"), "graph", "--json"}
	if code := run(t.Context(), args, &out, &errs); code != 0 {
		t.Fatalf("exit code %d, stderr %q", code, errs.String())
	}
	return out.String(), errs.String()
}

func TestGraph(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": graphSettings,
		"docs/guide.md": "# Guide\n\n[faq](faq.md) [again](faq.md#questions) [self](#guide)\n\n" +
			"[anchor](faq.md#nothing) [gone](gone.md) [pay](pay.md)\n\n" +
			"![map](map.png) [web](https://example.com) [home](../vault/home.md)\n",
		"docs/map.png":    "x",
		"docs/faq.md":     "# Questions\n",
		"docs/ops/log.md": "[up](../guide.md) [out](../../other.md) [[no link here]]\n",
		"vault/home.md":   "[[rota]] [[a/rota]] [guide](../docs/guide.md)\n",
		"vault/a/rota.md": "[[home#{{title}}]]\n",
		"vault/b/rota.md": "x\n",
	})
	const want = `{"incomplete":false,` +
		`"metrics":{"documents":6,"links":{"resolved":9,"broken":4,"unchecked":1},"without_outgoing":2,"without_incoming":2},` +
		`"documents":[` +
		`{"source":"docs:faq.md","doc_id":"docs/faq.md","links_to":[],"linked_from":["docs:guide.md"],"broken":0},` +
		`{"source":"docs:guide.md","doc_id":"docs/guide.md","links_to":["docs:faq.md","vault:home.md"],"linked_from":["docs:ops/log.md","vault:home.md"],"broken":3},` +
		`{"source":"docs:ops/log.md","doc_id":"docs/ops/log.md","links_to":["docs:guide.md"],"linked_from":[],"broken":0},` +
		`{"source":"vault:a/rota.md","doc_id":"vault/a/rota.md","links_to":["vault:home.md"],"linked_from":["vault:home.md"],"broken":0},` +
		`{"source":"vault:b/rota.md","doc_id":"vault/b/rota.md","links_to":[],"linked_from":[],"broken":0},` +
		`{"source":"vault:home.md","doc_id":"vault/home.md","links_to":["docs:guide.md","vault:a/rota.md"],"linked_from":["docs:guide.md","vault:a/rota.md"],"broken":1}` +
		"]}\n"
	same := func(state string) {
		t.Helper()
		if stdout, stderr := graphOf(t, dir); stdout != want || stderr != "" {
			t.Errorf("%s: stderr %q, stdout\n%s\nwant\n%s", state, stderr, stdout, want)
		}
	}
	same("first run")
	same("second run")

	// A hidden document changes no byte, although it links to two documents and
	// guide.md links to it.
	writeFiles(t, dir, map[string]string{"docs/pay.md": "---\nid: pay\nstatus: draft\n---\n[faq](faq.md) [guide](guide.md)\n"})
	same("with a hidden document")

	writeFiles(t, dir, map[string]string{"lorecite.yaml": strings.Replace(graphSettings, "path: docs}", "path: docs, check: {"+
		"rules: {link-target: false, link-anchor: false, link-ambiguous: false, wikilink-target: false}, "+
		`ignore_links: ["**"]}}`, 1)})
	same("without rules")

	var out, errs strings.Builder
	const text = "documents: 6\nlinks resolved: 9\nlinks broken: 4\nlinks unchecked: 1\n" +
		"without outgoing links: 2\nwithout incoming links: 2\n"
	args := []string{"--config", filepath.Join(dir, "lorecite.yaml"), "graph"}
	if code := run(t.Context(), args, &out, &errs); code != 0 || out.String() != text || errs.Len() > 0 {
		t.Errorf("text: exit code %d, stderr %q, stdout %q", code, errs.String(), out.String())
	}

	writeFiles(t, dir, map[string]string{"docs/broken.md": "\xff\n"})
	stdout, stderr := graphOf(t, dir)
	if got := strings.Count(stdout, `"incomplete":true`); got != 7 || stderr != incompleteNote {
		t.Errorf("%d times incomplete, want 7, stderr %q, stdout %s", got, stderr, stdout)
	}
}

// A block of more than 64 KiB is cut, so its link is not read.
func TestGraphCutText(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: index.db\nsources: [{name: book, path: book}]\n",
		"book/a.md":     strings.Repeat("x", 64<<10) + "\n[b](b.md)\n",
		"book/b.md":     "b\n",
	})
	stdout, stderr := graphOf(t, dir)
	if got := strings.Count(stdout, `"incomplete":true`); got != 3 || stderr != cutNote+incompleteNote {
		t.Errorf("%d times incomplete, want 3, stderr %q, stdout %.500s", got, stderr, stdout)
	}
}

func TestGraphUncommitted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: index.db\nsources: [{name: book, path: book, git: true}]\n",
		"book/a.md":     "a\n",
	})
	book := filepath.Join(dir, "book")
	gitRun(t, book, "init", "-q")
	gitRun(t, book, "add", "-A")
	gitRun(t, book, "commit", "-q", "-m", "test")
	clean, stderr := graphOf(t, dir)
	if stderr != "" {
		t.Errorf("clean: stderr %q", stderr)
	}
	writeFiles(t, book, map[string]string{"new.md": "[a](a.md)\n"})
	const note = "lorecite: source book: there are changes that are not committed. This command reads the commit\n"
	if stdout, stderr := graphOf(t, dir); stdout != clean || stderr != note {
		t.Errorf("changed: stderr %q, stdout %s, want %s", stderr, stdout, clean)
	}
	if err := os.WriteFile(filepath.Join(book, ".git", "index"), []byte("damaged"), 0o600); err != nil {
		t.Fatal(err)
	}
	const unknown = "lorecite: source book: cannot check for changes that are not committed\n"
	if stdout, stderr := graphOf(t, dir); stdout != clean || stderr != unknown {
		t.Errorf("damaged: stderr %q, stdout %s", stderr, stdout)
	}
}

func TestGraphUsage(t *testing.T) {
	t.Parallel()
	var out, errs strings.Builder
	if code := run(t.Context(), []string{"graph", "--json", "extra"}, &out, &errs); code != 2 || out.Len() > 0 {
		t.Errorf("exit code %d, stdout %q", code, out.String())
	}
}
