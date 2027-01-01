# How search compares words

This page describes how search compares the words of a question with the words of a document.

The rules are the same for Polish and English. There is no language setting, and one document can mix both languages.

## What is found

- **Upper and lower case** are the same.
- **Diacritics are optional**, in the question and in the document. `lodz` finds `Łódź`, and `łódź` finds `Lodz`.
- **Other forms of a word** are found when they differ only in a common ending:
  - Polish nouns and adjectives: `przystań` finds `przystaniach`, `rower` finds `rowerze`, `północny` finds `północnej`, `system` finds `systemy`.
  - Polish verbs: `sprawdzić` finds `sprawdza` and `sprawdził`.
  - English words: `ferry` finds `ferries`, `stop` finds `stopped` and `stopping`, `setting` finds `settings`, `tomato` finds `tomatoes`.
- **Codes** are split at punctuation: `KF-PUMP-12` gives `kf`, `pump` and `12`. A word with a digit, such as `e4012`, has no other forms. Without a digit, as in `read-only` or `lamp_test_mode`, each word counts, and the words together in this order count once more.

The exact word also counts by itself, so a document with the same form as in the question gets more weight than one with another form.

A question can have at most 4096 bytes, and the search uses its first 64 different words. In a large index, a long question can match so many sections that it is slow. Then the search leaves out the most frequent words of the question, such as `the` or `się`, and looks for the rarer ones. This starts when the words and codes of a question are together in more than about 30,000 sections. The number is an estimate: each different word or code counts once, a word in fewer than 500 sections counts as none, and a code counts as its rarest word. The three rarest words or codes always count. This step uses no fixed list of words, and it counts only visible documents.

An identifier of a document (`id` or `aliases` in the front matter) is compared as a whole, with its punctuation and its diacritics. Only upper and lower case and the number of spaces do not matter. In a question, an alias can have up to four words, and it has to be among the first 64 words. A question that is only the alias has no such limit.

## Names of documents

A document is also found by the words of its `id` from the front matter and of its path in the source, without the ending such as `.md`. Every section with text has these words, so they count like words of a heading, and a search does not show them as text. The name of the source does not count. Only the first 256 bytes of the `id` and the path together count. In a question, the ending of a file name is left out of a code with a digit, so `lamp-7-repair.md` also finds `lamp-7-repair`. An index of an older version does not have these words, so a search refuses it until `lorecite index` runs again.

## Function words

The program has one fixed list of function words for English and one for Polish. A question with at least three different function words of one language, such as `how`, `do` and `the`, is a sentence in that language. The search leaves out its function words of this language, because in an index with two languages those of the smaller one are rare and would weigh too much. With fewer, all words stay, so `jest config` and `go modules` keep both words. A question that fits both languages follows the one with more function words. When both have the same number, only words of both are left out, such as `do` and `i`. A word of two or more letters in capitals, such as `IT` or `WHO`, stays, and so do all words when nothing else is left.

## Known limits

- Forms where the word itself changes are not connected: `błąd` and `błędy`, `wiatr` and `wietrze`, `uczeń` and `ucznia`, `run` and `ran`.
- A few regular forms are missed too, for example `menu` and `menus`, or `agree` and `agreed`.
- At least three letters of a word stay, so `use` does not find `used`.
- Some different words look the same after the ending is cut, for example `wind` and `window`, `canoe` and `can`, or `lina` and `linia`. Such a document can appear lower in the results.
- Words without diacritics can also be different words: `sąd` (court) and `sad` (orchard).
- There are no synonyms and no correction of typing errors.
- Letters of other scripts are kept, but their words have no other forms. Vowel signs that are separate marks, for example in Hindi or Thai, are ignored. Text without spaces, for example in Chinese or Japanese, counts as one long word.
