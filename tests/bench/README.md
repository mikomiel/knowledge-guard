# Benchmark

Two programs measure a build of LoreCite against the limits of [issue 3](https://github.com/mikomiel/lorecite/issues/3). The peak of `check` has no limit there, so it gets the one of the index build. `generate` writes a large synthetic corpus. `measure` runs the build and prints a table. `measure` runs on Linux only.

## Run it

From the repository root:

```sh
bash tests/bench/run.sh /tmp/bench -json /tmp/bench.json
```

The script builds the program with the flags of `scripts/build_wheels.py`, generates the default corpus in `/tmp/bench/corpus` and runs `measure`. The directory must be new or empty. Flags after it go to `measure`, and the exit code is the one of `measure`.

Use a computer that has no other work. `measure` deletes the index file in the corpus directory and builds it again. Run only one `measure` for a corpus directory at a time. Commit a change of `tests/contract/corpus/handbook` first: the program reads it from the commit, so with an uncommitted change the two rows of the reference corpus fail.

| Exit code | Meaning |
|---|---|
| 0 | No row needs a fix. |
| 1 | At least one row needs a fix. |
| 2 | A measurement failed. The standard error output has the reason, and the row says `failed`. |

The table and the JSON file have no host name, user name or absolute path. The standard error output can have paths.

## In CI

The job `budgets` in [ci.yml](../../.github/workflows/ci.yml) runs on each pull request and each push to `main`, on `ubuntu-24.04`. It runs `run.sh` once with `-annotate`.

| Verdict | In the job |
|---|---|
| `ok`, `not measured here` | Passes. |
| `above target`: over the target, at or under the limit | A warning annotation. Passes. |
| `needs a fix`: over the limit | An error annotation. Fails. |
| `failed`: not measured | An error annotation. Fails. |

The tables are in the log and in the summary of the run. A failure before the tables, such as a wrong input, is only in the log. A change in a value that stays at or under its target is not reported.

A shared runner is noisy, and the job does not try a second time. A limit is changed only with a reason. The job is not a required check, but merge-guard merges only when every check is green, so a red result stops an automatic merge until somebody runs the job again.

## The required gate

Search quality does not depend on the computer, so the required job `checks` tests it too. On Linux, `go test ./...` runs `TestReferenceQuality`. It builds the program and applies two rows of the table to `tests/contract`. It fails when recall@5 is more than 0.03 below the baseline, or when an identifier query has a wrong first hit. A drop over 0.01 passes the test and is a warning in the job `budgets`. `go test -v -run TestReferenceQuality ./tests/bench/measure` shows the questions that rank below the baseline. As for `measure`, commit a change of `tests/contract/corpus/handbook` first.

## The corpus

The same flags give the same bytes on every platform and in every Go version. A test compares the digest of a small corpus. The default is 5000 files with about 60 MB: about 60 percent English and 40 percent Polish, most files from 2 to 15 KB and a few over 200 KB. The word frequencies are close to a Zipf distribution over about 40000 word forms. Common words such as "the" and "się" are real, all other words are invented.

- `docs` holds the Markdown files, and `lorecite.yaml` the configuration with one source `bench`.
- `queries.json` holds 100 queries with their kind. `must_not_be_found` lists the documents with an `audience`, which no answer may show. No visible document names them.

## Method

All searches go through the MCP tool `search_knowledge` over standard input and output. Each answer must follow the contract: all fields, no others, values in their range, the same query as the question, and a commit in the citation of `handbook` only. Each query of a frequent, medium or rare word and each identifier in `queries.json` must have a result, because a visible document holds exactly that text. Without one, the step fails. The children get only `PATH`, `HOME` and `TMPDIR` as environment, so `GOGC` or `GOMEMLIMIT` cannot change a result.

| Row | Method |
|---|---|
| Peak during index build | The maximum RSS that Linux reports for the finished process, for the first build without an old index. It includes a child process, such as Git, when that one is larger. Linux starts this value at the RSS of the parent, so a peak below the size of `measure` (some 10 MiB) is not visible. The time and the size of the index come from the same build. |
| Peak during check | As for the index build, for one run of `check` on the generated corpus, after the build. The exit codes 0 and 1 pass, because both mean that `check` read all documents. The time of the same run is in the second table. The generated documents link only to web addresses, which `check` does not follow. So this row measures the reading of documents and not a large graph of links. A test of `internal/check` limits the time for 5000 documents with 100000 links. |
| Idle RSS | `VmRSS` in `/proc/PID/status` after the MCP initialisation and `tools/list`, when five samples in 0.4 seconds differ by at most 1 percent. |
| RSS after 100 searches | `VmRSS` of the same process, directly after the last of the 100 queries. |
| p95 search latency | The time at the client from the request to the decoded reply, for the same 100 calls, one after the other. A percentile is the nearest rank. The first call counts, and the second table also shows it alone. |
| PSS of 10 processes | 10 processes answer the 100 queries at the same time. Then, while all of them live, the sum of `Pss` in `/proc/PID/smaps_rollup`. |
| Readers during a rebuild | 10 processes search in a loop while `index` runs at least twice, and until each reader has 20 answers. The last search of each reader starts after the last rebuild. An answer counts as a difference when it is not equal to the answer from before the rebuild. An invalid answer, `index_incomplete: true`, a timeout or the end of a process counts as an error. |
| recall@5 | The 40 questions of `tests/contract` on its corpus. This corpus has documents that cannot be read on purpose, so `index_incomplete: true` is right here. The row shows the recall of the baseline minus the measured recall. Results of the same document count once. An answer has at most 5 results, so it can hold fewer than 5 documents, while the baseline always ranks documents. The JSON file has the rank for each question. |
| Identifier queries | The first hit for each entry of `golden/identifiers.json`. For an entry with `null`, the answer may not show a hidden document or the identifier. |
| Section boundaries | Not measured here. The tests of `internal/doc` compare them with the golden files. |
| Hidden documents | Every search reply of all rows, also one that breaks the contract, and a search for the identifiers of the hidden documents (at most 200 searches). A reply shows a hidden document when its id, path or alias stands anywhere in the structured content or in the other content, in upper or lower case. Only the field `query` of a JSON answer may repeat the question. Without a leak, the row says `failed` when a search or a reader failed. |

MRR has no limit in issue 3, so it is in the second table. The program returns at most 5 results, so a document after them has no rank. That lowers the MRR, and the list of questions below the baseline says `now none` for it.

## Saved context

The last table compares what an agent loads for one question in two ways: the whole file, or the answer of `search_knowledge` and then the section of its first result, read with `get_document` to its end. It has no limit and fails nothing. A token is estimated as bytes / 4, which is only an estimate: JSON and Polish text usually have more tokens than that.

| Context for one question (estimated tokens) | Questions | Whole file | Search | Section | Saved |
|---|---|---|---|---|---|
| files under 8 KiB | 22 | 1099 | 705 | 729 | -30 % |
| files from 8 to 16 KiB | 43 | 3003 | 774 | 987 | 41 % |
| files from 16 KiB | 27 | 15044 | 767 | 2129 | 81 % |
| reference corpus | 40 | 225 | 502 | 162 | -195 % |

**With small files the program costs more than reading the file.** The search answer alone can be larger than the file. The reference corpus has only very small files. Its row takes the first result that is an expected document, and the whole file when there is none. The first three rows use the queries of the generated corpus that have a result.

Read the numbers with these limits:

- The agent that reads the whole file gets the right file for free. What it would cost to find it is not counted.
- The definitions of the tools come once in a session and are not counted.
- About 44 percent of a search answer on the generated corpus is not `display_text` but other fields and JSON.
- The generated corpus has invented words and synthetic sections. It shows the effect of the file size, not the saving on real documents.

The numbers change with the search answer and the queries. To make the table again, run `bash tests/bench/run.sh /tmp/bench` with a new or empty directory. The JSON file of `-json` holds the sums in bytes, so you can count tokens in another way.

## What it does not show

- The result is for one computer, with files that are probably in the page cache. Compare two builds only on the same computer.
- The text is synthetic. Real documents have other words, longer lines and more variety. The quality of the search is measured only on the small corpus of `tests/contract`.
- 100 queries give a rough p95: only five values are above it.
- RSS counts shared pages, such as mapped parts of the index file, in full. PSS divides them between the processes.
- `index` runs again on files that did not change. A program that skips unchanged files does less work in the rebuild row.
