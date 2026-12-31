package search

import (
	"maps"
	"slices"
	"strings"

	"github.com/mikomiel/knowledge-guard/internal/words"
)

// The function words of English and Polish, folded as words.Terms folds them.
const (
	english = "a an and are as at be been but by can could did do does for from had has have how i if " +
		"in into is it its me my not of on or our she should so such than that the their them then there " +
		"these they this to was we were what when where which who why will with would you your"
	polish = "a aby ale albo bez bo byc byl byla bylo by co czego czy dla do gdy gdzie go i ich ile im " +
		"ja jak jaka jaki jakie jako je jego jej jest jestem juz kiedy kto ktora ktore ktorego ktorej " +
		"ktory ma mam mi mnie na nad nie niz o od on ona oni oraz po pod przed przez przy sie sa ta tak " +
		"tam te tego tej ten to tu tym u w we z za ze zeby"
)

// functionWords returns the words that the search leaves out. In a mixed index
// the function words of the smaller language are rare and weigh too much. Three
// different ones make a sentence: one alone can be a name, such as "jest". Only
// the language with more of them counts, so "how do I use jest" keeps the name.
func functionWords(query string) map[string]bool {
	en, pl := found(query, english), found(query, polish)
	if max(len(en), len(pl)) < 3 {
		return nil
	}
	if len(en) == len(pl) {
		// The language is not clear. A word of both is no name.
		maps.DeleteFunc(en, func(word string, _ bool) bool { return !pl[word] })
		return en
	}
	if len(en) < len(pl) {
		return pl
	}
	return en
}

func found(query, list string) map[string]bool {
	known := strings.Fields(list)
	out := map[string]bool{}
	for _, field := range strings.Fields(query) {
		if terms := words.Terms(field); len(terms) == 1 && slices.Contains(known, terms[0].Word) {
			out[terms[0].Word] = true
		}
	}
	return out
}
