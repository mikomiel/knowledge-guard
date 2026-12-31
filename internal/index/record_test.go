package index_test

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/source"
)

func TestRecord(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	file := path + ".build.json"
	report := index.Report{Hidden: map[policy.Reason]int{policy.ReasonStatus: 2}}
	for i := range 150 {
		report.Skipped = append(report.Skipped, index.Skipped{Source: "vault", Path: fmt.Sprintf("%d-\xff.md", i), Reason: strings.Repeat("\x01", 100_000)})
	}
	failure := &index.Failure{Time: time.Unix(1, 0).UTC(), Reason: strings.Repeat("x", 5000)}
	cut := index.Failure{Time: failure.Time, Reason: failure.Reason[:4096]}
	// step writes a record and checks what it says about the index and the failure.
	step := func(name string, failure *index.Failure, known bool) {
		t.Helper()
		if err := index.WriteRecord(path, report, failure); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		r, err := index.ReadRecord(path)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if (r.Failure == nil) != (failure == nil) || failure != nil && *r.Failure != cut {
			t.Errorf("%s: failure %+.60v, want %+.60v", name, r.Failure, cut)
		}
		if known && (r.Hidden[policy.ReasonStatus] != 2 || r.SkippedCount != 150 || len(r.Skipped) != 100 || r.Skipped[99].Path != "99-\ufffd.md") ||
			!known && (r.Hidden != nil || r.SkippedCount != 0 || len(r.Skipped) != 0) {
			t.Errorf("%s: hidden %v, %d skipped, %d in the list", name, r.Hidden, r.SkippedCount, len(r.Skipped))
		}
	}
	if _, err := index.ReadRecord(path); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("without a record: error %v", err)
	}
	step("failure of the first build", failure, false)
	report.Build = mustBuild(t, path, newPolicy(t, nil)).Build
	step("good build", nil, true)
	if info, err := os.Stat(file); err != nil || runtime.GOOS != "windows" && info.Mode().Perm() != 0o600 {
		t.Errorf("mode of the record: %v, error %v", info, err)
	}
	step("failure", failure, true)
	step("second failure", failure, true)
	step("next good build", nil, true)
	step("failure after a good build", failure, true)
	setAge := func(path string, age time.Duration) {
		t.Helper()
		if err := os.Chtimes(path, time.Time{}, time.Now().Add(-age)); err != nil {
			t.Fatal(err)
		}
	}
	// The index is newer when its build could not write the record.
	mustBuild(t, path, newPolicy(t, nil))
	setAge(path, time.Minute)
	setAge(file, time.Hour)
	if r, err := index.ReadRecord(path); err != nil || r.Failure != nil || r.Hidden != nil {
		t.Errorf("after a build without a record: %+.60v, error %v", r, err)
	}
	step("failure after a build without a record", failure, false)

	// The operator puts an older index file back.
	setAge(path, time.Hour)
	backup := path + ".backup"
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	older := report.Build
	report.Build = mustBuild(t, path, newPolicy(t, nil)).Build
	step("good build again", nil, true)
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	step("failure with an older index", failure, false)
	step("second failure with an older index", failure, false)

	// Two builds at the same time: the index of the second, the record of the first.
	report.Build = mustBuild(t, path, newPolicy(t, nil)).Build
	step("record of the index in use", nil, true)
	report.Build = older
	// The time of both files can be the same.
	setAge(path, 0)
	step("record of a replaced index", nil, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	step("failure without an index", failure, false)
	if got := names(t, filepath.Dir(path)); len(got) != 1 {
		t.Errorf("files %q, want only the record", got)
	}
}

