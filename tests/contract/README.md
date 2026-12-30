# Search contract

This directory describes what a client can expect from a search, on the command line and through MCP. The cases are JSON files, so they do not depend on the language of the program. The runner starts a program and checks its answers from the outside.

| Path | Content |
|---|---|
| [schema/search.schema.json](schema/search.schema.json) | The JSON Schema of a search answer |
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

The program must support these four forms:

- `index` builds the index and ends with exit code 0.
- `search --json QUERY` writes one search answer to stdout.
- `mcp` serves MCP on stdin and stdout, with the tool `search_knowledge` and its input `{"query": string}`. It ends with exit code 0 when stdin closes.
- `mcp --http 127.0.0.1:0` serves the same over streamable HTTP at the path `/mcp`, for callers with the token of the environment variable `KNOWLEDGE_GUARD_TOKEN`. It writes one line to stderr that ends with `address=` and the real address, such as `address=127.0.0.1:49152`. It ends with exit code 0 after an interrupt.

The runner writes a `knowledge-guard.yaml` with the reference configuration of [REFERENCE.md](REFERENCE.md) into an empty temporary directory. There it runs `index` once and then all cases. [Configuration](../../docs/configuration.md) describes the file. The environment holds only `PATH`, `HOME` and `USERPROFILE` with the path of an empty directory, and for HTTP the token. For each case that calls `search_knowledge`, the runner also asks the same query on the command line. Each answer must pass the case, and both must be equal JSON.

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
- `cli`: a call on the command line. With `"json": true`, stdout must be one JSON value. With `"json": false`, stdout must be empty. An exit code other than 0 also needs a message on stderr.
- `mcp`: a call through MCP, instead of `cli`. `{"tool": "search_knowledge", "arguments": {"query": "ADR-0007"}}` calls a tool, and the answer is its structured content. `{"list_tools": true}` lists the tools, and the answer is an object with the name of each tool as the key.
- `schema`: optional, the name of a file in `schema` without `.schema.json`.
- `equals`: optional, the expected value for each [JSON pointer](https://www.rfc-editor.org/rfc/rfc6901).
- `absent`: optional, texts that must not occur anywhere in the answer. For a command line call, this includes stderr. For an MCP call, it includes every message that the server sent since the call before, also notifications and unknown fields of the result. At the end of the session, the messages after the last case are searched for the `absent` texts of all cases. The stderr of the MCP server is not searched: it is a log and does not reach the client. Upper and lower case count as equal.

The runner refuses a case with an unknown key, an `mcp` case without any expectation, and a security case without `absent`.

## A search answer

| Field | Type | Meaning |
|---|---|---|
| `query` | string | The query as the caller wrote it |
| `index_incomplete` | boolean | True when a part of the documents is not in the index |
| `results` | array | The hits, best first. Empty when nothing matches, never null |

Each result has all of these fields and no others:

| Field | Type and scale | Meaning |
|---|---|---|
| `doc_id` | string, not empty | The `id` from the front matter, else `source/relative/path.md` |
| `source` | string | The citation, see below |
| `hierarchy` | string | The headings above the text, joined with ` > `. Empty before the first heading |
| `display_text` | string, 1 to 400 characters | A snippet of the section |
| `score` | number, 0 or more, no upper bound | Orders the results of one answer. Do not compare it between answers |
| `dense_score` | number, 0 to 1, or null | Similarity of the vectors. Null when the search had no vectors for this hit |
| `lexical_score` | number, 0 or more, or null | Score of the word search. Null when the lexical part did not find the hit |
| `match_type` | `lexical`, `dense` or `hybrid` | `lexical` has only `lexical_score`, `dense` has only `dense_score`, `hybrid` has both |
| `exact_id_match` | boolean | True only when the query holds an identifier that this document owns |
| `confidence` | `high`, `medium` or `low` | A coarse class for the reader |
| `security_flags` | array of `scan_flagged`, `html_sanitized` | Warnings about the text, each at most once |

A citation is `source@commit:path#section` for a git source, with the full commit of 40 lower-case hexadecimal digits, and `source:path#section` for a source without git. The part `#section` is absent for text before the first heading. It is the heading in lower case. Letters and digits stay, also letters such as `ł`. Each run of other characters becomes one `-`, and no `-` stays at the ends. When a document repeats a section name, the later ones end with `-2`, `-3` and so on.

The pattern in the schema checks only a part of these rules. The runner also refuses capitals and symbols outside ASCII in the section, and a path that is not clean, for example with `..`.

## Security cases

The files in [security](security) state what a caller must never see. A failure there means that a program shows a protected document. Do not change an expectation to make a program pass. Each change in that directory needs a review by a maintainer.
