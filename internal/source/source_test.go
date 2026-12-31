package source_test

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/config"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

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

// git runs with a configuration of its own, and without the variables of a hook,
// which could lead it to another repository.
func git(t *testing.T, dir string, args ...string) string {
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

// repository commits the files and returns the directory and the commit.
func repository(t *testing.T, files map[string]string) (dir, commit string) {
	t.Helper()
	dir = t.TempDir()
	git(t, dir, "init", "-q")
	write(t, dir, files)
	return dir, commitAll(t, dir)
}

func commitAll(t *testing.T, dir string) string {
	t.Helper()
	git(t, dir, "add", "-A")
	git(t, dir, "commit", "-q", "--allow-empty", "-m", "test")
	return git(t, dir, "rev-parse", "HEAD")
}

func read(t *testing.T, s config.Source) (string, []source.File) {
	t.Helper()
	commit, files, err := source.Read(t.Context(), s)
	if err != nil {
		t.Fatal(err)
	}
	var all []source.File
	for file, err := range files {
		if err != nil {
			t.Fatal(err)
		}
		all = append(all, file)
	}
	return commit, all
}

// check compares the texts by path. A wanted text that starts with "!" is a
// part of the expected problem.
func check(t *testing.T, files []source.File, want map[string]string) {
	t.Helper()
	if !slices.IsSortedFunc(files, func(a, b source.File) int { return strings.Compare(a.Path, b.Path) }) {
		t.Error("the files are not sorted by path")
	}
	seen := map[string]bool{}
	for _, f := range files {
		text, ok := want[f.Path]
		problem, isProblem := strings.CutPrefix(text, "!")
		switch {
		case !ok || seen[f.Path]:
			t.Errorf("unexpected file %q", f.Path)
		case isProblem && (f.Problem == "" || !strings.Contains(f.Problem, problem) || f.Text != nil):
			t.Errorf("%q: problem %q with %d bytes, want the problem %q", f.Path, f.Problem, len(f.Text), problem)
		case !isProblem && (f.Problem != "" || string(f.Text) != text):
			t.Errorf("%q = %.50q, problem %q, want %.50q", f.Path, f.Text, f.Problem, text)
		}
		seen[f.Path] = true
	}
	for path := range want {
		if !seen[path] {
			t.Errorf("no file %q", path)
		}
	}
}

func TestRead(t *testing.T) {
	t.Parallel()
	limit := strings.Repeat("a", 4<<20)
	files := map[string]string{
		"a.md": "one\r\n", "a/b.TXT": "", "a-b.mdx": "three", "przystań łodzi.markdown": "żółć\xff",
		"limit.md": limit, "large.md": limit + "a", "a#b.md": "x",
		"image.png": "x", ".hidden.md": "x", ".obsidian/a.md": "x", "a/.git2/b.md": "x",
	}
	want := map[string]string{
		"a.md": "one\r\n", "a/b.TXT": "", "a-b.mdx": "three", "przystań łodzi.markdown": "żółć\xff",
		"limit.md": limit, "large.md": "!4 MiB", "a#b.md": "!'#'",
	}

	t.Run("directory", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		write(t, dir, files)
		commit, got := read(t, config.Source{Path: dir})
		if commit != "" {
			t.Errorf("commit = %q, want none", commit)
		}
		check(t, got, want)
	})
	t.Run("git", func(t *testing.T) {
		t.Parallel()
		dir, head := repository(t, files)
		commit, got := read(t, config.Source{Path: dir, Git: true})
		if commit != head {
			t.Errorf("commit = %q, want %q", commit, head)
		}
		check(t, got, want)
	})
}

func TestMissingDirectory(t *testing.T) {
	t.Parallel()
	_, files, err := source.Read(t.Context(), config.Source{Path: filepath.Join(t.TempDir(), "gone")})
	if err != nil {
		t.Fatal(err)
	}
	var last error
	for _, err := range files {
		last = err
	}
	if last == nil {
		t.Error("a missing directory gives no error")
	}
}

