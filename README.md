# knowledge-guard

[![CI](https://github.com/mikomiel/knowledge-guard/actions/workflows/ci.yml/badge.svg)](https://github.com/mikomiel/knowledge-guard/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/mikomiel/knowledge-guard)](LICENSE)

Context-efficient search and reading of Markdown knowledge across repositories and vaults, for AI agents. The goal is that an agent finds the right section and reads only that section, not whole files.

## Status

Early development. There is no release yet. A build from source can index local directories and Git checkouts, search them and read their documents, from the command line and over MCP. The first release is planned to search and read local directories, Git checkouts and Obsidian vaults, from the command line and over [MCP](https://modelcontextprotocol.io/).

The [issues](https://github.com/mikomiel/knowledge-guard/issues) show the plan and its progress. The plan can change.

| Release | Planned scope |
|---|---|
| [v0.1](https://github.com/mikomiel/knowledge-guard/issues/37) | Search and bounded reading of local Markdown, on the command line and over MCP |
| [v0.2](https://github.com/mikomiel/knowledge-guard/issues/38) | Checks for links and front matter, use in CI, link graph |
| [v0.3](https://github.com/mikomiel/knowledge-guard/issues/39) | Sync from GitHub, GitLab and Forgejo, more formats, optional vector search |
| [v0.4](https://github.com/mikomiel/knowledge-guard/issues/40) | Export of approved pages for a documentation portal, with a leak check |
| [v0.5](https://github.com/mikomiel/knowledge-guard/issues/41) | Optional hooks that steer agents away from large file reads |

## Build from source

You need the Go version that [go.mod](go.mod) names.

```sh
go build ./cmd/knowledge-guard
./knowledge-guard --version
```

## Use

Write a `knowledge-guard.yaml` that names your documents. [docs/configuration.md](docs/configuration.md) describes all keys.

```yaml
index: index.db
sources:
  - name: handbook
    path: ./handbook
```

```sh
./knowledge-guard index                          # build the index
./knowledge-guard search --json "lost property"  # print the answer as JSON
./knowledge-guard get --json handbook/index.md   # print the outline of a document as JSON
./knowledge-guard collections --json             # print the sources with their number of documents
./knowledge-guard status --json                  # print when the index was built and whether it is complete
./knowledge-guard doctor                         # check the configuration, the index and its last build
./knowledge-guard mcp                            # serve MCP on standard input and output
```

For an Obsidian vault, add [`syntax: obsidian`](docs/configuration.md#obsidian-vaults) to its source: then its comments are not in the index.

After a change of a document, run `index` again. It ends with an error when the number of documents of a source changes too much, see [large changes](docs/configuration.md#large-changes). A running server uses the new index at once. A source with `git: true` is read from the last commit, so a change that you did not commit is not in the index. `index` says when such a source has uncommitted changes. When a search does not find what you expect, [`doctor`](docs/doctor.md) helps to find the reason.

An MCP client starts the server itself. Many clients take an entry like this one, with absolute paths:

```json
{
  "mcpServers": {
    "knowledge-guard": {
      "command": "/path/to/knowledge-guard",
      "args": ["--config", "/path/to/knowledge-guard.yaml", "mcp"]
    }
  }
}
```

The server can also answer many clients over HTTP, with a token: see [MCP over HTTP](docs/http.md).

The server has four tools, and all of them only read. `search_knowledge` finds sections and `get_document` reads a document. `list_collections` lists the sources with their number of visible documents. `index_status` tells when the index was built and whether it is complete. [Read a document](docs/reading.md) describes how to read only the part that you need. The [contract](tests/contract/README.md) describes the answers.

[The agent skill](docs/skill.md) tells an agent how to use these tools: search, read one section, cite it.

An agent that reads one section loads less than with whole files when the files are long. For files from 16 KiB, a search and one section took 81 % less in [our benchmark](tests/bench/README.md#saved-context), by an estimate of the tokens; for files under 8 KiB, it took more.

## Contribute

[CONTRIBUTING.md](CONTRIBUTING.md) describes the setup, the checks and the review. Report vulnerabilities as [SECURITY.md](SECURITY.md) describes, not in a public issue.

The license is [Apache-2.0](LICENSE).
