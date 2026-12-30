package config

import (
	"errors"
	"path"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Selects reports whether the patterns of the source keep the file. The path is
// relative to the source and has slashes. An accented letter matches in both of
// its Unicode forms, because nobody sees which one a file name has.
func (s Source) Selects(file string) bool {
	split := func(path string) []string { return strings.Split(norm.NFC.String(path), "/") }
	parts := split(file)
	matches := func(pattern string) bool { return match(split(pattern), parts) }
	return (len(s.Include) == 0 || slices.ContainsFunc(s.Include, matches)) && !slices.ContainsFunc(s.Exclude, matches)
}

// checkPattern refuses also mistakes that path.Match accepts, because an exclude
// pattern with one would let the files in.
func checkPattern(pattern string) error {
	if strings.Contains(pattern, `\`) {
		return errors.New(`write / and not \`)
	}
	for part := range strings.SplitSeq(norm.NFC.String(pattern), "/") {
		switch {
		case part == "":
			return errors.New("the pattern has a slash at its start or end, or two in a row")
		case part == "." || part == "..":
			return errors.New("a part cannot be . or ..")
		case part != "**" && strings.Contains(part, "**"):
			return errors.New("** must be a whole part, as in a/**/b")
		case strings.Contains(part, "[!"):
			return errors.New("write [^a] and not [!a]")
		}
		if _, err := path.Match(part, ""); err != nil {
			return err
		}
		if emptyRange(part) {
			return errors.New("a range such as [z-a] is empty. Write the lower character first")
		}
	}
	return nil
}

// emptyRange expects a part with the right syntax.
func emptyRange(part string) bool {
	for rest, found := part, true; found; {
		var class string
		_, rest, found = strings.Cut(rest, "[")
		class, rest, _ = strings.Cut(rest, "]")
		list := []rune(strings.TrimPrefix(class, "^"))
		for i := 0; i+2 < len(list); i++ {
			if list[i+1] != '-' {
				continue
			}
			if list[i] > list[i+2] {
				return true
			}
			i += 2
		}
	}
	return false
}

// match goes back only to the last **, so that many of them cost no exponential
// time. That is enough, because each other part takes exactly one part.
func match(pattern, parts []string) bool {
	p, n := 0, 0
	stars, taken := -1, 0 // the last ** and the number of parts before its end
	for n < len(parts) {
		switch {
		case p < len(pattern) && pattern[p] == "**":
			stars, taken = p, n
			p++
		case p < len(pattern) && matchPart(pattern[p], parts[n]):
			p++
			n++
		case stars >= 0:
			taken++
			p, n = stars+1, taken
		default:
			return false
		}
	}
	for p < len(pattern) && pattern[p] == "**" {
		p++
	}
	return p == len(pattern)
}

func matchPart(pattern, part string) bool {
	ok, err := path.Match(pattern, part)
	return ok && err == nil // checkPattern has refused every bad pattern.
}
