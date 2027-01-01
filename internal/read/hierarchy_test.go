package read

import (
	"encoding/json"
	"fmt"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/source"
)

// A reader makes the headings above a section from the levels. They must be those
// that the index has, because a search answers with these.
func TestHierarchies(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("ł😀", 900)
	texts := []string{
		"", "only text\n",
		"text\n\n# a\n## b\n### c\n## d\n# e\n",
		"### deep first\n# a\n#### skipped\n## b\n###### c\n### d\n### d\n",
		"#\n## \n### x\n##\n# #\n",
		"# " + long + "\n## " + long + "\n## b\n# " + long + "\n### c...\n",
		"a\n===\nb\nc\n---\n### d\n",
		"---\ntitle: other\n---\n\n## a\n# b\n",
		"# \"q\" \\\\ \\<b\\> &amp; 'x' &#0; \x00 \x01 \u2028 \ufeff\n## [1]\n### null\n## {\"a\": 1}\n### 1.0\n# \U0010ffff\n",
		"\r# a\r## b\r\n# c\n\r",
	}
	random := rand.New(rand.NewPCG(1, 2))
	for range 20 {
		var b strings.Builder
		for i := range 60 {
			fmt.Fprintf(&b, "%s %s\n", strings.Repeat("#", 1+random.IntN(6)), []string{"", "a", "b", fmt.Sprint(i)}[random.IntN(4)])
		}
		texts = append(texts, b.String())
	}
	p, err := policy.New(policy.Config{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "index.db")
	report, err := index.Build(t.Context(), path, "one", time.Now(), policy.Rules{"vault": p}, []index.Source{{Name: "vault", Files: func(yield func(source.File, error) bool) {
		for i, text := range texts {
			if !yield(source.File{Path: fmt.Sprintf("%03d.md", i), Text: []byte(text)}, nil) {
				return
			}
		}
	}}})
	if err != nil || report.Documents != len(texts) {
		t.Fatalf("Build() = %+v, %v", report, err)
	}
	file, err := index.Open(t.Context(), path, "one")
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	for i, text := range texts {
		sections, err := readSections(t.Context(), file, int64(i+1))
		if err != nil {
			t.Fatal(err)
		}
		var stored string
		if err := file.QueryRowContext(t.Context(), "SELECT json_group_array(json(hierarchy) ORDER BY id) FROM sections WHERE document = ?", i+1).Scan(&stored); err != nil {
			t.Fatal(err)
		}
		var want [][]string
		if err := json.Unmarshal([]byte(stored), &want); err != nil {
			t.Fatal(err)
		}
		if got := hierarchies(sections); !slices.EqualFunc(got, want, slices.Equal[[]string]) {
			t.Errorf("%.80q: headings %.300q, the index has %.300q", text, got, want)
		}
		for n, s := range sections {
			if last := len(want[n]) - 1; last >= 0 && s.title != want[n][last] {
				t.Errorf("%.80q: title %.80q, the index has %.80q", text, s.title, want[n][last])
			}
		}
	}
}
