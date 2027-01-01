package main

import (
	"context"
	"fmt"
	"io"

	checker "github.com/mikomiel/lorecite/internal/check"
	"github.com/mikomiel/lorecite/internal/config"
	"github.com/mikomiel/lorecite/internal/policy"
)

func printGraph(ctx context.Context, file string, asJSON bool, stdout, stderr io.Writer) error {
	return printAnswer(file, asJSON, stdout, func(c *config.Config, rules policy.Rules) (any, error) {
		corpus, err := checker.Read(ctx, c, rules)
		if err != nil {
			return nil, err
		}
		noteUncommitted(ctx, c.Sources, stderr)
		if err := noteCut(corpus, rules, stderr); err != nil {
			return nil, err
		}
		if corpus.Incomplete {
			fmt.Fprintln(stderr, "lorecite: not all documents could be read as a whole, so this graph is incomplete. The command index names those that it skips")
		}
		return corpus.Graph(ctx, rules)
	})
}
