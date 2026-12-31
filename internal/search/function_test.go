package search

import (
	"strings"
	"testing"

	"github.com/mikomiel/knowledge-guard/internal/words"
)

// A word that Terms folds in another way would never be found in the lists.
func TestFunctionWordsAreFolded(t *testing.T) {
	t.Parallel()
	for _, word := range strings.Fields(english + " " + polish) {
		if terms := words.Terms(word); len(terms) != 1 || terms[0].Word != word {
			t.Errorf("%s: terms %v", word, terms)
		}
	}
}
