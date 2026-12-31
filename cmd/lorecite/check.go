package main

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"strings"

	checker "github.com/mikomiel/lorecite/internal/check"
)

// checkSources prints the findings of all sources. Each error has the exit code 3, so
// that a CI job can tell a wrong document from a check that did not work.
func checkSources(ctx context.Context, file string, stdout, stderr io.Writer) error {
	report, err := findProblems(ctx, file, stderr)
	if err == nil {
		_, err = io.WriteString(stdout, checkText(report))
	}
	code := exitCode(3)
	switch {
	case ctx.Err() != nil: // also when the whole report was written before the signal
		err = errors.New("interrupted")
	case err != nil:
	case report.Incomplete:
		err = errors.New("not all documents could be read as a whole, so this check is incomplete. The command index names those that it skips")
	case report.Documents == 0:
		err = errors.New("there is no document to check")
	case len(report.Findings) > 0:
		err, code = fmt.Errorf("the check found problems: %d", len(report.Findings)), 1
	default:
		return nil
	}
	fmt.Fprintln(stderr, "lorecite:", plain(err.Error()))
	return code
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

func checkText(report checker.Report) string {
	var b strings.Builder
	for _, f := range report.Findings {
		place := cmp.Or(f.File, f.Source+":"+f.Path)
		b.WriteString(oneLine(fmt.Sprintf("%s:%d: %s: %s: %q", place, f.Line, f.Rule, f.Message, label(f.Subject))))
		b.WriteByte('\n')
	}
	fmt.Fprintf(&b, "documents: %d\nunchecked links: %d\nfindings: %d\n", report.Documents, report.Unchecked, len(report.Findings))
	if report.Incomplete {
		b.WriteString("status: incomplete\n")
	}
	return b.String()
}
