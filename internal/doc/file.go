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
	Text []byte // without the comments of Obsidian
	cuts []cut  // the comments, in the order of the file
}

// cut is a removed comment. It holds the number of line ends and not the place in
// the raw file, so that a File does not keep the raw text in memory.
type cut struct{ at, lines int } // at is the place in Text

// ParseFile reads the file with the parser for the ending of its name. In a note of
// Obsidian with an unclear comment, the error is an ErrComment, and the File has the
// metadata but no text: the caller needs them to know whether the note is visible.
// With any other error the File is empty.
func (f Fields) ParseFile(name string, raw []byte, obsidian bool) (File, error) {
	parse := f.ParseMarkdown
	switch strings.ToLower(path.Ext(name)) {
	case ".md", ".markdown", ".mdx":
	case ".txt":
		parse = f.ParseText
	default:
		return File{}, errors.New("unknown type of file")
	}
	file := File{Text: raw}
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
	file.Document = d
	return file, nil
}

// Line returns the line in the raw file, from 1, of the byte at offset in Text.
func (f File) Line(offset int) int {
	line, start := 1, 0
	for _, c := range f.cuts {
		if c.at > offset {
			break
		}
		line += lineEnds(f.Text[start:c.at]) + c.lines
		start = c.at
	}
	if offset > start && offset < len(f.Text) && f.Text[offset-1] == '\r' && f.Text[offset] == '\n' {
		offset-- // The line ends after the LF.
	}
	return line + lineEnds(f.Text[start:offset])
}

// lineEnds counts each LF, CRLF and single CR, like unifyLineEnds.
func lineEnds(text []byte) int {
	return bytes.Count(text, []byte("\n")) + bytes.Count(text, []byte("\r")) - bytes.Count(text, []byte("\r\n"))
}
