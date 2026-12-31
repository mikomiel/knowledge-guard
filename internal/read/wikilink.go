package read

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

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
	d, err := onlyDocument(ctx, file, rules, l.fits(), "true")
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

// fits returns the comparison of the name with a file. A name with a folder starts
// at the root of the source, and a / before it changes nothing.
func (l link) fits() func(document) bool {
	name, hasFolder := strings.TrimPrefix(l.name, "/"), strings.Contains(l.name, "/")
	return func(d document) bool {
		file := norm.NFC.String(d.path)
		if !hasFolder {
			file = path.Base(file)
		}
		stem := file
		if ending := path.Ext(file); strings.EqualFold(ending, ".md") {
			stem = strings.TrimSuffix(file, ending)
		}
		return strings.EqualFold(name, file) || strings.EqualFold(name, stem)
	}
}

// section returns the place of the section that the link names, or -1. Equal
// headings come before equal locators, which drop the punctuation: C++ is not C.
func (l link) section(sections []part) int {
	if l.block != "" {
		return slices.IndexFunc(sections, func(s part) bool {
			for line := range strings.FieldsFuncSeq(s.heading+s.text, func(r rune) bool { return r == '\n' || r == '\r' }) {
				before, found := strings.CutSuffix(strings.TrimRight(line, " \t"), l.block)
				if found && (before == "" || strings.ContainsAny(before[len(before)-1:], " \t")) {
					return true
				}
			}
			return false
		})
	}
	// The locator of each heading without letters and digits is the same, so it says nothing.
	locator := func(heading string) string {
		if !strings.ContainsFunc(heading, isWord) {
			return ""
		}
		return doc.Locator(heading)
	}
	type wanted struct{ heading, locator string }
	headings := make([]wanted, len(l.headings)) // One time, because a link can be long.
	for i, heading := range l.headings {
		headings[i] = wanted{heading, locator(heading)}
	}
	find := func(equal func(string, wanted) bool) int {
		return slices.IndexFunc(sections, func(s part) bool {
			first := len(s.hierarchy) - len(headings)
			return first >= 0 && slices.EqualFunc(s.hierarchy[first:], headings, equal)
		})
	}
	same := func(heading string, w wanted) bool { return strings.EqualFold(heading, w.heading) }
	if at := find(same); at >= 0 {
		return at
	}
	return find(func(heading string, w wanted) bool {
		return same(heading, w) || w.locator != "" && locator(heading) == w.locator
	})
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
