package config

import (
	"errors"
	"slices"
	"strings"

	"golang.org/x/text/unicode/norm"
)

// Selects reports whether the patterns of the source keep the file. The path is
// relative to the source and has slashes. An accented letter matches in both of
// its Unicode forms, because nobody sees which one a file name has.
func (s Source) Selects(file string) bool { return selects(s.Include, s.Exclude, file) }

func selects(include, exclude []string, file string) bool {
	split := func(path string) []string { return strings.Split(norm.NFC.String(path), "/") }
	parts := split(file)
	matches := func(pattern string) bool { return match(split(pattern), parts) }
	return (len(include) == 0 || slices.ContainsFunc(include, matches)) && !slices.ContainsFunc(exclude, matches)
}

// checkPattern refuses also what could match nothing without a sign, because an
// exclude pattern like that would let the files in.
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
		}
		if _, err := parsePart(part); err != nil {
			return err
		}
	}
	return nil
}

// match reports whether the parts of a pattern match the parts of a path.
func match(pattern, parts []string) bool {
	return matchList(pattern, parts, func(p string) bool { return p == "**" }, func(p, part string) bool {
		// path.Match can divide a character that has more than one byte.
		units, err := parsePart(p)
		return err == nil && matchList(units, []rune(part), func(u unit) bool { return u.star }, unit.matches)
	})
}

// matchList goes back only to the last star, so that many of them cost no
// exponential time. That is enough, because everything else in a pattern takes
// exactly one item.
func matchList[P, I any](pattern []P, items []I, star func(P) bool, one func(P, I) bool) bool {
	p, n := 0, 0
	last, taken := -1, 0 // the last star and the number of items before its end
	for n < len(items) {
		switch {
		case p < len(pattern) && star(pattern[p]):
			last, taken = p, n
			p++
		case p < len(pattern) && one(pattern[p], items[n]):
			p++
			n++
		case last >= 0:
			taken++
			p, n = last+1, taken
		default:
			return false
		}
	}
	for p < len(pattern) && star(pattern[p]) {
		p++
	}
	return p == len(pattern)
}

// unit is a star, or what matches one character: one in the ranges, or with not
// one outside of them.
type unit struct {
	star, not bool
	ranges    [][2]rune
}

func (u unit) matches(r rune) bool {
	return u.not != slices.ContainsFunc(u.ranges, func(c [2]rune) bool { return c[0] <= r && r <= c[1] })
}

func parsePart(part string) ([]unit, error) {
	var units []unit
	for rest := []rune(part); len(rest) > 0; {
		first := rest[0]
		rest = rest[1:]
		switch first {
		case '*':
			units = append(units, unit{star: true})
		case '?':
			units = append(units, unit{not: true})
		case '[':
			end := slices.Index(rest, ']')
			if end < 0 {
				return nil, errors.New("a class has no ] at its end")
			}
			class, err := parseClass(rest[:end])
			if err != nil {
				return nil, err
			}
			units = append(units, class)
			rest = rest[end+1:]
		default:
			units = append(units, unit{ranges: [][2]rune{{first, first}}})
		}
	}
	return units, nil
}

func parseClass(text []rune) (unit, error) {
	var class unit
	if len(text) > 0 && text[0] == '!' {
		return unit{}, errors.New("write [^a] and not [!a]")
	}
	if len(text) > 0 && text[0] == '^' {
		class.not, text = true, text[1:]
	}
	if len(text) == 0 {
		return unit{}, errors.New("a class is empty")
	}
	for len(text) > 0 {
		low, high := text[0], text[0]
		text = text[1:]
		if len(text) > 0 && text[0] == '-' {
			if len(text) == 1 {
				return unit{}, errors.New("a range such as [a-] has no end")
			}
			high, text = text[1], text[2:]
		}
		if low == '-' || high == '-' {
			return unit{}, errors.New("a class cannot have a - at the start or end of a range")
		}
		if low > high {
			return unit{}, errors.New("a range such as [z-a] is empty. Write the lower character first")
		}
		class.ranges = append(class.ranges, [2]rune{low, high})
	}
	return class, nil
}
