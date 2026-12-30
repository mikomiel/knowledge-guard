package words

import (
	"strings"
)

const (
	// maxParts bounds the work for a long query. Candidates does not look for
	// an identifier behind this many parts.
	maxParts = 64
	// maxRun is the number of words that an alias inside a question can have.
	maxRun = 4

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
// of Identifier: the whole query, and each run of one to four words without the
// punctuation around it.
func Candidates(query string) []string {
	whole := Identifier(query)
	if whole == "" {
		return nil
	}
	found := []string{whole}
	seen := map[string]bool{"": true, whole: true}
	add := func(s string) {
		s = strings.TrimSpace(strings.TrimRight(strings.TrimLeft(s, opening), closing))
		if !seen[s] {
			seen[s] = true
			found = append(found, s)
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
