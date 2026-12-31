package read

import (
	"sort"
	"strings"

	"github.com/mikomiel/knowledge-guard/internal/doc"
)

// chunkEnd returns the end of the chunk of text that begins at start. The chunk
// has at most limit characters. It ends at a blank line, a line end or a space
// if there is one in its second half, and never inside code: when code at the
// start is longer than the limit, the chunk ends after it.
func chunkEnd(text string, start, limit int, code []doc.Span) int {
	last := start + byteOffset(text[start:], limit)
	if last == len(text) {
		return last
	}
	half := start + byteOffset(text[start:], limit/2)
	line, space := 0, 0
	for at := last; at > start && at >= half; at-- {
		if _, inside := spanAt(code, at); inside {
			continue
		}
		switch {
		case endsWithBlankLine(text, at):
			return at
		case line == 0 && endsWithLine(text, at):
			line = at
		case space == 0 && (text[at-1] == ' ' || text[at-1] == '\t'):
			space = at
		}
	}
	if line > 0 {
		return line
	}
	if space > 0 {
		return space
	}
	if span, inside := spanAt(code, last); inside {
		if span.Start > start {
			return span.Start
		}
		return span.End
	}
	return last
}

// spanAt returns the code that a cut at this position would divide.
func spanAt(code []doc.Span, at int) (span doc.Span, inside bool) {
	i := sort.Search(len(code), func(i int) bool { return code[i].End > at })
	if i == len(code) || code[i].Start >= at {
		return doc.Span{}, false
	}
	return code[i], true
}

// endsWithLine reports whether a line ends directly before the position. The
// position is not the end of the text.
func endsWithLine(text string, at int) bool {
	return text[at-1] == '\n' || text[at-1] == '\r' && text[at] != '\n'
}

func endsWithBlankLine(text string, at int) bool {
	if !endsWithLine(text, at) {
		return false
	}
	before := text[:at-1]
	if text[at-1] == '\n' {
		before = strings.TrimSuffix(before, "\r")
	}
	before = strings.TrimRight(before, " \t")
	return strings.HasSuffix(before, "\n") || strings.HasSuffix(before, "\r")
}

// byteOffset returns the position of the character with this number.
func byteOffset(text string, number int) int {
	for at := range text {
		if number == 0 {
			return at
		}
		number--
	}
	return len(text)
}
