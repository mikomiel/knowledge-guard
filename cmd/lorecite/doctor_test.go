package main

import (
	"context"
	"database/sql"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
)

type doctorTest struct {
	*testing.T
	dir, config string
}

const notesOnly = "index: index.db\nsources:\n  - {name: notes, path: notes, drift: {percent: 0, minimum: 1}}\n"

func newDoctorTest(t *testing.T, configuration string, files map[string]string) doctorTest {
	t.Helper()
	dir := t.TempDir()
	d := doctorTest{t, dir, filepath.Join(dir, "my notes.yaml")}
	d.write(map[string]string{"my notes.yaml": configuration})
	d.write(files)
	return d
}

func (d doctorTest) write(files map[string]string) {
	d.Helper()
	writeFiles(d.T, d.dir, files)
}

func (d doctorTest) must(err error) {
	d.Helper()
	if err != nil {
		d.Fatal(err)
	}
}

func (d doctorTest) call(code int, args ...string) string {
	d.Helper()
	var stdout, stderr strings.Builder
	got := run(d.Context(), append([]string{"--config", d.config}, args...), &stdout, &stderr)
	status := map[int]string{1: "lorecite: the status of doctor is failure\n", 3: "lorecite: the status of doctor is warning\n"}[code]
	if got != code || args[0] == "doctor" && code != 2 && stderr.String() != status {
		d.Errorf("%q: exit code %d, want %d, stdout %s, stderr %s", args, got, code, &stdout, &stderr)
	}
	return stdout.String()
}

func (d doctorTest) files() map[string]string {
	d.Helper()
	files := map[string]string{}
	d.must(filepath.WalkDir(d.dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			files[path] = ""
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		text, err := os.ReadFile(path)
		files[path] = info.ModTime().String() + string(text)
		return err
	}))
	return files
}

// doctor runs both forms. Each pattern is for one line "status check source: message | next",
// in the order of the report. A check without a pattern must pass.
func (d doctorTest) doctor(state string, code int, want ...string) (diagnosis, string) {
	d.Helper()
	before := d.files()
	output, text := d.call(code, "doctor", "--json"), d.call(code, "doctor")
	if !maps.Equal(d.files(), before) {
		d.Errorf("%s: doctor changed the files", state)
	}
	var report diagnosis
	d.must(json.Unmarshal([]byte(output), &report))
	if status := map[int]string{0: "pass", 1: "failure", 3: "warning"}[code]; report.Status != status || !strings.HasSuffix(text, "status: "+status+"\n") {
		d.Errorf("%s: status %q, want %q, text %s", state, report.Status, status, text)
	}
	names := map[string]bool{}
	for _, c := range report.Checks {
		names[c.Check] = true
		if (c.Status == "pass") != (c.Next == "") || !strings.Contains(text, oneLine(c.Message)) || !strings.Contains(text, oneLine(c.Next)) {
			d.Errorf("%s: check %+v, text %s", state, c, text)
		}
		line := fmt.Sprintf("%s %s %s: %s | %s", c.Status, c.Check, c.Source, c.Message, c.Next)
		if len(want) > 0 && regexp.MustCompile("(?s)^"+want[0]).MatchString(line) {
			want = want[1:]
		} else if c.Status != "pass" {
			d.Errorf("%s: unexpected %q", state, line)
		}
	}
	if len(want) > 0 || len(names) != 8 {
		d.Errorf("%s: missing %q in %s", state, want, output)
	}
	if strings.Contains(output+text, "hunter2") {
		d.Errorf("%s: a private value in %s%s", state, output, text)
	}
	return report, text
}

