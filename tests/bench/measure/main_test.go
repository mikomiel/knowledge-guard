//go:build linux

package main

import (
	"bytes"
	"context"
	"errors"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const (
	idle    = "Idle RSS (stdio)"
	pss     = "PSS of 10 processes together"
	peak    = "Peak during index build"
	checked = "Peak during check"
	latency = "p95 search latency"
	recall  = "recall@5, drop against the baseline"
	exact   = "Identifier queries with a wrong first hit"
	readers = "Errors and differences of 10 readers during a rebuild"
	hidden  = "Answers that show a hidden document"
)

func TestRunWithFakes(t *testing.T) {
	tests := []struct {
		mode     string
		change   func(*timeouts)
		code     int // -1: 0 or 1, because the memory of the test binary decides
		verdicts map[string]string
	}{
		{"", nil, -1, map[string]string{recall: ok, exact: ok, readers: ok, hidden: ok}},
		{"check gives no verdict", nil, 2, map[string]string{checked: failed, recall: ok, readers: ok, hidden: ok}},
		{"leaks", nil, 1, map[string]string{recall: ok, readers: ok, hidden: needsFix}},
		{"changes", nil, 1, map[string]string{readers: needsFix, hidden: ok}},
		{"incomplete probe", nil, 2, map[string]string{hidden: failed}},
		{"incomplete", nil, 2, map[string]string{readers: needsFix, hidden: failed}},
		{"leaks in the text", nil, 1, map[string]string{recall: ok, readers: ok, hidden: needsFix}},
		{"leaks in an invalid answer", nil, 1, map[string]string{readers: needsFix, hidden: needsFix}},
		{"dies in a rebuild", nil, 2, map[string]string{recall: ok, readers: needsFix, hidden: failed}},
		{"wrong reference answers", nil, 1, map[string]string{recall: needsFix, exact: needsFix, readers: ok, hidden: needsFix}},
		{"no sections", nil, 2, map[string]string{recall: ok, exact: ok, readers: ok, hidden: failed}},
		{"finds nothing", nil, 2, map[string]string{idle: failed, latency: failed, pss: failed, readers: failed, hidden: failed}},
		{"finds one word", nil, 2, map[string]string{idle: failed, latency: failed, pss: failed, readers: failed, hidden: failed}},
		{"exits early", nil, 2, map[string]string{idle: failed, latency: failed, pss: failed, recall: failed, readers: failed, hidden: failed}},
		{"search hangs", func(l *timeouts) { l.call, l.stop = 200*time.Millisecond, 100*time.Millisecond }, 2,
			map[string]string{idle: failed, latency: failed, pss: failed, recall: failed, readers: failed, hidden: failed}},
		{"mcp hangs", func(l *timeouts) { l.start, l.stop = 500*time.Millisecond, 100*time.Millisecond }, 2,
			map[string]string{idle: failed, pss: failed, recall: failed, readers: failed, hidden: failed}},
		{"index hangs", func(l *timeouts) { l.index = 500 * time.Millisecond }, 2,
			map[string]string{idle: failed, peak: failed, checked: failed, recall: failed, readers: failed, hidden: failed}},
	}
	// Each mode starts 10 processes at a time. With the race detector they need
	// about 450 MB, so not all modes may run together on a computer with many
	// processors: without memory, a search can wait longer than its limit.
	slots := make(chan struct{}, 4)
	for _, test := range tests {
		t.Run(test.mode, func(t *testing.T) {
			t.Parallel()
			slots <- struct{}{}
			t.Cleanup(func() { <-slots })
			o := setup(t, test.mode)
			o.annotate = test.mode == "" || test.mode == "leaks"
			if test.change != nil {
				test.change(&o.timeouts)
			}
			var stdout, stderr bytes.Buffer
			code, err := run(t.Context(), o, &stdout, &stderr)
			if err != nil {
				t.Fatal(err)
			}
			var result report
			if err := readJSON(o.json, &result); err != nil {
				t.Fatal(err)
			}
			if code != exitCode(result.Rows) || (test.code >= 0 && code != test.code) || (test.code < 0 && code > 1) {
				t.Errorf("exit code = %d, want %d", code, test.code)
			}
			for measure, want := range test.verdicts {
				i := slices.IndexFunc(result.Rows, func(r row) bool { return r.Measure == measure })
				if i < 0 || result.Rows[i].Verdict != want {
					t.Errorf("%s: want %s", measure, want)
				}
			}
			if t.Failed() {
				t.Logf("%s%s", &stdout, &stderr)
			}
			// Only with -annotate, and not between the tables.
			if strings.Contains(stdout.String(), "::") ||
				strings.Contains(stderr.String(), "::error title=Budget::"+hidden) != (test.mode == "leaks") {
				t.Errorf("annotations: %s%s", &stdout, &stderr)
			}
			if test.mode == "wrong reference answers" {
				v := result.Contract
				if v == nil || v.Recall != 0.5 || v.MRR != 0.5 || len(v.WrongIdentifiers) != 2 ||
					v.WrongIdentifiers[0].Identifier != "ADR-0007" || v.WrongIdentifiers[1].Identifier != "ADR-0015" {
					t.Errorf("contract = %+v", v)
				}
				if v := result.Hidden; v == nil || v.Leaks != 2 {
					t.Errorf("hidden = %+v, want one question and one identifier", v)
				}
			}
			if test.mode != "" {
				return
			}

			data, err := os.ReadFile(o.json)
			if err != nil {
				t.Fatal(err)
			}
			host, err := os.Hostname()
			if err != nil {
				t.Fatal(err)
			}
			for _, private := range []string{o.corpus, o.binary, o.contract, host} {
				if strings.Contains(string(data)+stdout.String(), private) {
					t.Errorf("the output has %q", private)
				}
			}
			// Linux counts the peak only approximately, the more processors the less exactly.
			if result.Index == nil || result.Index.SizeBytes != 1 || result.Index.PeakBytes < sharedBytes*3/4 || result.Index.PeakBytes > 1<<30 {
				t.Errorf("index = %+v", result.Index)
			}
			if v := result.Check; v == nil || v.PeakBytes < sharedBytes*3/4 || !strings.Contains(stdout.String(), "| Time of check | ") {
				t.Errorf("check = %+v", v)
			}
			if v := result.Searches; v == nil || len(v.Milliseconds) != 100 || v.IdleBytes < 1<<20 || v.AfterBytes < v.IdleBytes+sharedBytes*3/4 {
				t.Errorf("searches = %+v", v)
			}
			if v := result.Processes; v == nil || len(v.PSSBytes) != 10 || slices.Min(v.PSSBytes) < 1<<18 ||
				result.Searches == nil || slices.Max(v.PSSBytes) > result.Searches.AfterBytes-sharedBytes/2 {
				t.Errorf("processes = %+v", v)
			}
			if v := result.Rebuild; v == nil || len(v.Runs) < 2 || v.Searches < 200 {
				t.Errorf("rebuild = %+v", v)
			}
			if v := result.Context; len(v) != 4 || v[0].Questions != 100 || v[0].WholeBytes != 100_000 || v[0].SectionBytes != 2000 ||
				v[0].SearchBytes == 0 || v[1].Questions != 0 || v[3].Questions != 40 || v[3].SectionBytes != 800 {
				t.Errorf("context = %+v", v)
			}
			if v := result.Contract; v == nil || v.Recall != 1 || v.MRR != 1 || len(v.Questions) != 40 {
				t.Errorf("contract = %+v", v)
			}
		})
	}
}

// Exit code 1 says that check read all documents and found problems.
func TestCheckExitCodes(t *testing.T) {
	for mode, measured := range map[string]bool{"": true, "check finds problems": true, "check gives no verdict": false} {
		o := setup(t, mode)
		p := program{path: o.binary, env: o.env, timeouts: o.timeouts}
		run, err := p.check(t.Context(), filepath.Join(o.corpus, "lorecite.yaml"))
		if (err == nil) != measured || (run.PeakBytes > 0) != measured {
			t.Errorf("%q: check = %+v, %v", mode, run, err)
		}
	}
}

func TestQueryCount(t *testing.T) {
	o := setup(t, "")
	data := `{"queries": [{"query": "a", "kind": "rare word"}], "must_not_be_found": [{"doc_id": "note.hidden"}]}`
	if err := os.WriteFile(filepath.Join(o.corpus, "queries.json"), []byte(data), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, err := run(t.Context(), o, &bytes.Buffer{}, &bytes.Buffer{}); code != 2 || err == nil {
		t.Errorf("run with one query = %d, %v, want 2 and an error", code, err)
	}
}

func TestCheckCommitted(t *testing.T) {
	contract := t.TempDir()
	git := func(args ...string) {
		t.Helper()
		cmd := exec.CommandContext(t.Context(), "git", args...)
		cmd.Dir = contract
		cmd.Env = append(slices.DeleteFunc(os.Environ(), func(variable string) bool { return strings.HasPrefix(variable, "GIT_") }),
			// A commit can start a maintenance process that still writes when the test removes the directory.
			"GIT_CONFIG_COUNT=1", "GIT_CONFIG_KEY_0=maintenance.auto", "GIT_CONFIG_VALUE_0=false")
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %q: %v\n%s", args, err, output)
		}
	}
	file := filepath.Join(contract, "corpus", "handbook", "a.md")
	write := func(text string) {
		t.Helper()
		if err := errors.Join(os.MkdirAll(filepath.Dir(file), 0o700), os.WriteFile(file, []byte(text), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	write("old")
	git("init", "-q")
	git("add", ".")
	git("-c", "user.name=test", "-c", "user.email=test@example.com", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "test")
	if err := checkCommitted(t.Context(), contract); err != nil {
		t.Errorf("committed corpus: %v", err)
	}
	write("changed")
	if err := (&measurement{contract: contract}).searchContract(t.Context()); err == nil || !strings.Contains(err.Error(), "a.md") {
		t.Errorf("changed corpus: %v, want an error that names a.md", err)
	}
}

func TestContractConfig(t *testing.T) {
	root := t.TempDir()
	dir, contract := filepath.Join(root, "work"), filepath.Join(root, "it's")
	if err := errors.Join(os.Mkdir(dir, 0o700), os.MkdirAll(filepath.Join(contract, "corpus"), 0o700)); err != nil {
		t.Fatal(err)
	}
	file, err := writeContractConfig(dir, contract)
	if err != nil {
		t.Fatal(err)
	}
	got, err := os.ReadFile(file)
	if err != nil {
		t.Fatal(err)
	}
	const want = `index: index.db
sources:
  - name: handbook
    path: '../it''s/corpus/handbook'
    git: true
  - name: vault
    path: '../it''s/corpus/vault'
    syntax: obsidian
policy:
  audience: {allow: []}
  status: {allow: [active], required: false}
  sensitivity: {allow: [public], required: false}
  source_class: {allow: [curated], required: false}
`
	if string(got) != want {
		t.Errorf("configuration:\n%s", got)
	}
}

func TestInterruptEndsTheChildren(t *testing.T) {
	o := setup(t, "index hangs")
	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	start := time.Now()
	code, err := run(ctx, o, &bytes.Buffer{}, &bytes.Buffer{})
	if code != 2 || err == nil {
		t.Errorf("run = %d, %v, want 2 and an error", code, err)
	}
	if took := time.Since(start); took > 10*time.Second {
		t.Errorf("the end took %s", took)
	}
}

func TestLinkToTheCorpus(t *testing.T) {
	o := setup(t, "")
	if err := os.Symlink(filepath.Join(o.corpus, "one.md"), filepath.Join(o.corpus, "again.md")); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(t.TempDir(), "corpus")
	if err := os.Symlink(o.corpus, link); err != nil {
		t.Fatal(err)
	}
	for _, o.corpus = range []string{o.corpus, link} {
		m, _, err := prepare(t.Context(), o)
		if err != nil {
			t.Fatal(err)
		}
		if m.report.CorpusFiles != 2 || m.report.CorpusBytes != 1006 {
			t.Errorf("%s: %d files with %d bytes, want 2 with 1006", o.corpus, m.report.CorpusFiles, m.report.CorpusBytes)
		}
	}
}

func TestVerdict(t *testing.T) {
	tests := []struct {
		value *float64
		want  string
	}{
		{nil, failed}, {new(math.NaN()), failed}, {new(-1.0), ok}, {new(20.0), ok}, {new(20.001), aboveTarget},
		{new(30.0), aboveTarget}, {new(30.001), needsFix}, {new(math.Inf(1)), needsFix},
	}
	for _, test := range tests {
		if got := verdict(test.value, 20, 30); got != test.want {
			t.Errorf("verdict(%v) = %s, want %s", test.value, got, test.want)
		}
	}
	// 0.9 - 0.87 is a little more than 0.03 in floating point.
	r := report{Contract: &contractValues{BaselineRecall: 0.9, Recall: 0.87}}
	r.judge()
	for _, line := range r.Rows {
		if line.Measure == recall && line.Verdict != aboveTarget {
			t.Errorf("a drop of 0.03 = %s", line.Verdict)
		}
	}
}

func TestExitCode(t *testing.T) {
	for want, verdicts := range [][]string{{ok, aboveTarget, notMeasured}, {needsFix, ok}, {failed, needsFix}} {
		var rows []row
		for _, v := range verdicts {
			rows = append(rows, row{Verdict: v})
		}
		if got := exitCode(rows); got != want {
			t.Errorf("exitCode(%v) = %d, want %d", verdicts, got, want)
		}
	}
	if got := exitCode([]row{{}}); got != 2 {
		t.Errorf("exitCode without a verdict = %d, want 2", got)
	}
}

// A planted regression must fail the job, and a value between target and limit
// must only warn.
func TestBudgets(t *testing.T) {
	// within returns a report with each value at its target.
	within := func() report {
		return report{
			Index:     &indexValues{indexRun: indexRun{PeakBytes: 200 << 20}},
			Check:     &indexRun{PeakBytes: 200 << 20},
			Searches:  &searchValues{IdleBytes: 20 << 20, AfterBytes: 40 << 20, Milliseconds: []float64{100}},
			Processes: &processValues{PSSBytes: []int64{125 << 20, 125 << 20}},
			Rebuild:   &rebuildValues{},
			Contract:  &contractValues{BaselineRecall: 0.9, Recall: 0.89},
			Hidden:    &hiddenValues{},
		}
	}
	tests := []struct {
		measure string
		plant   func(*report)
		verdict string
		level   string
		code    int
	}{
		{"", func(*report) {}, ok, "", 0},
		{idle, func(r *report) { r.Searches.IdleBytes = 31 << 20 }, needsFix, "error", 1},
		{"RSS after 100 searches", func(r *report) { r.Searches.AfterBytes = 61 << 20 }, needsFix, "error", 1},
		{pss, func(r *report) { r.Processes.PSSBytes = []int64{401 << 20} }, needsFix, "error", 1},
		{peak, func(r *report) { r.Index.PeakBytes = 401 << 20 }, needsFix, "error", 1},
		{checked, func(r *report) { r.Check.PeakBytes = 401 << 20 }, needsFix, "error", 1},
		{latency, func(r *report) { r.Searches.Milliseconds = []float64{301} }, needsFix, "error", 1},
		{recall, func(r *report) { r.Contract.Recall = 0.86 }, needsFix, "error", 1},
		{exact, func(r *report) { r.Contract.WrongIdentifiers = []wrongIdentifier{{}} }, needsFix, "error", 1},
		{readers, func(r *report) { r.Rebuild.Differences = 1 }, needsFix, "error", 1},
		{hidden, func(r *report) { r.Hidden.Leaks = 1 }, needsFix, "error", 1},
		{idle, func(r *report) { r.Searches.IdleBytes = 30 << 20 }, aboveTarget, "warning", 0},
		{latency, func(r *report) { r.Searches.Milliseconds = []float64{101} }, aboveTarget, "warning", 0},
		{checked, func(r *report) { r.Check.PeakBytes = 201 << 20 }, aboveTarget, "warning", 0},
		{peak, func(r *report) { r.Index = nil }, failed, "error", 2},
		{checked, func(r *report) { r.Check = nil }, failed, "error", 2},
	}
	for _, test := range tests {
		r := within()
		test.plant(&r)
		r.judge()
		if got := exitCode(r.Rows); got != test.code {
			t.Errorf("%s %s: exit code = %d, want %d", test.measure, test.verdict, got, test.code)
		}
		var out strings.Builder
		if err := r.annotations(&out); err != nil {
			t.Fatal(err)
		}
		if test.level == "" {
			if out.Len() > 0 {
				t.Errorf("annotations without a finding: %q", &out)
			}
			continue
		}
		start := "::" + test.level + " title=Budget::" + test.measure + ": " + test.verdict + " (value "
		if !strings.HasPrefix(out.String(), start) || strings.Count(out.String(), "\n") != 1 {
			t.Errorf("annotations = %q, want one line that starts with %q", &out, start)
		}
	}
}

func TestAnnotationText(t *testing.T) {
	value := 101.0
	r := report{Rows: []row{{Measure: latency, Unit: "ms", Value: &value, Target: 100, Limit: 300, Verdict: aboveTarget}}}
	var out strings.Builder
	if err := r.annotations(&out); err != nil {
		t.Fatal(err)
	}
	want := "::warning title=Budget::" + latency + ": above target (value 101 ms, target 100, limit 300)\n"
	if out.String() != want {
		t.Errorf("annotations = %q, want %q", &out, want)
	}
}

func TestPercentile(t *testing.T) {
	var hundred []float64
	for i := range 100 {
		hundred = append(hundred, float64(100-i))
	}
	for _, test := range []struct {
		values []float64
		p      int
		want   float64
	}{{hundred, 50, 50}, {hundred, 95, 95}, {hundred, 100, 100}, {[]float64{7}, 95, 7}, {[]float64{1, 2, 3}, 50, 2}} {
		if got := percentile(test.values, test.p); got != test.want {
			t.Errorf("p%d of %d values = %v, want %v", test.p, len(test.values), got, test.want)
		}
	}
	if !math.IsNaN(percentile(nil, 95)) {
		t.Error("a percentile without values is a number")
	}
}

func TestMemoryField(t *testing.T) {
	const status = "Name:\tVmRSS\nVmHWM:\t   20480 kB\nVmRSS:\t   10240 kB\nThreads:\t9\n"
	const smaps = "00400000-7ffd rollup\nRss:                2048 kB\nPss:                1024 kB\nPss_Dirty:           512 kB\n"
	tests := []struct {
		text, field string
		want        int64
	}{
		{status, "VmRSS", 10240 * 1024}, {smaps, "Pss", 1024 * 1024},
		{"Name:\tzombie\n", "VmRSS", 0}, {"Pss: 0 kB\n", "Pss", 0}, {"Pss: 12\n", "Pss", 0}, {"Pss: x kB\n", "Pss", 0},
	}
	for _, test := range tests {
		got, err := memoryField(test.text, test.field)
		if got != test.want || (err == nil) != (test.want > 0) {
			t.Errorf("memoryField(%q) = %d, %v, want %d", test.text, got, err, test.want)
		}
	}
}

func TestSettle(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		value := int64(2000)
		falling := func() (int64, error) { value = max(value-100, 1000); return value, nil }
		if got, err := settle(t.Context(), time.Minute, falling); got != 1000 || err != nil {
			t.Errorf("settle = %d, %v, want 1000", got, err)
		}
		growing := func() (int64, error) { value *= 2; return value, nil }
		if _, err := settle(t.Context(), time.Second, growing); !errors.Is(err, context.DeadlineExceeded) {
			t.Errorf("settle without a stable value = %v", err)
		}
	})
}

func TestParseAnswer(t *testing.T) {
	object := func(change func(answer, result map[string]any)) map[string]any {
		r := fakeResult("note.a", "text")
		a := map[string]any{"query": "q", "index_incomplete": false, "results": []any{r}}
		change(a, r)
		return a
	}
	if _, err := parseAnswer("q", object(func(_, _ map[string]any) {})); err != nil {
		t.Errorf("a valid answer: %v", err)
	}
	commit := strings.Repeat("0a", 20)
	if _, err := parseAnswer("q", object(func(_, r map[string]any) { r["citation"] = "handbook@" + commit + ":a.md" })); err != nil {
		t.Errorf("a citation with a commit: %v", err)
	}
	for name, content := range map[string]any{
		"nothing":          nil,
		"no query":         object(func(a, _ map[string]any) { delete(a, "query") }),
		"other query":      object(func(a, _ map[string]any) { a["query"] = "other" }),
		"null results":     object(func(a, _ map[string]any) { a["results"] = nil }),
		"six results":      object(func(a, r map[string]any) { a["results"] = slices.Repeat([]any{r}, 6) }),
		"unknown field":    object(func(a, _ map[string]any) { a["more"] = 1 }),
		"removed field":    object(func(_, r map[string]any) { r["score"] = 1.5 }),
		"empty text":       object(func(_, r map[string]any) { r["display_text"] = "" }),
		"long text":        object(func(_, r map[string]any) { r["display_text"] = strings.Repeat("ż", 401) }),
		"short commit":     object(func(_, r map[string]any) { r["citation"] = "handbook@12ab:a.md" }),
		"no commit":        object(func(_, r map[string]any) { r["citation"] = "handbook:a.md" }),
		"commit, no git":   object(func(_, r map[string]any) { r["citation"] = "vault@" + commit + ":a.md" }),
		"backslash":        object(func(_, r map[string]any) { r["citation"] = `bench:a\b.md` }),
		"upper section":    object(func(_, r map[string]any) { r["citation"] = "bench:a.md#Part" }),
		"space in section": object(func(_, r map[string]any) { r["citation"] = "bench:a.md#a b" }),
		"path goes up":     object(func(_, r map[string]any) { r["citation"] = "bench:../a.md#part" }),
		"unknown flag":     object(func(_, r map[string]any) { r["security_flags"] = []string{"other"} }),
		"duplicate flag":   object(func(_, r map[string]any) { r["security_flags"] = []string{"scan_flagged", "scan_flagged"} }),
		"unknown trust":    object(func(_, r map[string]any) { r["confidence"] = "" }),
		"extra in result":  object(func(_, r map[string]any) { r["path"] = "a.md" }),
		"text as a number": object(func(_, r map[string]any) { r["hierarchy"] = 1 }),
	} {
		if _, err := parseAnswer("q", content); !errors.Is(err, errInvalid) {
			t.Errorf("%s: error = %v", name, err)
		}
	}
}

func TestLeaks(t *testing.T) {
	list := []hiddenDocument{{DocID: "note.hidden", Path: "bench/x/hidden.md", Aliases: []string{"BX-0007"}}, {DocID: "ADR-0015"}}
	one := func(field string, value any) *mcp.CallToolResult {
		return &mcp.CallToolResult{StructuredContent: map[string]any{
			"query": "note.hidden", "results": []any{map[string]any{field: value}}}}
	}
	text := func(s string) *mcp.CallToolResult {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: s}}}
	}
	for name, test := range map[string]struct {
		reply *mcp.CallToolResult
		want  bool
	}{
		"visible":        {one("display_text", "BX-0008"), false},
		"id":             {one("doc_id", "note.hidden"), true},
		"path":           {one("citation", "bench:x/hidden.md#a"), true},
		"git path":       {one("citation", "bench@"+strings.Repeat("0", 40)+":x/hidden.md"), true},
		"text":           {one("display_text", "see BX-0007"), true},
		"hierarchy":      {one("hierarchy", []string{"A", "note.hidden"}), true},
		"unknown field":  {one("more", "BX-0007"), true},
		"no owner":       {one("display_text", "ADR-0015"), true},
		"path alone":     {one("display_text", "see x/hidden.md"), true},
		"upper case":     {one("display_text", "see NOTE.HIDDEN"), true},
		"other path":     {one("citation", "bench:x/open.md"), false},
		"content":        {text("see BX-0007"), true},
		"content query":  {text(`{"query": "note.hidden", "results": []}`), false},
		"content id":     {text(`{"query": "note.hidden", "results": [{"doc_id": "note.hidden"}]}`), true},
		"content escape": {text(`{"doc_id": "note\u002ehidden"}`), true},
		"content meta":   {&mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "{}", Meta: mcp.Meta{"x": "BX-0007"}}}}, true},
		"reply meta":     {&mcp.CallToolResult{Meta: mcp.Meta{"x": "BX-0007"}}, true},
		"other content":  {&mcp.CallToolResult{Content: []mcp.Content{&mcp.ResourceLink{URI: "file:///x", Name: "BX-0007"}}}, true},
		"nothing":        {&mcp.CallToolResult{}, false},
	} {
		if got, err := leaks("note.hidden", test.reply, list); err != nil || (len(got) > 0) != test.want {
			t.Errorf("%s: leaks = %v, %v, want %v", name, got, err, test.want)
		}
	}
}

