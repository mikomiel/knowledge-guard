package main

import (
	"fmt"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"
)

const configuration = `index: index.db
sources:
  - name: bench
    path: docs
policy:
  allow_audiences: []
  status: {allow: [active], required: false}
  sensitivity: {allow: [public], required: false}
  source_class: {allow: [curated], required: false}
`

type document struct {
	// path is relative to the source and has slashes on every platform.
	path    string
	id      string // empty: no front matter
	aliases []string
	hidden  bool
	lang    *language
	title   string
	// topics come more often in this document than in others.
	topics []string
	size   int
}

func (d *document) docID() string {
	if d.id == "" {
		return "bench/" + d.path
	}
	return d.id
}

type corpus struct {
	english, polish *language
	documents       []*document
	// references are the aliases that a text may name: only visible documents.
	references []string
	// counts holds how often a word stands in the text of visible documents.
	counts map[string]int
}

func newCorpus(files, size int) *corpus {
	r := newRandom(0)
	c := &corpus{english: newEnglish(r), polish: newPolish(r), counts: map[string]int{}}

	var areas []string
	for range 12 {
		areas = append(areas, c.name(r))
	}
	// One width for all numbers: then no identifier is a part of another one.
	width := max(4, len(fmt.Sprint(files)))
	total := 0
	for i := range files {
		d := &document{lang: c.english, hidden: i%33 == 7, size: r.fileSize()}
		if r.percent(40) {
			d.lang = c.polish
		}
		for range 12 {
			d.topics = append(d.topics, d.lang.content(r))
		}
		d.title = capital(d.topics[0]) + " " + d.topics[1] + " " + d.topics[2]
		slug := fmt.Sprintf("%s-%0*d", c.name(r), width, i)
		d.path = path.Join(r.pick(areas), slug+".md")
		if r.percent(60) {
			d.path = path.Join(r.pick(areas), r.pick(areas), slug+".md")
		}
		if d.hidden || !r.percent(8) {
			d.id = "note." + slug
			if d.hidden || i%5 < 2 {
				d.aliases = append(d.aliases, fmt.Sprintf("BX-%0*d", width, i))
			}
			if r.percent(5) {
				d.aliases = append(d.aliases, fmt.Sprintf("unit-%0*d.toml", width, i))
			}
		}
		if !d.hidden {
			c.references = append(c.references, d.aliases...)
		}
		c.documents = append(c.documents, d)
		total += d.size
	}
	for _, d := range c.documents {
		d.size = int(int64(d.size) * int64(size) / int64(total))
	}
	return c
}

// name returns an invented word with ASCII letters only.
func (c *corpus) name(r random) string {
	return c.english.inflections[r.below(stemsPerLanguage)][0]
}

// fileSize has a long tail and a mean of about 12 KB.
func (r random) fileSize() int {
	switch n := r.below(1000); {
	case n < 100:
		return r.between(500, 2_000)
	case n < 850:
		return r.between(2_000, 15_000)
	case n < 970:
		return r.between(15_000, 30_000)
	case n < 997:
		return r.between(30_000, 100_000)
	default:
		return r.between(230_000, 500_000)
	}
}

// write returns the size of all documents together.
func (c *corpus) write(out string) (int, error) {
	total := 0
	for i, d := range c.documents {
		t := &text{corpus: c, document: d, r: newRandom(i + 1)}
		t.write()
		name := filepath.Join(out, "docs", filepath.FromSlash(d.path))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			return 0, err
		}
		if err := os.WriteFile(name, t.out, 0o644); err != nil {
			return 0, err
		}
		total += len(t.out)
	}
	queries, err := c.queries(newRandom(len(c.documents) + 1))
	if err != nil {
		return 0, err
	}
	if err := os.WriteFile(filepath.Join(out, "queries.json"), queries, 0o644); err != nil {
		return 0, err
	}
	return total, os.WriteFile(filepath.Join(out, "knowledge-guard.yaml"), []byte(configuration), 0o644)
}

// text builds one document.
type text struct {
	*corpus
	*document
	r   random
	out []byte
}

func (t *text) printf(format string, args ...any) { t.out = fmt.Appendf(t.out, format, args...) }

