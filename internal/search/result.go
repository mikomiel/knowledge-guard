package search

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/words"
)

const sectionQuery = `
SELECT d.id, d.doc_id, d.title, d.source, d.revision, d.path, d.metadata, d.flagged, s.hierarchy, s.locator, s.text
FROM sections s JOIN documents d ON d.id = s.document WHERE s.id = ?`

// result builds what the caller sees of a hit, and names its document. ok is false for a hit that
// nobody may see or that has nothing to show.
func (s *Searcher) result(ctx context.Context, file *index.Reader, h hit, parts []part) (_ Result, document int64, ok bool, err error) {
	var docID, title, source, commit, path, metadata, headings, locator, text string
	var flagged bool
	err = file.QueryRowContext(ctx, sectionQuery, h.section).
		Scan(&document, &docID, &title, &source, &commit, &path, &metadata, &flagged, &headings, &locator, &text)
	if err != nil {
		return Result{}, 0, false, fmt.Errorf("read a section: %w", err)
	}
	var meta policy.Metadata
	var hierarchy []string
	if err := json.Unmarshal([]byte(metadata), &meta); err != nil {
		return Result{}, 0, false, fmt.Errorf("read the metadata of a document: %w", err)
	}
	if err := json.Unmarshal([]byte(headings), &hierarchy); err != nil {
		return Result{}, 0, false, fmt.Errorf("read the headings of a section: %w", err)
	}

	var flags []string
	var denied error
	release := func(text string) string {
		released, err := s.rules[source].Release(meta, flagged, text)
		if err != nil {
			denied = err
			return ""
		}
		flags = append(flags, released.SecurityFlags()...)
		return released.Text()
	}
	docID = release(docID)
	citation := index.Citation(source, commit, path, locator)
	releasedCitation := release(citation)
	text = release(text)
	for i := range hierarchy {
		hierarchy[i] = release(hierarchy[i])
	}
	// The ">" between two headings can complete a tag, so the joined text goes
	// through the policy too.
	joined := release(strings.Join(hierarchy, " > "))
	if denied != nil {
		return Result{}, 0, false, nil
	}

	display := snippet(text, parts)
	if display == "" && len(hierarchy) > 0 {
		display = snippet(hierarchy[len(hierarchy)-1], parts)
	}
	if display == "" || docID == "" || releasedCitation != citation || !index.ValidCitation(citation) {
		return Result{}, 0, false, nil
	}
	slices.Sort(flags)
	return Result{
		DocID:         docID,
		Source:        citation,
		Hierarchy:     joined,
		DisplayText:   display,
		Score:         h.lexical,
		LexicalScore:  &h.lexical,
		MatchType:     "lexical",
		ExactIDMatch:  h.exact,
		Confidence:    confidence(h.exact, slices.DeleteFunc(slices.Clone(parts), part.repeats), index.Head(title, hierarchy), text),
		SecurityFlags: append([]string{}, slices.Compact(flags)...),
	}, document, true, nil
}

// confidence is a coarse class from the share of the query that the section has.
func confidence(exact bool, parts []part, texts ...string) string {
	found := make([]bool, len(parts))
	for _, text := range texts {
		terms := words.Terms(text)
		for i := range terms {
			for n, p := range parts {
				found[n] = found[n] || p.startsAt(terms, i)
			}
		}
	}
	count := 0
	for _, f := range found {
		if f {
			count++
		}
	}
	switch {
	case exact || count == len(parts):
		return "high"
	case 2*count >= len(parts):
		return "medium"
	}
	return "low"
}
