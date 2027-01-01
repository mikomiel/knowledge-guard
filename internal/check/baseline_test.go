package check_test

import (
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
)

func finding(line int, path, subject string) check.Finding {
	return check.Finding{Rule: "link-target", Source: "book", Path: path, Line: line, Subject: subject, Message: "none"}
}

func reportOf(findings ...check.Finding) check.Report {
	return check.Report{Documents: 1, Findings: findings, Visible: map[[2]string]bool{{"book", "a.md"}: true}}
}

func readBaseline(t *testing.T, file string) check.Baseline {
	t.Helper()
	b, err := check.ReadBaseline(file)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestBaselineFile(t *testing.T) {
	t.Parallel()
	file := filepath.Join(t.TempDir(), "known.json")
	const want = `{
  "lorecite_baseline": 1,
  "findings": [
    {
      "rule": "link-target",
      "source": "book",
      "path": "a.md",
      "subject": "",
      "count": 1
    },
    {
      "rule": "link-target",
      "source": "book",
      "path": "b.md",
      "subject": "<ł>",
      "count": 2
    }
  ]
}
`
	for _, tc := range []struct {
		report check.Report
		want   string
	}{
		{reportOf(finding(1, "b.md", "<ł>"), finding(9, "a.md", ""), finding(3, "b.md", "<ł>")), want},
		{reportOf(finding(7, "b.md", "<ł>"), finding(8, "b.md", "<ł>"), finding(1, "a.md", "")), want},
		{reportOf(), "{\n  \"lorecite_baseline\": 1,\n  \"findings\": []\n}\n"},
	} {
		if err := check.WriteBaseline(t.Context(), file, tc.report); err != nil {
			t.Fatal(err)
		}
		if got, err := os.ReadFile(file); err != nil || string(got) != tc.want {
			t.Errorf("%v, %s\nwant %s", err, got, tc.want)
		}
		if got := readBaseline(t, file).Apply(tc.report); len(got.Findings) != 0 || got.Known != len(tc.report.Findings) || len(got.Fixed) != 0 {
			t.Errorf("the same report again: %+v, %+v", got, got.Comparison)
		}
	}
}

func TestBaselineApply(t *testing.T) {
	t.Parallel()
	// Both are the same after a cut.
	long := strings.Repeat("ł", 2000)
	entry := func(path, subject string) check.Entry {
		return check.Entry{Rule: "link-target", Source: "book", Path: path, Subject: subject}
	}
	known := check.Baseline{entry("a.md", "x"): 2, entry("a.md", long+"1"): 1}
	fixed := func(path, subject string, count int) check.Entry {
		e := entry(path, subject)
		e.Count = count
		return e
	}
	longFixed := fixed("a.md", strings.Repeat("ł", 997)+"...", 1)
	for name, tc := range map[string]struct {
		report   check.Report
		known    int
		new      []check.Finding
		fixed    []check.Entry
		notFound int
	}{
		"moved":      {report: reportOf(finding(50, "a.md", "x"), finding(51, "a.md", "x"), finding(52, "a.md", long+"1")), known: 3},
		"a third":    {report: reportOf(finding(1, "a.md", "x"), finding(2, "a.md", "x"), finding(3, "a.md", "x"), finding(4, "a.md", long+"1")), known: 3, new: []check.Finding{finding(3, "a.md", "x")}},
		"fewer":      {report: reportOf(finding(1, "a.md", "x")), known: 1, fixed: []check.Entry{fixed("a.md", "x", 1), longFixed}},
		"renamed":    {report: check.Report{Documents: 1, Findings: []check.Finding{finding(1, "b.md", "x")}}, new: []check.Finding{finding(1, "b.md", "x")}, notFound: 3},
		"long":       {report: reportOf(finding(1, "a.md", "x"), finding(1, "a.md", "x"), finding(1, "a.md", long+"2")), known: 2, new: []check.Finding{finding(1, "a.md", long+"2")}, fixed: []check.Entry{longFixed}},
		"incomplete": {report: check.Report{Documents: 1, Incomplete: true, Findings: []check.Finding{finding(1, "a.md", "x")}}, known: 1},
		"nothing":    {report: check.Report{}},
	} {
		got := known.Apply(tc.report)
		if got.Known != tc.known || !reflect.DeepEqual(got.Findings, tc.new) || !reflect.DeepEqual(got.Fixed, tc.fixed) || got.NotFound != tc.notFound {
			t.Errorf("%s: %+v, %+v, want %+v", name, got, got.Comparison, tc)
		}
	}
	if len(known) != 2 || known[entry("a.md", "x")] != 2 {
		t.Errorf("Apply changed the baseline: %v", known)
	}
}

func TestReadBaselineRefuses(t *testing.T) {
	t.Parallel()
	const (
		none  = "it is not a baseline of LoreCite"
		entry = `{"rule":"r","source":"s","path":"p","subject":"x","count":1}`
	)
	with := func(entries string) string { return `{"lorecite_baseline":1,"findings":[` + entries + `]}` }
	file := filepath.Join(t.TempDir(), "known.json")
	for text, want := range map[string]string{
		"":                                none,
		"links":                           none,
		"null":                            none,
		"[]":                              none,
		`{"status":"pass","findings":[]}`: none,
		`{"lorecite_baseline":"1","findings":[]}`:                     none,
		`{"lorecite_baseline":2,"entries":{}}`:                        "its version is not supported",
		`{"lorecite_baseline":1}`:                                     none,
		`{"lorecite_baseline":1,"findings":null}`:                     none,
		`{"lorecite_baseline":1,"findings":[],"x":1}`:                 none,
		`{"lorecite_baseline":1,"lorecite_baseline":1}`:               none,
		with(entry) + "{}":                                            none,
		with("null"):                                                  none,
		with(strings.Replace(entry, `"rule":"r",`, "", 1)):            none,
		with(strings.Replace(entry, `"path":"p"`, `"path":""`, 1)):    none,
		with(strings.Replace(entry, `1}`, `1,"count":1}`, 1)):         none,
		with(strings.Replace(entry, `1}`, `1,"line":1}`, 1)):          none,
		with(strings.Replace(entry, `1}`, `1.5}`, 1)):                 none,
		with(strings.Replace(entry, `1}`, `0}`, 1)):                   "a count is below 1",
		with(strings.Replace(entry, `,"count":1`, "", 1)):             "a count is below 1",
		with(strings.Replace(entry, `1}`, `16777217}`, 1)):            none,
		with(strings.Replace(entry, `1}`, `9223372036854775807}`, 1)): none,
		with(entry + "," + strings.Replace(entry, `1}`, `2}`, 1)):     "it has the same finding twice",
		with("") + strings.Repeat(" ", 16<<20):                        none,
	} {
		if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := check.ReadBaseline(file); err == nil || err.Error() != "the baseline "+file+": "+want {
			t.Errorf("%.100s: %v, want %s", text, err, want)
		}
	}
}

// A path of 4 KB in each of 5000 entries needs 20 MB.
func TestWriteBaselineThatNobodyCouldRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(dir, "known.json")
	if err := check.WriteBaseline(t.Context(), file, reportOf()); err != nil {
		t.Fatal(err)
	}
	old, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	var findings []check.Finding
	for i := range 5000 {
		findings = append(findings, finding(1, strings.Repeat("a", 4000), fmt.Sprint(i)))
	}
	if err := check.WriteBaseline(t.Context(), file, reportOf(findings...)); err == nil || err.Error() != "the baseline "+file+": it would be larger than 16 MiB, so it was not written" {
		t.Errorf("error %v", err)
	}
	if now, err := os.ReadFile(file); err != nil || string(now) != string(old) {
		t.Errorf("the old file changed: %v", err)
	}
	if entries, err := os.ReadDir(dir); err != nil || len(entries) != 1 {
		t.Errorf("files %v, %v", entries, err)
	}
	// The largest one that fits: each other character of the file is there already.
	const limit = 16 << 20
	if err := check.WriteBaseline(t.Context(), file, reportOf(finding(1, "a", ""))); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	fits := limit - int(info.Size())
	if err := check.WriteBaseline(t.Context(), file, reportOf(finding(1, "a", strings.Repeat("x", fits)))); err != nil {
		t.Error(err)
	}
	readBaseline(t, file)
	if err := check.WriteBaseline(t.Context(), file, reportOf(finding(1, "a", strings.Repeat("x", fits+1)))); err == nil {
		t.Error("a file of more than 16 MiB")
	}
}

