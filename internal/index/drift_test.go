package index_test

import (
	"bytes"
	"database/sql"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

var usual = index.Limit{Percent: 30, Minimum: 20}

// numbered has the documents from <= i < to, each with its own marker.
func numbered(from, to int, front string) (list []source.File) {
	for i := from; i < to; i++ {
		list = append(list, file(fmt.Sprintf("d%03d.md", i), fmt.Sprintf("%smarker%03d\n", front, i)))
	}
	return list
}

func TestLimit(t *testing.T) {
	t.Parallel()
	for _, test := range []struct {
		before, now int
		limit       index.Limit
		blocked     bool
	}{
		{100, 130, usual, false}, // exactly the percent
		{100, 131, usual, true},
		{100, 70, usual, false},
		{100, 69, usual, true},
		{10, 30, usual, false}, // exactly the minimum
		{10, 31, usual, true},
		{100, 121, usual, false}, // over the minimum only
		{5, 0, usual, true},
		{5, 0, index.Limit{Percent: 1000000, Minimum: 1000000}, true},
		{0, 50, usual, false},
		{5, 6, index.Limit{}, true},
		{5, 5, index.Limit{}, false},
		{10, 99, index.Limit{Accept: true}, false},
		{10, 0, index.Limit{Accept: true}, false},
	} {
		path := filepath.Join(t.TempDir(), "index.db")
		for i, n := range []int{test.before, test.now} {
			report := mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(numbered(0, n, "")...), Limit: test.limit})
			if want := i == 1 && test.blocked; (len(report.Blocked) > 0) != want {
				t.Errorf("%d to %d with %+v: build %d blocked %+v, want %t", test.before, test.now, test.limit, i, report.Blocked, want)
			}
		}
	}
}