func TestLinkInThePathOfTheSource(t *testing.T) {
	t.Parallel()
	secret, _ := repository(t, map[string]string{"docs/secret.md": "secret"})
	checkout, _ := repository(t, map[string]string{"real/docs/a.md": "a"})
	outside := t.TempDir()
	for link, target := range map[string]string{
		filepath.Join(checkout, "docs"):    filepath.Join(secret, "docs"),
		filepath.Join(checkout, "parent"):  secret,
		filepath.Join(checkout, "inside"):  filepath.Join("real", "docs"),
		filepath.Join(outside, "good"):     filepath.Join(checkout, "real"),
		filepath.Join(outside, "relative"): "good/../real/docs",
		filepath.Join(outside, "bad"):      filepath.Join(checkout, "docs"),
		filepath.Join(outside, "loop"):     "loop",
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Skip(err)
		}
	}
	commitAll(t, checkout)

	for _, git := range []bool{false, true} {
		for _, path := range []string{
			filepath.Join(checkout, "docs"), filepath.Join(checkout, "parent", "docs"), filepath.Join(checkout, "inside"),
			filepath.Join(outside, "bad"), filepath.Join(outside, "loop"),
		} {
			_, files, err := source.Read(t.Context(), config.Source{Path: path, Git: git})
			if err == nil {
				for file, last := range files {
					if err = last; err == nil {
						t.Errorf("%s, git %t: file %q", path, git, file.Path)
					}
				}
			}
			if err == nil || !strings.Contains(err.Error(), "link") {
				t.Errorf("%s, git %t: error = %v, want one about a link", path, git, err)
			}
		}
		for _, path := range []string{filepath.Join(outside, "good", "docs"), filepath.Join(outside, "relative")} {
			_, files := read(t, config.Source{Path: path, Git: git})
			check(t, files, map[string]string{"a.md": "a"})
		}
	}
}

func TestDirectoryReplacedByLink(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "a", "b/c/x.md": "open", ".private/c/x.md": "hidden"})
	_, sequence, err := source.Read(t.Context(), config.Source{Path: dir})
	if err != nil {
		t.Fatal(err)
	}
	var files []source.File
	for file, err := range sequence {
		if err != nil {
			t.Fatal(err)
		}
		if file.Path == "a.md" {
			if err := os.RemoveAll(filepath.Join(dir, "b")); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(".private", filepath.Join(dir, "b")); err != nil {
				t.Skip(err)
			}
		}
		files = append(files, file)
	}
	check(t, files, map[string]string{"a.md": "a", "b/c/x.md": "!replaced"})
}

func TestGitReadsOnlyTheCommit(t *testing.T) {
	t.Parallel()
	dir, head := repository(t, map[string]string{
		"top.md": "top", "docs/a.md": "a", "docs/gone.md": "gone", "docs/sub/b.md": "b",
		".gitattributes": "*.md text eol=crlf diff=upper\n", "docs/lines.md": "1\n2\n",
	})
	git(t, dir, "config", "diff.upper.textconv", "false")
	write(t, dir, map[string]string{"docs/a.md": "changed", "docs/new.md": "new", "docs/staged.md": "staged"})
	git(t, dir, "add", "docs/staged.md")
	if err := os.Remove(filepath.Join(dir, "docs", "gone.md")); err != nil {
		t.Fatal(err)
	}
	before := git(t, dir, "status", "--porcelain")

	commit, files := read(t, config.Source{Path: filepath.Join(dir, "docs"), Git: true})
	if commit != head {
		t.Errorf("commit = %q, want %q", commit, head)
	}
	check(t, files, map[string]string{"a.md": "a", "gone.md": "gone", "sub/b.md": "b", "lines.md": "1\n2\n"})
	if after := git(t, dir, "status", "--porcelain"); after != before {
		t.Errorf("status = %q, want %q", after, before)
	}

	// The commit is chosen once: a later one does not change the sequence.
	_, sequence, err := source.Read(t.Context(), config.Source{Path: dir, Git: true})
	if err != nil {
		t.Fatal(err)
	}
	commitAll(t, dir)
	for file, err := range sequence {
		if err != nil || file.Path == "docs/new.md" {
			t.Errorf("file %q, error %v after a new commit", file.Path, err)
		}
	}
}

