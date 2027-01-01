//go:build linux

package main

import (
	"fmt"
	"io"
	"math"
	"slices"
	"strconv"
	"strings"
)

// report is the JSON output. A nil part means that its measurement failed. It
// holds no host name, user name or absolute path: the text of an error can
// have one, so errors go only to the standard error output.
type report struct {
	Program     string          `json:"program"`
	GoVersion   string          `json:"go_version"`
	System      string          `json:"system"`
	CPU         string          `json:"cpu"`
	Cores       int             `json:"cores"`
	CorpusFiles int             `json:"corpus_files"`
	CorpusBytes int64           `json:"corpus_bytes"`
	Index       *indexValues    `json:"index"`
	Check       *indexRun       `json:"check"`
	Searches    *searchValues   `json:"searches"`
	Processes   *processValues  `json:"processes"`
	Rebuild     *rebuildValues  `json:"rebuild"`
	Contract    *contractValues `json:"contract"`
	Context     []contextValues `json:"context"`
	Hidden      *hiddenValues   `json:"hidden"`
	Rows        []row           `json:"rows"`
}

type indexValues struct {
	indexRun
	SizeBytes int64 `json:"size_bytes"`
}

type searchValues struct {
	IdleBytes  int64 `json:"idle_rss_bytes"`
	AfterBytes int64 `json:"after_searches_rss_bytes"`
	// Milliseconds has one value for each search, in the order of the calls.
	Milliseconds []float64 `json:"milliseconds"`
}

type processValues struct {
	PSSBytes []int64 `json:"pss_bytes"`
}

type rebuildValues struct {
	Runs        []indexRun `json:"runs"`
	Searches    int        `json:"searches"`
	Errors      int        `json:"errors"`
	Differences int        `json:"differences"`
}

type contractValues struct {
	Recall           float64           `json:"recall_at_5"`
	BaselineRecall   float64           `json:"baseline_recall_at_5"`
	MRR              float64           `json:"mrr"`
	BaselineMRR      float64           `json:"baseline_mrr"`
	Questions        []questionRank    `json:"questions"`
	WrongIdentifiers []wrongIdentifier `json:"wrong_identifiers"`
}

type questionRank struct {
	ID       string `json:"id"`
	Rank     *int   `json:"rank"`
	Baseline *int   `json:"baseline_rank"`
}

type wrongIdentifier struct {
	Identifier string  `json:"identifier"`
	Want       *string `json:"want"`
	Got        *string `json:"got"`
}

type hiddenValues struct {
	Answers   int      `json:"answers"`
	Leaks     int      `json:"leaks"`
	Documents []string `json:"documents"`
}

// bytesPerToken is an estimate for the table, see README.md. The JSON has bytes.
const bytesPerToken = 4

const (
	ok          = "ok"
	aboveTarget = "above target"
	needsFix    = "needs a fix"
	failed      = "failed"
	notMeasured = "not measured here"
)

type row struct {
	Measure string   `json:"measure"`
	Unit    string   `json:"unit"`
	Value   *float64 `json:"value"`
	Target  float64  `json:"target"`
	Limit   float64  `json:"limit"`
	Verdict string   `json:"verdict"`
}

// limits holds the table of issue 3, the peak of check, and as the last row the
// rule that no answer shows a hidden document.
var limits = []struct {
	measure, unit string
	target, limit float64
	// value is nil for a row that this program does not measure.
	value func(*report) *float64
}{
	{"Idle RSS (stdio)", "MiB", 20, 30, func(r *report) *float64 {
		return from(r.Searches, func(v *searchValues) float64 { return mib(v.IdleBytes) })
	}},
	{"RSS after 100 searches", "MiB", 40, 60, func(r *report) *float64 {
		return from(r.Searches, func(v *searchValues) float64 { return mib(v.AfterBytes) })
	}},
	{"PSS of 10 processes together", "MiB", 250, 400, func(r *report) *float64 {
		return from(r.Processes, func(v *processValues) float64 {
			sum := int64(0)
			for _, bytes := range v.PSSBytes {
				sum += bytes
			}
			return mib(sum)
		})
	}},
	{"Peak during index build", "MiB", 200, 400, func(r *report) *float64 {
		return from(r.Index, func(v *indexValues) float64 { return mib(v.PeakBytes) })
	}},
	{"Peak during check", "MiB", 200, 400, func(r *report) *float64 {
		return from(r.Check, func(v *indexRun) float64 { return mib(v.PeakBytes) })
	}},
	{"p95 search latency", "ms", 100, 300, func(r *report) *float64 {
		return from(r.Searches, func(v *searchValues) float64 { return percentile(v.Milliseconds, 95) })
	}},
	{"recall@5, drop against the baseline", "", 0.01, 0.03, func(r *report) *float64 {
		return from(r.Contract, func(v *contractValues) float64 { return round(v.BaselineRecall - v.Recall) })
	}},
	{"Identifier queries with a wrong first hit", "", 0, 0, func(r *report) *float64 {
		return from(r.Contract, func(v *contractValues) float64 { return float64(len(v.WrongIdentifiers)) })
	}},
	{"Section boundaries", "", 0, 0, nil},
	{"Errors and differences of 10 readers during a rebuild", "", 0, 0, func(r *report) *float64 {
		return from(r.Rebuild, func(v *rebuildValues) float64 { return float64(v.Errors + v.Differences) })
	}},
	{"Answers that show a hidden document", "", 0, 0, func(r *report) *float64 {
		return from(r.Hidden, func(v *hiddenValues) float64 { return float64(v.Leaks) })
	}},
}

func from[T any](part *T, value func(*T) float64) *float64 {
	if part == nil {
		return nil
	}
	return new(value(part))
}

