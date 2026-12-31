package main

import (
	"encoding/json/v2"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// gitRun runs without the variables of a hook and without the settings of the user.
func gitRun(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", args...)
	cmd.Dir = dir
	cmd.Env = slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") })
	cmd.Env = append(cmd.Env, "GIT_CONFIG_GLOBAL="+os.DevNull, "GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Test", "GIT_AUTHOR_EMAIL=test@example.com",
		"GIT_COMMITTER_NAME=Test", "GIT_COMMITTER_EMAIL=test@example.com",
		// A commit must not start work in the background: it changes files in .git while a test reads them.
		"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false")
	output, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %q: %v\n%s", args, err, output)
	}
	return strings.TrimSpace(string(output))
}

func TestIndexNamesUncommittedChanges(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"knowledge-guard.yaml": "index: index.db\nsources: [{name: book, path: book, git: true}, {name: notes, path: notes}]\n",
		"book/a.md":            "a\n", "book/gone.md": "gone\n", "book/.gitignore": "ignored.md\n",
		"notes/b.md": "b\n",
	})
	book := filepath.Join(dir, "book")
	gitRun(t, book, "init", "-q")
	gitRun(t, book, "add", "-A")
	gitRun(t, book, "commit", "-q", "-m", "test")
	want := "source book: 2 from commit " + gitRun(t, book, "rev-parse", "HEAD") + "\nsource notes: 1\ndocuments: 3\n"
	index := func() (code int, stdout, stderr string) {
		var out, errs strings.Builder
		code = run(t.Context(), []string{"--config", filepath.Join(dir, "knowledge-guard.yaml"), "index"}, &out, &errs)
		return code, out.String(), errs.String()
	}
	check := func(state, note string) {
		t.Helper()
		if code, stdout, stderr := index(); code != 0 || !strings.HasPrefix(stdout, want) || stderr != note {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q, want %q and %q", state, code, stdout, stderr, want, note)
		}
	}
	const changes = "source book: changed documents that are not committed, so the index does not have the change: "

	check("clean", "")
	writeFiles(t, book, map[string]string{"ignored.md": "new\n"})
	check("ignored", "")
	writeFiles(t, book, map[string]string{"a.md": "changed\n"})
	check("changed", changes+"1\n")
	writeFiles(t, book, map[string]string{"new.md": "new\n"})
	check("new", changes+"2\n")
	if err := os.Remove(filepath.Join(book, "gone.md")); err != nil {
		t.Fatal(err)
	}
	check("deleted", changes+"3\n")

	// A warning does not take the number away.
	gitRun(t, book, "config", "filter.warn.clean", "printf 'trouble\\033[2J\\n' >&2; cat")
	writeFiles(t, book, map[string]string{".git/info/attributes": "a.md filter=warn\n", "a.md": "A\n"})
	// Git can run the filter more than once, so the warning can repeat.
	_, _, warned := index()
	const warning = "source book: cannot check for changes that are not committed: git status: trouble [2J"
	if !strings.HasPrefix(warned, warning) || !strings.HasSuffix(warned, "\n"+changes+"3\n") || strings.Count(warned, "\n") != 2 || strings.Contains(warned, "\x1b") {
		t.Errorf("warning: stderr %q", warned)
	}

	// A build that fails has no index, so it says nothing about one.
	writeFiles(t, dir, map[string]string{"index.db": "no index"})
	if code, _, stderr := index(); code != 1 || strings.Contains(stderr, "source book") {
		t.Errorf("failed build: exit code %d, stderr %q", code, stderr)
	}
	if err := os.Remove(filepath.Join(dir, "index.db")); err != nil {
		t.Fatal(err)
	}

	writeFiles(t, book, map[string]string{".git/index": "broken"})
	code, stdout, stderr := index()
	const failed = "source book: cannot check for changes that are not committed: git status: "
	if code != 0 || !strings.HasPrefix(stdout, want) || !strings.HasPrefix(stderr, failed) {
		t.Errorf("broken: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

// A commit after the start may not be in the index, so the time must not be later
// than the choice of the commit. "git status" runs after it, and here the filter
// makes it slow.
func TestStatusHasATimeBeforeTheCommitIsRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"knowledge-guard.yaml": "index: index.db\nsources: [{name: book, path: book, git: true}]\n",
		"book/a.md":            "a\n",
	})
	book := filepath.Join(dir, "book")
	gitRun(t, book, "init", "-q")
	gitRun(t, book, "add", "-A")
	gitRun(t, book, "commit", "-q", "-m", "test")
	gitRun(t, book, "config", "filter.slow.clean", "date +%s >>.git/started; sleep 1; cat")
	writeFiles(t, book, map[string]string{".git/info/attributes": "a.md filter=slow\n", "a.md": "A\n"})

	var stdout, stderr strings.Builder
	for _, args := range [][]string{{"index"}, {"status", "--json"}} {
		stdout.Reset()
		if code := run(t.Context(), append([]string{"--config", filepath.Join(dir, "knowledge-guard.yaml")}, args...), &stdout, &stderr); code != 0 {
			t.Fatalf("%q: exit code %d, stderr %q", args, code, &stderr)
		}
	}
	started, err := os.ReadFile(filepath.Join(book, ".git", "started"))
	if err != nil {
		t.Fatal(err) // The filter did not run, so the test would prove nothing.
	}
	first, _, _ := strings.Cut(string(started), "\n")
	seconds, err := strconv.ParseInt(first, 10, 64)
	if err != nil {
		t.Fatal(err)
	}
	var status struct {
		BuiltAt time.Time `json:"built_at"`
	}
	if err := json.Unmarshal([]byte(stdout.String()), &status); err != nil {
		t.Fatal(err)
	}
	if limit := time.Unix(seconds, 0); status.BuiltAt.IsZero() || status.BuiltAt.After(limit) {
		t.Errorf("built_at %v, want no time after %v", status.BuiltAt, limit)
	}
}