// A run can be killed at any time.
func TestRecordThatIsCut(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	report := index.Report{Build: mustBuild(t, path, newPolicy(t, nil)).Build, Hidden: map[policy.Reason]int{}}
	for _, text := range []string{"", `{"format":"knowledge-guard build record"`, `{"format":"knowledge-guard build record"}]}`} {
		if err := os.WriteFile(path+".build.json", []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if r, err := index.ReadRecord(path); err != nil || r.Hidden != nil || r.Failure != nil {
			t.Errorf("record %q: %+v, error %v", text, r, err)
		}
		if err := index.WriteRecord(path, report, nil); err != nil {
			t.Errorf("record %q: %v", text, err)
		}
		if r, err := index.ReadRecord(path); err != nil || r.Hidden == nil {
			t.Errorf("after record %q: %+v, error %v", text, r, err)
		}
		if runtime.GOOS == "windows" {
			continue
		}
		// Other users can have the file open, for example after a checkout.
		if err := errors.Join(os.WriteFile(path+".build.json", []byte(text), 0o600), os.Chmod(path+".build.json", 0o640)); err != nil {
			t.Fatal(err)
		}
		err := index.WriteRecord(path, report, nil)
		if got, _ := os.ReadFile(path + ".build.json"); err == nil || string(got) != text {
			t.Errorf("record %q that others can read: error %v, now %.60q", text, err, got)
		}
		if err := os.Remove(path + ".build.json"); err != nil {
			t.Fatal(err)
		}
	}
}

// A checkout can change a file or a directory between the check and the write.
func TestRecordWhilePathsChange(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("an open file or directory cannot be moved on each system")
	}
	const name = "index.db.build.json"
	must := func(err error) {
		if err != nil {
			t.Error(err)
		}
	}
	dir, outside, empty := t.TempDir(), t.TempDir(), t.TempDir()
	cache, moved, mine := filepath.Join(dir, "cache"), filepath.Join(dir, "moved"), filepath.Join(dir, "mine")
	must(os.Mkdir(filepath.Join(dir, ".git"), 0o755))
	must(os.Mkdir(cache, 0o755))
	must(os.WriteFile(filepath.Join(outside, name), []byte("mine"), 0o600))
	var changes sync.WaitGroup
	done := make(chan struct{})
	changes.Go(func() {
		defer close(done)
		for range 300 {
			for _, target := range []string{outside, empty} {
				must(os.Rename(cache, moved))
				must(os.Symlink(target, cache))
				time.Sleep(50 * time.Microsecond)
				must(os.Remove(cache))
				must(os.Rename(moved, cache))
			}

			must(os.WriteFile(mine, []byte("mine"), 0o600))
			must(os.Rename(mine, filepath.Join(cache, name)))
			time.Sleep(200 * time.Microsecond)
			if got, err := os.ReadFile(filepath.Join(cache, name)); string(got) != "mine" {
				t.Errorf("the record replaced a file: %.60q, error %v", got, err)
			}
			must(os.Remove(filepath.Join(cache, name)))
			time.Sleep(50 * time.Microsecond)
		}
	})
	written := 0
	for running := true; running; {
		select {
		case <-done:
			running = false
		default:
			if index.WriteRecord(filepath.Join(cache, "index.db"), index.Report{}, nil) == nil {
				written++
			}
		}
	}
	changes.Wait()
	if got, err := os.ReadFile(filepath.Join(outside, name)); string(got) != "mine" || len(names(t, outside)) != 1 || len(names(t, empty)) != 0 || written == 0 {
		t.Errorf("outside of the checkout: %.60q in %q and %q, error %v, written %d times", got, names(t, outside), names(t, empty), err, written)
	}
}

// A checkout can put a file at the path of the index during a build.
func TestBuildKeepsAFileThatCameDuringIt(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	notes := index.Source{Name: "notes", Files: func(func(source.File, error) bool) {
		if err := os.WriteFile(path, []byte("mine"), 0o600); err != nil {
			t.Error(err)
		}
	}}
	_, err := index.Build(t.Context(), path, fingerprint, time.Now(), newPolicy(t, nil), []index.Source{notes})
	if got, _ := os.ReadFile(path); err == nil || string(got) != "mine" || len(names(t, filepath.Dir(path))) != 1 {
		t.Errorf("Build() error %v, now %.60q", err, got)
	}
}

func TestRecordReplacesOnlyARecord(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"mine", "{}", `{"index": "index.db"}`,
		`{"format":"knowledge-guard build record"}` + strings.Repeat(" ", 8<<20) + "mine"} {
		path := filepath.Join(t.TempDir(), "index.db")
		file := path + ".build.json"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		err := index.WriteRecord(path, index.Report{}, nil)
		if got, _ := os.ReadFile(file); err == nil || string(got) != text {
			t.Errorf("file %.60q: error %v, now %.60q", text, err, got)
		}
	}

	// A commit can put a link into a checkout, as the record or in its path.
	dir, target := t.TempDir(), t.TempDir()
	path := filepath.Join(dir, "index.db")
	if err := index.WriteRecord(filepath.Join(target, "index.db"), index.Report{}, nil); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(target, "index.db.build.json"), path+".build.json"); err != nil {
		t.Skip(err)
	}
	if err := os.Symlink(target, filepath.Join(dir, "cache")); err != nil {
		t.Skip(err)
	}
	if err := os.Mkdir(filepath.Join(dir, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{path, filepath.Join(dir, "cache", "index.db")} {
		if err := index.WriteRecord(path, index.Report{}, nil); err == nil || errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s: WriteRecord() follows or replaces a link, error %v", path, err)
		}
	}
}