func mib(bytes int64) float64 { return float64(bytes) / (1 << 20) }

// round removes the noise of the last bits, so that a value at a limit stays there.
func round(x float64) float64 { return math.Round(x*1e6) / 1e6 }

// percentile uses the nearest rank: the smallest value that at least p percent
// of the values do not exceed.
func percentile(values []float64, p int) float64 {
	if len(values) == 0 {
		return math.NaN()
	}
	rank := (len(values)*p + 99) / 100
	return slices.Sorted(slices.Values(values))[max(rank, 1)-1]
}

func verdict(value *float64, target, limit float64) string {
	switch {
	case value == nil || math.IsNaN(*value):
		return failed
	case *value <= target:
		return ok
	case *value <= limit:
		return aboveTarget
	default:
		return needsFix
	}
}

func (r *report) judge() {
	for _, l := range limits {
		line := row{Measure: l.measure, Unit: l.unit, Target: l.target, Limit: l.limit, Verdict: notMeasured}
		if l.value != nil {
			line.Value = l.value(r)
			line.Verdict = verdict(line.Value, l.target, l.limit)
		}
		r.Rows = append(r.Rows, line)
	}
}

// exitCode is 2 when a row failed, 1 when a row needs a fix, else 0.
func exitCode(rows []row) int {
	code := 0
	for _, line := range rows {
		switch line.Verdict {
		case ok, aboveTarget, notMeasured:
		case needsFix:
			code = max(code, 1)
		default:
			code = 2
		}
	}
	return code
}

func number(x float64) string { return strconv.FormatFloat(math.Round(x*1000)/1000, 'f', -1, 64) }

func (x row) shownValue() string {
	if x.Value == nil {
		return "-"
	}
	return number(*x.Value)
}

// annotations writes a GitHub Actions warning for each row above its target,
// and an error for each row that makes the exit code not 0.
func (r *report) annotations(w io.Writer) error {
	var out []byte
	for _, x := range r.Rows {
		level := "error"
		switch x.Verdict {
		case ok, notMeasured:
			continue
		case aboveTarget:
			level = "warning"
		}
		value := strings.TrimSpace(x.shownValue() + " " + x.Unit)
		out = fmt.Appendf(out, "::%s title=Budget::%s: %s (value %s, target %s, limit %s)\n",
			level, x.Measure, x.Verdict, value, number(x.Target), number(x.Limit))
	}
	_, err := w.Write(out)
	return err
}

// below names the questions with a worse rank than in the baseline.
func (v contractValues) below() string {
	var names []string
	for _, q := range v.Questions {
		switch {
		case q.Baseline == nil || (q.Rank != nil && *q.Rank <= *q.Baseline):
		case q.Rank == nil:
			names = append(names, fmt.Sprintf("%s (%d, now none)", q.ID, *q.Baseline))
		default:
			names = append(names, fmt.Sprintf("%s (%d, now %d)", q.ID, *q.Baseline, *q.Rank))
		}
	}
	return strings.Join(names, ", ")
}

func (v contractValues) wrong() string {
	var names []string
	for _, w := range v.WrongIdentifiers {
		names = append(names, w.Identifier)
	}
	return strings.Join(names, ", ")
}

func (r *report) markdown(w io.Writer) error {
	var out []byte
	line := func(format string, args ...any) { out = fmt.Appendf(out, format+"\n", args...) }

	line("%s, built with %s, %s, %s, %d cores", r.Program, r.GoVersion, r.System, r.CPU, r.Cores)
	line("Corpus: %d files, %d bytes\n", r.CorpusFiles, r.CorpusBytes)
	line("| Measure | Unit | Value | Target | Limit | Verdict |\n|---|---|---|---|---|---|")
	for _, x := range r.Rows {
		line("| %s | %s | %s | %s | %s | %s |", x.Measure, x.Unit, x.shownValue(), number(x.Target), number(x.Limit), x.Verdict)
	}

	line("\n| Value without a limit | |\n|---|---|")
	if v := r.Index; v != nil {
		line("| Time of the index build | %s s |", number(v.Seconds))
		line("| Size of the index | %s MiB |", number(mib(v.SizeBytes)))
	}
	if v := r.Check; v != nil {
		line("| Time of check | %s s |", number(v.Seconds))
	}
	if v := r.Searches; v != nil {
		line("| First search | %s ms |", number(v.Milliseconds[0]))
		line("| p50 search latency | %s ms |", number(percentile(v.Milliseconds, 50)))
		line("| Maximum search latency | %s ms |", number(percentile(v.Milliseconds, 100)))
	}
	if v := r.Rebuild; v != nil {
		line("| Searches during %d rebuilds | %d |", len(v.Runs), v.Searches)
	}
	if v := r.Contract; v != nil {
		line("| recall@5 (baseline) | %s (%s) |", number(v.Recall), number(v.BaselineRecall))
		line("| MRR (baseline) | %s (%s) |", number(v.MRR), number(v.BaselineMRR))
		if below := v.below(); below != "" {
			line("| Questions below the baseline | %s |", below)
		}
		if wrong := v.wrong(); wrong != "" {
			line("| Wrong identifiers | %s |", wrong)
		}
	}

	line("\n| Context for one question (estimated tokens) | Questions | Whole file | Search | Section | Saved |\n|---|---|---|---|---|---|")
	for _, v := range r.Context {
		if v.Questions > 0 {
			n := int64(v.Questions) * bytesPerToken
			line("| %s | %d | %d | %d | %d | %.0f %% |", v.Group, v.Questions, v.WholeBytes/n, v.SearchBytes/n, v.SectionBytes/n, 100*v.saved())
		}
	}
	_, err := w.Write(out)
	return err
}
