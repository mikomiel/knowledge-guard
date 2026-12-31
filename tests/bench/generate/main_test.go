package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// The digest of the paths and the content of the small corpus. Another value
// means another corpus: results from before the change cannot be compared.
const smallDigest = "51c0ff0babca5399c3781105c56ac9afb5e2109e7f7444f156110fda5ae7cce2"

func small(t *testing.T) string {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "corpus")
	if _, err := run(dir, 40, 480_000); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestSameFlagsGiveSameBytes(t *testing.T) {
	for range 2 {
		sum := sha256.New()
		dir := os.DirFS(small(t))
		err := fs.WalkDir(dir, ".", func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := fs.ReadFile(dir, name)
			sum.Write([]byte(name + "\x00"))
			sum.Write(data)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
		if got := hex.EncodeToString(sum.Sum(nil)); got != smallDigest {
			t.Errorf("digest = %s, want %s", got, smallDigest)
		}
	}
}

func TestQueriesAndHiddenDocuments(t *testing.T) {
	dir := small(t)
	data, err := os.ReadFile(filepath.Join(dir, "queries.json"))
	if err != nil {
		t.Fatal(err)
	}
	var file queryFile
	if err := json.Unmarshal(data, &file); err != nil {
		t.Fatal(err)
	}
	seen, kinds := map[string]bool{}, map[string]int{}
	for _, q := range file.Queries {
		seen[q.Query] = true
		kinds[q.Kind]++
	}
	if len(seen) != 100 || len(kinds) != 7 {
		t.Errorf("%d distinct queries of the kinds %v", len(seen), kinds)
	}

	var visible strings.Builder
	hidden := map[string]hiddenDocument{}
	for _, d := range file.MustNotBeFound {
		hidden[strings.TrimPrefix(d.Path, "bench/")] = d
	}
	found := 0
	docs := os.DirFS(filepath.Join(dir, "docs"))
	err = fs.WalkDir(docs, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		text, err := fs.ReadFile(docs, name)
		d, isHidden := hidden[name]
		if got := strings.Contains(string(text), "\naudience: "); got != isHidden {
			t.Errorf("%s: audience = %v, listed as hidden = %v", name, got, isHidden)
		}
		if isHidden {
			found++
			if !strings.Contains(string(text), "\nid: "+d.DocID+"\n") {
				t.Errorf("%s does not have the id %s", name, d.DocID)
			}
		} else {
			visible.Write(text)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	if found == 0 || found != len(hidden) {
		t.Errorf("found %d of %d hidden documents", found, len(hidden))
	}
	for _, d := range hidden {
		for _, name := range append(d.Aliases, d.DocID) {
			if strings.Contains(visible.String(), name) {
				t.Errorf("a visible document names %s", name)
			}
		}
	}
	lower := strings.ToLower(visible.String())
	for _, q := range file.Queries {
		if q.Kind == "no hit" && strings.Contains(lower, q.Query) {
			t.Errorf("a document holds %q", q.Query)
		}
		if q.Kind == "identifier" && !strings.Contains(visible.String(), q.Query) {
			t.Errorf("no document holds %q", q.Query)
		}
	}
}

func TestFullCorpusPlan(t *testing.T) {
	c := newCorpus(5000, 60_000_000)
	for _, l := range []*language{c.english, c.polish} {
		distinct := slices.Compact(slices.Sorted(slices.Values(l.ranked)))
		if len(distinct) != len(l.ranked) || len(distinct) < 10_000 {
			t.Errorf("%d distinct of %d words", len(distinct), len(l.ranked))
		}
	}
	if n := len(c.english.ranked) + len(c.polish.ranked); n < 20_000 {
		t.Errorf("the vocabulary has %d words", n)
	}
	hidden, medium, long, polish := 0, 0, 0, 0
	ids := map[string]bool{}
	for _, d := range c.documents {
		ids[d.docID()] = true
		if d.hidden {
			hidden++
		}
		if d.lang == c.polish {
			polish++
		}
		if d.size >= 2_000 && d.size <= 15_000 {
			medium++
		}
		if d.size > 200_000 {
			long++
		}
	}
	if len(ids) != 5000 {
		t.Errorf("%d distinct ids", len(ids))
	}
	if hidden < 100 || hidden > 250 || medium < 3000 || long < 3 || long > 50 || polish < 1500 || polish > 2500 {
		t.Errorf("hidden %d, 2 to 15 KB %d, over 200 KB %d, Polish %d", hidden, medium, long, polish)
	}
}

// In a Zipf distribution, the frequency times the rank is constant.
func TestWordFrequencies(t *testing.T) {
	c := newCorpus(40, 2_000_000)
	if _, err := c.write(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	var counts []int
	for _, w := range c.english.ranked {
		counts = append(counts, c.counts[w])
	}
	slices.Sort(counts)
	slices.Reverse(counts)
	low, high := math.MaxInt, 0
	for _, rank := range []int{3, 10, 30, 100, 300, 1000} {
		product := counts[rank-1] * rank
		low, high = min(low, product), max(high, product)
	}
	if low == 0 || high > 4*low {
		t.Errorf("frequency times rank goes from %d to %d", low, high)
	}
}

func TestDocumentShape(t *testing.T) {
	c := newCorpus(40, 2_000_000)
	d := slices.MaxFunc(c.documents, func(a, b *document) int { return a.size - b.size })
	text := &text{corpus: c, document: d, r: newRandom(1)}
	text.write()
	for _, pattern := range []string{`# \S`, `## \S`, `### \S`, `#### \S`, "```toml\n# ", `- \S`, `1\. \S`, `\|---\|`, `> \S`} {
		if !regexp.MustCompile(`(?m)^` + pattern).Match(text.out) {
			t.Errorf("the document has no %q", pattern)
		}
	}
}

func TestRefusals(t *testing.T) {
	used := t.TempDir()
	if err := os.WriteFile(filepath.Join(used, "own.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := run(used, 40, 480_000); err == nil {
		t.Error("run wrote into a directory that has content")
	}
	if _, err := run(t.TempDir(), 40, 1000); err == nil {
		t.Error("run accepted files that are too small")
	}
}
