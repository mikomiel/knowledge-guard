package policy

import (
	"regexp"
	"slices"
	"strings"

	"golang.org/x/net/html"
)

var (
	// autolink is a complete Markdown link such as <https://example.com/on/a>.
	// HTML reads it as a tag, and each part of the path as an attribute. The
	// colon belongs to the tag name, so an autolink is never a script.
	autolink = regexp.MustCompile(`(?i)^<[a-z][a-z0-9+.-]{1,31}:[^\x00-\x20\x7f<>]*>$`)
	// mailLink has the form of a Markdown mail address. It is not always harmless:
	// <img/onerror=a@example.com> has this form too, so it loses nothing but is escaped.
	mailLink = regexp.MustCompile("(?i)^<[a-z0-9.!#$%&'*+/=?^_`{|}~-]+@[a-z0-9.-]+>$")
	// linkHandler is a part of a link that HTML reads as a handler with a value.
	// The name of a real handler has only letters.
	linkHandler = regexp.MustCompile(`(?i)[/"']on[a-z]*=`)
	// rawTextName is the start of an element whose content is text for HTML.
	rawTextName = regexp.MustCompile(`(?i)^<(iframe|noembed|noframes|noscript|style|textarea|title|xmp)\b`)
)

// sanitizeHTML makes the active HTML of Markdown text inert. Active is a script
// start tag, or a start tag with an attribute whose name starts with "on".
// Without its ">", a "<" starts no tag.
//
// Prose loses script elements and "on" attributes. Code keeps its text. The last
// step escapes the "<" of every active tag that is left, in code or anywhere
// else. It alone makes the result safe: a wrong guess about what is code can
// remove an example or keep a script as text, but never leaves an active tag.
func sanitizeHTML(text string) string {
	tags, closers := findTags(text)
	if !slices.ContainsFunc(tags, func(t tag) bool { return t.active }) {
		return text
	}
	code := findCode(text, tags, closers)
	closers = outside(closers, code)
	verbatim := verbatimEnds{}

	var b strings.Builder
	pos := 0
	for _, c := range append(code, span{len(text), len(text)}) {
		pos = writeProse(&b, text, pos, c.start, &closers, verbatim)
		if pos < c.end {
			b.WriteString(text[pos:c.end])
			pos = c.end
		}
	}
	return escapeActive(b.String())
}

// escapeActive leaves no active tag. One pass is enough: findTags reads "&lt;"
// inside another tag exactly as it reads "<".
func escapeActive(text string) string {
	tags, _ := findTags(text)
	var b strings.Builder
	pos := 0
	for _, t := range tags {
		if t.active {
			b.WriteString(text[pos:t.start])
			b.WriteString("&lt;")
			pos = t.start + 1
		}
	}
	b.WriteString(text[pos:])
	return b.String()
}

// writeProse writes text[pos:end] without script elements and "on" attributes.
// What Markdown does not read as a tag stays complete, because it can be a
// sentence: the last step makes it inert.
// It returns the position after the last byte that it handled, which is after
// end when a script element, a comment or an element such as textarea ends later.
func writeProse(b *strings.Builder, text string, pos, end int, closers *[]int, verbatim verbatimEnds) int {
	for pos < end {
		z := html.NewTokenizer(strings.NewReader(text[pos:end]))
		for {
			kind := z.Next()
			if kind == html.ErrorToken {
				// The rest is an unfinished tag, or nothing.
				b.WriteString(text[pos:end])
				return end
			}
			raw := text[pos : pos+len(z.Raw())]
			pos += len(raw)
			if kind == html.StartTagToken || kind == html.SelfClosingTagToken {
				if isEscaped(text, pos-len(raw)) {
					z.NextIsNotRawText()
					b.WriteString(raw)
					continue
				}
				if isScript(raw[1:]) {
					// In SVG, "/>" ends the element. Elsewhere it does not, but
					// to keep a script as text is better than to lose other text.
					next, ok := 0, false
					if kind == html.StartTagToken {
						next, ok = nextCloser(closers, pos)
					}
					if ok {
						pos = next + strings.IndexByte(text[next:], '>') + 1
						break // The tokenizer is still inside the element: start a new one.
					}
					z.NextIsNotRawText()
					continue
				}
				if !hasBlankLine(raw) && !autolink.MatchString(raw) && !mailLink.MatchString(raw) {
					raw = stripHandlers(raw)
				}
			}
			b.WriteString(raw)
			// The part after end is code for Markdown, but still a part of this for HTML.
			if next := verbatim.after(text, pos, kind, raw); next > end {
				b.WriteString(text[pos:next])
				return next
			}
		}
	}
	return pos
}

