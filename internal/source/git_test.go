package source_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/source"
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

// A repository can name a program that Git starts, and that program is not trusted.
func TestUncommittedKeepsSecretsFromFilters(t *testing.T) {
	out := filepath.ToSlash(t.TempDir())
	filter := func(name string) string { return "env > '" + out + "/" + name + "'; cat" }
	dir, _ := repository(t, map[string]string{"own.md": "a", "global.md": "a"})
	git(t, dir, "config", "filter.own.clean", filter("own"))
	home := t.TempDir()
	git(t, dir, "config", "--file", filepath.Join(home, ".gitconfig"), "filter.global.clean", filter("global"))
	write(t, dir, map[string]string{".gitattributes": "own.md filter=own\nglobal.md filter=global\n", "own.md": "b", "global.md": "b"})
	t.Setenv("HOME", home)
	t.Setenv("LORECITE_TOKEN", "not-a-secret-only-for-the-tests!")
	t.Setenv("LORECITE_TEST_UNKNOWN", "x")
	if n, err := source.Uncommitted(t.Context(), config.Source{Path: dir, Git: true}); err != nil || n != 2 {
		t.Fatalf("Uncommitted() = %d, %v, want 2", n, err)
	}
	// The second filter runs only when Git finds the configuration of the user,
	// which can also hold safe.directory.
	for _, name := range []string{"own", "global"} {
		text, err := os.ReadFile(filepath.Join(out, name))
		if err != nil {
			t.Fatalf("the filter did not run: %v", err)
		}
		environment := "\n" + string(text)
		for variable, want := range map[string]bool{"PATH": true, "HOME": true, "LORECITE_TOKEN": false, "LORECITE_TEST_UNKNOWN": false} {
			if got := strings.Contains(environment, "\n"+variable+"="); got != want {
				t.Errorf("the %s filter sees %s: %t, want %t", name, variable, got, want)
			}
		}
	}
}

// A link can lead to each file, so each change counts.
func TestHasChanges(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"top.png": "top", "docs/a.md": "a", "docs/draft.md": "a", "docs/plan.png": "plan", ".gitignore": "ignored.png\n"})
	s := config.Source{Path: filepath.Join(dir, "docs"), Git: true, Exclude: []string{"draft.md"}}
	check := func(state string, want bool) {
		t.Helper()
		if changed, err := source.HasChanges(t.Context(), s); err != nil || changed != want {
			t.Errorf("%s: HasChanges() = %v, %v, want %v", state, changed, err, want)
		}
	}
	check("clean", false)
	write(t, dir, map[string]string{"top.png": "2", "new.png": "new", "docs/ignored.png": "new"})
	check("other directory and ignored file", false)
	for _, step := range []struct{ name, text string }{{"docs/draft.md", "2"}, {"docs/new.png", "new"}, {"docs/plan.png", "2"}} {
		write(t, dir, map[string]string{step.name: step.text})
		check(step.name, true)
		git(t, dir, "stash", "push", "-q", "--include-untracked", "--", step.name)
		check("without "+step.name, false)
	}
	if err := os.Remove(filepath.Join(dir, "docs", "plan.png")); err != nil {
		t.Fatal(err)
	}
	check("deleted image", true)
	write(t, dir, map[string]string{".git/index": "broken"})
	if _, err := source.HasChanges(t.Context(), s); err == nil || !strings.HasPrefix(err.Error(), "git status: ") {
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

// The index has only files with content, so only their content counts.
func TestUncommittedKinds(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.md": "a", "b.md": "b", "c.md": "c"})
	link := func(name, target string) {
		t.Helper()
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Skip(err)
		}
	}
	remove := func(name string) {
		t.Helper()
		if err := os.Remove(filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	link("gone-link.md", "a.md")
	link("link.md", "a.md")
	link("both.md", "a.md")
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "-m", "links")
	for _, step := range []struct {
		name string
		do   func()
		want int
	}{
		{"mode in the Git index", func() { git(t, dir, "update-index", "--chmod=+x", "a.md") }, 0},
		{"new link", func() { link("new-link.md", "a.md") }, 0},
		{"new link in the Git index", func() { git(t, dir, "add", "new-link.md") }, 0},
		{"deleted link", func() { remove("gone-link.md") }, 0},
		{"content after the mode", func() { write(t, dir, map[string]string{"a.md": "2"}) }, 1},
		{"content in the Git index", func() { git(t, dir, "add", "a.md") }, 1},
		{"file becomes a link", func() { remove("b.md"); link("b.md", "a.md") }, 2},
		{"link becomes a file", func() { remove("link.md"); write(t, dir, map[string]string{"link.md": "text"}) }, 3},
		{"new file in the Git index", func() { write(t, dir, map[string]string{"new.md": "new"}); git(t, dir, "add", "new.md") }, 4},
		{"and deleted on the disk", func() { remove("new.md") }, 4},
		{"conflict of a file and of a link", func() {
			git(t, dir, "commit", "-q", "-a", "-m", "all") // Now only the conflict is left.
			git(t, dir, "checkout", "-q", "-b", "other", "HEAD~")
			write(t, dir, map[string]string{"c.md": "other"})
			remove("both.md")
			link("both.md", "b.md")
			git(t, dir, "commit", "-q", "-a", "-m", "other")
			git(t, dir, "checkout", "-q", "-")
			write(t, dir, map[string]string{"c.md": "ours"})
			remove("both.md")
			link("both.md", "c.md")
			git(t, dir, "commit", "-q", "-a", "-m", "ours")
			git(t, dir, "read-tree", "-m", "--aggressive", "HEAD~2", "HEAD", "other")
		}, 1},
	} {
		step.do()
		if n, err := source.Uncommitted(t.Context(), config.Source{Path: dir, Git: true}); err != nil || n != step.want {
			t.Errorf("%s: Uncommitted() = %d, %v, want %d", step.name, n, err, step.want)
		}
	}
}
