// Package words turns text and queries into the terms that the search index
// stores and looks up. It handles Polish and English without a language switch.
package words

import (
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// Version names the result of Terms and Identifier. An index that holds another
// version has to be built again. Raise the first number with every change of a
// rule; the other parts follow the Unicode tables of the build.
const Version = "2/" + unicode.Version + "/" + norm.Version

// Term is one word of a text.
type Term struct {
	// Word is the whole word in lower case and without diacritics.
	Word string
	// Stem is Word without its ending, or Word when there is nothing to cut.
	Stem string
	// Start and End are byte offsets of the original word in the text.
	Start, End int
}

// Terms returns the words of text in their order. Word and Stem hold only
// letters and digits that the FTS5 tokenizer unicode61 keeps as one token.
func Terms(text string) []Term {
	// All terms share the memory of one builder.
	var out strings.Builder
	out.Grow(len(text))
	terms := make([]Term, 0, len(text)/6+1)
	for i := 0; i < len(text); {
		r, size := utf8.DecodeRuneInString(text[i:])
		if simpleFold(r) == 0 && !isWordRune(r) {
			i += size
			continue
		}
		start, simple := i, true
		for i < len(text) {
			r, size = utf8.DecodeRuneInString(text[i:])
			if simpleFold(r) == 0 {
				if !isWordRune(r) && !isMark(r) {
					break
				}
				simple = false
			}
			i += size
		}
		from := out.Len()
		if simple {
			for _, r := range text[start:i] {
				out.WriteByte(simpleFold(r))
			}
		} else {
			out.WriteString(fold(text[start:i]))
		}
		word := out.String()[from:]
		terms = append(terms, Term{Word: word, Stem: stem(word, &out), Start: start, End: i})
	}
	return terms
}

// simpleFold folds the letters of nearly all Polish and English text without
// the Unicode tables. It returns 0 for every other rune.
func simpleFold(r rune) byte {
	switch {
	case 'a' <= r && r <= 'z', '0' <= r && r <= '9':
		return byte(r)
	case 'A' <= r && r <= 'Z':
		return byte(r - 'A' + 'a')
	case r < utf8.RuneSelf:
		return 0
	}
	switch r {
	case 'ą', 'Ą':
		return 'a'
	case 'ć', 'Ć':
		return 'c'
	case 'ę', 'Ę':
		return 'e'
	case 'ł', 'Ł':
		return 'l'
	case 'ń', 'Ń':
		return 'n'
	case 'ó', 'Ó':
		return 'o'
	case 'ś', 'Ś':
		return 's'
	case 'ź', 'Ź', 'ż', 'Ż':
		return 'z'
	}
	return 0
}

func isWordRune(r rune) bool {
	return (unicode.IsLetter(r) || unicode.IsDigit(r)) && !isMark(r)
}

// isMark reports a rune that belongs to the letter before it and that Word does
// not hold. These are the combining marks, and the letters that unicode61 takes
// for marks because its Unicode tables are older: New Tai Lue vowel signs and
// two Vedic signs.
func isMark(r rune) bool {
	return unicode.IsMark(r) || 0x19b0 <= r && r <= 0x19c0 || r == 0x19c8 || r == 0x19c9 ||
		r == 0x1cf2 || r == 0x1cf3
}

func fold(word string) string {
	word = Lower(word)
	folded := make([]byte, 0, len(word))
	var parts [utf8.UTFMax * 4]byte
	for _, r := range word {
		switch {
		case isMark(r):
			continue
		case r == 'ł':
			r = 'l'
		case r >= utf8.RuneSelf && unicode.Is(unicode.Latin, r):
			r, _ = utf8.DecodeRune(norm.NFD.AppendString(parts[:0], string(r)))
		}
		folded = utf8.AppendRune(folded, r)
	}
	// Without the marks, Korean letters can stand together and compose.
	return string(norm.NFC.Bytes(folded))
}

// Lower returns the text in lower case with composed letters. It normalises again
// at the end because some letters, such as "ΐ", have a composed form only in
// lower case.
func Lower(s string) string {
	return norm.NFC.String(strings.ToLower(norm.NFC.String(s)))
}
