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
	body, offset := withoutCR(text)
	var list []Span
	root := markdown.Parse(body)
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		if code, ok := n.(*ast.CodeSpan); ok {
			span := codeSpan(code, body)
			list = append(list, Span{offset(span.Start), offset(span.End)})
		}
	}
	return list
}

// withoutCR returns the text for goldmark, see sections. offset changes a place
// in it to the place in the text. It takes the places in rising order.
func withoutCR(text []byte) (body []byte, offset func(int) int) {
	raw := unifyLineEnds(text)
	body = bytes.ReplaceAll(raw, []byte("\r"), nil)
	at, bodyAt := 0, 0 // the same position in raw and in body
	return body, func(to int) int {
		for ; bodyAt < to; at++ {
			if raw[at] != '\r' {
				bodyAt++
			}
		}
		return at
	}
}

func codeSpan(code *ast.CodeSpan, body []byte) Span {
	lines := code.Value.Indices()
	start, end := lines[0].Start, lines[len(lines)-1].Stop
	// The markup of a quote or a list can stand before the closing backticks.
	end += bytes.IndexByte(body[end:], '`')
	for end < len(body) && body[end] == '`' && start > 0 && body[start-1] == '`' {
		end++
		start--
	}
	return Span{start, end}
}
