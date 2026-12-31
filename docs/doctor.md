# Doctor

`doctor` helps the operator to find out why a search does not work as expected:

```sh
lorecite --config lorecite.yaml doctor
lorecite --config lorecite.yaml doctor --json
```

It only reads. It writes no file, repairs nothing and does not use the network. It reads every document as `index` does, so it takes longer for a large source. **Its output can name hidden documents, so it is for the operator only.** It is not an MCP tool, see [visibility](visibility.md#hidden-and-missing-documents).

## Checks

| Check | Failure | Warning |
|---|---|---|
| `configuration` | The [configuration](configuration.md) has an error, or the directory of a source is missing. | |
| `git` | A source has `git: true`, but the program `git` cannot be used. | |
| `source`, one for each source | The source cannot be read. | The source has no document. |
| `index` | The index file is missing, cannot be used, or was made with another configuration. | |
| `build` | The record has a failed build after the build of the index. Or it blocked a [large change](configuration.md#large-changes): then this source has a check of its own. | |
| `changes`, one for each source | | The documents are not those that the last build read, or a Git source has [changes that are not committed](configuration.md#git-sources). |
| `documents` | | The index has no document of a source, for example because the policy hides all of them. |
| `skipped` | | The build [skipped](configuration.md#which-files-are-documents) documents. The check lists them. |

Each check has one of these values as its `status`: `pass`, `warning`, `failure` or `not_verified`. The last one means that the check could not run, for example because it needs the index or the program `git`. With a wrong configuration, this is so for all other checks. When only the directory of a source is missing, they still run.

`source` counts the documents that `path`, `include` and `exclude` select, also those that the policy hides or that `index` skips. `changes` compares the paths and the texts of these documents, and not the times of the files. It does not say which document changed. For a Git source it compares the last commit, so a new commit that changes no document is no change. It then looks for changes that are not committed, in the same way as `index`, so a `clean` filter of Git can run and write below `.git`.

`build`, `changes`, `documents` and `skipped` need the [record of the last build](configuration.md#record-of-the-last-build). Without it, or when its numbers do not belong to the index file, they are not verified. Some failed runs of `index` are not in the record, so `build` can pass after them: a run that a signal ended, a run that could not get the [lock](configuration.md#runs-at-the-same-time), for example because another one was at work, a run with an error in the configuration, and a run that could not write the record, for example because it must not write into the directory. The time of the index comes from the index itself.

## Output

Each check has a `message`. When it does not pass, `next` says what you can do. With `--json`, the output is one object. Here it is cut to one check:

```json
{"status":"warning","checks":[{"check":"skipped","status":"warning","message":"not in the index: 1","next":"Correct these documents. Run lorecite --config 'lorecite.yaml' index","skipped":[{"source":"notes","path":"b#.md","reason":"a citation cannot hold the character '#' of the path"}]}]}
```

- The first `status` is `failure` when a check fails. Else it is `warning` when a check has a warning or is not verified, and else `pass`.
- `source` is there only for a check of one source.
- `skipped` has at most 100 skipped documents, because the record has no more. The message always has the full number.
- `message` and `next` are texts for people and can change.

The report has no text of a document and no value of an environment variable. It can have paths, names from the configuration, a key or an id from the front matter of a skipped document, and the messages of Git, which can repeat a value of the configuration of Git.

## Exit codes

`doctor` ends with 0 when every check passed, with 1 when at least one check fails, and with 3 when there is no failure but a warning or a check that is not verified. With 1 and 3, it also writes a line such as `lorecite: the status of doctor is warning` to the standard error output. [Exit codes](configuration.md#exit-codes) lists the codes of all commands.

## What it does not check

- Whether every part of the index file is intact. It reads only the numbers and the list of the documents.
- The address and the token of [MCP over HTTP](http.md). The server names a problem with them at its start.
- Whether another program uses the same configuration, or a running server still has an older one.

When an `index` ends at the same time, the report can mix two builds. Then run `doctor` again.
