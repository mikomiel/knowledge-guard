package read

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/knowledge-guard/internal/doc"
	"github.com/mikomiel/knowledge-guard/internal/index"
	"github.com/mikomiel/knowledge-guard/internal/policy"
	"github.com/mikomiel/knowledge-guard/internal/words"
)

// ErrLink reports a wikilink that fits more than one visible document.
var ErrLink = errors.New("the link fits more than one document")

// link is a wikilink of Obsidian: [[name#heading#subheading|text]] or [[name#^block]].
type link struct {
	name     string
	headings []string
	block    string
}

var blockID = regexp.MustCompile(`^\^[A-Za-z0-9-]+$`)

func parseLink(s string) (l link, ok bool) {
	s, opened := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(s), "!"), "[[")
	s, closed := strings.CutSuffix(s, "]]")
	if !opened || !closed || strings.ContainsAny(s, "[]") {
		return link{}, false
	}
	s, _, _ = strings.Cut(s, "|")
	s = strings.TrimSuffix(s, `\`) // In a table, the text has \| for |.
	name, anchor, _ := strings.Cut(s, "#")
	l.name = norm.NFC.String(strings.TrimSpace(name))
	if anchor = strings.TrimSpace(anchor); blockID.MatchString(anchor) {
		l.block = anchor
	} else {
		for heading := range strings.FieldsFuncSeq(anchor, func(r rune) bool { return r == '#' }) {
			l.headings = append(l.headings, strings.TrimSpace(heading))
		}
	}
	return l, l.name != ""
}

// find returns the one visible document that the link names. The name of a file
// comes before an id and an alias.
func (l link) find(ctx context.Context, file *index.Reader, rules policy.Rules) (document, error) {
	d, err := onlyDocument(ctx, file, rules, l.fits, "true")
	if errors.Is(err, policy.ErrNotFound) {
		d, err = onlyDocument(ctx, file, rules, func(document) bool { return true },
			"id IN (SELECT document FROM identifiers WHERE identifier = ?)", words.Identifier(l.name))
	}
	return d, err
}

// onlyDocument returns the one visible document that fits. A hidden one does not
// count, so it cannot make a link ambiguous.
func onlyDocument(ctx context.Context, file *index.Reader, rules policy.Rules, fits func(document) bool, condition string, args ...any) (document, error) {
	rows, err := file.QueryContext(ctx, documentQuery+condition, args...)
	if err != nil {
		return document{}, fmt.Errorf("read the documents: %w", err)
	}
	defer rows.Close()
	var found []document
	for rows.Next() {
		d, err := scanDocument(rows)
		if err != nil {
			return document{}, err
		}
		if fits(d) && rules[d.source].Visible(d.meta) {
			found = append(found, d)
		}
	}
	if err := rows.Err(); err != nil {
		return document{}, fmt.Errorf("read the documents: %w", err)
	}
	switch len(found) {
	case 0:
		return document{}, policy.ErrNotFound
	case 1:
		return found[0], nil
	}
	return document{}, ErrLink
}

// fits compares the name with the file. A name with a folder starts at the root
// of the source, and a / before it changes nothing.
func (l link) fits(d document) bool {
	name, file := strings.TrimPrefix(l.name, "/"), norm.NFC.String(d.path)
	if !strings.Contains(l.name, "/") {
		file = path.Base(file)
	}
	stem := file
	if ending := path.Ext(file); strings.EqualFold(ending, ".md") {
		stem = strings.TrimSuffix(file, ending)
	}
	return strings.EqualFold(name, file) || strings.EqualFold(name, stem)
}

// section returns the place of the section that the link names, or -1. Equal
// headings come before equal locators, which drop the punctuation: C++ is not C.
func (l link) section(sections []part) int {
	if l.block != "" {
		line := regexp.MustCompile(`(?m)(^|[ \t\r])` + regexp.QuoteMeta(l.block) + `[ \t]*(\r|$)`)
		return slices.IndexFunc(sections, func(s part) bool { return line.MatchString(s.heading + s.text) })
	}
	find := func(headings []string, equal func(heading, wanted string) bool) int {
		return slices.IndexFunc(sections, func(s part) bool {
			first := len(s.hierarchy) - len(headings)
			return first >= 0 && slices.EqualFunc(s.hierarchy[first:], headings, equal)
		})
	}
	if at := find(l.headings, strings.EqualFold); at >= 0 {
		return at
	}
	locators := make([]string, len(l.headings)) // One time, because a link can be long.
	for i, heading := range l.headings {
		locators[i] = doc.Locator(heading)
	}
	return find(locators, func(heading, locator string) bool { return doc.Locator(heading) == locator })
}
