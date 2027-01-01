package check_test

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/config"
)

// The time must not be the number of the links times the number of the documents,
// or times the number of the links to one of them. Not parallel, as TestResolveTime.
func TestGraphTime(t *testing.T) {
	if testing.Short() {
		t.Skip("5000 documents")
	}
	const documents, many = 5000, 100_000
	dir := t.TempDir()
	files := map[string]string{"hub.md": strings.Repeat("- [[n0]]\n", many)}
	for i := range documents {
		var b strings.Builder
		for n := range 10 {
			to := (i*7 + n) % documents
			fmt.Fprintf(&b, "[a](n%d.md) and [[n%d]]\n", to, to)
		}
		files[fmt.Sprintf("n%d.md", i)] = b.String()
	}
	write(t, dir, files)
	sources := []config.Source{{Name: "vault", Path: dir, Obsidian: true}}
	start := time.Now()
	g, err := readCorpus(t, sources...).Graph(t.Context(), rulesFor(t, sources))
	took := time.Since(start)
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("%d links in %s", g.Metrics.Links.Resolved, took)
	if g.Incomplete || g.Metrics.Links.Resolved != documents*20+many || g.Metrics.Links.Broken != 0 {
		t.Errorf("incomplete %t, %+v", g.Incomplete, g.Metrics)
	}
	if took > timeLimit {
		t.Errorf("more than %s: %s", timeLimit, took)
	}
}

// Half a graph must not look like a whole one.
func TestGraphInterrupted(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, dir, map[string]string{"a.md": "[b](b.md)\n", "b.md": ""})
	source := config.Source{Name: "docs", Path: dir}
	c := readCorpus(t, source)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := c.Graph(ctx, rulesFor(t, []config.Source{source})); !errors.Is(err, context.Canceled) {
		t.Errorf("the error is %v", err)
	}
}
