package words

import "strings"

// A stem keeps at least minStem letters and one vowel. With 4 letters, short
// nouns such as "foka, foki" and "lina, liny" would not match.
const minStem = 3

// The endings are folded, and a longer ending comes before its own tail.
// A form with "i" before the ending ("przystaniach", "szybkiego")
// needs no entry, because cutEnding also drops that "i".
var (
	// Cases of Polish nouns and adjectives. The single vowels also cover the
	// silent "e" and the "y" of English words, and "oe" the plural "tomatoes".
	nounEndings = []string{
		"owi", "ami", "ymi", "ego", "emu", "ach", "ich", "ych",
		"om", "em", "ym", "ow", "ej", "oe", "a", "e", "o", "u", "y",
	}
	// These also end the base of many words. Cutting them once more gives
	// "system, systemy", "rozmowa, rozmowie" and "window, windows" one stem.
	baseEndings = []string{"ach", "om", "em", "im", "ow"}
	// What is left of a Polish verb after its personal ending.
	verbEndings = []string{
		"owac", "owal", "owan", "uj", "ac", "al", "aj", "am", "ic", "il", "yc", "yl",
	}
)

// stem cuts the ending of a folded word. A word with a digit or with a letter
// outside a-z stays whole. A stem that is not a prefix of word goes to out.
func stem(word string, out *strings.Builder) string {
	for i := range len(word) {
		if word[i] < 'a' || word[i] > 'z' {
			return word
		}
	}
	s := cutNoun(word)
	// What stays has to end like the base form, so every cut is followed by the
	// same steps. "embeddings" needs all three; the limit keeps the work linear.
	for range 3 {
		t := cutEnglish(s)
		if t == s {
			break
		}
		s = cutNoun(t)
	}
	for _, ending := range verbEndings {
		if t, ok := cut(s, ending, minStem+1); ok {
			s = t
			break
		}
	}
	// The last consonant changes before some endings: "samochód, samochodzie",
	// "rower, rowerze", "bilet, bilecie".
	if len(s) > minStem {
		switch s[len(s)-2:] {
		case "dz", "rz":
			return s[:len(s)-1]
		}
		if s[len(s)-1] == 'c' {
			from := out.Len()
			out.WriteString(s[:len(s)-1])
			out.WriteByte('t')
			return out.String()[from:]
		}
	}
	return s
}

func cutNoun(s string) string {
	return cutEnding(cutEnding(s, nounEndings), baseEndings)
}

func cutEnding(s string, endings []string) string {
	for _, ending := range endings {
		if t, ok := cut(s, ending, minStem); ok {
			s = t
			break
		}
	}
	if len(s) > minStem && s[len(s)-1] == 'i' {
		s = s[:len(s)-1]
	}
	return s
}

// cutEnglish cuts the plural "s", "ing" or "ed". It keeps the "s" of words such
// as "glass", "status" and "analysis".
func cutEnglish(s string) string {
	if n := len(s) - 1; n >= minStem && s[n] == 's' {
		if strings.IndexByte("siu", s[n-1]) < 0 {
			return s[:n]
		}
		return s
	}
	t, ok := cut(s, "ing", minStem)
	if !ok {
		t, ok = cut(s, "ed", minStem)
	}
	// "stopped" like "stop", but "called" like "call" and "adding" like "add".
	if n := len(t) - 1; ok && n >= minStem && t[n] == t[n-1] && strings.IndexByte("bdgmnprt", t[n]) >= 0 {
		return t[:n]
	}
	return t
}

// cut removes ending when at least keep letters and a vowel stay.
func cut(s, ending string, keep int) (string, bool) {
	t, ok := strings.CutSuffix(s, ending)
	if !ok || len(t) < keep || !strings.ContainsAny(t, "aeiouy") {
		return s, false
	}
	return t, true
}
