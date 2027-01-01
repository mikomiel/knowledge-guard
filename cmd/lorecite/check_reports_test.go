package main

import (
	"cmp"
	"context"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/google/jsonschema-go/jsonschema"

	checker "github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
)

// schemas is absolute, because a test can change the current directory.
var schemas, _ = filepath.Abs(filepath.Join("..", "..", "tests", "contract", "schema"))

type sarifReport struct {
	Runs []struct {
		Tool struct {
			Driver struct {
				Rules []struct{ ID string }
			}
		}
		Invocations []struct {
			ExecutionSuccessful        bool
			ToolExecutionNotifications []struct{ Message struct{ Text string } }
		}
		Results []struct {
			RuleID    string
			RuleIndex int
			Message   struct{ Text string }
			Locations []struct {
				PhysicalLocation struct {
					ArtifactLocation struct{ URI, URIBaseID string }
					Region           struct{ StartLine int }
				}
			}
		}
	}
}

// decode checks a report with its schema and reads it.
func decode(t *testing.T, name, text string, to any) {
	t.Helper()
	// Without an option, this refuses a text that is not UTF-8.
	if value := jsontext.Value(text); !value.IsValid() || strings.Count(text, "\n") != 1 {
		t.Fatalf("not one line of JSON: %.500q", text)
	}
	data, err := os.ReadFile(filepath.Join(schemas, name+".schema.json"))
	if err != nil {
		t.Fatal(err)
	}
	var schema jsonschema.Schema
	if err := json.Unmarshal(data, &schema); err != nil {
		t.Fatal(err)
	}
	resolved, err := schema.Resolve(nil)
	if err != nil {
		t.Fatal(err)
	}
	var value any
	if err := json.Unmarshal([]byte(text), &value); err != nil {
		t.Fatal(err)
	}
	if err := resolved.Validate(value); err != nil {
		t.Errorf("the schema %s refuses %.1000s: %v", name, text, err)
	}
	if err := json.Unmarshal([]byte(text), to, json.MatchCaseInsensitiveNames(true)); err != nil {
		t.Fatal(err)
	}
}

// sarifLines returns the results as lines of the text form, for subjects that no form cuts.
func sarifLines(t *testing.T, report sarifReport) []string {
	t.Helper()
	var lines []string
	for _, r := range report.Runs[0].Results {
		if config.CheckRules[r.RuleIndex] != r.RuleID {
			t.Errorf("the rule %d is not %s", r.RuleIndex, r.RuleID)
		}
		place := r.Locations[0].PhysicalLocation
		uri, err := url.Parse(place.ArtifactLocation.URI)
		if err != nil || uri.Scheme != "" || uri.Host != "" || uri.RawQuery != "" || uri.Fragment != "" {
			t.Fatalf("not a path: %q, %v", place.ArtifactLocation.URI, err)
		}
		path := uri.Path
		if base := place.ArtifactLocation.URIBaseID; base != "" {
			path = base + ":" + path
		}
		message := strings.NewReplacer("{{", "{", "}}", "}", `\](`, "](").Replace(r.Message.Text)
		lines = append(lines, fmt.Sprintf("%s:%d: %s: %s", path, place.Region.StartLine, r.RuleID, message))
	}
	return lines
}

