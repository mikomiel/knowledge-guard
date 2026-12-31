package search

import (
	"maps"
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
// different ones make a sentence: one alone can be a name, such as "jest".
func functionWords(query string) map[string]bool {
	out := map[string]bool{}
	for _, list := range []string{english, polish} {
		known := map[string]bool{}
		for _, word := range strings.Fields(list) {
			known[word] = true
		}
		found := map[string]bool{}
		for _, field := range strings.Fields(query) {
			if terms := words.Terms(field); len(terms) == 1 && known[terms[0].Word] {
				found[terms[0].Word] = true
			}
		}
		if len(found) >= 3 {
			maps.Copy(out, found)
		}
	}
	return out
}
