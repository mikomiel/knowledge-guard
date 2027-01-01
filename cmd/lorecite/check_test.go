package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const checkConfig = "index: index.db\nsources: [{name: book, path: book}]\n"

func callCheck(ctx context.Context, dir string) (code int, stdout, stderr string) {
	var out, errs strings.Builder
	code = run(ctx, []string{"--config", filepath.Join(dir, "lorecite.yaml"), "check"}, &out, &errs)
	return code, out.String(), errs.String()
}

func TestCheck(t *testing.T) {
	t.Parallel()
	const (
		broken     = "---\nowner: [\n---\n"
		incomplete = "lorecite: not all documents could be read as a whole, so this check is incomplete. The command index names those that it skips\n"
		nothing    = "documents: 0\nunchecked links: 0\nfindings: 0\n"
		noDocument = "lorecite: there is no document to check\n"
	)
	cut := "| a |\n|---|\n" + strings.Repeat("| b |\n", 11<<10)
	for _, tc := range []struct {
		name           string
		config         string // checkConfig without it
		files          map[string]string
		code           int
		stdout, stderr string
	}{
		{name: "good", files: map[string]string{"book/a.md": "[a](a.md) [b](../b.md)\n"}, stdout: "documents: 1\nunchecked links: 1\nfindings: 0\n"},
		{name: "findings", files: map[string]string{"book/a.md": "[a](gone.md)\n", "book/b.md": "\n[a](a.md#none)\n"}, code: 1,
			stdout: "book:a.md:1: link-target: no visible document or file has this path: \"gone.md\"\n" +
				"book:b.md:2: link-anchor: the target has no such heading or anchor: \"a.md#none\"\n" +
				"documents: 2\nunchecked links: 0\nfindings: 2\n",
			stderr: "lorecite: the check found problems: 2\n"},
		{name: "fields", config: "index: index.db\nsources:\n  - name: book\n    path: book\n    check:\n      front_matter:\n" +
			"        - fields: {owner: {allow: [crew]}, kind: {pattern: 'a|b'}, date: {required: true}}\n",
			files: map[string]string{"book/a.md": "---\nowner: hunter2\nkind: hunter2\n---\n"}, code: 1,
			stdout: "book:a.md:1: field-required: the field is missing or empty: \"date\"\n" +
				"book:a.md:2: field-value: the value is not one of the allowed values: \"owner\"\n" +
				"book:a.md:3: field-value: the value does not match the pattern: \"kind\"\n" +
				"documents: 1\nunchecked links: 0\nfindings: 3\n",
			stderr: "lorecite: the check found problems: 3\n"},
		{name: "incomplete", files: map[string]string{"book/a.md": "", "book/b.md": broken}, code: 3,
			stdout: "documents: 1\nunchecked links: 0\nfindings: 0\nstatus: incomplete\n", stderr: incomplete},
		// Nobody may learn the name of the hidden one.
		{name: "cut text", files: map[string]string{"book/a.md": cut, "book/b.md": "---\nstatus: draft\n---\n" + cut}, code: 3,
			stdout: "documents: 1\nunchecked links: 0\nfindings: 0\nstatus: incomplete\n", stderr: cutNote + incomplete},
		{name: "incomplete with a finding", files: map[string]string{"book/a.md": "[a](b.md)", "book/b.md": broken}, code: 3,
			stdout: "book:a.md:1: link-target: no visible document or file has this path: \"b.md\"\n" +
				"documents: 1\nunchecked links: 0\nfindings: 1\nstatus: incomplete\n", stderr: incomplete},
		{name: "incomplete with rules that are off", config: "index: index.db\nsources:\n  - name: book\n    path: book\n    check:\n" +
			"      rules: {link-target: false, link-anchor: false, link-ambiguous: false, wikilink-target: false, field-required: false, field-value: false}\n",
			files: map[string]string{"book/a.md": "[a](b.md)", "book/b.md": broken}, code: 3,
			stdout: "documents: 1\nunchecked links: 0\nfindings: 0\nstatus: incomplete\n", stderr: incomplete},
		{name: "no document", files: map[string]string{"book/a.png": ""}, code: 3, stdout: nothing, stderr: noDocument},
		{name: "only a hidden document", files: map[string]string{"book/a.md": "---\nstatus: draft\n---\n[a](gone.md)\n"}, code: 3, stdout: nothing, stderr: noDocument},
		{name: "wrong configuration", config: "index: a.db\n", code: 3, stderr: ": sources: the key is missing\n"},
		{name: "no directory", code: 3}, // The words on stderr depend on the system.
	} {
		dir := t.TempDir()
		if tc.config == "" {
			tc.config = checkConfig
		}
		writeFiles(t, dir, map[string]string{"lorecite.yaml": tc.config})
		writeFiles(t, dir, tc.files)
		code, stdout, stderr := callCheck(t.Context(), dir)
		if code != tc.code || stdout != tc.stdout || !strings.HasSuffix(stderr, tc.stderr) || (stderr == "") != (tc.code == 0) {
			t.Errorf("%s: exit code %d, stdout %s, stderr %s", tc.name, code, stdout, stderr)
		}
		// The path of the temporary directory has the name of the test.
		if tc.files != nil && strings.Contains(stdout+stderr, t.Name()) {
			t.Errorf("%s: an absolute path in %s%s", tc.name, stdout, stderr)
		}
		if _, err := os.Stat(filepath.Join(dir, "index.db")); err == nil {
			t.Errorf("%s: check made an index", tc.name)
		}
	}
}

