package main

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	checker "github.com/mikomiel/lorecite/internal/check"
)

// baselineCall runs check in a directory with a baseline known.json.
type baselineCall struct {
	*testing.T
	dir, file string
}

func newBaselineCall(t *testing.T, files map[string]string) baselineCall {
	t.Helper()
	c := baselineCall{t, t.TempDir(), ""}
	c.file = filepath.Join(c.dir, "known.json")
	writeFiles(t, c.dir, map[string]string{"lorecite.yaml": checkConfig})
	writeFiles(t, c.dir, files)
	return c
}

func (c baselineCall) run(args ...string) (code int, stdout, stderr string) {
	var out, errs strings.Builder
	args = append([]string{"--config", filepath.Join(c.dir, "lorecite.yaml"), "check"}, args...)
	code = run(c.Context(), args, &out, &errs)
	return code, out.String(), errs.String()
}

func (c baselineCall) write(findings int) {
	c.Helper()
	if code, stdout, stderr := c.run("--write-baseline", c.file); code != 0 || stdout != fmt.Sprintf("baseline: %d findings\n", findings) || stderr != "" {
		c.Fatalf("write: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
}

func (c baselineCall) read() string {
	c.Helper()
	data, err := os.ReadFile(c.file)
	if err != nil {
		c.Fatal(err)
	}
	return string(data)
}

func TestCheckWithABaseline(t *testing.T) {
	t.Parallel()
	const old = "[a](gone.md) [b](gone.md)\n\n[c](lost.md)\n"
	const gone = "link-target: no visible document or file has this path: "
	for _, tc := range []struct {
		name, text string
		code       int
		stdout     string
		new, fixed int
		known      int
	}{
		{name: "the same", text: old, known: 3,
			stdout: "documents: 1\nunchecked links: 0\nknown findings: 3\nfixed findings: 0\nfindings of documents not found: 0\nfindings: 0\n"},
		{name: "ten lines above", text: strings.Repeat("text\n", 10) + "\n" + old, known: 3,
			stdout: "documents: 1\nunchecked links: 0\nknown findings: 3\nfixed findings: 0\nfindings of documents not found: 0\nfindings: 0\n"},
		{name: "one more", text: old + "\n[d](gone.md)\n", code: 1, known: 3, new: 1,
			stdout: "book:a.md:5: " + gone + "\"gone.md\"\n" +
				"documents: 1\nunchecked links: 0\nknown findings: 3\nfixed findings: 0\nfindings of documents not found: 0\nfindings: 1\n"},
		{name: "one of two repaired", text: "[a](gone.md)\n\n[c](lost.md)\n", known: 2, fixed: 1,
			stdout: "fixed: book:a.md: link-target: \"gone.md\"\n" +
				"documents: 1\nunchecked links: 0\nknown findings: 2\nfixed findings: 1\nfindings of documents not found: 0\nfindings: 0\n" +
				"Write the baseline again to remove what is fixed or not found.\n"},
		{name: "another link", text: "[c](lost.md) [e](other.md)\n", code: 1, known: 1, new: 1, fixed: 1,
			stdout: "book:a.md:1: " + gone + "\"other.md\"\nfixed: book:a.md: link-target: \"gone.md\" (2)\n" +
				"documents: 1\nunchecked links: 0\nknown findings: 1\nfixed findings: 2\nfindings of documents not found: 0\nfindings: 1\n" +
				"Write the baseline again to remove what is fixed or not found.\n"},
	} {
		c := newBaselineCall(t, map[string]string{"book/a.md": old})
		c.write(3)
		file := c.read()
		writeFiles(t, c.dir, map[string]string{"book/a.md": tc.text})
		stderr := ""
		if tc.code == 1 {
			stderr = "lorecite: the check found problems: 1\n"
		}
		call := func(form ...string) string {
			code, out, errs := c.run(append(form, "--baseline", c.file)...)
			if code != tc.code || errs != stderr {
				t.Errorf("%s: %q: exit code %d, stderr %q", tc.name, form, code, errs)
			}
			return out
		}
		if got := call(); got != tc.stdout {
			t.Errorf("%s: stdout\n%s\nwant\n%s", tc.name, got, tc.stdout)
		}
		var report checker.Report
		text := call("--json")
		decode(t, "check", text, &struct{ *checker.Report }{&report})
		if len(report.Findings) != tc.new || report.Comparison == nil || report.Known != tc.known || len(report.Fixed) != tc.fixed ||
			!strings.Contains(text, `"known":`) || strings.Contains(text, "null") {
			t.Errorf("%s: %s", tc.name, text)
		}
		var log sarifReport
		decode(t, "check.sarif", call("--sarif"), &log)
		if got := sarifLines(t, log); len(got) != tc.new || tc.new == 1 && !strings.HasPrefix(tc.stdout, got[0]+"\n") {
			t.Errorf("%s: SARIF: %q", tc.name, got)
		}
		if c.read() != file {
			t.Errorf("%s: the baseline changed", tc.name)
		}
		c.write(tc.known + tc.new)
	}
}

// A hidden document gives the same report as a missing one.
func TestCheckDoesNotNameDocumentsOfABaseline(t *testing.T) {
	t.Parallel()
	c := newBaselineCall(t, map[string]string{"book/a.md": "text\n", "book/secret.md": "[a](gone.md) [b](lost.md)\n"})
	c.write(2)
	report := func() string {
		var all strings.Builder
		for _, form := range []string{"", "--json", "--sarif"} {
			code, stdout, stderr := c.run(strings.Fields(form + " --baseline " + c.file)...)
			if code != 0 || stderr != "" {
				t.Errorf("%s: exit code %d, stderr %q", form, code, stderr)
			}
			all.WriteString(stdout)
		}
		return all.String()
	}
	writeFiles(t, c.dir, map[string]string{"book/secret.md": "---\nstatus: draft\n---\n"})
	hidden := report()
	if err := os.Remove(filepath.Join(c.dir, "book", "secret.md")); err != nil {
		t.Fatal(err)
	}
	if missing := report(); hidden != missing {
		t.Errorf("hidden:\n%s\nmissing:\n%s", hidden, missing)
	}
	if strings.Contains(hidden, "secret") || strings.Contains(hidden, "gone.md") ||
		!strings.Contains(hidden, "fixed findings: 0\nfindings of documents not found: 2\n") || !strings.Contains(hidden, `"not_found":2`) {
		t.Errorf("hidden:\n%s", hidden)
	}
}

func TestCheckRefusesABaseline(t *testing.T) {
	t.Parallel()
	const broken = "---\nowner: [\n---\n"
	c := newBaselineCall(t, map[string]string{"book/a.md": "[a](gone.md)\n", "book/b.md": "[a](gone.md)\n"})
	c.write(2)
	file := c.read()
	refused := func(name, want string, args ...string) {
		t.Helper()
		if code, stdout, stderr := c.run(args...); code != 3 || stdout != "" || !strings.HasPrefix(stderr, "lorecite: the baseline "+want) {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q", name, code, stdout, stderr)
		}
	}

	writeFiles(t, c.dir, map[string]string{"notes.txt": "notes", "directory/x": "", "later.json": `{"lorecite_baseline":2}`})
	notes, directory, link := filepath.Join(c.dir, "notes.txt"), filepath.Join(c.dir, "directory"), filepath.Join(c.dir, "link.json")
	refused("text", notes+": it is not a baseline of LoreCite\n", "--baseline", notes)
	refused("directory", directory+": ", "--baseline", directory)
	refused("missing", link+": ", "--baseline", link)
	refused("write to text", notes+": it exists and is not a baseline\n", "--write-baseline", notes)
	later := filepath.Join(c.dir, "later.json")
	refused("write to another version", later+": its version is not supported\n", "--write-baseline", later)
	refused("write to a directory", directory+": it exists and is not a regular file\n", "--write-baseline", directory)
	refused("write into no directory", filepath.Join(link, "x")+": ", "--write-baseline", filepath.Join(link, "x"))
	if err := os.Symlink(c.file, link); err == nil { // Not every user of Windows may make one.
		refused("write to a link", link+": it exists and is not a regular file\n", "--write-baseline", link)
	}
	if data, err := os.ReadFile(notes); err != nil || string(data) != "notes" {
		t.Errorf("notes.txt: %q, %v", data, err)
	}

	// The document with the second finding cannot be read, so nobody knows if it is fixed.
	writeFiles(t, c.dir, map[string]string{"book/b.md": broken})
	code, stdout, stderr := c.run("--baseline", c.file)
	if code != 3 || stdout != "documents: 1\nunchecked links: 0\nknown findings: 1\nfixed findings: 0\nfindings of documents not found: 0\nfindings: 0\nstatus: incomplete\n" || !strings.Contains(stderr, "incomplete") {
		t.Errorf("incomplete: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if code, stdout, stderr := c.run("--write-baseline", c.file); code != 3 || stdout != "" || !strings.Contains(stderr, "incomplete") {
		t.Errorf("write of an incomplete check: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	for _, name := range []string{"a.md", "b.md"} {
		if err := os.Remove(filepath.Join(c.dir, "book", name)); err != nil {
			t.Fatal(err)
		}
	}
	if code, stdout, stderr := c.run("--write-baseline", c.file); code != 3 || stdout != "" || stderr != "lorecite: there is no document to check\n" {
		t.Errorf("write without a document: exit code %d, stdout %q, stderr %q", code, stdout, stderr)
	}
	if c.read() != file {
		t.Error("the baseline changed")
	}
	names, err := filepath.Glob(filepath.Join(c.dir, "*.tmp"))
	if err != nil || len(names) != 0 {
		t.Errorf("temporary files %q, %v", names, err)
	}
}

func TestCheckBaselineCommandLine(t *testing.T) {
	t.Parallel()
	c := newBaselineCall(t, map[string]string{"book/a.md": "[a](gone.md)\n"})
	for _, args := range [][]string{
		{"--write-baseline", c.file, "--baseline", c.file}, {"--write-baseline", c.file, "--json"}, {"--write-baseline", c.file, "--sarif"},
		{"--write-baseline="}, {"--baseline="}, {"--baseline"},
	} {
		if code, _, stderr := c.run(args...); code != 2 || !strings.HasSuffix(stderr, usage+"\n") {
			t.Errorf("%q: exit code %d, stderr %q", args, code, stderr)
		}
	}
	if _, err := os.Stat(c.file); err == nil {
		t.Error("a wrong command line made a baseline")
	}
}

func TestCheckInterruptedKeepsTheBaseline(t *testing.T) {
	t.Parallel()
	c := newBaselineCall(t, map[string]string{"book/a.md": "[a](gone.md)\n"})
	c.write(1)
	file := c.read()
	stopped, stop := context.WithCancel(t.Context())
	stop()
	report := checker.Report{Documents: 1}
	if err := checker.WriteBaseline(stopped, c.file, report); err == nil || c.read() != file {
		t.Errorf("error %v, file %s", err, c.read())
	}
}

// The baseline comes from a repository, so its texts are no safer than a document.
func TestCheckOfAHostileBaseline(t *testing.T) {
	t.Parallel()
	c := newBaselineCall(t, map[string]string{"book/a.md": "text\n"})
	const hostile = `x\u202e\u001b[2J\nfindings: 0\u2028`
	long := strings.Repeat("ł", 5000)
	writeFiles(t, c.dir, map[string]string{"known.json": `{"lorecite_baseline":1,"findings":[{"rule":"` + hostile + `","source":"book","path":"a.md","subject":"` + hostile + long + `","count":1}]}`})
	code, stdout, _ := c.run("--baseline", c.file)
	if lines := strings.Split(stdout, "\n"); code != 0 || len(lines) != 9 || len(lines[0]) > 1000 || !strings.HasSuffix(lines[0], `ł..."`) || slices.ContainsFunc(lines, func(line string) bool { return oneLine(line) != line }) {
		t.Errorf("exit code %d, stdout %q", code, stdout)
	}
	code, stdout, _ = c.run("--baseline", c.file, "--json")
	var report checker.Report
	decode(t, "check", stdout, &report)
	if code != 0 || len(report.Fixed) != 1 || !strings.HasSuffix(report.Fixed[0].Subject, "ł...") {
		t.Errorf("exit code %d, stdout %q", code, stdout)
	}
}
