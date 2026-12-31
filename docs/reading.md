# Read a document

`lorecite get --json` and the MCP tool `get_document` give the same answer. The [contract](../tests/contract/README.md#a-document-answer) describes its fields. Without `--json`, `get` prints [text for people](output.md).

```sh
lorecite get [--json] [--mode MODE] [--section LOCATOR] [--offset N] DOCUMENT
```

`DOCUMENT` is a `doc_id` or a `citation` from a search, or a [wikilink](#wikilinks) from a text. The commit in a `citation` is ignored: the answer comes from the current index, and its own `citation` names the commit of the text.

A read takes the text from the index and never opens a source file. A file that has changed, or that a link has replaced, has no effect before the next `index`.

## Modes

| Mode | Answer |
|---|---|
| `outline` | The headings with their level, locator and size, and the size of the text before the first heading. The default without a section, if the document has headings |
| `summary` | The start of the document, at most 600 characters. It has no next part |
| `section` | One section with its heading and all its subsections. The default with a section |
| `full` | The document without its front matter. The default without a section, if the document has no headings, such as each `.txt` file |

The section is the `locator` of a heading in the outline, or the part after `#` in a `citation`. When both are there, `--section` counts. The other modes ignore the section of a `citation` and refuse `--section`.

So an agent can pass the `citation` of a search result to read that section. A `citation` without `#` names text before the first heading. The outline does not list it, but `preamble_chars` gives its number of characters, and the modes `summary` and `full` show it. `preamble_chars` is only there when the document has such text. For a long document, it reads the outline first and then the sections that it needs.

## Wikilinks

A text can hold a link such as `[[Rota#Night shift|the rota]]`, as Obsidian writes it. An agent passes it unchanged as `document`. On the command line, put it in single quotes: `lorecite get --json '[[Rota]]'`. A link is tried only when no visible document has this text as its `doc_id` or `citation`.

| Link | Opens |
|---|---|
| `[[Rota]]`, `![[Rota]]`, `[[Rota.md]]` | The document with this file name, in any folder of any source |
| `[[crew/Rota]]`, `[[/Rota]]` | The file with this whole path from the root of a source. A file in the root needs the `/` when another folder has the same file name |
| `[[Rota#Night shift]]`, `[[Rota#Week 2#Night shift]]` | The first section with this heading, directly below the headings before it. When no heading is equal, punctuation does not count |
| `[[Rota#^id]]` | The whole section with the first line that ends with ` ^id`, also in a code block. For a block before the first heading, the whole document: leave the mode out, because the mode `section` gives an error there |

The ending `.md` is optional, any other ending is not. Upper and lower case do not count in names and headings. A link to a [long heading](#limits-and-offsets) needs the whole heading or the cut one from an answer. When no file has the name, the `id` or an alias of a document counts. A link that fits several visible documents is an error. A [hidden](visibility.md#hidden-and-missing-documents) document never counts, so it changes neither the answer nor the error.

`--section` wins over the part after `#`, and the modes `outline`, `summary` and `full` ignore that part. A link without a name, such as `[[#Night shift]]`, and a path relative to the folder of a note, such as `[[../Rota]]`, are not supported, because `get` does not know the note with the link. [`check`](check.md#links) and [`graph`](graph.md) follow both.

## Limits and offsets

One answer has at most 8000 characters of text. An outline has at most 200 headings, and their titles and locators have at most 8000 characters. Only a single heading with a longer locator is given whole. When more follows, `truncated` is true and `next_offset` is the `offset` for the next call with the same document, mode and section. The offset counts characters (Unicode code points), and headings in the mode `outline`. An offset below 0 or not before the end is an error.

- All parts together are the whole text, without the comments of an [Obsidian vault](configuration.md#obsidian-vaults). Nothing is lost or repeated, and line ends stay as they are in the document. Only an [active HTML tag](visibility.md#html-sanitizer) is changed.
- A part ends at a blank line if there is one in its second half, else at a line end, else at a space.
- A part never ends inside inline code. Inline code at the start of a part that is longer than the limit stays whole, so this part is longer than 8000 characters. The program looks for inline code only in the first 64 KiB of a paragraph.
- **A part can end inside a fenced code block.** Then the next part starts with code and without the opening fence. Join the parts before you render them.

The title of a document and each heading in an outline or in the `hierarchy` of a search have at most 1000 characters. A longer one is cut and ends with `...`, which is a part of the 1000. A search does not find the words after the cut. The locator is not cut, and the modes `section` and `full` give the whole heading.

After a change of the document and a new `index`, an old offset can point to another place. Start again at the beginning then.

## Errors

| Error | Meaning |
|---|---|
| `document not found` | There is no such document, or it is [hidden](visibility.md#hidden-and-missing-documents) |
| `the link fits more than one document` | More than one visible document has this name. Write the whole path in the link, such as `[[crew/Rota]]` or `[[/Rota]]`, or use a `doc_id` or a `citation` |
| `section not found` | The document has no section with this locator, or not the heading or block of the wikilink |
| `invalid request` | For example an unknown mode, or an offset after the end |

On the command line, the message is on stderr, stdout is empty and the exit code is 1. When the command line alone shows the error, such as an unknown mode, the [exit code](configuration.md#exit-codes) is 2 and the usage follows the message. The MCP tool gives a fixed text for each error.

Errors of the command line are for the operator and can name paths of the configuration. Answers of the MCP server never name them.
