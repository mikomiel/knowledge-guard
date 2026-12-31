// Package wikilink holds the rule of the wikilinks of Obsidian. It has no
// database: the caller gives the documents and their sections.
package wikilink

import (
	"errors"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/words"
)

var (
	// ErrAmbiguous reports a link that fits more than one visible document.
	ErrAmbiguous = errors.New("the link fits more than one document")
	// ErrNotFound reports a link that fits no visible document.
	ErrNotFound = errors.New("no document fits the link")
)

// Link is [[name#heading#subheading|text]] or [[name#^block]].
type Link struct {
	Name     string // NFC, empty in [[#Heading]]
	Headings []string
	Block    string // with ^
}

var blockID = regexp.MustCompile(`^\^[A-Za-z0-9-]+$`)

// Parse reads one link or embed. A link needs a name, a heading or a block.
func Parse(s string) (Link, bool) {
	s, opened := strings.CutPrefix(strings.TrimPrefix(strings.TrimSpace(s), "!"), "[[")
	s, closed := strings.CutSuffix(s, "]]")
	if !opened || !closed || strings.ContainsAny(s, "[]") {
		return Link{}, false
	}
	s, _, _ = strings.Cut(s, "|")
	s = strings.TrimSuffix(s, `\`) // In a table, the text has \| for |.
	name, anchor, _ := strings.Cut(s, "#")
	l := Link{Name: norm.NFC.String(strings.TrimSpace(name))}
	if anchor = strings.TrimSpace(anchor); blockID.MatchString(anchor) {
		l.Block = anchor
	} else {
		for heading := range strings.FieldsFuncSeq(anchor, func(r rune) bool { return r == '#' }) {
			l.Headings = append(l.Headings, strings.TrimSpace(heading))
		}
	}
	return l, l.Name != "" || l.Block != "" || len(l.Headings) > 0
}

// File returns the key of the name for a lookup among the keys of Names. A name
// with a folder starts at the root of the source, and a / before it changes nothing.
func (l Link) File() string {
	if !strings.Contains(l.Name, "/") {
		return fold(l.Name)
	}
	return "/" + fold(strings.TrimPrefix(l.Name, "/"))
}

// Names returns the keys under which a link finds a document with this path. A /
// starts the key of a whole path, so a name with a folder never fits a base name.
func Names(file string) []string {
	file = fold(norm.NFC.String(file))
	base := path.Base(file)
	keys := []string{base, withoutEnding(base), "/" + file, "/" + withoutEnding(file)}
	slices.Sort(keys)
	return slices.Compact(keys)
}

func withoutEnding(file string) string {
	if ending := path.Ext(file); strings.EqualFold(ending, ".md") {
		return strings.TrimSuffix(file, ending)
	}
	return file
}

// fold gives two texts the same key if and only if strings.EqualFold says that
// they are equal. strings.ToLower does not: it keeps the Kelvin sign apart from k.
func fold(s string) string {
	return strings.Map(func(r rune) rune {
		least := r
		for next := unicode.SimpleFold(r); next != r; next = unicode.SimpleFold(next) {
			least = min(least, next)
		}
		return least
	}, s)
}

// Find returns the one document that the link names. The name of a file comes
// before an id and an alias. The functions give only visible documents, so a
// hidden one cannot make a link ambiguous.
func Find[D any](l Link, byFile, byID func(key string) ([]D, error)) (D, error) {
	var none D
	found, err := byFile(l.File())
	if err == nil && len(found) == 0 {
		found, err = byID(words.Identifier(l.Name))
	}
	switch {
	case err != nil:
		return none, err
	case len(found) == 0:
		return none, ErrNotFound
	case len(found) > 1:
		return none, ErrAmbiguous
	}
	return found[0], nil
}

// Section is a heading of a document, as far as a link can name it.
type Section struct {
	Hierarchy []string // the whole headings down to this one
	Short     []string // the same headings as an answer gives them, where a long one is cut, or nil
	Blocks    []string // as Blocks gives them
}

// Blocks returns the block ids that end a line of the text, with ^.
func Blocks(text string) []string {
	var ids []string
	for line := range strings.FieldsFuncSeq(text, func(r rune) bool { return r == '\n' || r == '\r' }) {
		line = strings.TrimRight(line, " \t")
		at := strings.LastIndexByte(line, '^')
		if at >= 0 && blockID.MatchString(line[at:]) && (at == 0 || line[at-1] == ' ' || line[at-1] == '\t') {
			ids = append(ids, line[at:])
		}
	}
	return ids
}

// Section returns the place of the section that the link names, or -1. Equal
// headings come before equal locators, which drop the punctuation: C++ is not C.
func (l Link) Section(sections []Section) int {
	if l.Block != "" {
		return slices.IndexFunc(sections, func(s Section) bool { return slices.Contains(s.Blocks, l.Block) })
	}
	// The locator of each heading without letters and digits is the same, so it says nothing.
	locator := func(heading string) string {
		if !strings.ContainsFunc(heading, isWord) {
			return ""
		}
		return doc.Locator(heading)
	}
	locators := make([]string, len(l.Headings)) // One time, because a link can be long.
	for i, heading := range l.Headings {
		locators[i] = locator(heading)
	}
	best, most := -1, -1
	for i, s := range sections {
		first := len(s.Hierarchy) - len(l.Headings)
		if first < 0 {
			continue
		}
		equal := 0 // One bit for each equal heading. The last heading counts most.
		for level, heading := range s.Hierarchy[first:] {
			if strings.EqualFold(heading, l.Headings[level]) {
				equal |= 1 << level
			} else if s.Short != nil && strings.EqualFold(s.Short[first+level], l.Headings[level]) {
				continue // The link has the cut heading from an answer.
			} else if locators[level] == "" || locator(heading) != locators[level] {
				equal = -1
				break
			}
		}
		if equal > most {
			best, most = i, equal
		}
	}
	return best
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
