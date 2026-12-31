package source_test

import (
	"path/filepath"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/config"
)

// The patterns are on the path relative to the source, also below the top of a
// repository. A file that they leave out has no problem either.
func TestReadWithPatterns(t *testing.T) {
	t.Parallel()
	files := map[string]string{
		"docs/a.md": "a", "docs/b.txt": "b", "docs/templates/c.md": "c", "docs/d/drafts/e.md": "e",
		"docs/drafts/f#.md": "f", "docs/g.png": "g",
	}
	want := map[string]string{"a.md": "a"}
	patterns := config.Source{Include: []string{"**/*.md", "*.png"}, Exclude: []string{"templates/**", "**/drafts/**"}}

	t.Run("directory", func(t *testing.T) {
		t.Parallel()
		dir := t.TempDir()
		write(t, dir, files)
		s := patterns
		s.Path = filepath.Join(dir, "docs")
		_, got := read(t, s)
		check(t, got, want)
	})
	t.Run("git", func(t *testing.T) {
		t.Parallel()
		dir, _ := repository(t, files)
		s := patterns
		s.Path, s.Git = filepath.Join(dir, "docs"), true
		_, got := read(t, s)
		check(t, got, want)
	})
}
