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
	clean, _, err := f.withoutComments(raw)
	return clean, err
}

func (f Fields) withoutComments(raw []byte) (clean []byte, cuts []cut, err error) {
	d, err := f.ParseText(raw)
	if err != nil {
		return nil, nil, err
	}
	for _, name := range append([]string{d.ID, d.Title}, d.Aliases...) {
		if strings.Contains(name, marker) {
			return nil, nil, fmt.Errorf("%w: %s in the id, the title or an alias", ErrComment, marker)
		}
	}
	if !bytes.Contains(raw[d.BodyStart:], []byte(marker)) {
		return raw, nil, nil
	}
	body, offset := withoutCR(raw[d.BodyStart:])
	comments, at, problem := findComments(body)
	if problem != "" {
		line := 1 + bytes.Count(unifyLineEnds(raw)[:d.BodyStart], []byte("\n")) + bytes.Count(body[:at], []byte("\n"))
		return nil, nil, fmt.Errorf("%w: line %d: %s", ErrComment, line, problem)
	}
	clean, last := bytes.Clone(raw[:d.BodyStart]), d.BodyStart
	for _, c := range comments {
		start, end := d.BodyStart+offset(c.Start), d.BodyStart+offset(c.End)
		clean = append(clean, raw[last:start]...)
		cuts = append(cuts, cut{at: len(clean), lines: lineEnds(raw[start:end])})
		last = end
	}
	return append(clean, raw[last:]...), cuts, nil
}

