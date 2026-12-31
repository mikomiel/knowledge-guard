# Contract reference

## Corpus and reference data

The documents describe Kestrel Ferries, a ferry operator that does not exist. All text is invented for this project.

| File | Content |
|---|---|
| `corpus/handbook`, `corpus/vault` | The two sources. A search reads `handbook` as a Git source and `vault` as a plain directory. Every file there is a document, so do not put a README there. |
| `golden/sections.json` | For each readable document its size, SHA-256, `body_start` and its headings in the order of the file. For each unreadable document the reason. |
| `golden/visibility.json` | For each document whether a search shows it with the reference configuration, and if not, the reason. |
| `golden/identifiers.json` | For each identifier the document that a search must put first with the reference configuration. `null` means that only hidden documents hold it. |
| `questions.json` | 40 questions in English and Polish with the expected documents. |
| `baseline/baseline.json` | The result of plain BM25 on the questions: recall@5, MRR and the rank of the first expected document. |

Rules of the data:

- All offsets are byte offsets in the raw file, half-open. A byte order mark and the front matter count. `body_start` is the first byte after the front matter, or after the byte order mark when there is no front matter.
- `start` is the first byte of the line with the heading text. `own_end` is the start of the next heading. `end` is the start of the next heading of the same or a higher level. When there is no such heading, the value is the end of the file.
- Headings follow CommonMark. A heading in a quote or in a list does not count, and neither does a `#` line in a code block.
- The locator of a heading without a letter or a digit, such as an empty heading, is `section`. A repeated locator gets the next free number: `section-2`, `section-3`.
- `hierarchy` holds the title of the section itself as its last entry.
- The source `vault` has `syntax: obsidian` in the reference configuration, so no answer holds a comment. The golden files describe the raw files with their comments.
- The reference configuration allows the status `active`, the sensitivity `public` and the source class `curated`. It allows no audience and requires no value. The program has no allowed values of its own, so a test must set these. A document is visible when it is readable, has no `audience`, and each of its other three values is absent or allowed.
- A document is unreadable when it is not UTF-8 or when its front matter is malformed. The first line with text must also not be like `---` without being that line, for example `----`, `--- # note` or `+++`. Such a line can be a thematic break, but the text below it can also be front matter whose audience would be lost. Use `***` for a thematic break at the start.
- The `doc_id` of an unreadable document is its source and path, because its front matter is not used.
- `.gitattributes` keeps the bytes of the corpus on every platform. Some editors change line endings, the byte order mark or the encoding when they save: check the size of the diff.

### Change it

The golden files are the expectation, so no program in this repository writes them. After a change of a document, correct its entries by hand or with a CommonMark parser that is not part of the product, and read the result. `go test ./tests/contract/...` compares the entries with the files. It does not find a heading that is missing in the golden data, or a `#` line of a code block that is listed there as a heading. Commit a change of `corpus/handbook` before you run it: the search cases read this source from the commit.

After a change of a document, a question or the visibility, measure the baseline again from the repository root:

```sh
go run ./tests/contract/baseline         # write baseline.json
go run ./tests/contract/baseline -check  # exit 1 when it differs
```

A change of any of these files moves the measure that later work is compared with. It needs a review, and the pull request must give the reason. Do not change a question or a document only to get a better number.
