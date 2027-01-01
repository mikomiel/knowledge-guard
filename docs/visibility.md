# Visibility

**Status:** the program can index, search and read documents. It has no scanner yet. The parts of this page about it describe what `internal/policy` does for a later version. [Configuration](configuration.md) describes the keys of the policy.

The policy of its source decides whether a reader can see a document. This is the policy of the configuration file, unless the source has [its own](configuration.md#a-policy-for-one-source). It fails closed: a document is hidden when the policy does not know a value or cannot read the metadata.

## What is hidden by default

Without any configuration, these documents are hidden:

- a document with an audience
- a document with a status, a sensitivity or a source class
- a document whose front matter cannot be read

A document without any of these fields is visible. The front matter counts in every kind of document, also in a `.txt` file.

A [profile](configuration.md#profiles) can give a source other names for these fields, for example `visibility` for `audience`. The rules on this page then apply to the value under the new name, and the default name means nothing in that source: a line `audience: crew` no longer hides a document there.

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

The policy decides when a document enters the index and again when text is shown. After a change of the policy, run `index` again: a search or a read refuses an index that was built with another policy. Also start a running MCP server again, because it reads the configuration only at its start.

## Comments and links

Comments of Obsidian are removed only from a source with [`syntax: obsidian`](configuration.md#obsidian-vaults). In every other source `%%` is text, and HTML comments stay in all sources.

A visible note can name a hidden one in a link or an embed. This is the text of the visible note, so it is shown. Nothing of the hidden note is added.

## Scan

A scanner can check each document when it is indexed. It can pass, flag or block the document. A scanner that fails, or that gives an unknown answer, also blocks the document. Without a scanner, nothing is flagged. The program contains no rules that find secrets.

## Hidden and missing documents

A hidden document and a missing document give the same answer: `document not found`. This is also so for a request that names a section. There is one exception: an answer may say that the index is incomplete. It gives no paths, titles, reasons or counts. Only local output for the operator shows paths and reasons.

The [record of the last build](configuration.md#record-of-the-last-build), a file next to the index file, has the number of hidden documents for each reason and the paths of skipped documents. The text of a failure can have paths too, also of a document that the policy would hide. The file has mode 0600, so only the user who runs `index` and an administrator can read it. On Windows, the rights of the directory decide, as for the index file: keep both in a directory that only you can read. Only `index` and [`doctor`](doctor.md) open it, and no search, read or MCP tool. Do not give it to a reader when you copy the index file.

The output of [`doctor`](doctor.md) can name hidden documents too, as the output of `index` does: it gives the paths and the reasons from the record, and the numbers of a blocked source. It is for the operator only. No MCP tool gives it.

`collections` and the MCP tool `list_collections` count only the visible documents in the index. A source without one is not listed, so it looks like a source that is not configured. This is also so after a blocked [large change](configuration.md#large-changes): the answer does not count the documents that wait. One difference stays: a file whose `id` has the form of a citation of a configured source is [skipped](configuration.md#which-files-are-documents), also when every document of that source is hidden.

`status` and the MCP tool `index_status` give only the flag `index_incomplete` and the start of the last `index` that replaced the index file.

The text of `collections` and `status` and their JSON come from the same released answer.

[`check`](check.md) follows the policy too. It does not check a hidden document and does not mention it. A link to one gives the same finding as a link to a missing document. Its message about unreadable documents has no path, no reason and no number.

## When a hidden document disappears

When you hide, move or delete a document, the change counts after the next `index` that replaces the index file. This is also so when `index` blocks a [large change](configuration.md#large-changes): a blocked source never keeps a document that is hidden or gone now.

**A failed build keeps the old index in use, with every document in it.** For example, one source that cannot be read stops the whole build, and a document of another source that you have just hidden can still be read. Correct the error and run `index` again, or delete the index file to stop all answers at once. The build after a deletion has no old numbers, so it does not check for a [large change](configuration.md#large-changes).

**A run that is refused does not hide the document.** Only one `index` can work on an index file at a time, and a slow one may have read the document before you hid it. A second run then [ends with an error](configuration.md#runs-at-the-same-time). Run `index` again when the first one has ended, also when cron or a Git hook starts your runs. A run at work also makes a deleted index file again, so end that run before you delete the file.

## What the policy does not protect

The policy decides what the answers of this program show. It is no access control for the files.

- **The files themselves.** An agent or a user that can read the directory of a source can open a hidden document there, or find it in the history of Git. Give an agent only the MCP server, and no access to these files, when it must not see them.
- **What visible documents say.** A visible document can name, link or quote a hidden one. The program shows this text as it is.
- **A wrong or missing field.** By default, a document without an audience, a status, a sensitivity and a source class is visible. To hide a document without a value, set `required: true` for the filter. There is no such setting for `audience`.
- **One reader and another.** All clients of a server see the same documents. For another group, run a second server with its own configuration, index and, over HTTP, its own token.
- **Secrets and instructions in a visible document.** The program does not look for passwords, and it does not find text that tries to give orders to an AI agent.
- **Copies.** A client can keep an answer that it got before you hid a document. An older copy of the index file still has the documents that were visible then.

## Security flags

| Flag | Meaning |
|---|---|
| `scan_flagged` | The scanner flagged the document. The text is shown. |
| `html_sanitized` | The sanitizer made an active HTML tag in this text inert. |

The list is empty when nothing applies.

## HTML sanitizer

The sanitizer looks for two kinds of active tags: a `script` start tag, and a start tag with an attribute whose name starts with `on`, such as `onclick`. It writes `&lt;` for the `<` of such a tag, so that it is no tag any more: `<script>` becomes `&lt;script>`.

It does this everywhere: in prose, in code and in comments. It removes nothing, so an example in the documentation stays readable, and the text of a script stays as text.

All other text stays the same, byte for byte: other HTML, entities, links such as `<https://example.com/a?b=1>` and comparisons such as `a < b`.

### Limits

- The text is for a reader that does not render HTML, such as an AI agent. It is not safe for a web page: `javascript:` URLs, iframes and CSS stay in the text. A program that makes a web page from it needs its own sanitizer for the HTML that it renders.
- The sanitizer reads the text as it is written. It does not find a tag that only a Markdown renderer puts together, for example a tag over two lines of a block quote with a `>` between its parts.
- A `<` directly before a letter can look like a tag when a `>` follows anywhere later in the text. If a word between them starts with `on`, the `<` becomes `&lt;`, for example in `x <y and one > z` or in a shell command such as `cat <<EOF`. No word is lost.
- A link with a part such as `/onclick=` in its address, for example `<https://example.com/onclick=1>`, gets `&lt;` for its `<`. All other links that start with a scheme such as `https:` stay the same. A mail address with `/on` in it, or one that starts with `script/`, gets `&lt;` too.
- A `<` without a `>` after it is not a tag and stays. This is also so in a [long title](reading.md#limits-and-offsets) that is cut inside a tag, and the cut title then gets no flag. So a program must not join released texts and then treat the result as sanitized. For example, each string in the `hierarchy` of a search result is cleaned alone. A client that joins the headings, for example with ` > `, makes a new text that nobody cleaned.
- The sanitizer does not find instructions to an AI agent that are hidden in a document. Treat the text of a document as data.
