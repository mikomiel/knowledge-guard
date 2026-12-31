package main

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"strings"
	"testing"
)

func TestAcceptChange(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	config := filepath.Join(dir, "lorecite.yaml")
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": `index: index.db
sources:
  - {name: book, path: book, git: true}
  - {name: notes, path: notes, drift: {percent: 0, minimum: 1}}
  - {name: extra, path: extra, drift: {percent: 0, minimum: 1}}
`,
		"book/a.md": "a\n", "notes/a.md": "ferry\n", "extra/a.md": "ferry\n",
	})
	book := filepath.Join(dir, "book")
	gitRun(t, book, "init", "-q")
	gitRun(t, book, "add", "-A")
	gitRun(t, book, "commit", "-q", "-m", "test")
	commit := gitRun(t, book, "rev-parse", "HEAD")
	took := regexp.MustCompile(`time: .* s\n`)
	// One writer for both outputs shows their order.
	call := func(args ...string) (int, string) {
		var out strings.Builder
		code := run(t.Context(), append([]string{"--config", config}, args...), &out, &out)
		return code, took.ReplaceAllString(out.String(), "")
	}
	if code, out := call("index"); code != 0 {
		t.Fatalf("first build: exit code %d, output %q", code, out)
	}
	writeFiles(t, dir, map[string]string{"book/a.md": "changed\n",
		"notes/a.md": "ferry harbour\n", "notes/b.md": "ferry\n", "notes/c.md": "ferry\n", "extra/b.md": "ferry\n", "extra/c.md": "ferry\n"})

	report := func(notes, extra int) string {
		return fmt.Sprintf("source book: changed documents that are not committed, so the index does not have the change: 1\n"+
			"source book: 1 from commit %s\nsource notes: %d\nsource extra: %d\ndocuments: %d\nsections: %[4]d\n", commit, notes, extra, 1+notes+extra)
	}
	const (
		tooMuch = "lorecite: the number of documents changed too much. The new index is in use, but it is incomplete:\n"
		numbers = ": 1 documents before, 3 now, 1 in the index\n"
	)
	const advice = "Check each source. Accept its change only when it is right:\n"
	accept := func(source string) string {
		return fmt.Sprintf("%s --accept-change %s\n", indexCommand(config), source)
	}
	for _, step := range []struct {
		args       []string
		code       int
		want       string
		incomplete bool // in the answers after it
	}{
		{[]string{"index"}, 4, report(1, 1) + tooMuch + "source notes" + numbers + "source extra" + numbers +
			advice + accept("notes") + accept("extra"), true},
		{[]string{"index", "--accept-change", "notes"}, 4, report(3, 1) + tooMuch + "source extra" + numbers + advice + accept("extra"), true},
		{[]string{"get", "--json", "extra/b.md"}, 1, "lorecite: document not found\n", true},
		{[]string{"index", "--accept-change", "notes", "--accept-change", "extra"}, 0, report(3, 3), false},
		{[]string{"index"}, 0, report(3, 3), false},
	} {
		if code, out := call(step.args...); code != step.code || out != step.want {
			t.Errorf("%q: exit code %d, output\n%s\nwant %d and\n%s", step.args, code, out, step.code, step.want)
		}
		// Only the text of the new index has this word.
		_, found := call("search", "--json", "harbour")
		_, got := call("get", "--json", "extra/a.md")
		want := fmt.Sprintf(`"index_incomplete":%t`, step.incomplete)
		if !strings.Contains(found, `"citation":"notes:a.md"`) || !strings.Contains(found, want) || !strings.Contains(got, want) {
			t.Errorf("after %q: answers %s and %s, want %s", step.args, found, got, want)
		}
	}

	if err := os.Remove(filepath.Join(dir, "index.db")); err != nil {
		t.Fatal(err)
	}
	if code, out := call("index", "--accept-change", "no"); code != 2 || out != "--accept-change: no source has the name \"no\"\n"+usage+"\n" {
		t.Errorf("unknown name: exit code %d, output %q", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, "index.db")); !os.IsNotExist(err) {
		t.Errorf("an unknown name built an index, error %v", err)
	}
}

func TestQuote(t *testing.T) {
	t.Parallel()
	if got := quote(`C:\my notes\a.yaml`, true); got != `"C:\my notes\a.yaml"` {
		t.Errorf("Windows: %s", got)
	}
	const path = "/a b/$HOME `id` \"x\" it's \\ !.yaml"
	if got, want := quote(path, false), "'/a b/$HOME `id` \"x\" it'\\''s \\ !.yaml'"; got != want {
		t.Errorf("got %s, want %s", got, want)
	}
	if runtime.GOOS == "windows" {
		return
	}
	output, err := exec.CommandContext(t.Context(), "sh", "-c", "printf %s "+quote(path, false)).Output()
	if err != nil || string(output) != path {
		t.Errorf("the shell reads %q, error %v, want %q", output, err, path)
	}
}