func TestDoctor(t *testing.T) {
	t.Parallel()
	d := newDoctorTest(t, notesOnly, map[string]string{"notes/a.md": "ferry\n", "notes/hidden.md": "---\nstatus: draft\n---\n"})
	notes, away, database := filepath.Join(d.dir, "notes"), filepath.Join(d.dir, "away"), filepath.Join(d.dir, "index.db")
	command := regexp.QuoteMeta(indexCommand(d.config))
	broken := func(index string) []string {
		const reason = ": it needs the index "
		return []string{index, "not_verified build " + reason, "not_verified changes notes: it needs the index ", "not_verified documents " + reason, "not_verified skipped " + reason}
	}

	d.doctor("nothing built", 1, broken("failure index : there is no index file .*index.db \\| Run "+command+"$")...)
	d.call(0, "index")
	// The index file is newer than the start of its build.
	d.must(os.Chtimes(database, time.Time{}, time.Now().Add(time.Hour)))
	record, err := index.ReadRecord(database)
	d.must(err)
	d.must(index.WriteRecord(database, index.Report{Build: record.Build, Hidden: map[policy.Reason]int{policy.ReasonStatus: 1}, Digests: record.Digests}, nil))
	built := regexp.MustCompile(`"built_at":"([^"]+)"`).FindStringSubmatch(d.call(0, "status", "--json"))[1]
	d.doctor("good", 0, "pass configuration : sources: 1", "pass git : no source needs it", "pass source notes: documents: 2 ", "pass index ",
		"pass build : .*, which started at "+built+" ", "pass changes notes: ", `pass documents : in the index: 1, hidden \(status\): 1 `, "pass skipped ")

	// Such a run is not in the record, so no message may call this index the last build.
	d.write(map[string]string{"my notes.yaml": notesOnly + "x: 1\n"})
	d.call(1, "index")
	d.write(map[string]string{"my notes.yaml": notesOnly})
	d.doctor("failure without a record", 0, "pass configuration ", "pass git ", "pass source ", "pass index ", "pass build : the record names no failed build after the build of this index, ")

	good, err := os.ReadFile(database)
	d.must(err)
	d.write(map[string]string{"index.db": string(good[:len(good)/2])})
	d.doctor("damaged", 1, broken("failure index : the file .*index.db cannot be used: .* \\| Run "+command+"$")...)
	d.write(map[string]string{"index.db": "my text"})
	d.doctor("another file", 1, broken("failure index : the file .* cannot be used: .*index.db is not an index: choose another path, or remove the file when nothing needs it \\| Correct the problem with this file. Run "+command+"$")...)
	d.write(map[string]string{"index.db": string(good), "my notes.yaml": notesOnly + "policy: {audience: {allow: [crew]}}\n"})
	d.doctor("other configuration", 1, broken("failure index : the index was made with another configuration: .*index.db \\| Run .*MCP server again")...)
	d.write(map[string]string{"my notes.yaml": notesOnly})

	noDirectory := `failure configuration : .*sources\[0\].path: `
	const noSource, notRead = "failure source notes: it cannot be read: .* \\| Check the path ", "not_verified changes notes: the source was not read "
	d.must(os.Rename(notes, away))
	d.doctor("directory is missing", 1, noDirectory, "pass git ", noSource, "pass index ", "pass build ", notRead, "pass documents : in the index: 1, ", "pass skipped ")
	d.call(1, "index")
	d.doctor("failed build", 1, noDirectory, noSource, `failure build : the last build failed at 20\S+Z: .*path: .*\. Searches use the index from before it, but .* \| .*`+command, notRead)
	d.must(os.Rename(away, notes))
	const failedBuild = "failure build : the last build failed at "
	failed := failedBuild + `.*\. Searches use the index from before it \| `
	d.doctor("directory is back", 1, failed)

	// The numbers belong to the index of another build.
	numbers := []string{"not_verified changes notes: the documents of the last build are not known \\| .*index$", "not_verified documents : in the index: 1. The number of hidden documents is not known ", "not_verified skipped : the number"}
	otherBuild := func() {
		data, err := os.ReadFile(database)
		d.must(err)
		data[63] ^= 1 // the last byte of user_version, https://www.sqlite.org/fileformat2.html
		d.write(map[string]string{"index.db": string(data)})
		d.must(os.Chtimes(database, time.Time{}, time.Now().Add(-time.Hour)))
	}
	otherBuild()
	d.doctor("failure without numbers", 1, append([]string{failed}, numbers...)...)
	d.must(os.Remove(database))
	if _, text := d.doctor("failure without an index", 1, "failure index ", failedBuild, "not_verified changes ", "not_verified documents ", "not_verified skipped "); strings.Contains(text, "Searches use") {
		t.Errorf("no index, but %s", text)
	}
	d.call(0, "index")
	otherBuild()
	d.doctor("older index", 3, append([]string{"not_verified build : the record of the last build is damaged or does not belong to this index "}, numbers...)...)
	d.write(map[string]string{"index.db.build.json": "mine"})
	d.doctor("foreign record", 3, append([]string{"not_verified build : .* is not a record of a build: look at it, then move it "}, numbers...)...)
	d.must(os.Remove(database + ".build.json"))
	d.doctor("no record", 3, append([]string{"not_verified build : there is no record .*Run " + command}, numbers...)...)
	d.call(2, "doctor", "a")

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	var stdout, stderr strings.Builder
	if code := run(ctx, []string{"--config", d.config, "doctor"}, &stdout, &stderr); code != 1 || stdout.Len() > 0 || stderr.String() != "lorecite: interrupted\n" {
		t.Errorf("interrupted: exit code %d, stdout %q, stderr %q", code, &stdout, &stderr)
	}
}

