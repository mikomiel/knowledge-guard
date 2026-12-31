package source_test

import (
	"errors"
	"iter"
	"slices"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/source"
)

func TestWithDigest(t *testing.T) {
	t.Parallel()
	sequence := func(end error, files ...source.File) iter.Seq2[source.File, error] {
		return func(yield func(source.File, error) bool) {
			for _, file := range files {
				if !yield(file, nil) {
					return
				}
			}
			if end != nil {
				yield(source.File{}, end)
			}
		}
	}
	// digest reads the files up to a limit, as a caller that stops early does.
	digest := func(limit int, files iter.Seq2[source.File, error]) (sum string, paths []string) {
		for file, err := range source.WithDigest(files, func(s string) { sum = s }) {
			if err == nil {
				paths = append(paths, file.Path+"="+string(file.Text))
			}
			if limit--; limit == 0 {
				break
			}
		}
		return sum, paths
	}
	file := func(path, text string) source.File { return source.File{Path: path, Text: []byte(text)} }

	files := sequence(nil, file("a", "1"), file("b", "2"))
	sum, paths := digest(0, files)
	if again, _ := digest(0, files); len(sum) != 64 || again != sum || !slices.Equal(paths, []string{"a=1", "b=2"}) {
		t.Errorf("digests %q and %q of %q", sum, again, paths)
	}
	seen := map[string]int{sum: -1}
	for i, other := range []iter.Seq2[source.File, error]{
		sequence(nil), sequence(nil, file("a", "1")), sequence(nil, file("a", "1"), file("b", "3")), sequence(nil, file("a", "1"), file("c", "2")),
		sequence(nil, file("a", "12"), file("b", "")), sequence(nil, file("a", ""), file("b", "2")),
		sequence(nil, file("a", ""), source.File{Path: "b", Problem: "too large"}), sequence(nil, file("a", ""), file("b", "")),
	} {
		got, _ := digest(0, other)
		if before, same := seen[got]; same {
			t.Errorf("lists %d and %d have the same digest", before, i)
		}
		seen[got] = i
	}
	if got, _ := digest(0, sequence(errors.New("away"), file("a", "1"))); got != "" {
		t.Errorf("digest %q after an error", got)
	}
	if got, _ := digest(1, files); got != "" {
		t.Errorf("digest %q after a stop", got)
	}
}
