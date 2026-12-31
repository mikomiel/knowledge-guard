package doc

import (
	"bytes"
	"errors"
	"path"
	"strings"
)

// File is a parsed file with the text that a reader may see.
type File struct {
	*Document
	Text     []byte // without the comments of Obsidian
	cuts     []cut  // the comments, in the order of the file
	markdown bool
}

// cut is a removed comment. It holds the number of line ends and not the place in
// the raw file, so that a File does not keep the raw text in memory.
type cut struct{ at, lines int } // at is the place in Text

// ParseFile reads the file with the parser for the ending of its name. In a note of
// Obsidian with an unclear comment, the error is an ErrComment, and the File has the
// metadata but no text: the caller needs them to know whether the note is visible.
// With any other error the File is empty.
//
// Without an error, the title and the headings in the File went through shortTitle.
// The locators are those of the whole headings.
func (f Fields) ParseFile(name string, raw []byte, obsidian bool) (File, error) {
	parse := f.ParseMarkdown
	ending := strings.ToLower(path.Ext(name))
	switch ending {
	case ".md", ".markdown", ".mdx":
	case ".txt":
		parse = f.ParseText
	default:
		return File{}, errors.New("unknown type of file")
	}
	file := File{Text: raw, markdown: ending != ".txt"}
	if obsidian {
		// Nothing below may see a comment.
		var err error
		file.Text, file.cuts, err = f.withoutComments(raw)
		if errors.Is(err, ErrComment) {
			d, parseErr := f.ParseText(raw)
			if parseErr != nil {
				return File{}, parseErr
			}
			return File{Document: d}, err
		}
		if err != nil {
			return File{}, err
		}
	}
	d, err := parse(file.Text)
	if err != nil {
		return File{}, err
	}
	if obsidian && d.Title == "" {
		// The name of a note is the name of its file.
		d.Title = strings.TrimSuffix(path.Base(name), path.Ext(name))
	}
	d.shortenTitles()
	file.Document = d
	return file, nil
}

// maxTitle is the number of characters of a title. The index and the answers repeat
// the titles for each section, so a long one would multiply there.
const maxTitle = 1000

func (d *Document) shortenTitles() {
	d.Title = shortTitle(d.Title)
	var open []string // The sections share these, so that a long one is in memory once.
	for i := range d.Sections {
		s := &d.Sections[i]
		s.Title = shortTitle(s.Title)
		open = append(open[:len(s.Hierarchy)-1], s.Title)
		copy(s.Hierarchy, open)
	}
}

// shortTitle returns a title of at most maxTitle characters. One that is cut ends
// with "...", which counts too. The cut adds no "<" and no ">", so it cannot
// complete an HTML tag.
func shortTitle(title string) string {
	const mark = "..."
	count, end := 0, 0
	for i := range title {
		if count == maxTitle-len(mark) {
			end = i
		}
		if count == maxTitle {
			return title[:end] + mark
		}
		count++
	}
	return title
}

// Line returns the line in the raw file, from 1, of the byte at offset in Text.
func (f File) Line(offset int) int {
	return f.lines()(offset)
}

// lines returns Line for offsets in rising order. It reads the text only once.
func (f File) lines() func(offset int) int {
	line, start, cuts := 1, 0, f.cuts
	return func(offset int) int {
		for ; len(cuts) > 0 && cuts[0].at <= offset; cuts = cuts[1:] {
			line += lineEnds(f.Text[start:cuts[0].at]) + cuts[0].lines
			start = cuts[0].at
		}
		if offset > start && offset < len(f.Text) && f.Text[offset-1] == '\r' && f.Text[offset] == '\n' {
			offset-- // The line ends after the LF.
		}
		line += lineEnds(f.Text[start:offset])
		start = offset
		return line
	}
}

// lineEnds counts each LF, CRLF and single CR, like unifyLineEnds.
func lineEnds(text []byte) int {
	return bytes.Count(text, []byte("\n")) + bytes.Count(text, []byte("\r")) - bytes.Count(text, []byte("\r\n"))
}
