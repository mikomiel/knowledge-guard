# Contract

This directory describes what a client can expect from a search, from a read, from the list of collections and from the status, on the command line and through MCP. It also has the link graph, the report of `check` and the exit codes of `index` and `doctor`, which are only on the command line. The cases are JSON files, so they do not depend on the language of the program. The runner starts a program and checks its answers from the outside.

| Path | Content |
|---|---|
| [schema/search.schema.json](schema/search.schema.json) | The JSON Schema of a search answer |
| [schema/document.schema.json](schema/document.schema.json) | The JSON Schema of the answer to a read |
| [schema/collections.schema.json](schema/collections.schema.json) | The JSON Schema of the list of collections |
| [schema/status.schema.json](schema/status.schema.json) | The JSON Schema of the status |
| [schema/graph.schema.json](schema/graph.schema.json) | The JSON Schema of the link graph |
| [schema/check.schema.json](schema/check.schema.json) | The JSON Schema of the report of `check` |
| [schema/check.sarif.schema.json](schema/check.sarif.schema.json) | The JSON Schema of the same report as SARIF 2.1.0. It allows only the part of SARIF that the program writes |
| [schema/doctor.schema.json](schema/doctor.schema.json) | The JSON Schema of the report of `doctor`. This report is for the operator and can name hidden documents |
| [pages](pages) | A third source, with a page that is longer than one answer. The source `ledger` has the same files, but its own policy hides them all |
| [cases](cases) | One call and its expectations in each file |
| [security](security) | The same format, for texts that must not be visible |
| [contract_test.go](contract_test.go) | The runner |

[REFERENCE.md](REFERENCE.md) describes the corpus and the reference data. The documents belong to an invented ferry operator.

## Run it

From the root of the repository, with a build of this checkout:

```sh
go test ./tests/contract
```

With another program:

```sh
go test ./tests/contract -args -binary=./my-program
```

A relative path starts at the root of the repository. An empty path is an error. Name only this package, because the tests of other packages do not know the flag.

The program must support these ten forms:

- `index` builds the index and ends with exit code 0. Its stdout has the line `documents: N` and, when it skipped files, the line `skipped: N`.
- `search [--json] QUERY` writes one search answer to stdout.
- `get [--json] [--mode=MODE] [--section=LOCATOR] [--offset=N] DOCUMENT` writes one document answer to stdout. A `--` can stand before `DOCUMENT` and `QUERY`.
- `collections [--json]` writes the list of collections to stdout.
- `status [--json]` writes the status to stdout.
- `graph [--json]` writes the [link graph](../../docs/graph.md) to stdout. It reads the sources and not the index.
- `check [--json|--sarif] [--baseline=FILE]` writes the [problems in the documents](../../docs/check.md) to stdout. It reads the sources and not the index. It ends with exit code 0 when there is none, 1 when there is one, and 3 when there is no verdict. With 1 and 3, stderr has the reason. With `--baseline`, only a finding that is not in the file counts. `check --write-baseline=FILE` writes this file and ends with exit code 0 or 3.
- `doctor [--json]` writes its report to stdout. It ends with exit code 0 when every check passes, 1 when a check fails and else 3. Without `--json`, the report has the line `status: pass`, `status: warning` or `status: failure`. With 1 and 3, stderr has the line `lorecite: the status of doctor is failure` or `... warning`.
- `mcp` serves MCP on stdin and stdout, with exactly the tools `search_knowledge`, `get_document`, `list_collections` and `index_status`. The input of the first is `{"query": string}`. The input of the second is `{"document": string}` with the optional keys `mode`, `section` and `offset`. The other two take no arguments. It ends with exit code 0 when stdin closes.
- `mcp --http 127.0.0.1:0` serves the same over streamable HTTP at the path `/mcp`, for callers with the token of the environment variable `LORECITE_TOKEN`. It writes one line to stderr that ends with `address=` and the real address, such as `address=127.0.0.1:49152`. It ends with exit code 0 after an interrupt.

With `--json` or `--sarif`, stdout has the JSON answer. Without them, stdout has text for people with the same exit code. This text has no control character except line end and tab, and its other layout is no promise. The text of `search`, `get`, `collections`, `status`, `graph` and `check` shows no hidden document. The output of `index` and `doctor` is for the operator and can name hidden documents. So no case can check these two: a test in `contract_test.go` does it.

