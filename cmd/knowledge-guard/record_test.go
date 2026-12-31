package main

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
)

func TestRecordOfTheLastBuild(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	const configuration = "index: index.db\nsources:\n  - {name: notes, path: notes, drift: {percent: 0, minimum: 1}}\n"
	writeFiles(t, dir, map[string]string{
		"knowledge-guard.yaml": configuration,
		"notes/a.md":           "ferry\n", "notes/hidden.md": "---\nstatus: draft\n---\nferry\n", "notes/b#.md": "ferry\n",
	})
	notes, away, database := filepath.Join(dir, "notes"), filepath.Join(dir, "away"), filepath.Join(dir, "index.db")
	call := func(ctx context.Context, args ...string) (code int, stdout, stderr string) {
		var out, errs strings.Builder
		code = run(ctx, append([]string{"--config", filepath.Join(dir, "knowledge-guard.yaml")}, args...), &out, &errs)
		return code, out.String(), errs.String()
	}
	move := func(from, to string) {
		t.Helper()
		if err := os.Rename(from, to); err != nil {
			t.Fatal(err)
		}
	}
	text := func() string {
		t.Helper()
		data, err := os.ReadFile(database + ".build.json")
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	// check runs index and then compares the failure in the record with its message.
	check := func(state string, code int, failure string) {
		t.Helper()
		start := time.Now()
		got, _, stderr := call(t.Context(), "index")
		record, err := index.ReadRecord(database)
		if err != nil {
			t.Fatalf("%s: %v", state, err)
		}
		if got != code || record.Hidden[policy.ReasonStatus] != 1 || record.SkippedCount != 1 || len(record.Skipped) != 1 || record.Skipped[0].Path != "b#.md" {
			t.Errorf("%s: exit code %d, stderr %q, record %+v", state, got, stderr, record)
		}
		if failure == "" {
			if record.Failure != nil {
				t.Errorf("%s: failure %+v", state, record.Failure)
			}
			return
		}
		if f := record.Failure; f == nil || !strings.Contains(f.Reason, failure) || f.Time.Before(start) || f.Time.After(time.Now()) ||
			stderr != "knowledge-guard: "+f.Reason+"\n" && !strings.Contains(stderr, "\x1b") {
			t.Errorf("%s: failure %+v, stderr %q, want %q", state, f, stderr, failure)
		}
	}
	interrupted := func() {
		t.Helper()
		before := text()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if code, _, stderr := call(ctx, "index"); code != 1 || stderr != "knowledge-guard: interrupted\n" || text() != before {
			t.Errorf("interrupted: exit code %d, stderr %q, record %s, want %s", code, stderr, text(), before)
		}
	}

	check("first build", 0, "")
	interrupted()
	answers := func() (all string) {
		for _, args := range [][]string{{"search", "--json", "ferry"}, {"get", "--json", "notes/a.md"}, {"collections", "--json"}, {"status", "--json"}} {
			_, stdout, stderr := call(t.Context(), args...)
			all += stdout + stderr
		}
		return all
	}
	want := answers()

	move(notes, away)
	check("missing directory", 1, "line 3: sources[0].path: ")
	interrupted()
	if code, stdout, stderr := call(t.Context(), "status", "--json"); code != 1 || stdout != "" || !strings.Contains(stderr, "sources[0].path") {
		t.Errorf("status without the directory: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	before := text()
	if code, _, stderr := call(t.Context(), "index", "--accept-change", "other"); code != 1 || !strings.Contains(stderr, `no source has the name "other"`) || text() != before {
		t.Errorf("unknown name: exit code %d, stderr %q, record %s, want %s", code, stderr, text(), before)
	}
	move(away, notes)
	if got := answers(); got != want {
		t.Errorf("answers after a failure %s\nwant %s", got, want)
	}
	writeFiles(t, dir, map[string]string{"knowledge-guard.yaml": strings.Replace(configuration, "path: notes", `path: "gone\e[2J"`, 1)})
	check("control character", 1, "gone [2J")
	writeFiles(t, dir, map[string]string{"knowledge-guard.yaml": strings.Replace(configuration, "path: notes", "path: notes, git: true", 1)})
	check("not a Git checkout", 1, "source notes: ")
	writeFiles(t, dir, map[string]string{"knowledge-guard.yaml": configuration})
	check("corrected", 0, "")

	writeFiles(t, notes, map[string]string{"c.md": "ferry\n", "d.md": "ferry\n"})
	check("blocked source", 1, "")

	// A record that cannot be written changes neither the exit code nor the index.
	writeFiles(t, dir, map[string]string{"index.db.build.json": "mine"})
	const note = "cannot write the record of this build: "
	if code, _, stderr := call(t.Context(), "index", "--accept-change", "notes"); code != 0 || !strings.Contains(stderr, note) || text() != "mine" {
		t.Errorf("foreign file: exit code %d, stderr %q, file %q", code, stderr, text())
	}
	if _, stdout, _ := call(t.Context(), "collections", "--json"); !strings.Contains(stdout, "3") {
		t.Errorf("foreign file: collections %s", stdout)
	}
	move(notes, away)
	if code, _, stderr := call(t.Context(), "index"); code != 1 || !strings.HasPrefix(stderr, note) || !strings.Contains(stderr, "\nknowledge-guard: ") {
		t.Errorf("foreign file and a failure: exit code %d, stderr %q", code, stderr)
	}
}

// The next build would take a new empty directory for a source without documents.
func TestRecordMakesNoSourceDirectory(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"knowledge-guard.yaml": "index: notes/index.db\nsources: [{name: notes, path: notes}]\n"})
	var stdout, stderr strings.Builder
	code := run(t.Context(), []string{"--config", filepath.Join(dir, "knowledge-guard.yaml"), "index"}, &stdout, &stderr)
	if _, err := os.Stat(filepath.Join(dir, "notes")); code != 1 || !os.IsNotExist(err) {
		t.Errorf("exit code %d, stderr %q, directory of the source: %v", code, &stderr, err)
	}
}
