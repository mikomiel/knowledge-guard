package source_test

import (
	"context"
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/source"
)

func readNames(t *testing.T, s config.Source, commit string) *source.Names {
	t.Helper()
	names, err := source.ReadNames(t.Context(), s, commit)
	if err != nil {
		t.Fatal(err)
	}
	return names
}

// answers compares what one method says about each path.
func answers(t *testing.T, method string, ask func(string) bool, want bool, paths ...string) {
	t.Helper()
	for _, path := range paths {
		if got := ask(path); got != want {
			t.Errorf("%s(%q) = %t, want %t", method, path, got, want)
		}
	}
}

func TestNames(t *testing.T) {
	t.Parallel()
	dir, commit := repository(t, map[string]string{
		"img.png": "x", ".github/workflows/ci.yml": "x", "a/b/Run.SH": "x",
		"cafe\u0301.png": "x", "z\u00fcrich/map.svg": "x", "mixed/a.md": "x", "mixed/b.png": "x",
		"docs/a.md": "x", "docs/b.MARKDOWN": "x", "docs/c.mdx": "x", "docs/d.txt": "x", "docs/.b.md": "x", "docs/.md": "x",
		"drafts/plan.md": "x", ".notes/a.md": "x", ".notes/deep/B.MD": "x",
	})
	if err := os.Mkdir(filepath.Join(dir, "empty"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, isGit := range []bool{false, true} {
		n := readNames(t, config.Source{Path: dir, Git: isGit, Exclude: []string{"drafts/**", "img.png"}}, commit)
		answers(t, "Has", n.Has, true, ".", "img.png", ".github", ".github/workflows/ci.yml", "a", "a/b", "a/b/Run.SH",
			"caf\u00e9.png", "cafe\u0301.png", "z\u00fcrich", "zu\u0308rich/map.svg", "mixed", "mixed/b.png")
		answers(t, "Has", n.Has, false, "", "IMG.png", "A/b", "a/b/run.sh", "Run.SH", "gone.png", "img.png/x", "empty",
			"mixed/a.md", "docs", "docs/a.md", "docs/b.MARKDOWN", "docs/c.mdx", "docs/d.txt", "docs/.b.md", "docs/.md",
			"drafts", "drafts/plan.md", ".notes", ".notes/a.md", ".notes/deep", ".notes/deep/B.MD")
		answers(t, "Attachment", n.Attachment, true, "img.png", "IMG.PNG", "run.sh", "A/B/run.sh",
			"CAF\u00c9.png", "ZU\u0308RICH/Map.svg", "map.svg", "ci.yml")
		answers(t, "Attachment", n.Attachment, false, "b/Run.SH", "a/b", "mixed", "gone.png",
			"a.md", "mixed/a.md", "plan.md", ".b.md", "b.md")
		answers(t, "Opaque", n.Opaque, false, ".", "img.png", "a/b", "docs", "docs/a.md", "gone/x")
	}
}

// A linked work tree has a file .git in place of the directory.
func TestNamesWithoutGitData(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"img.png": "x"})
	write(t, dir, map[string]string{"linked/.git": "x"})
	n := readNames(t, config.Source{Path: dir}, "")
	answers(t, "Has", n.Has, true, "img.png")
	answers(t, "Has", n.Has, false, ".git", ".git/HEAD", "linked", "linked/.git")
	answers(t, "Attachment", n.Attachment, false, "HEAD")
}

func TestNamesOfLinks(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	write(t, outside, map[string]string{"far.png": "x"})
	dir, _ := repository(t, map[string]string{"sub/img.png": "x", "only/a.md": "x", "notes/a.md": "x"})
	for name, target := range map[string]string{
		"file.png": filepath.Join("sub", "img.png"), "directory": "sub", "outside": outside,
		"only/link": filepath.Join("..", "sub"), "notes/link.MD": "a.md",
	} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Skip(err)
		}
	}
	commit := commitAll(t, dir)
	for _, isGit := range []bool{false, true} {
		n := readNames(t, config.Source{Path: dir, Git: isGit}, commit)
		answers(t, "Opaque", n.Opaque, true, "file.png", "directory", "directory/img.png", "outside",
			"outside/far.png", "outside/gone/x", "only/link", "notes/link.MD")
		answers(t, "Opaque", n.Opaque, false, "sub", "sub/img.png", "only", "notes", "notes/a.md", "File.png")
		answers(t, "Has", n.Has, true, "sub", "only")
		answers(t, "Has", n.Has, false, "file.png", "directory", "directory/img.png", "outside",
			"outside/far.png", "only/a.md", "notes", "notes/link.MD")
		answers(t, "Attachment", n.Attachment, false, "file.png", "far.png", "directory/img.png", "link.md")
	}
}

