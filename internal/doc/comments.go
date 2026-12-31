package doc

import (
	"bytes"
	"errors"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/text"
)

// ErrComment reports a comment of Obsidian that has more than one reading.
var ErrComment = errors.New("ambiguous comment")

const marker = "%%"

// WithoutComments returns a note of Obsidian without its comments (%%). It
// follows the public description of Obsidian. Where that leaves two readings, one
// of them could show a part of a comment, so the note is refused.
func (f Fields) WithoutComments(raw []byte) ([]byte, error) {
	d, err := f.ParseText(raw)
	if err != nil {
		return nil, err
	}
	for _, name := range append([]string{d.ID, d.Title}, d.Aliases...) {
		if strings.Contains(name, marker) {
			return nil, fmt.Errorf("%w: %s in the id, the title or an alias", ErrComment, marker)
		}
	}
	if !bytes.Contains(raw[d.BodyStart:], []byte(marker)) {
		return raw, nil
	}
	body, offset := withoutCR(raw[d.BodyStart:])
	comments, at, problem := findComments(body)
	if problem != "" {
		line := 1 + bytes.Count(unifyLineEnds(raw)[:d.BodyStart], []byte("\n")) + bytes.Count(body[:at], []byte("\n"))
		return nil, fmt.Errorf("%w: line %d: %s", ErrComment, line, problem)
	}
	clean, last := bytes.Clone(raw[:d.BodyStart]), d.BodyStart
	for _, c := range comments {
		clean = append(clean, raw[last:d.BodyStart+offset(c.Start)]...)
		last = d.BodyStart + offset(c.End)
	}
	return append(clean, raw[last:]...), nil
}

// findComments returns the comments with their markers. A problem says why the
// marker at this place is not certain.
//
// A marker that is only text would shift all pairs after it, and then the text of
// a comment would stay. This needs other syntax that starts before the marker and
// ends after it, so the paragraph of a marker must have none. When the whole
// paragraph is in math or HTML, a comment on one line is still a pair. One over
// more lines is not, so nothing may be open at its markers.
func findComments(body []byte) (comments []Span, at int, problem string) {
	inline, fenced, html := opaque(body)
	text := withoutCode(body, inline, fenced)
	checked, clear, table := 0, false, false // the last paragraph: its end and what is in it
	paragraph := func(at int) bool {
		if at >= checked {
			start := paragraphStart(text[:at])
			checked = len(text)
			if end := bytes.Index(text[at:], []byte("\n\n")); end >= 0 {
				checked = at + end
			}
			rest := simple(text[start:checked])
			clear, table = !special.Match(rest), bytes.IndexByte(rest, '|') >= 0
		}
		return clear
	}
	closed := 0 // Nothing is open here. Math and HTML comments can go over blank lines.
	block := func(at int) bool {
		if !paragraph(at) || inside(html, at) || open.Match(mathBlock.ReplaceAllLiteral(text[closed:at], []byte{math})) {
			return false
		}
		closed = at
		return true
	}
	last := 0 // the end of the last comment over more than one line
	for next := 0; ; {
		found := bytes.Index(body[next:], []byte(marker))
		if found < 0 {
			return comments, 0, ""
		}
		at = next + found
		if code, ok := around(fenced, at); ok {
			next = code.End
			continue
		}
		if code, ok := around(inline, at); ok {
			if bytes.ContainsAny(body[code.Start:code.End], "\n|") || !block(at) {
				return nil, at, notCertain
			}
			next = code.End
			continue
		}
		next = at + len(marker)
		end := len(body) // Without a second marker, Obsidian hides the rest of the note.
		found = bytes.Index(body[next:], []byte(marker))
		if found >= 0 {
			end = next + found
		}
		for _, m := range []int{at, end} {
			switch {
			case m == len(body):
			case inside(fenced, m) || inside(inline, m):
				return nil, m, "%% in code inside a comment"
			case bytes.HasPrefix(body[m+len(marker):], []byte("%")):
				return nil, m, "more than two % in a row"
			case m > 0 && body[m-1] == '\\':
				return nil, m, `\ before %%`
			}
		}
		first, _, lines := bytes.Cut(text[at:end], []byte("\n"))
		if found >= 0 && !lines {
			// A | can end a cell of a table before the comment ends, and that of a link too.
			// Code in the comment can hold the end of math that is open before it.
			if !paragraph(at) || table && bytes.IndexByte(first, '|') >= 0 ||
				bytes.ContainsAny(first, "\x00\x01") && !block(at) {
				return nil, at, notCertain
			}
			next = end + len(marker)
			comments = append(comments, Span{at, next})
			continue
		}
		if at > 0 && body[at-1] != '\n' {
			return nil, at, "a comment that starts inside a line must end on it"
		}
		before := simple(text[last+paragraphStart(text[last:at]) : at])
		if !block(at) || bytes.IndexByte(first, '|') >= 0 || bytes.IndexByte(before, '|') >= 0 {
			return nil, at, notCertain
		}
		if found < 0 {
			return append(comments, Span{at, end}), 0, ""
		}
		if !block(end) || bytes.IndexByte(text[bytes.LastIndexByte(text[:end], '\n')+1:end], '|') >= 0 {
			return nil, end, notCertain
		}
		next = end + len(marker)
		comments, last = append(comments, Span{at, next}), next
	}
}

