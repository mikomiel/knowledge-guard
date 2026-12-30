package policy

import (
	"regexp"
	"slices"
	"strings"
)

var (
	// autolink is a complete Markdown link such as <https://example.com/on/a>.
	// HTML reads it as a tag, and each part of the path as an attribute. The
	// colon belongs to the tag name, so an autolink is never a script.
	autolink = regexp.MustCompile(`(?i)^<[a-z][a-z0-9+.-]{1,31}:[^\x00-\x20\x7f<>]*>$`)
	// linkHandler is a part of a link that HTML reads as a handler with a value.
	// The name of a real handler has only letters.
	linkHandler = regexp.MustCompile(`(?i)[/"']on[a-z]*=`)
)

// sanitizeHTML makes the active HTML of a text inert: it writes "&lt;" for the
// "<" of each active tag. Active is a script start tag, or a start tag with an
// attribute whose name starts with "on".
//
// It removes nothing. To remove a script element, it would have to know where
// Markdown code, HTML comments and other elements end, and each wrong guess
// about that would lose text of the author.
//
// One pass is enough: activeTags reads "&lt;" inside another tag exactly as it
// reads "<".
func sanitizeHTML(text string) string {
	var b strings.Builder
	pos := 0
	for _, start := range activeTags(text) {
		b.WriteString(text[pos:start])
		b.WriteString("&lt;")
		pos = start + 1
	}
	b.WriteString(text[pos:])
	return b.String()
}

// activeTags returns the positions of the active tags. It reads every "<" as the
// possible start of a tag, also inside other tags, comments and code. Without a
// ">" after it, a "<" starts no tag.
//
// It goes from the end to the start and keeps the answer for each state. A scan
// from each "<" would need quadratic time for "<a <a <a".
func activeTags(text string) []int {
	if !strings.Contains(text, "<") {
		return nil
	}
	type answer struct {
		end     int // the position after the ">" of the tag, or 0 without one
		handler bool
	}
	var starts []int
	var after [tagStates]answer
	for i := len(text) - 1; i >= 0; i-- {
		c := text[i]
		if c == '<' && i+1 < len(text) && isLetter(text[i+1]) {
			tag := after[inTagName]
			if tag.handler {
				link := text[i:tag.end]
				tag.handler = !autolink.MatchString(link) || linkHandler.MatchString(link)
			}
			if tag.handler || tag.end > 0 && isScript(text[i+1:]) {
				starts = append(starts, i)
			}
		}
		var now [tagStates]answer
		for s := range tagStates {
			a := answer{end: i + 1}
			if n := s.next(c); n != tagEnd {
				a = after[n]
			}
			a.handler = a.handler || a.end > 0 && s.startsHandler(c)
			now[s] = a
		}
		after = now
	}
	slices.Reverse(starts)
	return starts
}

// isScript reports whether the tag name at the start of s is "script". The tag
// has a ">", so a character follows the name.
func isScript(s string) bool {
	const name = "script"
	return len(s) > len(name) && strings.EqualFold(s[:len(name)], name) &&
		(isSpace(s[len(name)]) || s[len(name)] == '/' || s[len(name)] == '>')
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
