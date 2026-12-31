package index_test

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/mikomiel/lorecite/internal/index"
)

func TestLock(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	for range 2 { // The second time, the file is there.
		release, err := index.Lock(path)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := index.Lock(path); err == nil {
			t.Error("a second Lock() has no error")
		}
		release()
	}
	info, err := os.Lstat(path + ".lock")
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != 0 || runtime.GOOS != "windows" && info.Mode() != 0o600 {
		t.Errorf("the file has %d bytes and mode %v", info.Size(), info.Mode())
	}
}

func TestLockChangesNoFile(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path, target, missing := filepath.Join(dir, "index.db"), filepath.Join(dir, "target"), filepath.Join(dir, "missing")
	if err := os.WriteFile(target, []byte("mine"), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, to := range []string{target, missing} {
		if err := os.Symlink(to, path+".lock"); err != nil {
			t.Skip(err)
		}
		if _, err := index.Lock(path); err == nil || !strings.Contains(err.Error(), path+".lock") {
			t.Errorf("Lock() with a link to %s: error %v, want one with the path", to, err)
		}
		if err := os.Remove(path + ".lock"); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Lstat(missing); !os.IsNotExist(err) {
		t.Errorf("Lock() made the target of the link, error %v", err)
	}
	if err := os.Rename(target, path+".lock"); err != nil {
		t.Fatal(err)
	}
	// Some file systems give each file such a mode.
	if err := os.Chmod(path+".lock", 0o644); err != nil {
		t.Fatal(err)
	}
	release, err := index.Lock(path)
	if err != nil {
		t.Fatal(err)
	}
	release()
	if got, err := os.ReadFile(path + ".lock"); string(got) != "mine" {
		t.Errorf("the file is now %q, error %v", got, err)
	}
}