const (
	notCertain = "%% near math, a link, a table or HTML"
	math       = '\x01' // stands for math that has one reading
	// Characters that cannot start or end other syntax. Code is a zero byte.
	plain = `[^%\[\]$<>|\\\n\x00` + "`]"
	words = `(?:%?` + plain + `)*`
)

var (
	blankLine = regexp.MustCompile(`(?m)^[ \t]+$`)
	fenceLine = regexp.MustCompile("(?m)^[ \t>]*(?:```+|~~~+)" + words + "$")

	linkPattern = regexp.MustCompile(`\[` + words + `\]\((?:%?[^%\[\]()$<>|\\\s"'\x00` + "`" + `])*\)`)
	wikilink    = regexp.MustCompile(`\[\[(?:%?(?:\||` + plain + `))*\]\]`)
	brackets    = regexp.MustCompile(`\[` + words + `\]`) // such as [ ], [!note] and [^1]
	// The start of the address or the name of a link that is not simple.
	linkTail = regexp.MustCompile(`\][(\[]|[^\]]\]:`)
	// No space next to a $ and no digit after it: this is math for every program.
	inlineMath = regexp.MustCompile(`\$((?:\\[A-Za-z]|[^\s%$<>\[\]|:\\\x00` + "`" + `])(?:[ ]*(?:\\[A-Za-z]|[^\s%$<>\[\]|:\\\x00` + "`" + `]))*)\$([^0-9$]|$)`)
	mathBlock  = regexp.MustCompile(`(?m)^\$\$(?:\n?(?:[^$%<\n\x00` + "`" + `]|<[^!$%\n\x00` + "`" + `]))+\n?\$\$$`)
	open       = regexp.MustCompile(`\$\$|<!--|\$(?:\n?[^\n])*\n?\x01`)
	// What can start or end other syntax. One $ is a price, and math needs two.
	special = regexp.MustCompile(`[\[\]` + "`" + `]|\\[!-/:-@\[-` + "`" + `{-~]|<[A-Za-z/!?]|-->|\$[^$]*[$\x01]|\x01[^$]*\$|(?i:://|www\.|mailto:)\S*(?:%%|[\x00\x01])`)
)

// simple returns the text with a dot for each simple link and a sign for simple
// math. What is left of others matches special.
func simple(text []byte) []byte {
	dot := []byte(".")
	text = linkPattern.ReplaceAllLiteral(inlineMath.ReplaceAll(text, []byte("\x01$2")), dot)
	if linkTail.Match(text) {
		return []byte("[")
	}
	return brackets.ReplaceAllLiteral(wikilink.ReplaceAllLiteral(text, dot), dot)
}

// paragraphStart returns the start of the last paragraph of the text.
func paragraphStart(text []byte) int {
	if i := bytes.LastIndex(text, []byte("\n\n")); i >= 0 {
		return i + 2
	}
	return 0
}

// withoutCode returns the body with zero bytes for code and for the lines of a
// fence. Math or a cell of a table can end in inline code when it starts before
// the code, so a $ becomes math, and a | becomes a lone backtick.
func withoutCode(body []byte, inline, fenced []Span) []byte {
	text := bytes.Clone(body)
	hide := func(start, end int, dollar, pipe byte) {
		for i := start; i < end; i++ {
			switch text[i] {
			case '\n':
			case '$':
				text[i] = dollar
			case '|':
				text[i] = pipe
			default:
				text[i] = 0
			}
		}
	}
	for _, code := range inline {
		hide(code.Start, code.End, math, '`')
	}
	for _, code := range fenced {
		hide(code.Start, code.End, 0, 0)
	}
	for _, line := range fenceLine.FindAllIndex(text, -1) {
		hide(line[0], line[1], 0, 0)
	}
	return blankLine.ReplaceAllFunc(text, func(b []byte) []byte { return bytes.Repeat([]byte("\n"), len(b)) })
}

// opaque returns the inline code, the fenced code and the HTML of the body.
func opaque(body []byte) (inline, fenced, html []Span) {
	lines := func(list []text.Segment) []Span {
		if len(list) == 0 {
			return nil
		}
		return []Span{{list[0].Start, list[len(list)-1].Stop}}
	}
	root := markdown.Parse(body)
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		switch n := n.(type) {
		case *ast.CodeSpan:
			inline = append(inline, codeSpan(n, body))
		case *ast.CodeBlock:
			if n.CodeBlockKind == ast.CodeBlockKindFenced {
				fenced = append(fenced, lines(n.Value.Segments())...)
			}
		case *ast.HTMLBlock:
			html = append(html, lines(n.Value.Segments())...)
		case *ast.RawHTML:
			indices := n.Value.Indices()
			html = append(html, Span{indices[0].Start, indices[len(indices)-1].Stop})
		}
	}
	return inline, fenced, html
}

func inside(list []Span, at int) bool {
	_, ok := around(list, at)
	return ok
}

func around(list []Span, at int) (Span, bool) {
	i := sort.Search(len(list), func(i int) bool { return list[i].End > at })
	if i < len(list) && list[i].Start <= at {
		return list[i], true
	}
	return Span{}, false
}