// Many references can name one long target. This test is not parallel, as TestResolveTime.
func TestBaselineTimeOfOneLongTarget(t *testing.T) {
	const references = 1_000_000
	file := filepath.Join(t.TempDir(), "known.json")
	// As in a document, the references share one text.
	findings := make([]check.Finding, references)
	target := strings.Repeat("x/", 5000)
	for i := range findings {
		findings[i] = finding(i+1, "a.md", target)
	}
	start := time.Now()
	if err := check.WriteBaseline(t.Context(), file, reportOf(findings...)); err != nil {
		t.Fatal(err)
	}
	report := readBaseline(t, file).Apply(reportOf(findings...))
	took := time.Since(start)
	t.Logf("%s", took)
	if info, err := os.Stat(file); err != nil || info.Size() > 20_000 {
		t.Errorf("the file: %v, %v", info, err)
	}
	if report.Known != references || len(report.Findings) != 0 {
		t.Errorf("%d known and %d new findings", report.Known, len(report.Findings))
	}
	if took > timeLimit/4 {
		t.Errorf("more than %s: %s", timeLimit/4, took)
	}
}

// A report shows a link with characters of HTML escaped. Another link that is shown in
// the same way is not the known one.
func TestBaselineOfLinksThatLookEqual(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	file := filepath.Join(t.TempDir(), "known.json")
	run := func(link string) check.Report {
		write(t, dir, map[string]string{"vault/Home.md": "# One\n\n" + link + "\n"})
		return runCheck(t, config.Source{Name: "vault", Path: filepath.Join(dir, "vault"), Obsidian: true})
	}
	first := run("[[<script>]]")
	if err := check.WriteBaseline(t.Context(), file, first); err != nil {
		t.Fatal(err)
	}
	known := readBaseline(t, file)
	if got := known.Apply(first); got.Known != 1 || len(got.Findings) != 0 {
		t.Fatalf("the same link: %+v, %+v", got.Findings, got.Comparison)
	}
	second := run("[[&lt;script>]]")
	if a, b := lines(first), lines(second); !slices.Equal(a, b) {
		t.Fatalf("the links have to look equal: %q and %q", a, b)
	}
	got := known.Apply(second)
	if got.Known != 0 || len(got.Findings) != 1 || len(got.Fixed) != 1 {
		t.Errorf("another link: %+v, %+v", got.Findings, got.Comparison)
	}
}
