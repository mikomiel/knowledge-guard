package read

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/index"
	"github.com/mikomiel/lorecite/internal/policy"
	"github.com/mikomiel/lorecite/internal/wikilink"
)

// ErrLink reports a wikilink that fits more than one visible document.
var ErrLink = wikilink.ErrAmbiguous

// findLink returns the one visible document that the link names.
func findLink(ctx context.Context, file *index.Reader, rules policy.Rules, l wikilink.Link) (document, error) {
	d, err := wikilink.Find(l,
		func(key string) ([]document, error) {
			named := func(d document) bool { return slices.Contains(wikilink.Names(d.path), key) }
			return visibleDocuments(ctx, file, rules, named, "true")
		},
		func(id string) ([]document, error) {
			return visibleDocuments(ctx, file, rules, func(document) bool { return true },
				"id IN (SELECT document FROM identifiers WHERE identifier = ?)", id)
		})
	if errors.Is(err, wikilink.ErrNotFound) {
		err = policy.ErrNotFound // A hidden document answers like a missing one.
	}
	return d, err
}

// visibleDocuments returns the visible documents that fit.
func visibleDocuments(ctx context.Context, file *index.Reader, rules policy.Rules, fits func(document) bool, condition string, args ...any) ([]document, error) {
	rows, err := file.QueryContext(ctx, documentQuery+condition, args...)
	if err != nil {
		return nil, fmt.Errorf("read the documents: %w", err)
	}
	defer rows.Close()
	var found []document
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return nil, err
		}
		if fits(d) && rules[d.source].Visible(d.meta) {
			found = append(found, d)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("read the documents: %w", err)
	}
	return found, nil
}

// linkSection returns the place of the section that the link names, or -1. A link
// can have a heading as an answer shows it: cut, and changed by the sanitizer.
func linkSection(l wikilink.Link, sections []part, release func(string) policy.Released) int {
	named := make([]wikilink.Section, len(sections))
	short := hierarchies(sections)
	whole := wholeTitles(sections, short)
	shown := map[string]string{} // Many sections can stand below one long heading.
	for i, s := range sections {
		named[i].Hierarchy, named[i].Short = whole[i], make([]string, len(short[i]))
		for level, title := range short[i] {
			if _, known := shown[title]; !known {
				shown[title] = release(title).Text()
			}
			named[i].Short[level] = shown[title]
		}
		if l.Block != "" { // Only a link to a block needs the text.
			named[i].Blocks = wikilink.Blocks(s.heading + s.text)
		}
	}
	return wikilink.NewSections(named).Find(l)
}

// wholeTitles returns the hierarchy of each section with the whole headings. The
// index has only the start of a long one there, so its document is parsed again:
// a heading can need a link definition from another place.
func wholeTitles(sections []part, short [][]string) [][]string {
	// Another title can end so too.
	if !slices.ContainsFunc(sections, func(s part) bool { return strings.HasSuffix(s.title, "...") }) {
		return short
	}
	parsed := doc.Sections([]byte(join(sections)))
	list := make([][]string, len(sections)-len(parsed), len(sections)) // the text before the first heading
	for _, s := range parsed {
		list = append(list, s.Hierarchy)
	}
	return list
}
