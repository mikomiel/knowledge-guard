package main

import (
	"context"
	"fmt"
	"io"

	checker "github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

// noteCut names each document that makes the result incomplete because the parser cut it.
func noteCut(corpus *checker.Corpus, rules policy.Rules, stderr io.Writer) error {
	names, err := corpus.Cut(rules)
	for _, name := range names {
		fmt.Fprintln(stderr, "lorecite:", oneLine(name)+": a block, such as a table, has more than 64 KiB of text, and the rest of it was not read")
	}
	return err
}

// noteUncommitted says for each Git source when the work tree differs from the commit,
// also in a file that is no document, because a link can lead to it. It gives no number
// and no path, because a hidden document counts too.
func noteUncommitted(ctx context.Context, sources []config.Source, stderr io.Writer) {
	for _, s := range sources {
		if !s.Git {
			continue
		}
		// With a warning of Git, a change and an error come together.
		changed, err := source.HasChanges(ctx, s)
		if changed {
			fmt.Fprintf(stderr, "lorecite: source %s: there are changes that are not committed. This command reads the commit\n", s.Name)
		}
		if err != nil && ctx.Err() == nil {
			fmt.Fprintf(stderr, "lorecite: source %s: cannot check for changes that are not committed\n", s.Name)
		}
	}
}
