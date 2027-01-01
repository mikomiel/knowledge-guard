package doc

import (
	"bytes"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/yuin/goldmark/v2/ast"
	"github.com/yuin/goldmark/v2/parser"
	"github.com/yuin/goldmark/v2/text"
	"golang.org/x/net/html"
)

// LinkForm is the syntax of a link.
type LinkForm int

const (
	Markdown LinkForm = iota // inline and reference links
	Image
	HTML     // a[href] and img[src]
	Wikilink // [[name]]
	Embed    // ![[name]]
)

// Link is one link of a document. Nothing says that its target exists.
type Link struct {
	Form   LinkForm
	Target string // a wikilink has its brackets, but not the ! of an embed
	Line   int    // in the raw file, from 1
}

// Links is what a document links to, and what a link can name in it.
type Links struct {
	Links   []Link          // in the order of the text
	Anchors map[string]bool // in lower case
	// The parser did not read all the text of a long block. Links and anchors can be
	// missing, and a wikilink can be one in code.
	Truncated bool
}

var openWikilink = regexp.MustCompile(`!?\[\[[^\[\]\n]+\]\]`)

// Links returns the links and the anchors of a Markdown file. Another file has none.
// Wikilinks are links only in a note of Obsidian.
func (f File) Links(obsidian bool) Links {
	if !f.markdown {
		return Links{}
	}
	body, offset := withoutCR(f.Text[f.BodyStart:])
	context := parser.NewContext()
	root := withFootnotes.Parse(body, parser.WithContext(context))
	found := finder{anchors: map[string]bool{}, targets: map[int]string{}, numbers: [4]locatorSet{{}, {}, {}, {}}}
	var afterImage ast.Node
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		if n == afterImage {
			found.image = false
		}
		switch n := n.(type) {
		case *ast.Heading:
			found.open = false
			found.heading(headingText(n, body, true), headingText(n, body, false))
		case *ast.Text:
			found.text(n.Value.Value(body))
			if n.SoftLineBreak() || n.HardLineBreak() {
				found.text(" ")
			}
		case *ast.CodeSpan:
			found.text(n.Value.Value(body))
		case *ast.Link:
			found.add(Markdown, found.target(n.Destination, body), n.Pos())
		case *ast.Image:
			found.add(Image, found.target(n.Destination, body), n.Pos())
			if !found.image {
				found.image, afterImage = true, following(last(n), root)
			}
		case *ast.AutoLink:
			found.text(n.Label.Value(body))
		case *ast.RawHTML:
			found.tags(n.Value.Bytes(body), func(int) int { return n.Pos() })
		case *ast.HTMLBlock:
			// A tag can go over lines, so all lines are one text.
			lines, end := n.Value.Segments(), 0
			found.tags(n.Value.Bytes(body), func(at int) int {
				for end+lines[0].Len() <= at {
					end += lines[0].Len()
					lines = lines[1:]
				}
				return lines[0].Start
			})
		}
	}
	if obsidian {
		found.links = withWikilinks(found.links, root, body)
	}
	result := Links{Anchors: found.anchors, Truncated: context.Get(truncated) != nil}
	line := f.lines()
	for _, l := range found.links {
		l.Line = line(f.BodyStart + offset(l.at))
		result.Links = append(result.Links, l.Link)
	}
	return result
}

// withFootnotes reads the text of a footnote as text. For the shared parser, a footnote
// such as "[^1]: [a](b.md)" is a definition with the destination "[a](b.md)".
var withFootnotes = newParser(footnotes{})

var footnoteStart = regexp.MustCompile(`^ *\[\^[^\]]+\]:`)

// footnotes reads the definitions of links above the first footnote of a paragraph. All
// after it is text on GitHub too.
type footnotes struct{}

func (footnotes) Transform(p *ast.Paragraph, reader text.Reader, pc parser.Context) {
	lines := p.Source()
	first := slices.IndexFunc(lines, func(line text.Segment) bool {
		return footnoteStart.Match(line.Bytes(reader.Source()))
	})
	if first == 0 {
		return
	}
	if first > 0 {
		above := ast.NewParagraph()
		above.SetSource(lines[:first])
		p.Parent().InsertBefore(p, above)
		p.SetSource(lines[first:])
		p = above
	}
	parser.LinkReferenceParagraphTransformer.Transform(p, reader, pc)
}

// anchor returns the anchor that GitHub gives to the first heading with this text.
func anchor(text string) string {
	return strings.Map(func(r rune) rune {
		switch {
		case r == ' ':
			return '-'
		case r == '-', unicode.In(r, unicode.L, unicode.M, unicode.Nd, unicode.Pc):
			return r
		}
		return -1
	}, strings.ToLower(text))
}

// placed is a link with its place in the body.
type placed struct {
	Link
	at int
}

