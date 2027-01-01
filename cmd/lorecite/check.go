package main

import (
	"bufio"
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/mikomiel/lorecite/internal/buildinfo"
	checker "github.com/mikomiel/lorecite/internal/check"
)

// baselineFiles are the values of --baseline and --write-baseline. At most one is set.
type baselineFiles struct{ known, write string }

// checkSources writes the findings of all sources in one form, or a new baseline. Each
// error has the exit code 3, so that a CI job can tell a wrong document from a check that
// did not work.
func checkSources(ctx context.Context, file string, baseline baselineFiles, write func(checker.Report, io.Writer) error, stdout, stderr io.Writer) error {
	report, err := findProblems(ctx, file, baseline.known, stderr)
	switch {
	case err != nil:
	case baseline.write != "":
		if err = checker.WriteBaseline(ctx, baseline.write, report); err == nil {
			_, err = fmt.Fprintf(stdout, "baseline: %d findings\n", len(report.Findings))
		}
	default:
		err = write(report, interruptible{ctx, stdout})
	}
	code := exitCode(3)
	switch {
	case ctx.Err() != nil: // also when the whole report was written before the signal
		err = errors.New("interrupted")
	case err != nil:
	case report.Unverified() != "":
		err = errors.New(report.Unverified())
	case len(report.Findings) > 0 && baseline.write == "":
		err, code = fmt.Errorf("the check found problems: %d", len(report.Findings)), 1
	default:
		return nil
	}
	fmt.Fprintln(stderr, "lorecite:", plain(err.Error()))
	return code
}

// interruptible fails after a signal, because a hostile document can make a report of
// many GB.
type interruptible struct {
	ctx context.Context
	io.Writer
}

func (w interruptible) Write(p []byte) (int, error) {
	if err := w.ctx.Err(); err != nil {
		return 0, err
	}
	return w.Writer.Write(p)
}

func findProblems(ctx context.Context, file, baseline string, stderr io.Writer) (checker.Report, error) {
	c, rules, err := load(file)
	if err != nil {
		return checker.Report{}, err
	}
	// Before the sources, so that a wrong name fails fast.
	var known checker.Baseline
	if baseline != "" {
		if known, err = checker.ReadBaseline(baseline); err != nil {
			return checker.Report{}, err
		}
	}
	corpus, err := checker.Read(ctx, c, rules)
	if err != nil {
		return checker.Report{}, err
	}
	if err := noteCut(corpus, rules, stderr); err != nil {
		return checker.Report{}, err
	}
	report, err := checker.Run(corpus, c, rules)
	if err != nil {
		return checker.Report{}, err
	}
	if baseline != "" {
		report = known.Apply(report)
	}
	noteUncommitted(ctx, c.Sources, stderr)
	return report, ctx.Err()
}

func checkText(report checker.Report, w io.Writer) error {
	b := bufio.NewWriter(w) // It keeps the first error for Flush.
	for _, f := range report.Findings {
		place := cmp.Or(f.File, f.Source+":"+f.Path)
		b.WriteString(oneLine(fmt.Sprintf("%s:%d: %s: %s: %q", place, f.Line, f.Rule, f.Message, label(f.Subject))))
		if err := b.WriteByte('\n'); err != nil {
			return err
		}
	}
	fixed := 0
	if report.Comparison != nil {
		for _, e := range report.Fixed {
			line := fmt.Sprintf("fixed: %s:%s: %s: %q", e.Source, e.Path, e.Rule, label(e.Subject))
			if e.Count > 1 {
				line += fmt.Sprintf(" (%d)", e.Count)
			}
			b.WriteString(oneLine(line))
			b.WriteByte('\n')
			fixed += e.Count
		}
	}
	fmt.Fprintf(b, "documents: %d\nunchecked links: %d\n", report.Documents, report.Unchecked)
	if report.Comparison != nil {
		fmt.Fprintf(b, "known findings: %d\nfixed findings: %d\nfindings of documents not found: %d\n", report.Known, fixed, report.NotFound)
	}
	fmt.Fprintf(b, "findings: %d\n", len(report.Findings))
	if report.Comparison != nil && fixed+report.NotFound > 0 {
		b.WriteString("Write the baseline again to remove what is fixed or not found.\n")
	}
	if report.Incomplete {
		b.WriteString("status: incomplete\n")
	}
	return b.Flush()
}

func checkSARIF(report checker.Report, w io.Writer) error {
	return report.SARIF(w, buildinfo.Version())
}
