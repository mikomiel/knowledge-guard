# Link graph

`graph` prints which documents link to which, with numbers that two runs can compare:

```sh
lorecite --config lorecite.yaml graph --json
```

It reads the sources and needs no index. A source with `git: true` is read from the last commit. The command says on the standard error output when such a source has changes that are not committed.

```json
{"incomplete":false,
 "metrics":{"documents":3,"links":{"resolved":3,"broken":1,"unchecked":0},"without_outgoing":2,"without_incoming":1},
 "documents":[
  {"source":"docs:faq.md","doc_id":"docs/faq.md","links_to":[],"linked_from":["docs:guide.md"],"broken":0},
  {"source":"docs:guide.md","doc_id":"docs/guide.md","links_to":["docs:faq.md","docs:setup.md"],"linked_from":[],"broken":1},
  {"source":"docs:setup.md","doc_id":"docs/setup.md","links_to":[],"linked_from":["docs:guide.md"],"broken":0}]}
```

Without `--json`, the command prints the numbers of `metrics` as [text for people](output.md), and not the documents. The last line is `graph: incomplete` when the graph is [incomplete](#an-incomplete-graph). The exit codes are those of [`search`](configuration.md#exit-codes), also for an incomplete graph.

## Keys

| Key | Meaning |
|---|---|
| `incomplete` | True when [a document could not be read](#an-incomplete-graph). |
| `metrics.documents` | The number of documents. |
| `metrics.links.resolved` | Links that lead to a document, to another file or to a directory. |
| `metrics.links.broken` | Links whose target is missing, that fit more than one document, or whose anchor the document does not have. |
| `metrics.links.unchecked` | Links that lead outside of the sources, or through a symbolic link or a submodule. |
| `metrics.without_outgoing` | Documents with an empty `links_to`. |
| `metrics.without_incoming` | Documents with an empty `linked_from`. |
| `documents` | All documents, sorted by `source`. |
| `documents[].source` | The citation of the document, without a commit. [`get`](reading.md) accepts it. |
| `documents[].doc_id` | The id of the document. |
| `documents[].links_to` | The documents that this one links to, sorted, each once and never itself. |
| `documents[].linked_from` | The documents that link to this one, in the same form. |
| `documents[].broken` | The number of broken links in this document. |
| `documents[].incomplete` | `true` in every document of an incomplete graph. Else the key is absent. |

The numbers under `metrics.links` count links and not pairs of documents: two links to one document are two links and one entry in `links_to`. A link with a wrong anchor is broken, but it stays in both lists, because the document exists. A link that fits more than one document is in no list. A link to the own document, another file or a directory adds nothing to the lists. A document that [`include` or `exclude`](configuration.md#which-files-are-documents) leaves out counts as missing. A Markdown or HTML link or image is not counted when its target has a scheme, such as `https:` or `mailto:`, starts with `//` or is a template placeholder, such as `{{page}}`. A wikilink that fits no document is not counted when its name is a web address or when it has a placeholder.

The settings `check.rules` and `check.ignore_links` of a source are for [`check`](check.md) and do **not** change the graph. Else two runs could not be compared.

## An incomplete graph

The graph is incomplete when a document could not be read, or when its text is so large that not all of it was read. [`index`](configuration.md#which-files-are-documents) names the documents that it cannot read. Then `linked_from` can miss a document, and a broken link can lead to the one that could not be read. So "this document has no dependents" is not proven.

## Hidden documents

A [hidden document](visibility.md#hidden-and-missing-documents) is not in the list, in no `links_to` or `linked_from` and in no number of documents. A link to it is broken, the same as a link to a missing document. A hidden document that links to a visible one is not counted. So "no dependents" means "no visible dependents".

## Compare two runs

A citation has no commit, so the output of two commits differs only where the documents or their links differ. To compare the numbers:

```sh
lorecite graph --json | jq .metrics > after.json
diff before.json after.json
```
