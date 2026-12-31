// Package wikilink holds the rule of the wikilinks of Obsidian. It has no
// database: the caller gives the documents and their sections.
package wikilink

import (
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/text/unicode/norm"

	"github.com/mikomiel/lorecite/internal/doc"
	"github.com/mikomiel/lorecite/internal/words"
)

// WholePath is the next step after ErrAmbiguous.
const WholePath = "Write the whole path, such as [[folder/name]] or [[/name]], or pass a doc_id or a citation"

var (
	// ErrAmbiguous reports a link that fits more than one visible document.
	ErrAmbiguous = errors.New("the link fits more than one document. " + WholePath)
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
	l := Fragment(anchor)
	l.Name = norm.NFC.String(strings.TrimSpace(name))
	return l, l.Name != "" || l.Block != "" || len(l.Headings) > 0
}

// Fragment reads what stands after the first # of a link. The result has no name.
func Fragment(s string) Link {
	var l Link
	if s = strings.TrimSpace(s); blockID.MatchString(s) {
		l.Block = s
		return l
	}
	for heading := range strings.FieldsFuncSeq(s, func(r rune) bool { return r == '#' }) {
		l.Headings = append(l.Headings, strings.TrimSpace(heading))
	}
	return l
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
	Short     []string // the same headings as an answer shows them, or nil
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

// Sections finds the sections of one document for many links. It has a number for
// each text, so that a comparison does not depend on the length of a heading.
type Sections struct {
	headings [][]heading     // the hierarchy of each section
	numbers  map[string]int  // from 1, of folded headings and of locators
	places   map[level][]int // the sections that have the number there, in order
	whole    map[level]bool  // the numbers there that are whole headings
	blocks   map[string]int  // the first section with the block
}

// level is a place in a hierarchy, counted from its end, with a number there.
type level struct{ fromEnd, number int }

// heading holds numbers. 0 fits nothing.
type heading struct{ whole, short, locator int }

// NewSections takes the sections of a document in their order.
func NewSections(sections []Section) *Sections {
	x := &Sections{numbers: map[string]int{}, places: map[level][]int{}, whole: map[level]bool{}, blocks: map[string]int{}}
	number := func(text string) int {
		if x.numbers[text] == 0 {
			x.numbers[text] = len(x.numbers) + 1
		}
		return x.numbers[text]
	}
	var above []string
	seen := map[string]bool{}
	for i, s := range sections {
		headings := make([]heading, len(s.Hierarchy))
		for at, text := range s.Hierarchy {
			h := &headings[at]
			if at < len(above) && above[at] == text { // One long heading can have many sections.
				*h = x.headings[i-1][at]
				h.short = 0
			} else {
				h.whole = number(fold(text))
				if l := locator(text); l != "" {
					h.locator = number(l)
				}
			}
			if s.Short != nil && s.Short[at] != text {
				h.short = number(fold(s.Short[at]))
			}
		}
		above = s.Hierarchy
		x.headings = append(x.headings, headings)
		for _, block := range s.Blocks {
			if _, known := x.blocks[block]; !known {
				x.blocks[block] = i
			}
		}
		// The first of equal hierarchies always wins, so no link needs the others.
		key := fmt.Sprint(headings)
		if seen[key] {
			continue
		}
		seen[key] = true
		for at, h := range headings {
			x.whole[level{len(headings) - at, h.whole}] = true
			numbers := []int{h.whole, h.short, h.locator}
			slices.Sort(numbers)
			for _, n := range slices.Compact(numbers) {
				if n != 0 {
					l := level{len(headings) - at, n}
					x.places[l] = append(x.places[l], i)
				}
			}
		}
	}
	return x
}

// Find returns the place of the section that the link names, or -1. Equal headings
// come before equal locators, which drop the punctuation: C++ is not C.
func (x *Sections) Find(l Link) int {
	if l.Block != "" {
		if i, found := x.blocks[l.Block]; found {
			return i
		}
		return -1
	}
	if len(l.Headings) == 0 {
		return min(0, len(x.headings)-1) // the start of the document
	}
	// A section must fit at each level, so the level with the fewest sections is enough.
	var link []heading
	var whole, located []int
	possible := 0 // the best result that compare can give
	for i, text := range l.Headings {
		h := heading{whole: x.numbers[fold(text)], locator: x.numbers[locator(text)]}
		link = append(link, h)
		if x.whole[level{len(l.Headings) - i, h.whole}] {
			possible |= 1 << i
		}
		w, l := x.places[level{len(l.Headings) - i, h.whole}], x.places[level{len(l.Headings) - i, h.locator}]
		if i == 0 || len(w)+len(l) < len(whole)+len(located) {
			whole, located = w, l
		}
	}
	best, most := -1, -1
	for _, places := range [][]int{whole, located} {
		for _, i := range places {
			equal := compare(link, x.headings[i])
			if equal > most || equal == most && i < best {
				best, most = i, equal
			}
			if equal == possible {
				break // Nothing later in this list is better. The other list can have an earlier one.
			}
		}
	}
	return best
}

// compare returns one bit for each equal heading at the end of the hierarchy, or -1
// when one does not fit. The last heading counts most.
func compare(link, hierarchy []heading) int {
	first := len(hierarchy) - len(link)
	if first < 0 {
		return -1
	}
	equal := 0
	for at, h := range hierarchy[first:] {
		l := link[at]
		switch {
		case l.whole == h.whole: // never 0 in the hierarchy
			equal |= 1 << at
		case l.whole != 0 && l.whole == h.short: // The link has the heading from an answer.
		case l.locator == 0 || l.locator != h.locator:
			return -1
		}
	}
	return equal
}

// locator is empty for a heading without letters and digits. All of these have the
// same locator, so it says nothing.
func locator(heading string) string {
	if !strings.ContainsFunc(heading, isWord) {
		return ""
	}
	return doc.Locator(heading)
}

func isWord(r rune) bool { return unicode.IsLetter(r) || unicode.IsDigit(r) }
