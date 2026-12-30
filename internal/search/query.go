package search

import (
	"slices"
	"strings"
	"unicode"

	"github.com/mikomiel/knowledge-guard/internal/words"
)

// maxTerms bounds the work for one query.
const maxTerms = 64

// part is what the word search looks for as one thing: one word in all its
// forms, or the exact words of a code such as KF-PUMP-12 in their order.
// Without that order, ADR-0031 would find every document with an ADR.
type part []words.Term

// queryParts returns the different parts of the query in their order.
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
	for _, field := range strings.Fields(query) {
		terms := words.Terms(field)
		if strings.ContainsFunc(field, unicode.IsDigit) {
			// The start of a code is another code, so it counts only as a whole.
			if len(terms) <= left {
				add(terms)
			}
			continue
		}
		for i := range terms[:min(len(terms), left)] {
			add(terms[i : i+1])
		}
	}
	return parts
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
