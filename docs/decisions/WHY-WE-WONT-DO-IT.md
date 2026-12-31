# Why we won't do it

These are things this project does not do on purpose. An agent proposes and the
maintainer decides. An entry is never rewritten; a new entry supersedes it.

## WONT-001: No incremental index build

- **Status:** active, 2026-12-31
- **Decision:** The index is always rebuilt in full. We gain speed with a faster full
  build, not by updating the index in place.
- **Why:** In a prototype, text of removed documents stayed in the bytes of the index
  file. SQLite secure delete removed it, but updating 500 documents then took 39 s,
  against 5.5 s for a full build.
- **Rejected:** An incremental build, with or without SQLite secure delete.
- **Evidence:** [Decision and prototype measurements](https://github.com/mikomiel/knowledge-guard/issues/8#issuecomment-8239594431),
  pull request #62 (the faster full build).
- **Revisit when:** not recorded

## WONT-002: No built-in secret detection rules

- **Status:** active, 2026-12-30
- **Decision:** The program ships no rules that find secrets. The policy has a hook for
  a scanner at indexing time, and a failing or unknown answer blocks the document. No
  scanner is connected yet.
- **Why:** Specialized scanners do this. Our own rules would give a false sense of
  safety.
- **Rejected:** Built-in secret detection rules.
- **Evidence:** [visibility](../visibility.md), pull request #46.
- **Revisit when:** not recorded

## WONT-003: Vectors and models are never required

- **Status:** active, 2026-12-30
- **Decision:** Search works without a vector store or a model. Vector search is planned
  only as an optional feature.
- **Why:** The program has to work locally, without a network and without a model.
- **Rejected:** Mandatory vectors and bundled models.
- **Evidence:** [README.md](../../README.md), pull request #43, issues
  [#39](https://github.com/mikomiel/knowledge-guard/issues/39) and [#27](https://github.com/mikomiel/knowledge-guard/issues/27).
- **Revisit when:** not recorded
