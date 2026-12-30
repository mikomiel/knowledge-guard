package words

import (
	"strings"
	"unicode/utf8"
)

const (
	// maxParts bounds the work for a long query. Candidates does not look for
	// an identifier behind this many parts.
	maxParts = 64
	// maxRun is the number of words that an alias inside a question can have.
	maxRun = 4
	// maxTrim is the number of characters that can be cut one by one at each end.
	maxTrim = 3

	opening = "\"'`([{<„“”‚‘’«»"
	closing = "\"'`)]}>„“”‚‘’«»,.;:?!…"
)

// Identifier returns the normal form in which two identifiers are compared:
// lower case, composed letters, and single spaces only between words. It keeps
// punctuation and diacritics.
func Identifier(s string) string {
	return strings.Join(strings.Fields(lower(s)), " ")
}

// Candidates returns the parts of query that can be an identifier, in the form
// of Identifier: the whole query, and each run of one to four words. A run comes
// with, without and with a part of the punctuation around it, because the
// punctuation can belong to the identifier: "is it printf()?".
func Candidates(query string) []string {
	whole := Identifier(query)
	if whole == "" {
		return nil
	}
	found := []string{whole}
	seen := map[string]bool{"": true, whole: true}
	keep := func(s string) {
		if s = strings.TrimSpace(s); !seen[s] {
			seen[s] = true
			found = append(found, s)
		}
	}
	add := func(run string) {
		starts := cuts(run, strings.TrimLeft(run, opening), func(s string) string {
			_, size := utf8.DecodeRuneInString(s)
			return s[size:]
		})
		for _, s := range starts {
			ends := cuts(s, strings.TrimRight(s, closing), func(s string) string {
				_, size := utf8.DecodeLastRuneInString(s)
				return s[:len(s)-size]
			})
			for _, s := range ends {
				keep(s)
			}
		}
	}
	add(whole)
	parts := strings.SplitN(whole, " ", maxParts+1)
	parts = parts[:min(len(parts), maxParts)]
	for i := range parts {
		for n := 1; n <= maxRun && i+n <= len(parts); n++ {
			add(strings.Join(parts[i:i+n], " "))
		}
	}
	return found
}

// cuts returns short, then s and what cut leaves of it, step by step.
func cuts(s, short string, cut func(string) string) []string {
	list := []string{short}
	for n := 0; n <= maxTrim && len(s) > len(short); n++ {
		list = append(list, s)
		s = cut(s)
	}
	return list
}
