//go:build unix && !darwin

// The file system of macOS refuses names that are not UTF-8.

package source_test

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/config"
)

func TestSpecialFiles(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	write(t, outside, map[string]string{"secret.md": "secret"})
	dir, _ := repository(t, map[string]string{
		`it's "quoted" $(x).md`: "quoted", "two\nlines.md": "x", `back\slash.md`: "x",
		"not-utf8-\xff.md": "x", "-rf.md": "option", "real.md": "real",
	})
	for name, target := range map[string]string{
		"file.md": filepath.Join(outside, "secret.md"), "directory": outside, "inside.md": "real.md",
	} {
		if err := os.Symlink(target, filepath.Join(dir, name)); err != nil {
			t.Fatal(err)
		}
	}
	commitAll(t, dir)
	if err := syscall.Mkfifo(filepath.Join(dir, "fifo.md"), 0o600); err != nil {
		t.Fatal(err)
	}
	want := map[string]string{
		`it's "quoted" $(x).md`: "quoted", "two\nlines.md": `!'\n'`, `back\slash.md`: `!'\\'`,
		"not-utf8-\xff.md": "!UTF-8", "-rf.md": "option", "real.md": "real",
	}
	for _, git := range []bool{false, true} {
		_, files := read(t, config.Source{Path: dir, Git: git})
		check(t, files, want)
	}
}

func TestUnreadable(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root can read every file")
	}
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "a", "closed.md": "x", "closed/b.md": "x"})
	for _, name := range []string{"closed.md", "closed"} {
		path := filepath.Join(dir, name)
		if err := os.Chmod(path, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(path, 0o700) })
	}
	_, files := read(t, config.Source{Path: dir})
	check(t, files, map[string]string{"a.md": "a", "closed": "!permission", "closed.md": "!permission"})
}
