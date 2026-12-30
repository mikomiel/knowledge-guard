# How search compares words

This page describes how search will compare the words of a question with the words of a document. The search command does not exist yet.

The rules are the same for Polish and English. There is no language setting, and one document can mix both languages.

## What is found

- **Upper and lower case** are the same.
- **Diacritics are optional**, in the question and in the document. `lodz` finds `Łódź`, and `łódź` finds `Lodz`.
- **Other forms of a word** are found when they differ only in a common ending:
  - Polish nouns and adjectives: `przystań` finds `przystaniach`, `rower` finds `rowerze`, `północny` finds `północnej`, `system` finds `systemy`.
  - Polish verbs: `sprawdzić` finds `sprawdza` and `sprawdził`.
  - English words: `ferry` finds `ferries`, `stop` finds `stopped` and `stopping`, `setting` finds `settings`.
- **Codes** are split at punctuation: `KF-PUMP-12` gives `kf`, `pump` and `12`. A word with a digit, such as `e4012`, has no other forms.

The exact word also counts by itself, so a document with the same form as in the question gets more weight than one with another form.

An identifier of a document (`id` or `aliases` in the front matter) is compared as a whole, with its punctuation and its diacritics. Only upper and lower case and the number of spaces do not matter. In a question, an alias can have up to four words, and it has to be among the first 64 words. A question that is only the alias has no such limit.

## Known limits

- Forms where the word itself changes are not connected: `błąd` and `błędy`, `wiatr` and `wietrze`, `uczeń` and `ucznia`, `run` and `ran`.
- A few regular forms are missed too, for example `menu` and `menus`, or `agree` and `agreed`.
- At least three letters of a word stay, so `use` does not find `used`.
- Some different words look the same after the ending is cut, for example `wind` and `window`, or `lina` and `linia`. Such a document can appear lower in the results.
- Words without diacritics can also be different words: `sąd` (court) and `sad` (orchard).
- There are no synonyms and no correction of typing errors.
- Letters of other scripts are kept, but their words have no other forms. Vowel signs that are separate marks, for example in Hindi or Thai, are ignored. Text without spaces, for example in Chinese or Japanese, counts as one long word.
