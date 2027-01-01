# LoreCite

[![CI](https://github.com/mikomiel/lorecite/actions/workflows/ci.yml/badge.svg)](https://github.com/mikomiel/lorecite/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/mikomiel/lorecite)](LICENSE)
<!-- mcp-name: io.github.mikomiel/lorecite -->

**Find the section. Read only that. Cite it.**

LoreCite searches the Markdown in your repositories and Obsidian vaults, so that your AI agent reads one section instead of whole files and says where the answer comes from. It is one program with a command line and an [MCP](https://modelcontextprotocol.io/) server, for Claude Code, Visual Studio Code, Cursor, Codex, OpenCode and other MCP clients.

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

The first line of a result is its citation: source, file and section. With it, an agent can read that one section and cite it in its answer.

- **Local.** The index is one file on your computer. LoreCite needs no model, no vector store and no network.
- **Read-only for agents.** The four MCP tools only read.
- **You choose what an agent finds.** A [policy](docs/visibility.md) hides documents by their front matter. It is [no access control](docs/visibility.md#what-the-policy-does-not-protect) for the files themselves.
- **Early development.** Before version 1.0, a new minor version can change commands, options and output.

## What an agent reads for one question

These are the estimated tokens in [our benchmark](tests/bench/README.md#saved-context). Its documents are synthetic and a token is counted as 4 bytes, so your numbers will differ. What it costs to find the whole file is not counted. Small files cost more with LoreCite: with the very small files of our test corpus it took almost three times as much, 664 tokens and not 225.

| Size of the file | Whole file | Search and one section | Difference |
|---|---|---|---|
| From 16 KiB | 15044 | 2896 | 81 % less |
| 8 to 16 KiB | 3003 | 1761 | 41 % less |
| Under 8 KiB | 1099 | 1434 | 30 % more |

## Install

```sh
uv tool install lorecite
```

This needs [uv](https://docs.astral.sh/uv/). Or use `pipx install lorecite`, or `go install github.com/mikomiel/lorecite/cmd/lorecite@latest` with Go. The packages for uv and pipx hold the program for Linux, macOS 13 or later and Windows, on x86-64 and ARM64. You can [check how a release was built](SECURITY.md#check-a-release).

## Quickstart

This repository has the [example documents](examples/README.md) of a ferry company that does not exist. Get it with `git clone https://github.com/mikomiel/lorecite`, and go to its directory with `cd lorecite`. Then build the index, search, and read the one section that answers the question. `index` also reports one hidden document: it names an audience, and the policy allows none by default.

<!-- CI runs this block. -->
```sh
lorecite --config examples/lorecite.yaml index
lorecite --config examples/lorecite.yaml search "how long do you keep an umbrella"
lorecite --config examples/lorecite.yaml get "handbook:lost-property.md#umbrellas"
```

## Connect your agent

Build the index first, because the server does not build it. For Claude Code, run this in the same directory, start Claude Code there and ask it how long the office keeps an umbrella:

```sh
claude mcp add lorecite -- lorecite --config "$PWD/examples/lorecite.yaml" mcp
```

[Clients](docs/clients.md) has the entries for the other clients, also for a server [over HTTP](docs/http.md). [The agent skill](docs/skill.md) tells an agent to search first, read one section and cite it.

## Use your own documents

Write a `lorecite.yaml`, and run `lorecite index` in its directory. Run it again after each change of a document. A source with `git: true` shows only committed changes. `index` ends with an error when [too many documents change](docs/configuration.md#large-changes). `lorecite --help` lists all commands.

```yaml
index: index.db
sources:
  - name: handbook
    path: ./handbook
```

Then connect it: in the project where your agent works, run `claude mcp add lorecite -- lorecite --config /path/to/lorecite.yaml mcp`. Claude Code adds a server only for the current project. With `claude mcp add --scope user` and the same rest, it is there in all your projects.

| You want to | Read |
|---|---|
| Choose files, read the last Git commit, or use an Obsidian vault | [configuration](docs/configuration.md), [examples](examples/README.md) |
| Read a part of a document | [reading](docs/reading.md), [output](docs/output.md) |
| Find out why a search misses something | [`lorecite doctor`](docs/doctor.md), [search words](docs/search-words.md) |
| Find broken links and wrong front matter, also in CI | [`lorecite check`](docs/check.md), [`lorecite graph`](docs/graph.md) |

## When it is not the right tool

- Your files are short, or the agent already knows which short file to open. Reading the file costs less.
- You need search by meaning. LoreCite compares words and their forms in English and Polish, [without synonyms](docs/search-words.md#known-limits) and without correction of typing errors.
- The agent has to write notes, or the documents are PDF, Office files or web pages. LoreCite reads only Markdown and plain text.
- Users of one server need different rights. All clients of a server see the same documents.

## Plan, help and contributing

Planned are [a GitHub Action](https://github.com/mikomiel/lorecite/issues/38), [sync from forges, more formats and optional vector search](https://github.com/mikomiel/lorecite/issues/39), [export for a documentation portal](https://github.com/mikomiel/lorecite/issues/40) and [hooks against large file reads](https://github.com/mikomiel/lorecite/issues/41). The plan can change. [Open an issue](https://github.com/mikomiel/lorecite/issues/new/choose) for a question, a bug or an idea. One person maintains LoreCite, so no response time is promised. [CONTRIBUTING.md](CONTRIBUTING.md) describes how to help, and [SECURITY.md](SECURITY.md) how to report a vulnerability in private. The license is [Apache-2.0](LICENSE).