type brokenWriter struct{}

func (brokenWriter) Write([]byte) (int, error) { return 0, errors.New("the disk is full") }

func TestCheckThatDoesNotWork(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"lorecite.yaml": checkConfig, "book/a.md": "[a](gone.md)"})
	args := []string{"--config", filepath.Join(dir, "lorecite.yaml"), "check"}
	var stderr strings.Builder
	if code := run(t.Context(), args, brokenWriter{}, &stderr); code != 3 || stderr.String() != "lorecite: the disk is full\n" {
		t.Errorf("no output: exit code %d, stderr %q", code, &stderr)
	}
	stopped, stop := context.WithCancel(t.Context())
	stop()
	if code, stdout, stderr := callCheck(stopped, dir); code != 3 || stdout != "" || stderr != "lorecite: interrupted\n" {
		t.Errorf("after a signal: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, args := range [][]string{{"check", "a"}, {"check", "--json", "--sarif"}} {
		stderr.Reset()
		if code := run(t.Context(), args, &strings.Builder{}, &stderr); code != 2 || !strings.HasSuffix(stderr.String(), usage+"\n") {
			t.Errorf("%q: exit code %d, stderr %q", args, code, &stderr)
		}
	}
}

// stopAfterWrite sends the signal when the report is written.
type stopAfterWrite struct{ stop context.CancelFunc }

func (w stopAfterWrite) Write(p []byte) (int, error) {
	w.stop()
	return len(p), nil
}

func TestCheckInterruptedAfterTheReport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"lorecite.yaml": checkConfig, "book/a.md": ""})
	ctx, stop := context.WithCancel(t.Context())
	defer stop()
	var stderr strings.Builder
	if code := run(ctx, []string{"--config", filepath.Join(dir, "lorecite.yaml"), "check"}, stopAfterWrite{stop}, &stderr); code != 3 || stderr.String() != "lorecite: interrupted\n" {
		t.Errorf("exit code %d, stderr %q", code, &stderr)
	}
}

// A link to a hidden document is like a link to a missing one, and a hidden document
// that is wrong itself changes nothing.
func TestCheckKeepsHiddenDocuments(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: index.db\nsources:\n  - name: book\n    path: book\n    syntax: obsidian\n    check:\n      front_matter: [{fields: {owner: {required: true}}}]\n",
		"book/a.md":     "---\nowner: crew\n---\n[a](hr/pay.md#pay) [b](hr) [[pay]] [[Payroll]] [[pay#none]]\n",
	})
	code, stdout, stderr := callCheck(t.Context(), dir)
	if code != 1 || strings.Count(stdout, "\n") != 8 {
		t.Fatalf("exit code %d, stdout %s", code, stdout)
	}
	writeFiles(t, dir, map[string]string{"book/hr/pay.md": "---\nstatus: draft\naliases: [Payroll]\n---\n# Pay\n\n[a](gone.md) %%x\n"})
	if code2, stdout2, stderr2 := callCheck(t.Context(), dir); code2 != code || stdout2 != stdout || stderr2 != stderr {
		t.Errorf("exit code %d, stdout %s, stderr %s, want %d, %s, %s", code2, stdout2, stderr2, code, stdout, stderr)
	}
}

func TestCheckOfACommit(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: index.db\nsources: [{name: book, path: book, git: true}]\n",
		"book/a.md":     "[a](gone.md)\n",
	})
	book := filepath.Join(dir, "book")
	gitRun(t, book, "init", "-q")
	gitRun(t, book, "add", "-A")
	gitRun(t, book, "commit", "-q", "-m", "test")
	const found = "lorecite: the check found problems: 1\n"
	check := func(state, note string) {
		t.Helper()
		if code, stdout, stderr := callCheck(t.Context(), dir); code != 1 || !strings.HasPrefix(stdout, "book:a.md:1: link-target: ") || stderr != note+found {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q", state, code, stdout, stderr)
		}
	}
	check("clean", "")
	const note = "lorecite: source book: there are changes that are not committed. This command reads the commit\n"
	writeFiles(t, book, map[string]string{"plan.png": "new"})
	check("changed image", note)
	if err := os.Remove(filepath.Join(book, "plan.png")); err != nil {
		t.Fatal(err)
	}
	check("clean again", "")
	writeFiles(t, book, map[string]string{"a.md": "no link\n"})
	check("changed", note)
	writeFiles(t, book, map[string]string{".git/index": "broken"})
	check("broken", "lorecite: source book: cannot check for changes that are not committed\n")
}

// A path and a link come from the author of a document.
func TestCheckOfAHostileDocument(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml":         checkConfig,
		"book/a\u202e\u0085.md": "<a href='x\u202e\x1b[2J\nlorecite: fine\u2028'>a</a>\n\n[a](" + strings.Repeat("ł", 5000) + ")\n",
	})
	code, stdout, _ := callCheck(t.Context(), dir)
	if code != 1 || strings.Count(stdout, "\n") != 5 || len(stdout) > 1500 || !strings.Contains(stdout, `ł..."`) {
		t.Errorf("exit code %d, stdout %q", code, stdout)
	}
	if got := strings.ReplaceAll(stdout, "\n", ""); plain(got) != got {
		t.Errorf("a control character in %q", stdout)
	}
}