// Each step builds the index at the same path. The other source has a new document
// in each step, and nothing withholds it.
func TestLargeChange(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	const board = "---\naudience: board\n---\n"
	smaller := numbered(70, 120, "")
	hidden := append(numbered(0, 60, board), numbered(60, 100, "")...)
	blocked := func(before, now, indexed int) []index.Change {
		return []index.Change{{Source: "vault", Before: before, Now: now, Indexed: indexed}}
	}
	for _, step := range []struct {
		name     string
		files    []source.File
		accept   bool
		blocked  []index.Change
		from, to int // the documents in the index
	}{
		{"first build", numbered(0, 100, ""), false, nil, 0, 100},
		{"30 old and 20 new", smaller, false, blocked(100, 50, 30), 70, 100},
		{"second run", smaller, false, blocked(100, 50, 30), 70, 100},
		{"repaired", numbered(0, 100, ""), false, nil, 0, 100},
		{"60 are hidden now", hidden, false, blocked(100, 40, 40), 60, 100},
		{"accepted", hidden, true, nil, 60, 100},
		{"the accepted number counts", hidden, false, nil, 60, 100},
		{"growth", numbered(60, 200, ""), false, blocked(40, 140, 40), 60, 100},
		{"accepted growth", numbered(60, 200, ""), true, nil, 60, 200},
		{"none left", nil, false, blocked(140, 0, 0), 0, 0},
		{"none left, accepted", nil, true, nil, 0, 0},
	} {
		limit := usual
		limit.Accept = step.accept
		report := mustBuild(t, path, newPolicy(t, nil),
			index.Source{Name: "vault", Files: files(step.files...), Limit: limit},
			index.Source{Name: "handbook", Files: files(file(step.name+".md", "another source"), file("b.md", board)), Limit: usual})
		if !slices.Equal(report.Blocked, step.blocked) {
			t.Errorf("%s: blocked %+v, want %+v", step.name, report.Blocked, step.blocked)
		}
		// A second pass must not count twice.
		n := step.to - step.from
		hiddenNow := 1
		for _, f := range step.files {
			hiddenNow += bytes.Count(f.Text, []byte(board))
		}
		if want := []index.SourceReport{{Name: "vault", Documents: n}, {Name: "handbook", Documents: 1}}; !slices.Equal(report.Sources, want) ||
			report.Documents != n+1 || report.Sections != n+1 || report.Hidden[policy.ReasonAudience] != hiddenNow {
			t.Errorf("%s: report %+v, want %d and 1 documents and %d hidden", step.name, report, n, hiddenNow)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		for i := range 200 {
			if in := i >= step.from && i < step.to; bytes.Contains(data, fmt.Appendf(nil, "marker%03d", i)) != in {
				t.Errorf("%s: document %d is in the file: %t, want %t", step.name, i, !in, in)
			}
		}
		if !bytes.Contains(data, []byte("another source")) {
			t.Errorf("%s: the other source is missing", step.name)
		}
		r, err := index.Open(t.Context(), path, fingerprint)
		if err != nil {
			t.Fatal(err)
		}
		accepted, found := n, n
		if step.blocked != nil {
			accepted, found = step.blocked[0].Before, step.blocked[0].Now
		}
		var gotAccepted, gotFound int
		err = r.QueryRowContext(t.Context(), "SELECT accepted, found FROM sources WHERE name = 'vault'").Scan(&gotAccepted, &gotFound)
		if err != nil || gotAccepted != accepted || gotFound != found || r.Incomplete != (step.blocked != nil) {
			t.Errorf("%s: accepted %d, found %d, incomplete %t, error %v", step.name, gotAccepted, gotFound, r.Incomplete, err)
		}
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	}
}

// A withheld document must not take the id of a document in the index, in its own
// source or in a later one.
func TestWithheldDocumentHasNoID(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	build := func(vault ...source.File) index.Report {
		return mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(vault...)},
			index.Source{Name: "handbook", Files: files(file("h.md", "---\nid: two\n---\ntext\n"))})
	}
	old := file("b.md", "---\nid: one\n---\ntext\n")
	build(old)
	report := build(file("a.md", "---\nid: one\n---\nnew\n"), old, file("c.md", "---\nid: two\n---\nnew\n"), file("d.md", "\xff"))
	if want := []index.SourceReport{{Name: "vault", Documents: 1}, {Name: "handbook", Documents: 1}}; !slices.Equal(report.Sources, want) ||
		len(report.Skipped) != 1 || report.Skipped[0].Path != "d.md" || len(report.Blocked) != 1 || report.Blocked[0].Source != "vault" {
		t.Errorf("report %+v, want b.md and h.md in the index and only d.md skipped", report)
	}
}

// The wrong copies in the first source take the ids of the second one. This must not
// block the second source, whose own change is small.
func TestBlockedSourceDoesNotBlockTheNext(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "index.db")
	first := file("first.md", "text")
	var documents []source.File
	for i := range 60 {
		documents = append(documents, file(fmt.Sprintf("d%03d.md", i), fmt.Sprintf("---\nid: x%03d\n---\ntext\n", i)))
	}
	build := func(vault, handbook []source.File) index.Report {
		return mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(vault...), Limit: usual},
			index.Source{Name: "handbook", Files: files(handbook...), Limit: usual})
	}
	build([]source.File{first}, documents)
	report := build(append([]source.File{first}, documents...), append([]source.File{file("own.md", "text")}, documents...))
	if want := []index.Change{{Source: "vault", Before: 1, Now: 61, Indexed: 1}}; !slices.Equal(report.Blocked, want) || report.Sources[1].Documents != 61 {
		t.Errorf("report %+v, want blocked %+v and 61 documents of handbook", report, want)
	}
}

