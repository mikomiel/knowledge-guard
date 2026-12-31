package doc

import (
	"bytes"
	"cmp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"github.com/yuin/goldmark/v2/util"
)

const (
	maxDepth = 100
	maxText  = 64 << 10
)

// markdown is the CommonMark parser of goldmark with limits against input
// that takes goldmark v2.2.1 a time that grows with the square of its size.
// Each call of Parse has its own state, so all goroutines can share it.
var markdown = parser.New(
	parser.WithDefaultParsers(false),
	parser.WithBlockParsers(
		util.Prioritized(parser.NewSetextHeadingParser(), 100),
		util.Prioritized(parser.NewThematicBreakParser(), 200),
		util.Prioritized[parser.BlockParser](depthLimit{parser.NewListParser()}, 300),
		util.Prioritized(parser.NewListItemParser(), 400),
		util.Prioritized(parser.NewCodeBlockParser(), 500),
		util.Prioritized[parser.BlockParser](headingLimit{parser.NewATXHeadingParser()}, 600),
		util.Prioritized(parser.NewFencedCodeBlockParser(), 700),
		util.Prioritized[parser.BlockParser](depthLimit{parser.NewBlockquoteParser()}, 800),
		util.Prioritized(parser.NewHTMLBlockParser(), 900),
		util.Prioritized(parser.NewParagraphParser(), 1000),
	),
	parser.WithInlineParsers(
		util.Prioritized(parser.NewCodeSpanParser(), 100),
		util.Prioritized(parser.NewLinkParser(), 200),
		util.Prioritized(parser.NewAutoLinkParser(), 300),
		util.Prioritized(parser.NewRawHTMLParser(), 400),
		util.Prioritized(parser.NewEmphasisParser(), 500),
	),
	parser.WithParagraphTransformers(
		util.Prioritized[parser.ParagraphTransformer](paragraphLimit{}, 0),
		util.Prioritized(parser.LinkReferenceParagraphTransformer, 100),
	),
)

// depthLimit reads a list or a quote below maxDepth other blocks as plain text.
// A blank line continues every open list, so deep lists make each line slow.
type depthLimit struct{ parser.BlockParser }

func (p depthLimit) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	// In a list, the list parser only prepares the next item.
	if _, inList := parent.(*ast.List); !inList {
		depth := 0
		for n := parent; n != nil; n = n.Parent() {
			depth++
		}
		if depth > maxDepth {
			return nil, parser.NoChildren
		}
	}
	return p.BlockParser.Open(parent, reader, pc)
}

// headingLimit and paragraphLimit drop the text after maxText. Many brackets or
// link reference definitions in one block are slow. The title of a heading can
// become shorter. A Setext heading is lost when more than maxText of definitions
// stand directly above its text.
type headingLimit struct{ parser.BlockParser }

func (p headingLimit) Open(parent ast.Node, reader text.Reader, pc parser.Context) (ast.Node, parser.State) {
	node, state := p.BlockParser.Open(parent, reader, pc)
	if heading, ok := node.(*ast.Heading); ok {
		limitText(heading, reader.Source())
	}
	return node, state
}

// The underlined text of a Setext heading is a paragraph first.
type paragraphLimit struct{}

func (paragraphLimit) Transform(p *ast.Paragraph, reader text.Reader, _ parser.Context) {
	limitText(p, reader.Source())
}

func limitText(block ast.BlockNode, source []byte) {
	room := maxText
	lines := block.Source()
	for i, line := range lines {
		size := line.Stop - line.Start
		if size <= room {
			room -= size
			continue
		}
		for !utf8.RuneStart(source[line.Start+room]) {
			room--
		}
		lines[i].Stop = line.Start + room
		if room > 0 {
			i++
		}
		block.SetSource(lines[:i])
		return
	}
}

// Sections returns the sections of a text without front matter, with the whole titles.
func Sections(body []byte) []Section { return sections(unifyLineEnds(body), 0) }

// sections needs raw with each CR directly before a LF, see unifyLineEnds.
func sections(raw []byte, bodyStart int) []Section {
	// goldmark does not see an empty list item in "-\r\n". The body without CR
	// has the same lines, so counting them gives the offsets in the raw file.
	body := bytes.ReplaceAll(raw[bodyStart:], []byte("\r"), nil)
	start, bodyLine := bodyStart, 0 // the same line in raw and in body
	var list []Section
	var open []int // indexes of the parents, the levels rise
	locators := locatorSet{}
	for n := markdown.Parse(body).FirstChild(); n != nil; n = n.NextSibling() {
		heading, ok := n.(*ast.Heading)
		if !ok {
			continue
		}
		// Pos is behind the indentation.
		line := bytes.LastIndexByte(body[:heading.Pos()], '\n') + 1
		for range bytes.Count(body[bodyLine:line], []byte("\n")) {
			start += bytes.IndexByte(raw[start:], '\n') + 1
		}
		bodyLine = line
		title := visibleText(heading, body)
		if len(list) > 0 {
			list[len(list)-1].OwnEnd = start
		}
		for len(open) > 0 && list[open[len(open)-1]].Level >= heading.Level {
			list[open[len(open)-1]].End = start
			open = open[:len(open)-1]
		}
		hierarchy := make([]string, 0, len(open)+1)
		for _, i := range open {
			hierarchy = append(hierarchy, list[i].Title)
		}
		open = append(open, len(list))
		list = append(list, Section{
			Level:     heading.Level,
			Title:     title,
			Hierarchy: append(hierarchy, title),
			Locator:   locators.add(title),
			Start:     start,
			OwnEnd:    len(raw),
			End:       len(raw),
		})
	}
	return list
}

// visibleText returns the text of a heading that a reader sees. It does not
// call itself, because the nesting of the markup has no limit.
func visibleText(heading ast.Node, body []byte) string {
	var b strings.Builder
	for n := heading.FirstChild(); n != nil; n = following(n, heading) {
		switch n := n.(type) {
		case *ast.Text:
			b.WriteString(n.Value.Value(body))
			if n.SoftLineBreak() || n.HardLineBreak() {
				b.WriteByte(' ')
			}
		case *ast.CodeSpan:
			b.WriteString(n.Value.Value(body))
		case *ast.AutoLink:
			b.WriteString(n.Label.Value(body))
		case *ast.RawHTML:
			tag := n.Value.Bytes(body)
			if len(tag) > 3 && strings.EqualFold(string(tag[:3]), "<br") && bytes.IndexByte([]byte(" \t\n/>"), tag[3]) >= 0 {
				b.WriteByte(' ')
			}
		}
	}
	return strings.Join(strings.Fields(b.String()), " ")
}

// following returns the node after n below root in the order of the text.
func following(n, root ast.Node) ast.Node {
	if child := n.FirstChild(); child != nil {
		return child
	}
	for n != root {
		if next := n.NextSibling(); next != nil {
			return next
		}
		n = n.Parent()
	}
	return nil
}

// locatorSet holds the locators of one document with the last number that was
// tried for each.
type locatorSet map[string]int

func (used locatorSet) add(title string) string {
	base := Locator(title)
	locator := base
	for used[locator] > 0 {
		used[base]++
		locator = base + "-" + strconv.Itoa(used[base])
	}
	used[locator] = 1
	return locator
}

// Locator returns the locator of the first heading with this title.
func Locator(title string) string {
	return cmp.Or(strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	}), "-"), "section")
}
