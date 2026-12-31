# Output of the command line

`search`, `get`, `collections`, `status` and [`graph`](graph.md) have two forms. Without `--json`, they print text for people. With `--json`, they print the JSON that the [contract](../tests/contract/README.md) describes. The text can change, so programs use `--json`. [`check`](check.md) and [`doctor`](doctor.md) have both forms too, but other exit codes.

```text
$ lorecite --config examples/lorecite.yaml search "how long do you keep an umbrella"
1. handbook:lost-property.md#umbrellas
   Lost property > Umbrellas
   Umbrellas have their own rack behind the door. The office keeps them for 14 days, not for 90 days like other items.
   confidence: medium

2. handbook:lost-property.md#lost-property
   Lost property
   The office at the north pier keeps everything that passengers leave on a ferry.
   confidence: low

results: 2
next: lorecite --config 'examples/lorecite.yaml' get 'handbook:lost-property.md#umbrellas'
```

## The text

- A text of a document is indented or stands behind a label such as `title:`. A line that starts at column 0 comes from the program, so a document cannot fake a `next:` line. `get` indents the text by two spaces. For the exact text, use `--json`.
- Line ends and tabs stay. CR LF and a lone CR become a line end. Every other control character, every bidirectional control, U+2028, U+2029 and every byte that is not UTF-8 become `�` (U+FFFD). A field on one line has a space for a line end or a tab.
- `confidence` says how many words of the question the section has, with its headings and the title of the document. [Function words](search-words.md#function-words) that the search leaves out do not count. Another word with the same start can count as [another form](search-words.md#known-limits), such as `window` for `wind`. The value is `high` for all words, or when the question holds an identifier of the document, `medium` for at least half, else `low`. It does not say that the section answers the question.
- A title and a heading path are cut after 200 characters and end with `...`.
- The text is for a terminal only, not for a web page. It joins the headings above a section with ` > `, and the [sanitizer](visibility.md#html-sanitizer) did not clean the joined line.

## Next steps

A line that starts with `next:` holds a complete command, with the program as you called it and the configuration in use. In the command after an outline, replace `LOCATOR` with a locator of the outline. The word `CITATION` stands for a citation that no quotes make safe to paste. Then copy the citation yourself and check how your shell reads it. In the same way, `FILE` stands for the path of such a configuration, and `PROGRAM` for such a name of the program. When the citation holds `�`, take it from the answer with `--json`, because a copy of the text names no document.

## Exit codes and errors

Both forms have the same exit codes: 0 for an answer, also with no results, 1 for a failure and 2 for a wrong command line, see [exit codes](configuration.md#exit-codes). A failure prints its message on stderr and nothing on stdout.

The JSON is exact. It leaves some characters, such as U+202E, as they are. So do not print it to a terminal when you do not trust the documents.
