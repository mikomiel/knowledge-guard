# LoreCite

[![CI](https://github.com/mikomiel/lorecite/actions/workflows/ci.yml/badge.svg)](https://github.com/mikomiel/lorecite/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/mikomiel/lorecite)](LICENSE)

Context-efficient search and reading of Markdown knowledge across repositories and vaults, for AI agents. The goal is that an agent finds the right section and reads only that section, not whole files.

The name joins *lore*, the knowledge that a group shares, and *cite*: every search result names the file and the section it comes from.

## Status

Early development. There is no release yet. A build from source can index local directories and Git checkouts, search them and read their documents, from the command line and over MCP. The first release is planned to search and read local directories, Git checkouts and Obsidian vaults, from the command line and over [MCP](https://modelcontextprotocol.io/).

The [issues](https://github.com/mikomiel/lorecite/issues) show the plan and its progress. The plan can change.

| Release | Planned scope |
|---|---|
| [v0.1](https://github.com/mikomiel/lorecite/issues/37) | Search and bounded reading of local Markdown, on the command line and over MCP |
| [v0.2](https://github.com/mikomiel/lorecite/issues/38) | Checks for links and front matter, use in CI, link graph |
| [v0.3](https://github.com/mikomiel/lorecite/issues/39) | Sync from GitHub, GitLab and Forgejo, more formats, optional vector search |
| [v0.4](https://github.com/mikomiel/lorecite/issues/40) | Export of approved pages for a documentation portal, with a leak check |
| [v0.5](https://github.com/mikomiel/lorecite/issues/41) | Optional hooks that steer agents away from large file reads |

## Install

There is no release yet. Until then, build the program as the [quickstart](#quickstart) does. From the first release on, each of these commands installs it:

| From | Command |
|---|---|
| [PyPI](https://pypi.org/), with [uv](https://docs.astral.sh/uv/) | `uv tool install lorecite` |
| PyPI, with [pipx](https://pipx.pypa.io/) | `pipx install lorecite` |
| Source, with Go | `go install github.com/mikomiel/lorecite/cmd/lorecite@latest` |

`lorecite --version` then prints the version. The packages on PyPI hold the program for Linux, macOS 13 or later and Windows, on x86-64 and ARM64. The program itself needs no Python.

The [GitHub release](https://github.com/mikomiel/lorecite/releases) has the same packages, with a signed statement of how they were built. To check it, use the [GitHub CLI](https://cli.github.com/):

```sh
gh release download --repo mikomiel/lorecite --pattern '*.whl'
for file in *.whl; do gh attestation verify "$file" --repo mikomiel/lorecite; done
```

## Quickstart

You need Git and the Go version that [go.mod](go.mod) names. Get the source, with some [example documents](examples/README.md):

```sh
git clone https://github.com/mikomiel/lorecite
cd lorecite
```

Then build the program and the index, search, and read the one section that answers the question:

<!-- CI runs this block. -->
```sh
go build ./cmd/lorecite
./lorecite --config examples/lorecite.yaml index
./lorecite --config examples/lorecite.yaml search "how long do you keep an umbrella"
./lorecite --config examples/lorecite.yaml get --mode section --section umbrellas handbook:lost-property.md
```

`index` says that it has two documents and hides one. That one names an audience, and the [policy](docs/visibility.md) allows none by default.

**Connect your agent:** [clients](docs/clients.md) has the entry for Claude Code, Visual Studio Code, Cursor, Codex and OpenCode. [The agent skill](docs/skill.md) tells the agent how to use the tools: search, read one section, cite it.

## Use your own documents

Write a `lorecite.yaml` that names them. [docs/configuration.md](docs/configuration.md) describes all keys, and [examples](examples/README.md) has more files.

```yaml
index: index.db
sources:
  - name: handbook
    path: ./handbook
```

| Command | It does |
|---|---|
| `index` | Builds the index. |
| `search "lost property"` | Prints the sections that fit. |
| `get handbook:index.md` | Prints the outline of a document, or its text when it has no headings. It can also print [a part of it](docs/reading.md). |
| `collections` | Prints the sources with their number of documents. |
| `status` | Prints when the index was built and whether it is complete. |
| `doctor` | Checks the configuration, the sources and the index, see [doctor](docs/doctor.md). |
| `check` | Finds broken links and wrong front matter, also in CI, see [check](docs/check.md). A [baseline](docs/check.md#old-findings) accepts the old ones. |
| `graph` | Prints which documents link to which, see [graph](docs/graph.md). |
| `mcp` | Serves MCP on standard input and output, or [over HTTP](docs/http.md). |

`search`, `get`, `collections`, `status` and `graph` print [text for people](docs/output.md), and with `--json` they print JSON for programs. `check` and `doctor` have both forms too, and `check` also has [SARIF](docs/check.md#sarif) with `--sarif`.

For an Obsidian vault, add [`syntax: obsidian`](docs/configuration.md#obsidian-vaults) to its source: then its comments are not in the index.

After a change of a document, run `index` again. It ends with an error when the number of documents of a source changes too much, see [large changes](docs/configuration.md#large-changes). A running server uses the new index at once. A source with `git: true` is read from the last commit, so a change that you did not commit is not in the index. `index` says when such a source has uncommitted changes. When a search does not find what you expect, [`doctor`](docs/doctor.md) helps to find the reason.

The server has four tools, and all of them only read. `search_knowledge` finds sections and `get_document` reads a document. `list_collections` lists the sources with their number of visible documents. `index_status` tells when the index was built and whether it is complete. [Read a document](docs/reading.md) describes how to read only the part that you need. The [contract](tests/contract/README.md) describes the answers.

An agent that reads one section loads less than with whole files when the files are long. For files from 16 KiB, a search and one section took 81 % less in [our benchmark](tests/bench/README.md#saved-context), by an estimate of the tokens; for files under 8 KiB, it took more.

## Contribute

[CONTRIBUTING.md](CONTRIBUTING.md) describes the setup, the checks and the review. Report vulnerabilities as [SECURITY.md](SECURITY.md) describes, not in a public issue.

The license is [Apache-2.0](LICENSE).
