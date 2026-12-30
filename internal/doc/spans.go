package doc

import (
	"bytes"

	"github.com/yuin/goldmark/v2/ast"
)

// Span is a range of bytes, half-open.
type Span struct{ Start, End int }

// CodeSpans returns the inline code of a Markdown text with its backticks, in
// the order of the text. Like headings, code after maxText of one paragraph is
// not found.
func CodeSpans(text []byte) []Span {
	raw := unifyLineEnds(text)
	body := bytes.ReplaceAll(raw, []byte("\r"), nil) // See sections.
	at, bodyAt := 0, 0                               // the same position in raw and in body
	offset := func(to int) int {
		for ; bodyAt < to; at++ {
			if raw[at] != '\r' {
				bodyAt++
			}
		}
		return at
	}
	var list []Span
	root := markdown.Parse(body)
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		code, ok := n.(*ast.CodeSpan)
		if !ok {
			continue
		}
		lines := code.Value.Indices()
		start, end := lines[0].Start, lines[len(lines)-1].Stop
		// The markup of a quote or a list can stand before the closing backticks.
		end += bytes.IndexByte(body[end:], '`')
		for end < len(body) && body[end] == '`' && start > 0 && body[start-1] == '`' {
			end++
			start--
		}
		list = append(list, Span{offset(start), offset(end)})
	}
	return list
}