func TestScore(t *testing.T) {
	rank, share := score([]string{"a", "b", "c", "d", "e", "f"}, []string{"b", "f"})
	if rank == nil || *rank != 2 || share != 0.5 {
		t.Errorf("score = %v, %v, want 2, 0.5", rank, share)
	}
	if rank, share := score([]string{"a"}, []string{"b"}); rank != nil || share != 0 {
		t.Errorf("score without a hit = %v, %v", rank, share)
	}
}

func TestIndexPath(t *testing.T) {
	for line, valid := range map[string]bool{
		"index: index.db": true, "index: sub/index.db": false, "index: ..": false, "index: ../index.db": false, "index: /tmp/index.db": false, "sources: []": false,
	} {
		config := t.TempDir() + "/lorecite.yaml"
		if err := os.WriteFile(config, []byte(line+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := indexPath(config); (err == nil) != valid {
			t.Errorf("%q: error = %v", line, err)
		}
	}
}

// The tables say which question and which identifier failed, only when one did.
func TestMarkdownNamesFailures(t *testing.T) {
	values := contractValues{
		Questions: []questionRank{
			{"q01", new(1), new(1)}, {"q02", new(4), new(2)}, {"q03", nil, new(13)}, {"q04", new(2), nil},
		},
		WrongIdentifiers: []wrongIdentifier{{Identifier: "ADR-0007"}, {Identifier: "ADR-0015"}},
	}
	for _, test := range []struct {
		values contractValues
		want   []string
	}{
		{values, []string{"| Questions below the baseline | q02 (2, now 4), q03 (13, now none) |\n",
			"| Wrong identifiers | ADR-0007, ADR-0015 |\n"}},
		{contractValues{Questions: values.Questions[:1]}, nil},
	} {
		var out strings.Builder
		if err := (&report{Contract: &test.values}).markdown(&out); err != nil {
			t.Fatal(err)
		}
		for _, want := range test.want {
			if !strings.Contains(out.String(), want) {
				t.Errorf("no %q in %s", want, &out)
			}
		}
		if test.want == nil && (strings.Contains(out.String(), "below the") || strings.Contains(out.String(), "Wrong")) {
			t.Errorf("failures without one: %s", &out)
		}
	}
}