type finder struct {
	links   []placed
	anchors map[string]bool
	targets map[int]string // by the place of the destination
	numbers [4]locatorSet  // one for each reading of a heading
	open    bool           // The text is in a heading of HTML, such as <h2 align="center">.
	title   strings.Builder
	bare    strings.Builder // the title without the text of images
	image   bool            // The text is that of an image.
}

// heading adds the anchors of a heading, from its text with and without its images. It
// is not certain what GitHub does with several spaces and with the text of an image, so
// all readings count.
func (f *finder) heading(all, bare string) {
	for i, title := range []string{all, joinSpaces(all), bare, joinSpaces(bare)} {
		f.anchors[f.numbers[i].add(anchor(title), 0)] = true
	}
}

// text keeps the text of an open heading of HTML.
func (f *finder) text(s string) {
	if f.open {
		f.title.WriteString(s)
		if !f.image {
			f.bare.WriteString(s)
		}
	}
}

// GitHub gives an anchor to a heading of HTML too.
var htmlHeading = regexp.MustCompile(`(?i)</?h[1-6][\s/>]`)

func (f *finder) add(form LinkForm, target string, at int) {
	f.links = append(f.links, placed{Link{Form: form, Target: target}, at})
}

// target returns a copy, because the value can share the memory of the whole body.
// Many references can name one long definition, so they share the copy.
func (f *finder) target(destination text.SingleLineValue, body []byte) string {
	start := destination.Index().Start
	target, found := f.targets[start]
	if !found {
		target = strings.Clone(destination.Value(body))
		f.targets[start] = target
	}
	return target
}

// tags reads the tags of the text. place changes an offset in it to a place in the
// body, and it gets rising offsets.
func (f *finder) tags(text []byte, place func(int) int) {
	if bytes.IndexByte(text, '=') < 0 && !f.open && !htmlHeading.Match(text) {
		return // No attribute has a value, and a tokenizer needs 4 KiB for each tag.
	}
	z := html.NewTokenizer(bytes.NewReader(text))
	for at := 0; ; at += len(z.Raw()) {
		switch z.Next() {
		case html.ErrorToken:
			return
		case html.StartTagToken, html.SelfClosingTagToken:
			tag := z.Token()
			if isHeading(tag.Data) {
				f.open = true
				f.title.Reset()
				f.bare.Reset()
			} else if tag.Data == "br" {
				f.text(" ")
			}
			for _, a := range tag.Attr {
				switch {
				case tag.Data == "a" && a.Key == "href", tag.Data == "img" && a.Key == "src":
					f.add(HTML, a.Val, place(at))
				case a.Key == "id", tag.Data == "a" && a.Key == "name":
					f.anchors[strings.ToLower(a.Val)] = true
				}
			}
		case html.TextToken:
			if f.open {
				f.text(z.Token().Data)
			}
		case html.EndTagToken:
			if f.open && isHeading(z.Token().Data) {
				f.open = false
				f.heading(f.title.String(), f.bare.String())
			}
		}
	}
}

func isHeading(tag string) bool {
	return len(tag) == 2 && tag[0] == 'h' && '1' <= tag[1] && tag[1] <= '6'
}

// withWikilinks returns the links together with the wikilinks of the body. For the
// parser, [[a]] is text, or a reference link in brackets when a has a definition.
func withWikilinks(links []placed, root ast.Node, body []byte) []placed {
	inline, fenced, indented, tags := opaque(root, body)
	var other []Span // autolinks and the text after the ``` of a fence
	for n := root.FirstChild(); n != nil; n = following(n, root) {
		switch n := n.(type) {
		case *ast.AutoLink:
			other = append(other, Span{n.Text.Index().Start, n.Text.Index().Stop})
		case *ast.CodeBlock:
			if !n.Info.IsEmpty() {
				other = append(other, Span{n.Info.Index().Start, n.Info.Index().Stop})
			}
		}
	}
	var all []placed
	for _, match := range openWikilink.FindAllIndex(body, -1) {
		start, end := match[0], match[1]
		if (start-len(bytes.TrimRight(body[:start], `\`)))%2 == 1 {
			if body[start] != '!' {
				continue
			}
			start++ // Only the ! is escaped.
		}
		if inside(inline, start) || inside(fenced, start) || inside(indented, start) || inside(tags, start) || inside(other, start) {
			continue
		}
		for len(links) > 0 && links[0].at < start {
			all, links = append(all, links[0]), links[1:]
		}
		if len(links) > 0 && links[0].at == start {
			continue // [[1]](u.md) is a link with the text [1].
		}
		for len(links) > 0 && links[0].at < end {
			links = links[1:]
		}
		form := Wikilink
		target, embed := bytes.CutPrefix(body[start:end], []byte("!"))
		if embed {
			form = Embed
		}
		all = append(all, placed{Link{Form: form, Target: string(target)}, start})
	}
	return append(all, links...)
}