func TestGitIgnoresReplacedObjects(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.md": "committed", "b.md": "other"})
	git(t, dir, "replace", git(t, dir, "rev-parse", "HEAD:a.md"), git(t, dir, "rev-parse", "HEAD:b.md"))
	_, files := read(t, config.Source{Path: dir, Git: true})
	check(t, files, map[string]string{"a.md": "committed", "b.md": "other"})
}

// Git itself writes no such tree, but a repository can hold one.
func TestGitAbsolutePath(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.md": "a"})
	object, err := hex.DecodeString(git(t, dir, "rev-parse", "HEAD:a.md"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"tree": "100644 /data/a.md\x00" + string(object) + "100644 b.md\x00" + string(object)})
	tree := git(t, dir, "hash-object", "-t", "tree", "--literally", "-w", "tree")
	git(t, dir, "update-ref", "HEAD", git(t, dir, "commit-tree", "-m", "test", tree))
	_, files := read(t, config.Source{Path: dir, Git: true})
	check(t, files, map[string]string{"/data/a.md": "!the path", "b.md": "a"})
}

func TestGitMissingObject(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.md": "a", "b.md": "b"})
	object := git(t, dir, "rev-parse", "HEAD:a.md")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}
	_, files := read(t, config.Source{Path: dir, Git: true})
	check(t, files, map[string]string{"a.md": "!not in the local repository", "b.md": "b"})
}

// A partial clone knows where a missing object is, and Git would load it.
func TestGitPartialClone(t *testing.T) {
	t.Parallel()
	origin, _ := repository(t, map[string]string{"a.md": "a"})
	git(t, origin, "config", "uploadpack.allowFilter", "true")
	dir := filepath.Join(t.TempDir(), "clone")
	git(t, origin, "clone", "-q", "--no-checkout", "--filter=blob:none", "file://"+filepath.ToSlash(origin), dir)
	missing := func() string { return git(t, dir, "rev-list", "--objects", "--missing=print", "HEAD") }
	before := missing()
	if !strings.Contains(before, "?") {
		t.Fatal("the clone has all objects")
	}
	// Git before 2.45 gives an error for the whole source.
	if _, files, err := source.Read(t.Context(), config.Source{Path: dir, Git: true}); err == nil {
		for file, err := range files {
			if err == nil && file.Problem == "" {
				t.Errorf("%s has a text", file.Path)
			}
		}
	}
	if after := missing(); after != before {
		t.Errorf("objects after the read:\n%s\nbefore:\n%s", after, before)
	}
}

func TestGitErrors(t *testing.T) {
	t.Parallel()
	empty := t.TempDir()
	git(t, empty, "init", "-q")
	untracked, first := repository(t, map[string]string{"a.md": "a"})
	// A submodule that was not loaded, with a commit that is in this repository.
	git(t, untracked, "update-index", "--add", "--cacheinfo", "160000,"+first+",module")
	git(t, untracked, "commit", "-q", "-m", "module")
	write(t, untracked, map[string]string{"new/a.md": "a"})
	if err := os.Mkdir(filepath.Join(untracked, "module"), 0o755); err != nil {
		t.Fatal(err)
	}
	sha256 := t.TempDir()
	git(t, sha256, "init", "-q", "--object-format=sha256")
	commitAll(t, sha256)
	// Git gives an empty prefix for each of these, as at the top of a repository.
	bare, _ := repository(t, map[string]string{"private.md": "x", "docs/a.md": "a"})
	git(t, bare, "config", "core.bare", "true")
	moved, _ := repository(t, map[string]string{"private.md": "x", "docs/a.md": "a"})
	git(t, moved, "config", "core.worktree", t.TempDir())

	for _, tc := range []struct{ name, dir, want string }{
		{"no repository", t.TempDir(), "not a git repository"},
		{"no commit", empty, "has no commit"},
		{"directory without a commit", filepath.Join(untracked, "new"), "not in the commit"},
		{"submodule", filepath.Join(untracked, "module"), "no directory in the commit"},
		{"SHA-256", sha256, "SHA-256"},
		{"core.bare", filepath.Join(bare, "docs"), "not in a Git work tree"},
		{"core.worktree", filepath.Join(moved, "docs"), "not in a Git work tree"},
		{"inside .git", filepath.Join(untracked, ".git", "refs"), "not in a Git work tree"},
	} {
		_, _, err := source.Read(t.Context(), config.Source{Path: tc.dir, Git: true})
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Read() = %v, want an error with %q", tc.name, err, tc.want)
		}
	}
}