func TestCheckReports(t *testing.T) {
	const allRules = "index: index.db\nsources:\n  - name: book\n    path: book\n    syntax: obsidian\n    check:\n" +
		"      front_matter: [{include: [a.md], fields: {owner: {required: true}, kind: {allow: [crew]}}}]\n"
	const broken = "---\nowner: [\n---\n"
	for _, tc := range []struct {
		name, config string
		files        map[string]string
		away         bool // the current directory is not above the source
		code         int
		status       string
		findings     int
		reason       string
		absent       []string // in no form
	}{
		{name: "clean", files: map[string]string{"book/a.md": "[a](a.md)\n"}, status: "pass"},
		{name: "all rules", config: allRules, files: map[string]string{
			"book/a.md": "---\nkind: x\n---\n[a](gone.md) [b](a.md#none) [[Gone]] [[twin]]\n" +
				"[c](<[x](y){0}}>) [d](<\"\\](z)>)\n",
			"book/x/twin.md": "", "book/y/twin.md": "", "book/z ł%/b.md": "[a](gone.md)\n",
		}, code: 1, status: "failure", findings: 9},
		{name: "not below the current directory", files: map[string]string{"book/a b.md": "[a](gone.md)\n"}, away: true, code: 1, status: "failure", findings: 1},
		{name: "incomplete", files: map[string]string{"book/a.md": "[a](gone.md)\n", "book/b.md": broken}, code: 3, status: "not_verified", findings: 1,
			reason: "not all documents could be read as a whole, so this check is incomplete. The command index names those that it skips"},
		{name: "no document", files: map[string]string{"book/a.png": ""}, code: 3, status: "not_verified", reason: "there is no document to check"},
		{name: "a link to a hidden document", files: map[string]string{
			"book/hr/a.md":   "[a](pay.md)\n",
			"book/hr/pay.md": "---\ntitle: Payroll\nstatus: draft\n---\n# Wages\n\n[a](gone.md)\n",
		}, code: 1, status: "failure", findings: 1, absent: []string{"hr/pay.md", "Payroll", "draft", "Wages", "gone.md"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			writeFiles(t, dir, map[string]string{"lorecite.yaml": cmp.Or(tc.config, checkConfig)})
			writeFiles(t, dir, tc.files)
			t.Chdir(dir)
			if tc.away {
				t.Chdir(t.TempDir())
			}
			call := func(form ...string) (string, string) {
				var out, errs strings.Builder
				args := append([]string{"--config", filepath.Join(dir, "lorecite.yaml"), "check"}, form...)
				if code := run(t.Context(), args, &out, &errs); code != tc.code {
					t.Errorf("%q: exit code %d, want %d", form, code, tc.code)
				}
				if strings.Contains(out.String(), filepath.Base(filepath.Dir(dir))) {
					t.Errorf("%q: an absolute path in %s", form, out.String())
				}
				for _, hidden := range tc.absent {
					if strings.Contains(out.String()+errs.String(), hidden) {
						t.Errorf("%q: %q in %s%s", form, hidden, out.String(), errs.String())
					}
				}
				return out.String(), errs.String()
			}
			text, stderr := call()
			var want []string
			for line := range strings.Lines(text) {
				if strings.Contains(line, ": the ") || strings.Contains(line, ": no ") || strings.Contains(line, ": more ") {
					want = append(want, strings.TrimSuffix(line, "\n"))
				}
			}
			if len(want) != tc.findings {
				t.Fatalf("%d findings, want %d: %s", len(want), tc.findings, text)
			}

			text, errs := call("--json")
			var report struct {
				Status string
				checker.Report
			}
			decode(t, "check", text, &report)
			var got []string
			for _, f := range report.Findings {
				got = append(got, fmt.Sprintf("%s:%d: %s: %s: %q", cmp.Or(f.File, f.Source+":"+f.Path), f.Line, f.Rule, f.Message, f.Subject))
			}
			if !slices.Equal(got, want) || errs != stderr || report.Status != tc.status || report.Incomplete != strings.HasPrefix(tc.reason, "not all") {
				t.Errorf("JSON: stderr %q, %s\nwant %q", errs, text, want)
			}

			text, errs = call("--sarif")
			var log sarifReport
			decode(t, "check.sarif", text, &log)
			if got := sarifLines(t, log); !slices.Equal(got, want) || errs != stderr {
				t.Errorf("SARIF: stderr %q, findings\n%s\nwant\n%s", errs, strings.Join(got, "\n"), strings.Join(want, "\n"))
			}
			invocation, reason := log.Runs[0].Invocations[0], ""
			if len(invocation.ToolExecutionNotifications) > 0 {
				reason = invocation.ToolExecutionNotifications[0].Message.Text
			}
			if reason != tc.reason || invocation.ExecutionSuccessful != (tc.reason == "") {
				t.Errorf("SARIF: successful %t, reason %q, want %q", invocation.ExecutionSuccessful, reason, tc.reason)
			}
		})
	}
}

// On Linux and macOS, a relative path can look like an absolute one of Windows.
func TestCheckReportsOfPathsLikeWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no directory with such a name")
	}
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": "index: index.db\nsources:\n  - {name: book, path: docs}\n  - {name: drive, path: 'C:'}\n  - {name: notes, path: '\\notes'}\n",
		"docs/C:/a.md":  "[a](gone.md)\n",
		"C:/b.md":       "[a](gone.md)\n",
		`\notes/c.md`:   "[a](gone.md)\n",
	})
	t.Chdir(dir)
	call := func(form string) string {
		var out, errs strings.Builder
		if code := run(t.Context(), []string{"check", form}, &out, &errs); code != 1 {
			t.Fatalf("%s: exit code %d, want 1: %s", form, code, errs.String())
		}
		return out.String()
	}
	var report checker.Report
	decode(t, "check", call("--json"), &report)
	var files []string
	for _, f := range report.Findings {
		files = append(files, f.File)
	}
	want := []string{"docs/C:/a.md", "C:/b.md", `\notes/c.md`}
	if !slices.Equal(files, want) {
		t.Errorf("files %q, want %q", files, want)
	}
	var log sarifReport
	decode(t, "check.sarif", call("--sarif"), &log)
	files = nil
	for _, line := range sarifLines(t, log) {
		files = append(files, strings.SplitN(line, ":1: ", 2)[0])
	}
	if !slices.Equal(files, want) {
		t.Errorf("SARIF: files %q, want %q", files, want)
	}
}