func TestDoctorWithAWrongConfiguration(t *testing.T) {
	t.Setenv("LORECITE_TOKEN", "hunter2")
	d := newDoctorTest(t, "", nil)
	for _, tc := range []struct{ text, want string }{
		{notesOnly + "color: hunter2\n", "line 4: color: unknown key"},
		{"index: *hunter2\n", "line 1: write a value that starts with "},
		{strings.Replace(notesOnly, "path: notes", "path: notes, profile: hunter2", 1), "a source uses a profile that the file does not have"},
	} {
		d.write(map[string]string{"my notes.yaml": tc.text})
		want := []string{"failure configuration : .*" + tc.want}
		for _, name := range []string{"git", "source", "index", "build", "changes", "documents", "skipped"} {
			want = append(want, "not_verified "+name+" : there is no valid configuration ")
		}
		d.doctor(tc.want, 1, want...)
	}

	d.config = filepath.Join(d.dir, "k\xff.yaml")
	var report diagnosis
	d.must(json.Unmarshal([]byte(d.call(1, "doctor", "--json")), &report)) // It refuses invalid UTF-8.
}

func TestDoctorNamesSkippedDocuments(t *testing.T) {
	t.Parallel()
	d := newDoctorTest(t, notesOnly, map[string]string{"notes/a.md": "---\nstatus: draft\n---\n",
		"notes/#bad.md": "a\n", "notes/title.md": "---\ntitle: *hunter2\n---\n",
		"notes/type.md": "---\ntitle: !hunter2 a\n---\n", "notes/type2.md": "---\nstatus: !!hunter2 a\n---\n"})
	d.call(0, "index")
	empty := `warning documents : in the index: 0, hidden \(status\): 1. The index has no document of notes \| Check .* Then run lorecite `
	report, text := d.doctor("four", 3, empty, "warning skipped : not in the index: 4 ")
	documents := report.Checks[len(report.Checks)-1].Skipped
	if output := d.call(3, "doctor", "--json"); !strings.Contains(output, `"skipped":[{"source":"notes"`) {
		t.Errorf("output %s", output)
	}
	if len(documents) != 4 || documents[0].Source != "notes" || documents[0].Path != "#bad.md" || !strings.Contains(documents[1].Reason, "line 2: write a value") ||
		!strings.Contains(text, `skipped notes "#bad.md": `+documents[0].Reason) || !strings.Contains(text, `skipped notes "title.md": `+documents[1].Reason) {
		t.Errorf("documents %q, text %s", documents, text)
	}
	for _, s := range documents[2:] {
		if !strings.HasSuffix(s.Reason, ": write a value that starts with ! in quotes") {
			t.Errorf("reason %q", s.Reason)
		}
	}

	more := map[string]string{}
	for i := range 99 {
		more[fmt.Sprintf("notes/#%d.md", i)] = "a\n"
	}
	d.write(more)
	d.call(0, "index")
	report, text = d.doctor("many", 3, empty, "warning skipped : not in the index: 103. The record names only the first 100 ")
	if n := len(report.Checks[len(report.Checks)-1].Skipped); n != 100 || strings.Count(text, " skipped notes ") != 100 {
		t.Errorf("%d documents, text %s", n, text)
	}

	// The texts come from documents, from Git and from a record that anybody can change.
	const bad = "bad\x1b[2J\nvalue"
	record, err := index.ReadRecord(filepath.Join(d.dir, "index.db"))
	d.must(err)
	for _, failure := range []*index.Failure{nil, {Time: time.Now(), Reason: bad}} {
		d.must(index.WriteRecord(filepath.Join(d.dir, "index.db"), index.Report{Build: record.Build, Hidden: map[policy.Reason]int{}, Skipped: []index.Skipped{{Source: bad, Path: bad, Reason: bad}}}, failure))
	}
	if text := d.call(1, "doctor"); strings.Count(text, "bad�[2J value") != 3 || !strings.Contains(text, `"bad\x1b[2J\nvalue"`) || strings.Contains(text, "\x1b") {
		t.Errorf("control characters in %q", text)
	}
}