// A Git that fails in the middle of a read is named by its subcommand.
func TestGitErrorNamesTheCommand(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"docs/a.md": "a"})
	object := git(t, dir, "rev-parse", "HEAD:docs")
	if err := os.Remove(filepath.Join(dir, ".git", "objects", object[:2], object[2:])); err != nil {
		t.Fatal(err)
	}
	_, files, err := source.Read(t.Context(), config.Source{Path: dir, Git: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, last := range files {
		err = last
	}
	if err == nil || !strings.HasPrefix(err.Error(), "git ls-tree: ") {
		t.Errorf("error = %v, want one of git ls-tree", err)
	}
}

func TestGitProgramMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	_, _, err := source.Read(t.Context(), config.Source{Path: t.TempDir(), Git: true})
	if err == nil || !strings.Contains(err.Error(), "the program git is missing") {
		t.Errorf("Read() = %v", err)
	}
}

// A Git hook starts its programs with these variables.
func TestGitEnvironmentOfTheCaller(t *testing.T) {
	dir, head := repository(t, map[string]string{"a.md": "a"})
	other, _ := repository(t, map[string]string{"b.md": "b"})
	t.Setenv("GIT_DIR", filepath.Join(other, ".git"))
	t.Setenv("GIT_WORK_TREE", other)
	t.Setenv("GIT_INDEX_FILE", filepath.Join(other, ".git", "index"))
	commit, files := read(t, config.Source{Path: dir, Git: true})
	if commit != head {
		t.Errorf("commit = %q, want %q", commit, head)
	}
	check(t, files, map[string]string{"a.md": "a"})
}

func TestStop(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for _, name := range []string{"a.md", "b.md", "c.md"} {
		files[name] = strings.Repeat(name, 1<<18) // More than a pipe holds.
	}
	dir, _ := repository(t, files)
	for _, s := range []config.Source{{Path: dir}, {Path: dir, Git: true}} {
		_, sequence, err := source.Read(t.Context(), s)
		if err != nil {
			t.Fatal(err)
		}
		for file, err := range sequence {
			if file.Path != "a.md" || err != nil {
				t.Errorf("first file %q, error %v", file.Path, err)
			}
			break
		}

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		_, sequence, err = source.Read(ctx, s)
		if err != nil {
			t.Fatal(err)
		}
		var last error
		for file, err := range sequence {
			cancel()
			last = err
			if err == nil && file.Path != "a.md" {
				t.Errorf("git %t: %s after the end of the context", s.Git, file.Path)
			}
		}
		if !errors.Is(last, context.Canceled) {
			t.Errorf("git %t: last error = %v, want %v", s.Git, last, context.Canceled)
		}
	}

	// These files need no reply from Git, only the list of names.
	names, _ := repository(t, map[string]string{"a#.md": "a", "b#.md": "b", "c#.md": "c"})
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	_, sequence, err := source.Read(ctx, config.Source{Path: names, Git: true})
	if err != nil {
		t.Fatal(err)
	}
	count := 0
	for _, err := range sequence {
		cancel()
		if err == nil {
			count++
		}
	}
	if count != 1 {
		t.Errorf("%d files, want 1 before the end of the context", count)
	}
}
