# Why we do it

These are the choices this project keeps. An agent proposes and the maintainer decides.
An entry is never rewritten; a new entry supersedes it.

## WHY-001: One fail-closed visibility policy

- **Status:** active, 2026-12-30
- **Decision:** One policy per source decides what a caller sees. A document is hidden
  when a value is unknown or its metadata cannot be read. A hidden document answers like
  a missing one.
- **Why:** Content leaves the program only when the policy allows it.
- **Rejected:** not recorded
- **Evidence:** [visibility](../visibility.md), pull request #46.
- **Revisit when:** not recorded

## WHY-002: SQLite FTS5 without cgo, one index file

- **Status:** active, 2026-12-30
- **Decision:** We keep SQLite FTS5 without cgo and one index file that each build
  replaces. A client starts its own process; serving many clients over HTTP is optional.
- **Why:** A measured slice met every memory, latency and quality target on a generated
  corpus of 5000 files.
- **Rejected:** Another SQLite driver, another index layout or a shared service as the
  design. They were fallbacks in case a limit failed.
- **Evidence:** [measured results and decision](https://github.com/mikomiel/knowledge-guard/issues/3#issuecomment-8236039770),
  [benchmark](../../tests/bench/README.md), [MCP over HTTP](../http.md), pull requests #49 and #51.
- **Revisit when:** A measured value is over its limit in the benchmark ("needs a fix").