func (t *text) full() bool { return len(t.out) >= t.size }

func (t *text) write() {
	if t.id != "" {
		t.frontMatter()
	}
	t.printf("# %s\n\n", t.title)
	t.paragraph()
	level := 1
	for !t.full() {
		level = t.r.between(2, min(4, level+1))
		heading := t.r.pick(t.lang.headings)
		if t.r.percent(85) {
			heading = capital(t.words(t.r.between(1, 4)))
		}
		t.printf("%s %s\n\n", strings.Repeat("#", level), heading)
		for range t.r.between(1, 5) {
			t.block()
			if t.full() {
				break
			}
		}
	}
}

func (t *text) frontMatter() {
	t.printf("---\nid: %s\ntitle: %s\n", t.id, t.title)
	if t.hidden && t.r.percent(50) {
		t.printf("audience: board\n")
	} else if t.hidden {
		t.printf("audience: [board, crew]\n")
	}
	for _, line := range []string{"status: active", "sensitivity: public", "source_class: curated"} {
		if t.r.percent(75) {
			t.printf("%s\n", line)
		}
	}
	if len(t.aliases) > 0 {
		t.printf("aliases:\n")
	}
	for _, alias := range t.aliases {
		t.printf("  - %s\n", alias)
	}
	t.printf("---\n\n")
}

func (t *text) block() {
	switch n := t.r.below(100); {
	case n < 62:
		t.paragraph()
	case n < 78:
		ordered := t.r.percent(30)
		for i := range t.r.between(3, 8) {
			if ordered {
				t.printf("%d. ", i+1)
			} else {
				t.printf("- ")
			}
			t.printf("%s\n", capital(t.words(t.r.between(3, 12))))
		}
		t.printf("\n")
	case n < 86:
		t.table()
	case n < 95:
		t.code()
	default:
		t.printf("> %s\n\n", t.sentence())
	}
}

func (t *text) paragraph() {
	for range t.r.between(2, 7) {
		t.printf("%s ", t.sentence())
		if t.full() {
			break
		}
	}
	t.out[len(t.out)-1] = '\n'
	t.printf("\n")
}

func (t *text) table() {
	columns := t.r.between(2, 4)
	for row := range t.r.between(4, 10) {
		for column := range columns {
			switch {
			case row == 1:
				t.printf("|---")
			case row > 1 && column > 0 && t.r.percent(50):
				t.printf("| %d ", t.r.below(10_000))
			default:
				t.printf("| %s ", t.words(t.r.between(1, 3)))
			}
		}
		t.printf("|\n")
	}
	t.printf("\n")
}

func (t *text) code() {
	t.printf("```toml\n# %s\n[%s]\n", t.words(4), t.name(t.r))
	for range t.r.between(2, 10) {
		if t.r.percent(50) {
			t.printf("%s_%s = %d\n", t.name(t.r), t.name(t.r), t.r.below(100_000))
		} else {
			t.printf("%s = \"%s-%05x\"\n", t.name(t.r), t.name(t.r), t.r.below(1<<20))
		}
	}
	t.printf("```\n\n")
}

func (t *text) sentence() string {
	s := capital(t.words(t.r.between(4, 11)))
	switch n := t.r.below(100); {
	case n < 35:
		s += ", " + t.words(t.r.between(3, 8))
	case n < 41:
		s += fmt.Sprintf(" %d", t.r.below(5000))
	case n < 44:
		s += " (" + t.r.pick(t.references) + ")"
	case n < 47:
		s += fmt.Sprintf(" [%s](https://example.com/%s)", t.words(2), t.name(t.r))
	case n < 51:
		s += " **" + t.words(2) + "**"
	}
	return s + "."
}

func (t *text) words(n int) string {
	list := make([]string, n)
	for i := range list {
		if t.r.percent(8) {
			list[i] = t.r.pick(t.topics)
		} else {
			list[i] = t.lang.word(t.r)
		}
		if !t.hidden {
			t.counts[list[i]]++
		}
	}
	return strings.Join(list, " ")
}

func capital(s string) string {
	first, size := utf8.DecodeRuneInString(s)
	return string(unicode.ToUpper(first)) + s[size:]
}
