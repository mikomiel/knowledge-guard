package main

import (
	"context"
	"fmt"
	"io"

	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/source"
)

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