The runner writes a `lorecite.yaml` with the reference configuration of [REFERENCE.md](REFERENCE.md) and the sources `pages` and `ledger` into an empty temporary directory. There it runs `index` once and then all cases. [Configuration](../../docs/configuration.md) describes the file. The environment holds only `PATH`, `HOME` and `USERPROFILE` with the path of an empty directory, and for HTTP the token. For each case that calls a tool, the runner also makes the same call on the command line. Each answer must pass the case, and both must be equal JSON. Each tool of the server needs such a case. When the case expects an error, the command line must end with exit code 1, or with the `exit_code` of the `mcp` call, and an empty stdout.

Each call of a tool and each `cli` case with `--json` also runs on the command line without `--json`. The exit code must be the same, and the text must hold no `absent` text of the case.

The runner then runs all MCP cases a second time over HTTP, with a random token. It also sends requests with no token, a wrong token and two tokens, and each must get status 401. The token must not occur in the head or the body of any HTTP answer, on stdout or on stderr.

The program reads `corpus/handbook` from the commit of `HEAD`. So the runner stops when this directory has a change that is not committed.

No answer may name a document that `golden/visibility.json` lists as hidden, whatever the query is.

## A case

```json
{
  "name": "cli-search-by-identifier",
  "cli": { "args": ["search", "--json", "ADR-0007"], "exit_code": 0, "json": true },
  "schema": "search",
  "equals": {
    "/results/0/doc_id": "decision.signal-relay",
    "/results/0/exact_id_match": true
  },
  "absent": ["board.fare-review"]
}
```

