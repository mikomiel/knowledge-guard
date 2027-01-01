package search

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/mikomiel/lorecite/internal/words"
)

// maxTerms bounds the work for one query.
const maxTerms = 64

// part is what the word search looks for as one thing: one word in all its
// forms, or the exact words of a code such as KF-PUMP-12 in their order.
// Without that order, ADR-0031 would find every document with an ADR.
type part []words.Term

// fileEndings are the endings of documents. The index does not have them in the
// name of a file.
var fileEndings = map[string]bool{"md": true, "markdown": true, "mdx": true, "txt": true}

// queryParts returns the different parts of the query in their order. Of a code
// without a digit, such as read-only, these are its words and also its phrase.
func queryParts(query string) []part {
	var parts []part
	left := maxTerms
	add := func(p part) {
		same := func(other part) bool {
			return slices.EqualFunc(p, other, func(a, b words.Term) bool { return a.Word == b.Word })
		}
		if len(p) > 0 && !slices.ContainsFunc(parts, same) {
			parts = append(parts, p)
			left -= len(p)
		}
	}
	var phrases []part // They come last, so that they take no place of a word.
	read := func(leftOut map[string]bool) {
		for _, field := range strings.Fields(query) {
			terms := words.Terms(field)
			if strings.ContainsFunc(field, unicode.IsDigit) {
				// A code with the ending of a file is the name of this file.
				if n := len(terms); n > 1 && fileEndings[terms[n-1].Word] {
					terms = terms[:n-1]
				}
				// The start of a code is another code, so it counts only as a whole.
				if len(terms) <= left {
					add(terms)
				}
				continue
			}
			// A word in capitals, such as IT or WHO, is a name.
			if len(terms) == 1 && leftOut[terms[0].Word] && (len(terms[0].Word) == 1 || strings.ToUpper(field) != field) {
				continue
			}
			for i := range terms {
				if left > 0 {
					add(terms[i : i+1])
				}
			}
			if len(terms) > 1 {
				phrases = append(phrases, terms)
			}
		}
	}
	read(functionWords(query))
	if len(parts) == 0 {
		read(nil)
	}
	for _, p := range phrases {
		if len(p) <= left {
			add(p)
		}
	}
	return parts
}

// repeats reports the phrase of a code without a digit. Its words are parts of
// their own, so confidence does not count it too.
func (p part) repeats() bool {
	return len(p) > 1 && !slices.ContainsFunc(p, func(term words.Term) bool {
		return strings.ContainsFunc(term.Word, unicode.IsDigit)
	})
}

const (
	// leastParts are always searched, so a short question never loses a word.
	leastParts = 3
	// maxMatches bounds the sum of the sections that the parts of a longer
	// question match, because each match costs time.
	maxMatches = 30_000
)

// rarest leaves frequent words out of a question that would match too many
// sections. They cost the most time and say the least about a section. The map
// holds the number of sections of each frequent term.
func rarest(parts []part, frequent map[string]int) []part {
	// A rare word stays rare when its stem is also the stem of a frequent one.
	word := func(p part) int {
		n := math.MaxInt
		for _, term := range p {
			n = min(n, frequent[term.Word])
		}
		return n
	}
	parts = slices.Clone(parts)
	slices.SortStableFunc(parts, func(a, b part) int { return cmp.Compare(word(a), word(b)) })
	var kept []part
	matches := 0
	for _, p := range parts {
		n := word(p)
		if len(p) == 1 {
			n = max(n, frequent[p[0].Stem])
		}
		if len(kept) < leastParts || matches+n <= maxMatches {
			kept = append(kept, p)
			matches += n
		}
	}
	return kept
}

// startsAt reports whether the part stands in terms at position i.
func (p part) startsAt(terms []words.Term, i int) bool {
	if len(p) == 1 {
		return terms[i].Word == p[0].Word || terms[i].Stem == p[0].Stem
	}
	if len(terms)-i < len(p) {
		return false
	}
	for n := range p {
		if terms[i+n].Word != p[n].Word {
			return false
		}
	}
	return true
}

// matchExpression returns the FTS5 query for the parts. Everything from the
// caller stands in quotes and has only letters and digits.
func matchExpression(parts []part) string {
	var phrases []string
	for _, p := range parts {
		list := make([]string, len(p))
		for i, term := range p {
			list[i] = term.Word
		}
		phrases = append(phrases, `{head_words text_words} : "`+strings.Join(list, " ")+`"`)
		if len(p) == 1 {
			phrases = append(phrases, `{head_stems text_stems} : "`+p[0].Stem+`"`)
		}
	}
	// Two words can have the same stem. It counts once.
	slices.Sort(phrases)
	return strings.Join(slices.Compact(phrases), " OR ")
}
