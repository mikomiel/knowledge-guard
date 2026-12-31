// Package doc reads one document and gives its metadata and its sections with
// exact byte offsets in the raw file.
package doc

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"unicode/utf8"
)

// The errors carry details of the document, so they are for the operator only.
var (
	ErrEncoding    = errors.New("invalid UTF-8")
	ErrFrontMatter = errors.New("malformed front matter")
)

// Document is the metadata and the outline of one file. A field that the front
// matter does not have is empty. An audience, status, sensitivity or source
// class that is present is never empty: such a document is refused.
type Document struct {
	ID, Title                        string
	Aliases, Audience                []string
	Status, Sensitivity, SourceClass string
	BodyStart                        int // first byte after the byte order mark and the front matter
	Sections                         []Section
	// Properties are the keys of the front matter in their order, without keys
	// that are a list or a mapping. A value can be private text: neither the
	// index nor an answer may hold it.
	Properties []Property
}

// Property is one key of the front matter.
type Property struct {
	Name string
	// Line is the line of the key in the raw file. In the front matter, YAML also
	// ends a line at U+0085, U+2028 and U+2029, so each of them before the key
	// adds one.
	Line int
	// Values are the scalars of a value or of a list, as YAML reads them and
	// without white space around them. A null and an empty text give none.
	// Aliases of one value share the slice.
	Values []string
	Plain  bool // true for a text, number, date, boolean or null, and for a list of these
}

// Section is one heading with its text. The offsets are bytes in the raw file.
type Section struct {
	Level     int
	Title     string
	Hierarchy []string // titles of the parents and of the section itself
	Locator   string   // unique in the document and never empty
	Start     int      // start of the line with the heading text
	OwnEnd    int      // start of the next heading
	End       int      // start of the next heading of the same or a higher level
}

var byteOrderMark = []byte("\ufeff")

// ParseMarkdown reads a Markdown or MDX document.
func (f Fields) ParseMarkdown(raw []byte) (*Document, error) {
	d, err := f.ParseText(raw)
	if err != nil {
		return nil, err
	}
	d.Sections = sections(unifyLineEnds(raw), d.BodyStart)
	if d.Title == "" {
		first := slices.IndexFunc(d.Sections, func(s Section) bool { return s.Level == 1 })
		if first >= 0 {
			d.Title = d.Sections[first].Title
		}
	}
	return d, nil
}

// ParseText reads a plain text document. It has no sections. Its front matter
// counts like that of Markdown, because an audience in it must not be lost.
func (f Fields) ParseText(raw []byte) (*Document, error) {
	if !utf8.Valid(raw) {
		return nil, fmt.Errorf("%w at byte %d", ErrEncoding, invalidAt(raw))
	}
	d := &Document{BodyStart: len(raw) - len(bytes.TrimPrefix(raw, byteOrderMark))}
	if err := d.readFrontMatter(unifyLineEnds(raw), f); err != nil {
		return nil, fmt.Errorf("%w: %w", ErrFrontMatter, err)
	}
	return d, nil
}

func invalidAt(raw []byte) int {
	at := 0
	for {
		r, size := utf8.DecodeRune(raw[at:])
		if r == utf8.RuneError && size <= 1 {
			return at
		}
		at += size
	}
}

// unifyLineEnds replaces each CR without LF by LF. CommonMark and YAML end a
// line there, goldmark does not. The offsets stay the same.
func unifyLineEnds(raw []byte) []byte {
	var out []byte
	for i, c := range raw {
		if c != '\r' || i+1 < len(raw) && raw[i+1] == '\n' {
			continue
		}
		if out == nil {
			out = bytes.Clone(raw)
		}
		out[i] = '\n'
	}
	if out == nil {
		return raw
	}
	return out
}