// A wikilink has only the base name of a file, or the path from the root of the source.
func TestNamesInWikilinks(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"sub/img.png": "x", "sub/a.md": "x", "top.png": "x"})
	for name, target := range map[string]string{"sub/Link.md": "a.md", "sub/Pic.png": "img.png", "sub/far": t.TempDir(), "sub/.md": "a.md"} {
		if err := os.Symlink(target, filepath.Join(dir, filepath.FromSlash(name))); err != nil {
			t.Skip(err)
		}
	}
	commit := commitAll(t, dir)
	for _, isGit := range []bool{false, true} {
		n := readNames(t, config.Source{Path: dir, Git: isGit}, commit)
		answers(t, "OpaqueName", n.OpaqueName, true, "link", "LINK.md", "pic.PNG", "far", "sub/link", "/Sub/Pic.png", "sub/FAR/gone.png")
		answers(t, "OpaqueName", n.OpaqueName, false, "", "pic", "/pic.png", "far/gone.png", "gone.png", "img.png", "a", "sub", "sub/a.md", "sub/gone", "/gone")
		answers(t, "Attachment", n.Attachment, true, "/top.png", "/sub/img.png")
		answers(t, "Attachment", n.Attachment, false, "/img.png", "pic.png")
	}
}

func TestNamesOfSubmodules(t *testing.T) {
	t.Parallel()
	dir, object := repository(t, nil)
	for _, name := range []string{"vendor/module", "notes/module.md"} {
		git(t, dir, "update-index", "--add", "--cacheinfo", "160000,"+object+","+name)
	}
	git(t, dir, "commit", "-q", "-m", "modules")
	n := readNames(t, config.Source{Path: dir, Git: true}, "HEAD")
	answers(t, "Opaque", n.Opaque, true, "vendor/module", "vendor/module/img.png", "notes/module.md")
	answers(t, "Opaque", n.Opaque, false, "vendor", "notes")
	answers(t, "Has", n.Has, true, "vendor")
	answers(t, "Has", n.Has, false, "vendor/module", "notes", "notes/module.md")
}

func TestNamesOfSubdirectory(t *testing.T) {
	t.Parallel()
	dir, commit := repository(t, map[string]string{"above.png": "x", "sub/in.png": "x"})
	for _, isGit := range []bool{false, true} {
		n := readNames(t, config.Source{Path: filepath.Join(dir, "sub"), Git: isGit}, commit)
		answers(t, "Has", n.Has, true, "in.png")
		answers(t, "Has", n.Has, false, "above.png", "../above.png", "sub", "sub/in.png")
		answers(t, "Attachment", n.Attachment, false, "above.png")
	}
}

func TestNamesOfCommit(t *testing.T) {
	t.Parallel()
	dir, commit := repository(t, map[string]string{"first.png": "x"})
	write(t, dir, map[string]string{"later.png": "x"})
	commitAll(t, dir)
	write(t, dir, map[string]string{"uncommitted.png": "x"})
	s := config.Source{Path: dir, Git: true}
	n := readNames(t, s, commit)
	answers(t, "Has", n.Has, true, "first.png")
	answers(t, "Has", n.Has, false, "later.png", "uncommitted.png")

	for _, unknown := range []string{"", strings.Repeat("1", 40)} {
		if _, err := source.ReadNames(t.Context(), s, unknown); err == nil {
			t.Errorf("commit %q gives no error", unknown)
		}
	}
}

func TestNamesErrors(t *testing.T) {
	t.Parallel()
	dir, commit := repository(t, map[string]string{"img.png": "x"})
	stopped, stop := context.WithCancel(t.Context())
	stop()
	for _, isGit := range []bool{false, true} {
		s := config.Source{Path: dir, Git: isGit}
		if _, err := source.ReadNames(stopped, s, commit); !errors.Is(err, context.Canceled) {
			t.Errorf("git %t: error = %v, want %v", isGit, err, context.Canceled)
		}
		s.Path = filepath.Join(dir, "gone")
		if _, err := source.ReadNames(t.Context(), s, commit); !errors.Is(err, os.ErrNotExist) {
			t.Errorf("git %t: error = %v, want %v", isGit, err, os.ErrNotExist)
		}
	}
}

// Git itself writes no such tree, but a repository can hold one.
func TestReadNamesInvalidPath(t *testing.T) {
	t.Parallel()
	dir, _ := repository(t, map[string]string{"a.png": "a"})
	object, err := hex.DecodeString(git(t, dir, "rev-parse", "HEAD:a.png"))
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, map[string]string{"tree": "100644 /data/a.png\x00" + string(object) + "120000 /link\x00" + string(object) + "100644 b.png\x00" + string(object)})
	tree := git(t, dir, "hash-object", "-t", "tree", "--literally", "-w", "tree")
	names, err := source.ReadNames(t.Context(), config.Source{Path: dir, Git: true}, git(t, dir, "commit-tree", "-m", "test", tree))
	if err != nil {
		t.Fatal(err)
	}
	if !names.Has("b.png") || names.Has("/data/a.png") || names.Has("/data") || names.Has("/") || names.Attachment("a.png") || names.Opaque("/link") {
		t.Errorf("names %+v, want only b.png", names)
	}
}