func TestCheckReportWithoutACheck(t *testing.T) {
	t.Parallel()
	for _, form := range []string{"--json", "--sarif"} {
		var out, errs strings.Builder
		if code := run(t.Context(), []string{"--config", filepath.Join(t.TempDir(), "none"), "check", form}, &out, &errs); code != 3 || out.Len() > 0 || errs.Len() == 0 {
			t.Errorf("%s: exit code %d, stdout %q, stderr %q", form, code, out.String(), errs.String())
		}
	}
}

// Not every system can have such names, so no file has them here.
func TestCheckReportsOfHostileTexts(t *testing.T) {
	t.Parallel()
	const subject = "x\u202e\x1b[2J\n\u2028<b>](https://example.com){0}\\](y)"
	for file, wantJSON := range map[string]string{
		"a:b/50% #1?/ł &+;.md":      "a:b/50% #1?/ł &+;.md",
		"a\xff/\u202e\x7f\u0085.md": "a\ufffd/\u202e\x7f\u0085.md",
	} {
		report := checker.Report{Documents: 1, Findings: []checker.Finding{
			{Rule: "link-target", Source: "book", Path: "a.md", File: file, Line: 1, Subject: subject, Message: "none"},
		}}
		var out strings.Builder
		if err := report.JSON(&out); err != nil {
			t.Fatal(err)
		}
		var got checker.Report
		decode(t, "check", out.String(), &got)
		if f := got.Findings[0]; f.File != wantJSON || f.Subject != subject {
			t.Errorf("JSON: %q, %q", f.File, f.Subject)
		}

		out.Reset()
		if err := report.SARIF(&out, "1.0.0"); err != nil {
			t.Fatal(err)
		}
		var log sarifReport
		decode(t, "check.sarif", out.String(), &log)
		result := log.Runs[0].Results[0]
		if uri, err := url.Parse(result.Locations[0].PhysicalLocation.ArtifactLocation.URI); err != nil || uri.Path != file {
			t.Errorf("SARIF: %v, %v, want %q", uri, err, file)
		}
		const want = `none: "x\u202e\x1b[2J\n\u2028<b>\](https://example.com){{0}}\\\](y)"`
		if result.Message.Text != want {
			t.Errorf("SARIF: message %s, want %s", result.Message.Text, want)
		}
	}
}

// Each reference costs a few bytes, so without a limit this document of 66 KB makes
// a report of 200 MB.
func TestCheckReportsOfOneLongTarget(t *testing.T) {
	t.Parallel()
	const references = 4000
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{
		"lorecite.yaml": checkConfig,
		"book/a.md":     "[a]: " + strings.Repeat("ł", 25_000) + "\n\n" + strings.Repeat("[a] ", references) + "\n",
	})
	for _, form := range []string{"--json", "--sarif"} {
		var out strings.Builder
		if code := run(t.Context(), []string{"--config", filepath.Join(dir, "lorecite.yaml"), "check", form}, &out, io.Discard); code != 1 {
			t.Errorf("%s: exit code %d", form, code)
		}
		if got := strings.Count(out.String(), strings.Repeat("ł", 997)+"..."); got != references || out.Len() > references*2500 {
			t.Errorf("%s: %d findings with a cut target in %d bytes", form, got, out.Len())
		}
	}
}

// stopWriter is an output during which a signal comes.
type stopWriter struct {
	strings.Builder
	stop   context.CancelFunc
	writes int
}

func (w *stopWriter) Write(p []byte) (int, error) {
	w.stop()
	w.writes++
	return w.Builder.Write(p)
}

// A hostile document can make a report of many GB, so a signal must end the output too.
func TestCheckInterruptedDuringTheReport(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	writeFiles(t, dir, map[string]string{"lorecite.yaml": checkConfig, "book/a.md": strings.Repeat("[a](gone.md)\n\n", 10_000)})
	for _, form := range [][]string{nil, {"--json"}, {"--sarif"}} {
		ctx, stop := context.WithCancel(t.Context())
		out, errs := stopWriter{stop: stop}, strings.Builder{}
		args := append([]string{"--config", filepath.Join(dir, "lorecite.yaml"), "check"}, form...)
		if code := run(ctx, args, &out, &errs); code != 3 || errs.String() != "lorecite: interrupted\n" || out.writes != 1 {
			t.Errorf("%q: exit code %d, stderr %q, %d writes of together %d bytes", form, code, errs.String(), out.writes, out.Len())
		}
	}
}
