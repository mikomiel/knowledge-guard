package source_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

func TestUncommitted(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{
		"top.md": "top", "docs/a.md": "a", "docs/gone.md": "gone", "docs/same.md": "same", "docs/draft.md": "draft", ".gitignore": "ignored.md\n",
	})
	s := config.Source{Path: filepath.Join(dir, "docs"), Git: true, Exclude: []string{"draft.md"}}
	check := func(want int) {
		t.Helper()
		if n, err := source.Uncommitted(t.Context(), s); err != nil || n != want {
			t.Errorf("Uncommitted() = %d, %v, want %d", n, err, want)
		}
	}
	check(0)
	// Only the mode of a file changes, so its text is the one in the commit.
	if err := os.Chmod(filepath.Join(dir, "docs", "a.md"), 0o700); err != nil {
		t.Fatal(err)
	}
	check(0)
	write(t, dir, map[string]string{
		"top.md": "2", "docs/a.md": "2", "docs/draft.md": "2", "docs/new/łódź x.md": "new", "docs/ignored.md": "new", "docs/plan.png": "new",
	})
	if err := os.Remove(filepath.Join(dir, "docs", "gone.md")); err != nil {
		t.Fatal(err)
	}
	git(t, dir, "rm", "-q", "--cached", "docs/a.md") // Now deleted and also new.
	git(t, dir, "mv", "docs/same.md", "docs/moved.md")

	marker := filepath.Join(t.TempDir(), "started")
	if runtime.GOOS != "windows" { // The program of the repository is a shell script.
		program := filepath.Join(t.TempDir(), "monitor")
		if err := os.WriteFile(program, []byte("#!/bin/sh\ntouch '"+marker+"'\n"), 0o700); err != nil {
			t.Fatal(err)
		}
		git(t, dir, "config", "core.fsmonitor", program)
	}
	check(5) // a.md, gone.md, the new one and both names of the renamed one
	if _, err := os.Stat(marker); err == nil {
		t.Error("the check started the program in core.fsmonitor")
	}

	if err := os.WriteFile(filepath.Join(dir, ".git", "index"), []byte("broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := source.Uncommitted(t.Context(), s); err == nil || !strings.HasPrefix(err.Error(), "git status: ") {
		t.Errorf("error = %v, want one of git status", err)
	}
}

// Git can leave out what it cannot read, and then it only warns.
func TestUncommittedWithWarning(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.md": "a"})
	// A filter is the portable way to make a successful "git status" warn.
	git(t, dir, "config", "filter.warn.clean", "echo trouble >&2; cat")
	write(t, dir, map[string]string{".git/info/attributes": "a.md filter=warn\n", "new.md": "new"})
	if err := os.Chtimes(filepath.Join(dir, "a.md"), time.Time{}, time.Unix(1, 0)); err != nil {
		t.Fatal(err)
	}
	n, err := source.Uncommitted(t.Context(), config.Source{Path: dir, Git: true})
	if n != 1 || err == nil || !strings.HasPrefix(err.Error(), "git status: trouble") {
		t.Errorf("Uncommitted() = %d, %v, want 1 and the warning", n, err)
	}
}
