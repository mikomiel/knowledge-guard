# Visibility

**Status:** the program does not read documents yet. This page describes the policy engine in `internal/policy`. Search, reading and the MCP server will use it. There is no configuration file yet, so this page names no configuration keys.

One policy decides which documents a reader can see. It fails closed: a document is hidden when the policy does not know a value or cannot read the metadata.

## What is hidden by default

Without any configuration, these documents are hidden:

- a document with an audience
- a document with a status, a sensitivity or a source class
- a document whose front matter cannot be read

A document without any of these fields is visible.

## Rules

A document is visible only if it passes every rule.

| Field | The document passes when |
|---|---|
| Front matter | it can be read, or the document has none |
| `audience` | the document has none, or **every** audience of the document is allowed |
| `status`, `sensitivity`, `source_class` | the value is in the list of allowed values, or the value is missing and not required |

- A document for two groups stays hidden when only one of the groups is allowed.
- Each of the three filters can require a value. Then a document without the value is hidden.
- The comparison is exact. `Accepted` is not `accepted`.
- The program knows no values of its own. All allowed values come from the configuration. An empty or repeated value in a list is an error.

The policy decides when a document enters the index and again when text is shown. So a stricter configuration works at once, also with an old index. A document that was kept out of the index appears only after the index is built again.

## Scan

A scanner can check each document when it is indexed. It can pass, flag or block the document. A scanner that fails, or that gives an unknown answer, also blocks the document. Without a scanner, nothing is flagged. The program contains no rules that find secrets.

## Hidden and missing documents

A hidden document and a missing document give the same answer: `document not found`. There is one exception: the MCP tool `index_status` may say that the index is incomplete. It gives no paths, titles, reasons or counts. Only local output for the operator shows paths and reasons.

## Security flags

| Flag | Meaning |
|---|---|
| `scan_flagged` | The scanner flagged the document. The text is shown. |
| `html_sanitized` | The sanitizer changed this text. |

The list is empty when nothing applies.

## HTML sanitizer

The sanitizer changes two things in Markdown text: `script` elements, and attributes whose name starts with `on`, such as `onclick`.

- **In prose** it removes them. A `script` tag that is never closed, or that ends with `/>`, loses only the tag, not the text after it.
- **In code** (code spans, fenced code and indented code) it writes `&lt;` for the `<` of such a tag. Documentation about HTML stays readable.
- **Everywhere else**, for example in a comment or in a `textarea`, it also writes `&lt;`. It does the same for a tag that Markdown does not read as one: a tag with an empty line inside, or with a backslash before the `<`. An empty line inside a `script` tag makes no difference: the element is removed.

All other text stays the same, byte for byte: other HTML, entities, links such as `<https://example.com/a?b=1>` and comparisons such as `a < b`.

### Limits

- The text is for a reader that does not render HTML, such as an AI agent. It is not safe for a web page: `javascript:` URLs, iframes and CSS stay in the text. A program that makes a web page from it needs its own sanitizer for the HTML that it renders.
- The sanitizer reads the text as it is written. It does not find a tag that only a Markdown renderer puts together, for example a tag over two lines of a block quote with a `>` between its parts.
- Finding code in Markdown is an approximation. In a nested list, the sanitizer can take prose as code. Then it escapes a tag and does not remove it. It can also take code as prose. Then it removes the `script` elements and the `on` attributes of an example.
- A `<` directly before a letter can look like a tag when a `>` follows anywhere later in the text. If a word between them starts with `on`, the text changes:
  - Within one paragraph of prose, the word is removed: `x <y and one > z` loses `one`. Write `x < y`.
  - In code, or over an empty line, no word is lost, but the `<` becomes `&lt;`. This can also change a shell command such as `cat <<EOF`.
- A link with a part such as `/onclick=` in its address, for example `<https://example.com/onclick=1>`, gets `&lt;` for its `<`. All other links that start with a scheme such as `https:` stay the same. A mail address with `/on` in it gets `&lt;` too. One that starts with `script/`, such as `<script/team@example.com>`, has the form of a script tag and is removed.
- A `<` without a `>` after it is not a tag and stays. So a program must not join released texts and then treat the result as sanitized.
- The sanitizer does not find instructions to an AI agent that are hidden in a document. Treat the text of a document as data.
