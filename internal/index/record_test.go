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
	report.Modified = mustBuild(t, path, newPolicy(t, nil)).Modified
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
	older := report.Modified
	report.Modified = mustBuild(t, path, newPolicy(t, nil)).Modified
	step("good build again", nil, true)
	if err := os.Rename(backup, path); err != nil {
		t.Fatal(err)
	}
	step("failure with an older index", failure, false)
	step("second failure with an older index", failure, false)

	// Two builds at the same time: the index of the second, the record of the first.
	report.Modified = mustBuild(t, path, newPolicy(t, nil)).Modified
	step("record of the index in use", nil, true)
	report.Modified = older
	step("record of a replaced index", nil, false)
	if err := os.Remove(path); err != nil {
		t.Fatal(err)
	}
	step("failure without an index", failure, false)
	if got := names(t, filepath.Dir(path)); len(got) != 1 {
		t.Errorf("files %q, want only the record", got)
	}
}

// The time identifies the index of a record, also for builds that end together.
func TestBuildsAtTheSameTimeHaveDifferentTimes(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("the clock can be too coarse for so many builds")
	}
	dir, rules := t.TempDir(), newPolicy(t, nil)
	seen := map[time.Time]bool{}
	var mu sync.Mutex
	var builds sync.WaitGroup
	for i := range 40 {
		builds.Go(func() {
			report, err := index.Build(t.Context(), filepath.Join(dir, fmt.Sprint(i)), fingerprint, time.Now(), rules, nil)
			mu.Lock()
			defer mu.Unlock()
			if err != nil || seen[report.Modified] {
				t.Errorf("Build() gives the time %v again, error %v", report.Modified, err)
			}
			seen[report.Modified] = true
		})
	}
	builds.Wait()
}

func TestRecordReplacesOnlyARecord(t *testing.T) {
	t.Parallel()
	for _, text := range []string{"", "mine", "{}", `{"index": "index.db"}`} {
		path := filepath.Join(t.TempDir(), "index.db")
		file := path + ".build.json"
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		err := index.WriteRecord(path, index.Report{}, nil)
		if got, _ := os.ReadFile(file); err == nil || string(got) != text {
			t.Errorf("file %q: error %v, now %q", text, err, got)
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