// verbatimEnds holds the ends of comments and raw text elements that the text
// does not have after some position. Without it, many open ones need quadratic time.
type verbatimEnds map[string]bool

// after returns the end of the comment or of the raw text element that the token
// before pos opened, or -1.
func (missing verbatimEnds) after(text string, pos int, kind html.TokenType, raw string) int {
	var mark string
	switch kind {
	case html.CommentToken, html.DoctypeToken:
		mark = ">"
		if strings.HasPrefix(raw, "<!--") {
			mark = "-->"
		}
		if strings.HasSuffix(raw, mark) || strings.HasSuffix(raw, "--!>") {
			return -1
		}
	case html.StartTagToken:
		name := rawTextName.FindString(raw)
		if name == "" {
			return -1
		}
		mark = "</" + strings.ToLower(name[1:])
	default:
		return -1
	}
	if missing[mark] {
		return -1
	}
	for i := pos; i+len(mark) <= len(text); i++ {
		if strings.EqualFold(text[i:i+len(mark)], mark) {
			if kind == html.StartTagToken {
				return i
			}
			return i + len(mark)
		}
	}
	missing[mark] = true
	return -1
}

// nextCloser drops the closers before pos and returns the first one after it.
func nextCloser(closers *[]int, pos int) (int, bool) {
	for len(*closers) > 0 && (*closers)[0] < pos {
		*closers = (*closers)[1:]
	}
	if len(*closers) == 0 {
		return 0, false
	}
	return (*closers)[0], true
}

