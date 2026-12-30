# knowledge-guard

[![CI](https://github.com/mikomiel/knowledge-guard/actions/workflows/ci.yml/badge.svg)](https://github.com/mikomiel/knowledge-guard/actions/workflows/ci.yml)
[![License](https://img.shields.io/github/license/mikomiel/knowledge-guard)](LICENSE)

Context-efficient search and reading of Markdown knowledge across repositories and vaults, for AI agents. The goal is that an agent finds the right section and reads only that section, not whole files.

## Status

Early development. There is no release yet, and the program only prints its version. The first release is planned to search and read local directories, Git checkouts and Obsidian vaults, from the command line and over [MCP](https://modelcontextprotocol.io/). The [issues](https://github.com/mikomiel/knowledge-guard/issues) show the plan and its progress.

## Build from source

You need the Go version that [go.mod](go.mod) names.

```sh
go build ./cmd/knowledge-guard
./knowledge-guard --version
```

## Contribute

[CONTRIBUTING.md](CONTRIBUTING.md) describes the setup, the checks and the review. Report vulnerabilities as [SECURITY.md](SECURITY.md) describes, not in a public issue.

The license is [Apache-2.0](LICENSE).
