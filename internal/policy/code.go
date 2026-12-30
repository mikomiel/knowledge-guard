package policy

import (
	"math"
	"slices"
	"strings"
)

// span is text[start:end].
type span struct{ start, end int }

// outside returns the positions that are in none of the sorted spans.
func outside(positions []int, spans []span) []int {
	var out []int
	for _, p := range positions {
		for len(spans) > 0 && spans[0].end <= p {
			spans = spans[1:]
		}
		if len(spans) == 0 || p < spans[0].start {
			out = append(out, p)
		}
	}
	return out
}

// findCode returns the fenced code, indented code and code spans of Markdown
// text, in order. It is an approximation: in a list, it takes every paragraph
// with an indent of four or more after an empty line as code.
func findCode(text string, tags []tag, closers []int) []span {
	var (
		code       []span
		fence      codeFence
		block      = -1 // the start of the open paragraph
		blockDepth int
	)
	closeBlock := func(end int) {
		if block >= 0 {
			code = appendCodeSpans(code, text, block, end, tags)
			block = -1
		}
	}
	for pos := 0; pos < len(text); {
		end := lineEnd(text, pos)
		if fence.size > 0 {
			rest, depth := unquote(text[pos:end], fence.depth)
			if depth == fence.depth {
				code = append(code, span{pos, end})
				if fence.closedBy(rest) {
					fence = codeFence{}
				}
				pos = end
				continue
			}
			fence = codeFence{} // the block quote of the fence ended
		}

		rest, depth := unquote(text[pos:end], math.MaxInt)
		line := strings.TrimSpace(rest)
		if line == "" || block >= 0 && depth > blockDepth {
			closeBlock(pos)
		}
		if line == "" {
			pos = end
			continue
		}
		indented := indent(rest) >= 4
		if indented && block < 0 {
			code = append(code, span{pos, end})
			pos = end
			continue
		}
		body := trimListMarkers(line)
		if !indented && body[0] == '<' && isScript(body[1:]) {
			// A script at the start of a line is an HTML block: it has no Markdown code inside.
			start := pos + strings.LastIndex(text[pos:end], body)
			if next, ok := nextCloser(&closers, pos); ok && !selfClosing(text, start, tags) {
				closeBlock(pos)
				pos = lineEnd(text, next)
				continue
			}
		}
		if opened, ok := openFence(body); ok {
			closeBlock(pos)
			fence = opened
			fence.depth = depth
			fence.indent = indent(rest)
			code = append(code, span{pos, end})
			pos = end
			continue
		}
		// A heading, the line below a heading, or a thematic break.
		single := body[0] == '#' || strings.Trim(line, "=-*_ \t") == ""
		if single || len(body) != len(line) {
			closeBlock(pos)
		}
		if block < 0 {
			block, blockDepth = pos, depth
		}
		if single {
			closeBlock(end)
		}
		pos = end
	}
	closeBlock(len(text))
	return code
}

// selfClosing reports whether the tag at start ends with "/>".
func selfClosing(text string, start int, tags []tag) bool {
	i, found := slices.BinarySearchFunc(tags, start, func(t tag, pos int) int { return t.start - pos })
	return found && tags[i].end > 0 && text[tags[i].end-2] == '/'
}

func lineEnd(text string, pos int) int {
	if i := strings.IndexByte(text[pos:], '\n'); i >= 0 {
		return pos + i + 1
	}
	return len(text)
}

// unquote removes at most limit block quote markers.
func unquote(line string, limit int) (rest string, depth int) {
	for depth < limit {
		i := 0
		for i < 3 && i < len(line) && line[i] == ' ' {
			i++
		}
		if i == len(line) || line[i] != '>' {
			break
		}
		line = strings.TrimPrefix(line[i+1:], " ")
		depth++
	}
	return line, depth
}

// indent returns the width of the white space at the start of the line.
func indent(line string) int {
	width := 0
	for i := 0; i < len(line); i++ {
		switch line[i] {
		case ' ':
			width++
		case '\t':
			width += 4 - width%4
		default:
			return width
		}
	}
	return width
}

// trimListMarkers removes markers such as "- " and "1. ". The result is not
// empty when the line is not empty.
func trimListMarkers(line string) string {
	for {
		i := 0
		for i < len(line) && i < 9 && '0' <= line[i] && line[i] <= '9' {
			i++
		}
		markers := "-+*"
		if i > 0 {
			markers = ".)"
		}
		if i+1 >= len(line) || strings.IndexByte(markers, line[i]) < 0 || line[i+1] != ' ' && line[i+1] != '\t' {
			return line
		}
		line = strings.TrimLeft(line[i+1:], " \t")
	}
}

// codeFence is an open fence. Size zero means that no fence is open.
type codeFence struct {
	marker byte
	size   int
	depth  int // the number of block quotes around it
	indent int
}

func openFence(line string) (codeFence, bool) {
	marker := line[0]
	if marker != '`' && marker != '~' {
		return codeFence{}, false
	}
	info := strings.TrimLeft(line, line[:1])
	size := len(line) - len(info)
	if size < 3 || marker == '`' && strings.Contains(info, "`") {
		return codeFence{}, false
	}
	return codeFence{marker: marker, size: size}, true
}

func (f codeFence) closedBy(line string) bool {
	if indent(line) > f.indent+3 {
		return false
	}
	line = strings.TrimSpace(line)
	return len(line) >= f.size && strings.Trim(line, string(rune(f.marker))) == ""
}

// appendCodeSpans adds the code spans of the paragraph text[start:end]. The
// first of a tag and a code span wins: a backtick in an attribute opens nothing.
func appendCodeSpans(code []span, text string, start, end int, tags []tag) []span {
	var runs []span
	for i := start; i < end; {
		next := strings.IndexByte(text[i:end], '`')
		if next < 0 {
			break
		}
		run := span{i + next, i + next}
		for run.end < end && text[run.end] == '`' {
			run.end++
		}
		runs = append(runs, run)
		i = run.end
	}
	if len(runs) < 2 {
		return code
	}
	// partner holds for each run the next run of the same length, or -1.
	partner := make([]int, len(runs))
	last := map[int]int{}
	for i := len(runs) - 1; i >= 0; i-- {
		size := runs[i].end - runs[i].start
		partner[i] = -1
		if p, ok := last[size]; ok {
			partner[i] = p
		}
		last[size] = i
	}

	first, _ := slices.BinarySearchFunc(tags, start, func(t tag, pos int) int { return t.start - pos })
	tags = tags[first:]
	pos := start
	for i := 0; i < len(runs); i++ {
		run := runs[i]
		for len(tags) > 0 && tags[0].start < run.start {
			if tags[0].start >= pos && tags[0].end <= end {
				pos = max(pos, tags[0].end)
			}
			tags = tags[1:]
		}
		if run.start < pos || partner[i] < 0 || isEscaped(text, run.start) {
			continue
		}
		i = partner[i]
		pos = runs[i].end
		code = append(code, span{run.start, pos})
	}
	return code
}