func TestDoctorNamesABlockedSource(t *testing.T) {
	t.Parallel()
	d := newDoctorTest(t, notesOnly+"  - {name: other, path: other}\n", map[string]string{"notes/a.md": "a\n", "other/a.md": "a\n"})
	d.call(0, "index")
	d.write(map[string]string{"notes/b.md": "b\n", "notes/c.md": "c\n"})
	d.call(4, "index")
	blocked := regexp.QuoteMeta(fmt.Sprintf("failure build notes: 1 documents before, 3 now, 1 in the index. The index in use is incomplete | "+
		"Check this source. Accept its change only when it is right: %s --accept-change notes", indexCommand(d.config))) + "$"
	if report, _ := d.doctor("blocked", 1, blocked); len(report.Checks) != 10 {
		t.Errorf("a check of the build passes too: %+v", report.Checks)
	}
	notes, away := filepath.Join(d.dir, "notes"), filepath.Join(d.dir, "away")
	d.must(os.Rename(notes, away))
	d.call(1, "index")
	d.must(os.Rename(away, notes))
	d.doctor("failed after blocked", 1, `failure build : the last build failed at .*\. Searches use the index from before it \| `, blocked)
	d.must(os.Remove(filepath.Join(d.dir, "index.db.build.json")))
	d.doctor("blocked without a record", 1, "not_verified build : there is no record", blocked, "not_verified changes notes", "not_verified changes other", "not_verified documents ", "not_verified skipped ")

	// The number can come back to the old one while the build runs.
	db, err := sql.Open("sqlite", filepath.Join(d.dir, "index.db"))
	d.must(err)
	_, err = db.Exec("UPDATE sources SET accepted = found")
	d.must(errors.Join(err, db.Close()))
	d.doctor("equal numbers", 1, "not_verified build : ", "failure build notes: 3 documents before, 3 now, 1 in the index", "not_verified changes notes", "not_verified changes other", "not_verified documents ", "not_verified skipped ")

	database, err := os.ReadFile(filepath.Join(d.dir, "index.db"))
	d.must(err)
	d.must(os.Remove(filepath.Join(d.dir, "index.db")))
	d.write(map[string]string{"index.db": strings.ReplaceAll(string(database), "notes", "n;ls\x1b")})
	report, text := d.doctor("a source of somebody else", 1, "failure index : the file .* cannot be used: it has a source that the configuration does not have", "not_verified build ", "not_verified changes notes", "not_verified changes other", "not_verified documents ", "not_verified skipped ")
	if all := fmt.Sprint(report, text); strings.Contains(all, ";ls") {
		t.Errorf("the name of the source in %s", all)
	}
}

