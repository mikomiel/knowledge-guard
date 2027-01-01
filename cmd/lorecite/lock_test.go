package main

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/index"
)

// lockTest has one Git source with an index. A run stops in "git status", after it
// chose the commit, as long as the file hold is there.
type lockTest struct {
	*testing.T
	config, book, database string
}

func newLockTest(t *testing.T) lockTest {
	t.Helper()
	dir := t.TempDir()
	l := lockTest{t, filepath.Join(dir, "lorecite.yaml"), filepath.Join(dir, "book"), filepath.Join(dir, "new", "index.db")}
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: new/index.db\nsources: [{name: book, path: book, git: true, drift: {percent: 100}}]\n",
		"book/a.md":     "ferry\n", "book/b.md": "b\n", "book/c.md": "c\n",
	})
	gitRun(t, l.book, "init", "-q")
	gitRun(t, l.book, "add", "-A")
	gitRun(t, l.book, "commit", "-q", "-m", "test")
	l.index(t.Context(), 0, "")
	gitRun(t, l.book, "config", "filter.slow.clean", "echo >.git/started; while [ -e .git/hold ]; do sleep 0.1; done; cat")
	writeFiles(t, l.book, map[string]string{".git/info/attributes": "b.md filter=slow\n", ".git/hold": "", "b.md": "B\n"})
	t.Cleanup(l.remove)
	return l
}

// remove waits for the git process of a killed run: it can still write in the
// directory, and the cleanup of the test fails then. Git cannot make it again.
func (l lockTest) remove() {
	l.resume()
	err := os.RemoveAll(l.book)
	for end := time.Now().Add(20 * time.Second); err != nil && time.Now().Before(end); err = os.RemoveAll(l.book) {
		time.Sleep(10 * time.Millisecond)
	}
	if err != nil {
		l.Error(err)
	}
}

func (l lockTest) index(ctx context.Context, code int, message string) {
	l.Helper()
	var stdout, stderr strings.Builder
	if got := run(ctx, []string{"--config", l.config, "index"}, &stdout, &stderr); got != code || !strings.Contains(stderr.String(), message) {
		l.Errorf("index: exit code %d, stderr %q, want %d and %q", got, &stderr, code, message)
	}
}

// waitForPause lets only the first run stop: without a lock, a second one must end.
func (l lockTest) waitForPause() {
	l.Helper()
	for end := time.Now().Add(20 * time.Second); ; time.Sleep(10 * time.Millisecond) {
		if _, err := os.Stat(filepath.Join(l.book, ".git", "started")); err == nil {
			break
		}
		if time.Now().After(end) {
			l.Fatal("the run did not reach git status")
		}
	}
	gitRun(l.T, l.book, "config", "filter.slow.clean", "cat")
}

func (l lockTest) resume() { os.Remove(filepath.Join(l.book, ".git", "hold")) }

// refused checks that a run changes nothing now.
func (l lockTest) refused() {
	l.Helper()
	files := func() (all string) {
		for _, name := range []string{l.database, l.database + ".build.json"} {
			data, err := os.ReadFile(name)
			if err != nil {
				l.Fatal(err)
			}
			all += string(data)
		}
		return all
	}
	before := files()
	l.index(l.Context(), 1, "lorecite: another run of index works on ")
	if files() != before {
		l.Error("the refused run changed the index or the record")
	}
}

func (l lockTest) free(state string) {
	l.Helper()
	release, err := index.Lock(l.database)
	if err != nil {
		l.Fatalf("%s: %v", state, err)
	}
	release()
}

func TestSlowRunCannotBringBackAHiddenDocument(t *testing.T) {
	t.Parallel()
	l := newLockTest(t)
	done := make(chan struct{})
	go func() {
		defer close(done)
		l.index(t.Context(), 0, "")
	}()
	l.waitForPause()
	writeFiles(t, l.book, map[string]string{"a.md": "---\nstatus: draft\n---\nferry\n"})
	gitRun(t, l.book, "commit", "-q", "-m", "hide", "a.md")
	l.refused()
	l.resume()
	<-done

	l.index(t.Context(), 0, "")
	var stdout, stderr strings.Builder
	if code := run(t.Context(), []string{"--config", l.config, "search", "--json", "ferry"}, &stdout, &stderr); code != 0 || strings.Contains(stdout.String(), "a.md") {
		t.Errorf("search: exit code %d, stdout %s, stderr %q", code, &stdout, &stderr)
	}
}

func TestLockEndsWithTheRun(t *testing.T) {
	t.Parallel()
	l := newLockTest(t)
	l.free("success")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	l.index(ctx, 1, "interrupted")
	l.free("interrupted")

	// Before the kill, whose git process still uses the directory.
	git, moved := filepath.Join(l.book, ".git"), filepath.Join(l.book, "moved")
	if err := os.Rename(git, moved); err != nil {
		t.Fatal(err)
	}
	l.index(t.Context(), 1, "source book: ")
	l.free("failure")
	if err := os.Rename(moved, git); err != nil {
		t.Fatal(err)
	}

	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), executable, "--config", l.config, "index")
	cmd.Env = append(os.Environ(), "LORECITE_TEST_MAIN=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	l.waitForPause()
	l.refused()
	if err := cmd.Process.Kill(); err != nil {
		t.Fatal(err)
	}
	cmd.Wait() // It returns the kill as an error.
	// Its child git still runs here, so this also shows that git has no copy of the lock.
	l.free("killed")
	l.resume()
}