- `name`: the name of the file without `.json`.
- `cli`: a call on the command line. With `"json": true`, stdout must be one JSON value. With `"text": true`, stdout must be text for people: UTF-8 with a line end at its end, not JSON, and without control characters. The optional `contains` lists texts that it must hold. Without both, stdout must be empty. An exit code other than 0 also needs a message on stderr. The optional `stderr` is the exact text of stderr.
- `mcp`: a call through MCP, instead of `cli`. `{"tool": "search_knowledge", "arguments": {"query": "ADR-0007"}}` calls a tool, and the answer is its structured content. With `"error": "document not found"` next to `tool`, the answer must be a tool error with exactly this text and nothing else. With `"exit_code": 2` next to `error`, the same call on the command line must end with this code, because the command line is wrong. `{"list_tools": true}` lists the tools, and the answer is an object with the name of each tool as the key.
- `schema`: optional, the name of a file in `schema` without `.schema.json`.
- `equals`: optional, the expected value for each [JSON pointer](https://www.rfc-editor.org/rfc/rfc6901).
- `absent`: optional, texts that must not occur anywhere in the answer. For a command line call, this includes stderr. For an MCP call, it includes every message that the server sent since the call before, also notifications and unknown fields of the result. At the end of the session, the messages after the last case are searched for the `absent` texts of all cases. The stderr of the MCP server is not searched: it is a log and does not reach the client. Upper and lower case count as equal.

The runner refuses a case with an unknown key, an `mcp` case without any expectation, an `error` together with `schema`, `equals` or `list_tools`, `text` together with `json`, `schema` or `equals`, `contains` without `text`, and a security case without `absent`.

## A search answer

| Field | Type | Meaning |
|---|---|---|
| `query` | string | The query as the caller wrote it |
| `index_incomplete` | boolean | True when a part of the documents is not in the index, because it could not be read or a source changed too much |
| `results` | array | The hits, in order, best first: at most 5, and at most 2 of one document. Empty when nothing matches, never null |

The order is the ranking, and an answer has no scores. The sections of a document that owns an identifier in the query come before all others. With four or more such documents, each has one section, so that up to five of them fit.

Each result has all of these fields and no others:

| Field | Type and scale | Meaning |
|---|---|---|
| `doc_id` | string, not empty | The `id` from the front matter, else `source/relative/path.md` |
| `citation` | string | The citation, see below |
| `hierarchy` | array of at most 6 strings | The headings above the text, one string each, outermost first. Each has [at most 1000 characters](#long-titles). Empty before the first heading, never null |
| `display_text` | string, 1 to 400 characters | A snippet of the section |
| `exact_id_match` | boolean | True only when the query holds an identifier that this document owns |
| `confidence` | `high`, `medium` or `low` | How many [words of the question](../../docs/output.md#the-text) the section has |
| `security_flags` | array of `scan_flagged`, `html_sanitized` | Warnings about the text, each at most once |

A citation is `source@commit:path#section` for a git source, with the full commit of 40 lower-case hexadecimal digits, and `source:path#section` for a source without git. The part `#section` is absent for text before the first heading. It is the heading in lower case. Letters and digits stay, also letters such as `ł`. Each run of other characters becomes one `-`, and no `-` stays at the ends. When a document repeats a section name, the later ones end with `-2`, `-3` and so on.

The pattern in the schema checks only a part of these rules. The runner also refuses capitals and symbols outside ASCII in the section, and a path that is not clean, for example with `..`.

## A document answer

| Field | Type | Meaning |
|---|---|---|
| `doc_id` | string, not empty | As in a search answer |
| `citation` | string | The citation. It has the part `#section` only in the mode `section` |
| `title` | string | The title from the front matter, else the first heading of level 1. Without both it is empty, or the name of the file in a source with `syntax: obsidian`. It has [at most 1000 characters](#long-titles) |
| `mode` | `outline`, `summary`, `section` or `full` | The mode of the answer, also when the caller gave none |
| `index_incomplete` | boolean | As in a search answer |
| `security_flags` | array | As in a search answer |
| `preamble_chars` | integer, 1 or more | The number of characters of the text before the first heading. Only in the mode `outline`, and only when there is such text |
| `outline` | array of at most 200 headings | Only in the mode `outline` |
| `text` | string | In all other modes. At most 600 characters in the mode `summary`, else at most 8000, or more when it starts with longer inline code |
| `truncated` | boolean | True when more follows |
| `next_offset` | integer, 1 or more | The `offset` of the next part. Only when more follows, never in the mode `summary` |

Each heading has a `level` from 1 to 6, a `title` of [at most 1000 characters](#long-titles), a `locator` and `chars`, the number of characters of its section with all subsections. [Read a document](../../docs/reading.md) describes the modes, the limits and the errors.

A hidden document gives exactly the answer of a missing one, for its `doc_id`, its citation, its path and a wikilink to it.

`DOCUMENT` can also be a [wikilink](../../docs/reading.md#wikilinks) such as `[[Rota#Night shift|the rota]]`. When it fits more than one visible document, the error is `the link fits more than one document. Write the whole path, such as [[folder/name]] or [[/name]], or pass a doc_id or a citation` on the command line. Through MCP, it is the same text with a capital letter at the start. A hidden document with the same name changes nothing.

### Long titles

A title or a heading in `title`, `hierarchy` and `outline` has at most 1000 characters before the sanitizer. A longer one has its first 997 characters and then `...`. The locator and the `text` have the whole heading.

The [sanitizer](../../docs/visibility.md#html-sanitizer) works after the cut and writes `&lt;`, four characters, for the `<` of an active tag. A letter follows each such `<`, so 1000 characters have at most 500 of them, and the answer has at most 2500 characters. This is the `maxLength` in the schemas.

## A list of collections

| Field | Type | Meaning |
|---|---|---|
| `index_incomplete` | boolean | As in a search answer |
| `collections` | array | The sources with a visible document, sorted by name. Empty when there is none, never null |

Each collection has a `name` and `documents`, the number of its visible documents in the index, 1 or more. A source without a visible document is not in the list. The answer never says that something was left out.

## A status

| Field | Type | Meaning |
|---|---|---|
| `index_incomplete` | boolean | As in a search answer |
| `built_at` | string | The start of the last `index` that replaced the index file, in UTC, such as `2026-01-02T03:04:05Z`. A later change of a document may not be in the index |

## Security cases

The files in [security](security) state what a caller must never see. A failure there means that a program shows a protected document. Do not change an expectation to make a program pass. Each change in that directory needs a review by a maintainer.