func TestDoctorNeedsGitOnlyForAGitSource(t *testing.T) {
	d := newDoctorTest(t, strings.Replace(notesOnly, "path: notes", "path: notes, git: true", 1), map[string]string{"notes/a.md": "a\n"})
	notes := filepath.Join(d.dir, "notes")
	gitRun(t, notes, "init", "-q")
	gitRun(t, notes, "add", "-A")
	gitRun(t, notes, "commit", "-q", "-m", "test")
	d.call(0, "index")
	d.doctor("git", 0, "pass configuration ", "pass git : the program is in PATH ")
	const commit = "warning changes notes: changed documents that are not committed, so the index does not have the change: 1 \\| Commit them. Run "
	d.write(map[string]string{"notes/a.md": "b\n", "notes/other.png": "new"})
	d.doctor("not committed", 3, "pass source notes: documents: 1 ", commit)
	gitRun(t, notes, "commit", "-q", "-a", "-m", "test")
	d.doctor("committed", 3, "warning changes notes: the documents are not those of the last build ")
	d.call(0, "index")
	gitRun(t, notes, "commit", "-q", "--allow-empty", "-m", "test")
	d.doctor("commit without a change", 0, "pass changes notes: ")
	d.must(os.Rename(filepath.Join(notes, ".git"), filepath.Join(d.dir, "git")))
	d.doctor("no work tree", 1, "failure source notes: it cannot be read: open the Git repository: .* \\| Correct this problem. A source with git: true needs ", "not_verified changes notes: the source was not read ")
	d.must(os.Rename(filepath.Join(d.dir, "git"), filepath.Join(notes, ".git")))
	t.Setenv("PATH", filepath.Join(d.dir, "hunter2"))
	d.doctor("no git", 1, "pass configuration ", "failure git : a source has git: true, but the program git cannot be used: .* \\| Install git, or correct PATH ",
		"not_verified source notes: it needs the program git ", "not_verified changes notes: the source was not read ")
}

func TestDoctorSeesEachChange(t *testing.T) {
	t.Parallel()
	d := newDoctorTest(t, notesOnly+"  - {name: other, path: other}\n", map[string]string{"notes/a.md": "a\n", "notes/hidden.md": "---\nstatus: draft\n---\n", "other/a.md": "a\n"})
	d.call(0, "index")
	const changed = "warning changes notes: the documents are not those of the last build \\| Run "
	old := time.Now().Add(-24 * time.Hour)
	a, b := filepath.Join(d.dir, "notes", "a.md"), filepath.Join(d.dir, "notes", "b.md")
	d.write(map[string]string{"notes/a.md": "b\n"})
	d.must(os.Chtimes(a, old, old))
	d.doctor("same size and an old time", 3, changed, "pass changes other: ")
	d.write(map[string]string{"notes/a.md": "a\n", "notes/picture.png": "new"})
	d.doctor("no document changed", 0)
	d.must(os.Rename(a, b))
	d.doctor("other name", 3, changed)
	d.must(os.Rename(b, a))
	d.write(map[string]string{"notes/hidden.md": "---\nstatus: draft\n---\nmore\n"})
	d.doctor("hidden document", 3, changed)
	d.must(os.RemoveAll(filepath.Join(d.dir, "notes")))
	d.must(os.Mkdir(filepath.Join(d.dir, "notes"), 0o700))
	d.doctor("empty", 3, "warning source notes: it has no document \\| Check path, include and exclude ", "pass source other: documents: 1 ", changed)
}
