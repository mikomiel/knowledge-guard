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

// checkSources writes the findings of all sources in one form. Each error has the exit
// code 3, so that a CI job can tell a wrong document from a check that did not work.
func checkSources(ctx context.Context, file string, write func(checker.Report, io.Writer) error, stdout, stderr io.Writer) error {
	report, err := findProblems(ctx, file, stderr)
	if err == nil {
		err = write(report, interruptible{ctx, stdout})
	}
	code := exitCode(3)
	switch {
	case ctx.Err() != nil: // also when the whole report was written before the signal
		err = errors.New("interrupted")
	case err != nil:
	case report.Unverified() != "":
		err = errors.New(report.Unverified())
	case len(report.Findings) > 0:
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

func findProblems(ctx context.Context, file string, stderr io.Writer) (checker.Report, error) {
	c, rules, err := load(file)
	if err != nil {
		return checker.Report{}, err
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
	fmt.Fprintf(b, "documents: %d\nunchecked links: %d\nfindings: %d\n", report.Documents, report.Unchecked, len(report.Findings))
	if report.Incomplete {
		b.WriteString("status: incomplete\n")
	}
	return b.Flush()
}

func checkSARIF(report checker.Report, w io.Writer) error {
	return report.SARIF(w, buildinfo.Version())
}
