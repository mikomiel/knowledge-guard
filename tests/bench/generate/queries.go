package main

import (
	"cmp"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const queryCount = 100

type query struct {
	Query string `json:"query"`
	Kind  string `json:"kind"`
}

// hiddenDocument names a document that no answer may show. Path starts with
// the name of the source.
type hiddenDocument struct {
	DocID   string   `json:"doc_id"`
	Path    string   `json:"path"`
	Aliases []string `json:"aliases"`
}

type queryFile struct {
	Queries        []query          `json:"queries"`
	MustNotBeFound []hiddenDocument `json:"must_not_be_found"`
}

// queries needs the word counts, so it runs after the documents.
func (c *corpus) queries(r random) ([]byte, error) {
	var file queryFile
	used := map[string]bool{}
	add := func(kind, text string) bool {
		if used[text] {
			return false
		}
		used[text] = true
		file.Queries = append(file.Queries, query{text, kind})
		return true
	}

	for _, l := range []*language{c.english, c.polish} {
		var seen []string
		for _, w := range l.ranked[len(l.common):] {
			if c.counts[w] > 0 {
				seen = append(seen, w)
			}
		}
		if len(seen) < 100 {
			return nil, fmt.Errorf("the corpus has only %d words of one language", len(seen))
		}
		slices.SortFunc(seen, func(a, b string) int {
			return cmp.Or(cmp.Compare(c.counts[b], c.counts[a]), cmp.Compare(a, b))
		})
		for i := range 5 {
			add("frequent word", seen[i])
			add("medium word", seen[len(seen)/20+5+i])
			add("rare word", seen[len(seen)-1-20*i])
		}
	}

	// The query is the rarest form of a stem that has a more frequent form.
	inflections := slices.Clone(c.polish.inflections)
	shuffle(r, inflections)
	byCount := func(a, b string) int { return cmp.Compare(c.counts[a], c.counts[b]) }
	for left := 25; left > 0 && len(inflections) > 0; inflections = inflections[1:] {
		rare, frequent := slices.MinFunc(inflections[0], byCount), slices.MaxFunc(inflections[0], byCount)
		if c.counts[frequent] > c.counts[rare]+2 && add("inflected form", rare) {
			left--
		}
	}

	visible := slices.DeleteFunc(slices.Clone(c.documents), func(d *document) bool { return d.hidden })
	shuffle(r, visible)
	aliases, ids := 8, 4
	for _, d := range visible {
		if aliases > 0 && len(d.aliases) > 0 && add("identifier", d.aliases[0]) {
			aliases--
		} else if ids > 0 && d.id != "" && add("identifier", d.id) {
			ids--
		}
	}
	for i := range 25 {
		d := visible[i]
		words := slices.Clone(d.topics[:r.between(2, 5)])
		if i%3 == 0 {
			words = slices.Insert(words, 1, r.pick(d.lang.common))
		}
		add("several words", strings.Join(words, " "))
	}
	for left := 8; left > 0; {
		if add("no hit", "q"+c.name(r)+"qu") {
			left--
		}
	}
	if len(file.Queries) != queryCount {
		return nil, fmt.Errorf("the corpus gives %d distinct queries, not %d", len(file.Queries), queryCount)
	}
	shuffle(r, file.Queries)

	for _, d := range c.documents {
		if d.hidden {
			file.MustNotBeFound = append(file.MustNotBeFound,
				hiddenDocument{d.docID(), "bench/" + d.path, append([]string{}, d.aliases...)})
		}
	}
	data, err := json.MarshalIndent(file, "", "  ")
	return append(data, '\n'), err
}