// isEscaped reports whether a backslash escapes the character at pos.
func isEscaped(text string, pos int) bool {
	before := text[:pos]
	return (len(before)-len(strings.TrimRight(before, `\`)))%2 == 1
}

// hasBlankLine reports whether a tag has a line without text inside.
func hasBlankLine(tag string) bool {
	_, rest, _ := strings.Cut(tag, "\n")
	for line := range strings.Lines(rest) {
		if strings.TrimSpace(line) == "" {
			return true
		}
	}
	return false
}

// isScript reports whether a tag name at the start of s is "script". The name
// can be all of s, because s can be one line of a longer tag.
func isScript(s string) bool {
	const name = "script"
	return len(s) >= len(name) && strings.EqualFold(s[:len(name)], name) &&
		(len(s) == len(name) || isSpace(s[len(name)]) || s[len(name)] == '/' || s[len(name)] == '>')
}

func isSpace(c byte) bool {
	return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f'
}

func isLetter(c byte) bool {
	return 'a' <= c && c <= 'z' || 'A' <= c && c <= 'Z'
}

// state is a position inside a tag, as in the HTML standard.
type state int

const (
	inTagName state = iota
	beforeAttr
	inAttrO // after an "o" that starts an attribute name
	inAttr
	afterAttr
	beforeValue
	inDoubleQuotes
	inSingleQuotes
	inUnquoted
	tagStates // the number of states above
	tagEnd    = tagStates
)

func (s state) next(c byte) state {
	switch s {
	case inDoubleQuotes:
		if c == '"' {
			return beforeAttr
		}
		return s
	case inSingleQuotes:
		if c == '\'' {
			return beforeAttr
		}
		return s
	}
	if c == '>' {
		return tagEnd
	}
	space := isSpace(c)
	switch s {
	case inTagName:
		if space || c == '/' {
			return beforeAttr
		}
		return s
	case inUnquoted:
		if space {
			return beforeAttr
		}
		return s
	case beforeValue:
		switch {
		case space:
			return s
		case c == '"':
			return inDoubleQuotes
		case c == '\'':
			return inSingleQuotes
		}
		return inUnquoted
	case inAttrO, inAttr:
		switch {
		case space:
			return afterAttr
		case c == '/':
			return beforeAttr
		case c == '=':
			return beforeValue
		}
		return inAttr
	}
	// beforeAttr and afterAttr
	switch {
	case space:
		return s
	case c == '/':
		return beforeAttr
	case c == '=' && s == afterAttr:
		return beforeValue
	case c == 'o' || c == 'O':
		return inAttrO
	}
	return inAttr
}

// startsHandler reports whether c completes the "on" of an attribute name.
func (s state) startsHandler(c byte) bool {
	return s == inAttrO && (c == 'n' || c == 'N')
}

// tag is a "<" with a letter after it.
type tag struct {
	start int
	// end is the position after the ">", or -1 when Markdown sees no tag here:
	// there is no ">", or a backtick outside quotes comes first.
	end    int
	active bool
}

// findTags reads every "<" as the possible start of a tag, also inside other
// tags, comments and code. It also returns the positions of all "</script" that
// have a ">" after them.
//
// It goes from the end to the start and keeps the answer for each state. A scan
// from each "<" would need quadratic time for "<a <a <a".
func findTags(text string) (tags []tag, closers []int) {
	if !strings.Contains(text, "<") {
		return nil, nil
	}
	type answer struct {
		end    int
		closed bool // a ">" ends the tag, also after a backtick
		active bool
	}
	var after [tagStates]answer
	for s := range after {
		after[s].end = -1
	}
	lastAngle := strings.LastIndexByte(text, '>')
	for i := len(text) - 1; i >= 0; i-- {
		c := text[i]
		if c == '<' && i+1 < len(text) {
			switch {
			case isLetter(text[i+1]):
				a := after[inTagName]
				active := a.active || a.closed && isScript(text[i+1:])
				if active && a.end > 0 {
					link := text[i:a.end]
					active = !autolink.MatchString(link) || linkHandler.MatchString(link)
				}
				tags = append(tags, tag{i, a.end, active})
			case text[i+1] == '/' && i < lastAngle && isScript(text[i+2:]):
				closers = append(closers, i)
			}
		}
		var now [tagStates]answer
		for s := range tagStates {
			a := answer{end: i + 1, closed: true}
			if n := s.next(c); n != tagEnd {
				a = after[n]
			}
			if c == '`' && s != inDoubleQuotes && s != inSingleQuotes {
				a.end = -1
			}
			a.active = a.active || a.closed && s.startsHandler(c)
			now[s] = a
		}
		after = now
	}
	slices.Reverse(tags)
	slices.Reverse(closers)
	return tags, closers
}

// stripHandlers removes the attributes of a complete start tag whose names start
// with "on". It keeps all other bytes, except separators that are not needed.
func stripHandlers(raw string) string {
	var b strings.Builder
	var (
		kept    int // everything before it is written or removed
		gap     int // the end of the part before the attribute
		start   int // the start of the attribute
		nameEnd int
		handler bool
		s       = inTagName
	)
	for i := 1; i < len(raw); i++ {
		n := s.next(raw[i])
		handler = handler || s.startsHandler(raw[i])
		if n == afterAttr && s != afterAttr {
			nameEnd = i
		}
		newName := (n == inAttr || n == inAttrO) && (s == beforeAttr || s == afterAttr)
		if s != beforeAttr && (n == beforeAttr || n == tagEnd || newName) {
			// The tag name or an attribute ended.
			end := i
			switch s {
			case inDoubleQuotes, inSingleQuotes:
				end = i + 1
			case afterAttr:
				end = nameEnd
			}
			if handler {
				// Without a space after it, the attribute leaves its separator for the next one.
				if isSpace(raw[end]) || raw[end] == '>' {
					start = gap
				}
				b.WriteString(raw[kept:start])
				kept = end
				handler = false
			}
			gap = end
		}
		if newName {
			start = i
		}
		if n == tagEnd {
			break
		}
		s = n
	}
	b.WriteString(raw[kept:])
	return b.String()
}