// Before is 100. Each case is what the first and the second pass read.
func TestWithheldNumber(t *testing.T) {
	t.Parallel()
	list := func(directory string, from, to int) (list []source.File) {
		for i := from; i < to; i++ {
			list = append(list, file(fmt.Sprintf("%s/d%03d.md", directory, i), fmt.Sprintf("---\nid: x%03d\n---\ntext\n", i)))
		}
		return list
	}
	copies := slices.Concat(list("a", 0, 40), list("notes", 0, 40), list("z", 0, 40))
	moved := slices.Concat(list("a", 0, 40), list("b", 0, 40))
	for _, test := range []struct {
		name          string
		first, second []source.File
		want          index.Change
	}{
		{"copies have the ids of indexed documents", copies, copies, index.Change{Source: "vault", Before: 100, Now: 40, Indexed: 40}},
		{"copies have the ids of withheld documents", moved, moved, index.Change{Source: "vault", Before: 100, Now: 40}},
		// The number is inside the limit in the second pass, but documents wait.
		{"files change during the build", nil, list("notes", 20, 110), index.Change{Source: "vault", Before: 100, Now: 90, Indexed: 80}},
	} {
		path := filepath.Join(t.TempDir(), "index.db")
		vault := index.Source{Name: "vault", Files: files(list("notes", 0, 100)...), Limit: usual}
		mustBuild(t, path, newPolicy(t, nil), vault)
		pass := 0
		vault.Files = func(yield func(source.File, error) bool) {
			pass++
			if pass == 1 {
				files(test.first...)(yield)
			} else {
				files(test.second...)(yield)
			}
		}
		if report := mustBuild(t, path, newPolicy(t, nil), vault); !slices.Equal(report.Blocked, []index.Change{test.want}) {
			t.Errorf("%s: blocked %+v, want %+v", test.name, report.Blocked, test.want)
		}
	}
}

func TestOldIndexWithoutNumbers(t *testing.T) {
	t.Parallel()
	change := func(statement string) func(*testing.T, string) {
		return func(t *testing.T, path string) {
			db, err := sql.Open("sqlite", path)
			if err != nil {
				t.Fatal(err)
			}
			defer db.Close()
			if _, err := db.Exec(statement); err != nil {
				t.Fatal(err)
			}
		}
	}
	for _, test := range []struct {
		name    string
		damage  func(*testing.T, string)
		blocked bool
	}{
		{"good index", func(*testing.T, string) {}, true},
		{"layout 6", change("ALTER TABLE meta DROP COLUMN built; UPDATE meta SET layout = 6"), true},
		{"missing table", change("DROP TABLE sources"), false},
		{"view in place of a table", change("DROP TABLE sources; CREATE VIEW sources AS SELECT 'vault' AS name, 100 AS accepted, 100 AS found"), false},
		{"damaged pages", func(t *testing.T, path string) {
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			copy(data[100:], strings.Repeat("x", len(data))) // The header stays.
			if err := os.WriteFile(path, data, 0o600); err != nil {
				t.Fatal(err)
			}
		}, false},
	} {
		path := filepath.Join(t.TempDir(), "index.db")
		build := func(n int) index.Report {
			return mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Files: files(numbered(0, n, "")...), Limit: usual})
		}
		build(100)
		test.damage(t, path)
		for range 2 { // The second build must not accept what the first one blocked.
			if report := build(10); (len(report.Blocked) > 0) != test.blocked || report.Documents != 10 {
				t.Errorf("%s: report %+v, want blocked %t", test.name, report, test.blocked)
			}
		}
	}
}

// Each pass takes an hour of the clock of the bubble. A change of a document after
// the start may not be in the index, so the time is the start of the first pass.
func TestTimeOfTheBuild(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		path := filepath.Join(t.TempDir(), "index.db")
		for _, n := range []int{100, 100, 10} { // The last build needs a second pass.
			passes := 0
			start := time.Now().UTC().Truncate(time.Second)
			mustBuild(t, path, newPolicy(t, nil), index.Source{Name: "vault", Limit: usual, Files: func(yield func(source.File, error) bool) {
				passes++
				time.Sleep(time.Hour)
				files(numbered(0, n, "")...)(yield)
			}})
			r, err := index.Open(t.Context(), path, fingerprint)
			if err != nil {
				t.Fatal(err)
			}
			if !r.Built.Equal(start) || r.Built.Location() != time.UTC || (passes == 2) != (n == 10) {
				t.Errorf("%d documents: built %v after %d passes, want %v", n, r.Built, passes, start)
			}
			if err := r.Close(); err != nil {
				t.Error(err)
			}
		}
	})
}