// findComments returns the comments with their markers. A problem says why the
// marker at this place is not certain.
//
// A marker that is only text would shift all pairs after it, and then the text of
// a comment would stay. This needs other syntax that starts before the marker and
// ends after it, so the paragraph of a marker must have none. No block of code, math
// or HTML may be open there, because the comment can be a part of it. Another tag
// can be open at a comment on one line, which is still a pair. It cannot be open at
// one over more lines or at code that holds a marker, because it can end in them.
func findComments(body []byte) (comments []Span, at int, problem string) {
	inline, fenced, indented, html := opaque(markdown.Parse(body), body)
	text := withoutCode(body, inline, fenced)
	tag, literal := openTag(body), len(body)
	if element := rawElement.FindIndex(body); element != nil {
		literal = element[0] // After it, the text can be code over many paragraphs.
	}
	last := paragraph{body: body, text: text, tag: tag}
	fence := last.uncertainFence(fenced)
	var tildes []Span // The rest of such a line can be the name of a language.
	for _, line := range tildeLine.FindAllIndex(body, -1) {
		tildes = append(tildes, Span{line[0], line[1]})
	}
	closed := 0 // Nothing is open here. Math and HTML can go over blank lines.
	line := func(at int) bool {
		if !last.clearAt(at) || literal < at || fence < at || inside(html, at) || openMath.Match(mathBlock.ReplaceAllLiteral(text[closed:at], []byte{math})) {
			return false
		}
		closed = at
		return true
	}
	block := func(at int) bool { return tag >= at && line(at) }
	after := 0 // the end of the last comment over more than one line
	for next := 0; ; {
		found := bytes.Index(body[next:], []byte(marker))
		if found < 0 {
			return comments, 0, ""
		}
		at = next + found
		if code, ok := around(fenced, at); ok {
			if !block(code.Start) {
				return nil, at, notCertain
			}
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
			case inside(tildes, m) || inside(indented, m): // Not all programs agree which lines are such code.
				return nil, m, notCertain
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
			if !line(at) || last.table && bytes.IndexByte(first, '|') >= 0 ||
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
		before, _ := simple(text[after+paragraphStart(text[after:at]) : at])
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
		comments, after = append(comments, Span{at, next}), next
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

	tildeLine = regexp.MustCompile("~~~.*")

	// The start of a line that can be the first or the last one of a fence.
	fenceMark = regexp.MustCompile("(?m)^[ \t>]*(?:(?:[-*+]|[0-9]+[.)])[ \t]+)*(?:```|~~~)")

	linkPattern = regexp.MustCompile(`\[` + words + `\]\((?:%?[^%\[\]()$<>|\\\s"'\x00` + "`" + `])*\)`)
	wikilink    = regexp.MustCompile(`\[\[(?:%?(?:\||` + plain + `))*\]\]`)
	brackets    = regexp.MustCompile(`\[` + words + `\]`) // such as [ ], [!note] and [^1]
	// The start of the address or the name of a link that is not simple.
	linkTail = regexp.MustCompile(`\][(\[]|[^\]]\]:`)
	// No space next to a $ and no digit after it: this is math for every program.
	inlineMath = regexp.MustCompile(`\$((?:\\[A-Za-z]|[^\s%$<>\[\]|:\\\x00` + "`" + `])(?:[ ]*(?:\\[A-Za-z]|[^\s%$<>\[\]|:\\\x00` + "`" + `]))*)\$([^0-9$]|$)`)
	mathBlock  = regexp.MustCompile(`(?m)^\$\$(?:\n?(?:[^$%<\n\x00` + "`" + `]|<[^!$%\n\x00` + "`" + `]))+\n?\$\$$`)
	openMath   = regexp.MustCompile(`\$\$|\$(?:\n?[^\n])*\n?\x01`)
	// Some programs also make a link of example.com/a and of an email address, with
	// letters and signs of all languages.
	url = regexp.MustCompile(`(?i://|mailto:|[^\s.]\.[^\s.%])\S*(?:%%|[\x00\x01])|%%\S*@\S*\.`)
	// What can start or end other syntax.
	special = regexp.MustCompile(`[\[\]` + "`" + `]|\\[!-/:-@\[-` + "`" + `{-~]|<[A-Za-z/!?]`)

	tagStart  = regexp.MustCompile(`<[A-Za-z/!?]`)
	simpleTag = regexp.MustCompile(`<[A-Za-z/](?:[^<>"'%$\n` + "`" + `]|"[^<>"%$\n` + "`" + `]*"|'[^<>'%$\n` + "`" + `]*')*>`)
	// The text in these elements is not Markdown.
	rawElement = regexp.MustCompile(`(?i:<(?:pre|code|script|style|textarea|math)\b)`)
)

// simple returns the text with a dot for each simple link and a sign for simple
// math. The text is clear when nothing is left that can start or end other syntax.
func simple(text []byte) (rest []byte, clear bool) {
	dot := []byte(".")
	text = inlineMath.ReplaceAll(text, []byte("\x01$2"))
	// One $ is a price. Two, or one and that of other math, can be math.
	dollars := bytes.Count(text, []byte("$"))
	clear = dollars == 0 || dollars == 1 && bytes.IndexByte(text, math) < 0
	text = linkPattern.ReplaceAllLiteral(text, dot)
	clear = clear && !linkTail.Match(text) && !url.Match(text)
	text = brackets.ReplaceAllLiteral(wikilink.ReplaceAllLiteral(text, dot), dot)
	return text, clear && !special.Match(text)
}

// openTag returns the place of the first tag or HTML comment that is not certainly
// closed, or the length of the body. It also looks into code, because the code can be
// a part of other syntax.
func openTag(body []byte) int {
	rest := simpleTag.ReplaceAllFunc(body, func(tag []byte) []byte {
		if rawElement.Match(tag) {
			return tag
		}
		return bytes.Repeat([]byte(" "), len(tag))
	})
	if at := tagStart.FindIndex(rest); at != nil {
		return at[0]
	}
	return len(body)
}

// paragraph knows the last paragraph that was asked for. The places must not go back.
type paragraph struct {
	body, text   []byte
	tag          int // the result of openTag
	end          int
	clear, table bool
}

// clearAt tells whether the paragraph at this place has no unclear syntax.
func (p *paragraph) clearAt(at int) bool {
	if at < p.end {
		return p.clear
	}
	start := paragraphStart(p.text[:at])
	p.end = len(p.text)
	if end := bytes.Index(p.text[at:], []byte("\n\n")); end >= 0 {
		p.end = at + end
	}
	rest, clear := simple(p.text[start:p.end])
	// Every tag and every HTML comment ends with a >.
	p.clear = clear && (p.tag >= start || bytes.IndexByte(p.body[start:p.end], '>') < 0)
	p.table = bytes.IndexByte(rest, '|') >= 0
	return p.clear
}

// uncertainFence returns the place of the first line that can start or end fenced
// code only in some readings, or the length of the body. All fences after it can be
// the other way round.
func (p paragraph) uncertainFence(fenced []Span) int {
	for _, line := range fenceMark.FindAllIndex(p.body, -1) {
		i := sort.Search(len(fenced), func(i int) bool { return fenced[i].End > line[0] })
		if i > 0 && fenced[i-1].End == line[0] {
			continue // the end of a fence
		}
		if i == len(fenced) {
			return line[0]
		}
		if fenced[i].Start < line[1] {
			continue // in a fence, maybe after the > of a quote
		}
		_, prefix, _ := bytes.Cut(p.body[line[1]:fenced[i].Start], []byte("\n"))
		if len(bytes.Trim(prefix, " \t>")) > 0 || !p.clearAt(line[0]) {
			return line[0]
		}
	}
	return len(p.body)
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
		hide(code.Start, code.End, math, 0)
	}
	for _, line := range fenceLine.FindAllIndex(text, -1) {
		hide(line[0], line[1], 0, 0)
	}
	return blankLine.ReplaceAllFunc(text, func(b []byte) []byte { return bytes.Repeat([]byte("\n"), len(b)) })
}

// opaque returns the code and the HTML of the parsed body.
func opaque(root ast.Node, body []byte) (inline, fenced, indented, html []Span) {
	lines := func(list []text.Segment) []Span {
		if len(list) == 0 {
			return nil
		}
		return []Span{{list[0].Start, list[len(list)-1].Stop}}
	}
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		switch n := n.(type) {
		case *ast.CodeSpan:
			inline = append(inline, codeSpan(n, body))
		case *ast.CodeBlock:
			if n.CodeBlockKind == ast.CodeBlockKindFenced {
				fenced = append(fenced, lines(n.Value.Segments())...)
			} else {
				indented = append(indented, lines(n.Value.Segments())...)
			}
		case *ast.HTMLBlock:
			html = append(html, lines(n.Value.Segments())...)
		case *ast.RawHTML:
			indices := n.Value.Indices()
			html = append(html, Span{indices[0].Start, indices[len(indices)-1].Stop})
		}
	}
	return inline, fenced, indented, html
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
