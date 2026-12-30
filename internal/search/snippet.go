package search

import (
	"strings"
	"unicode/utf8"

	"github.com/mikomiel/knowledge-guard/internal/words"
)

const maxSnippet = 400 // characters

// snippet returns the place of a released text where most parts of the query
// are close together. A piece of a released text is safe too: the sanitizer
// judges each "<" alone, up to the end of its tag. For the same reason only the
// white space of HTML collapses, because another space would change a tag name.
func snippet(text string, parts []part) string {
	text = strings.Join(strings.FieldsFunc(text, func(r rune) bool {
		return strings.ContainsRune(" \t\n\r\f", r)
	}), " ")
	if strings.TrimSpace(text) == "" {
		return ""
	}
	total := utf8.RuneCountInString(text)
	if total <= maxSnippet {
		return text
	}

	from, to := bestWindow(text, parts)
	start := max(0, from-(maxSnippet-(to-from))/2)
	start = min(start, total-maxSnippet)
	first := byteOffset(text, start)
	last := first + byteOffset(text[first:], maxSnippet)
	// A word that is cut goes, unless the place that was found would go too.
	if start > 0 && text[first-1] != ' ' {
		if space := strings.IndexByte(text[first:last], ' '); space >= 0 && first+space < byteOffset(text, from) {
			first += space + 1
		}
	}
	if last < len(text) && text[last] != ' ' {
		if space := strings.LastIndexByte(text[first:last], ' '); space > 0 && first+space >= byteOffset(text, to) {
			last = first + space
		}
	}
	return strings.TrimSpace(text[first:last])
}

// bestWindow returns the shortest range of characters that holds the most
// different parts and fits into a snippet. The first one wins a tie.
func bestWindow(text string, parts []part) (from, to int) {
	type place struct{ part, start, end int }
	var places []place
	terms := words.Terms(text)
	at, runes := 0, 0
	for i, term := range terms {
		runes += utf8.RuneCountInString(text[at:term.Start])
		at = term.Start
		for n, p := range parts {
			if p.startsAt(terms, i) {
				size := utf8.RuneCountInString(text[term.Start:terms[i+len(p)-1].End])
				places = append(places, place{n, runes, runes + min(size, maxSnippet)})
			}
		}
	}
	inside := make([]int, len(parts))
	different, most, left := 0, 0, 0
	for _, p := range places {
		if inside[p.part]++; inside[p.part] == 1 {
			different++
		}
		for p.end-places[left].start > maxSnippet || inside[places[left].part] > 1 {
			if inside[places[left].part]--; inside[places[left].part] == 0 {
				different--
			}
			left++
		}
		if width := p.end - places[left].start; different > most || different == most && width < to-from {
			most, from, to = different, places[left].start, p.end
		}
	}
	return from, to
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
