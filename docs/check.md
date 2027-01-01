# Check

`check` finds broken links and wrong front matter in the documents of your [sources](configuration.md):

```sh
lorecite --config lorecite.yaml check
```

It reads the sources and not the index, so it needs no `index` before it. It does not use the network, and it writes no file, except for the [baseline](#old-findings) when you ask for one. All rules for links are on without any setting. The front matter is checked only against the rules that you write.

When your repository already has many problems, start with a [baseline](#old-findings): then only new ones fail.

**A hidden document is not checked, and the report does not mention it.** The [policy](visibility.md) decides this, as for a search. So a wrong word such as `status: activ` can take a document out of the check without a message. `index` prints how many documents are hidden. To check more documents, use a second configuration with a wider policy.

The [link graph](graph.md) of the same documents is for programs that compare two runs.

## Report

```text
docs/guide.md:3: field-required: the field is missing or empty: "owner"
docs/guide.md:12: link-target: no visible document or file has this path: "setup.md"
docs/guide.md:20: link-anchor: the target has no such heading or anchor: "faq.md#cost"
documents: 14
unchecked links: 1
findings: 3
```

Each finding has the file, the line, the rule, a message, and the link as it is written or the name of the field. A path is relative to the current directory. A document that is not below it has the name of its source and its path there, such as `docs:guide.md`. The report adds no absolute path and no value of a front matter, but a link that is an absolute path itself is shown as it is written.

A control character is shown as `�`, and a link is cut after 200 characters. Another character of a link that nobody can see has its number, such as `\u200b`.

The text can change. For a program, use one of the two other forms. All forms have the same findings in the same order, the same messages on the standard error output and the same [exit codes](#exit-codes). After a wrong configuration, a source that could not be read or a signal before the report starts, the standard output is empty. A signal or a write error during the report ends it with exit code 3, and the output is cut.

### JSON

`check --json` prints one object on one line:

```json
{"status":"failure","incomplete":false,"documents":14,"unchecked":1,"findings":[
 {"rule":"link-target","source":"docs","path":"guide.md","file":"docs/guide.md","line":12,"subject":"setup.md","message":"no visible document or file has this path"}]}
```

| `status` | Exit code |
|---|---|
| `pass` | 0 |
| `failure` | 1 |
| `not_verified` | 3 |

`path` is the path in the source, and `file` the path from the current directory. `file` is absent for a document that is not below it. `findings` can have entries when the status is `not_verified`. The [schema](../tests/contract/schema/check.schema.json) describes all keys.

### SARIF

`check --sarif` prints a log in the format [SARIF 2.1.0](https://docs.oasis-open.org/sarif/sarif/v2.1.0/errata01/os/sarif-v2.1.0-errata01-os-complete.html), which code scanning tools read. Each finding is a result with the level `error`. The [schema](../tests/contract/schema/check.sarif.schema.json) describes the part of the format that LoreCite uses.

- **Run the check in the root of the repository**, because the paths are relative to the current directory. For a document that is not below it, the path is that in its source, and `uriBaseId` is the name of the source.
- Without a verdict, `executionSuccessful` is `false`, and a notification has the reason. Such a log can miss findings, so do not take a finding that is gone as solved.
- The message holds the link in quotes. In a message of SARIF, braces are placeholders and `[text](address)` is a link. So `{` is written as `{{`, `}` as `}}` and `](` as `\](`.

### Long links

JSON and SARIF have at most 1000 characters of a link. A longer one has its first 997 characters and then `...`. Thousands of references can name one target of up to 64 KiB, so without this limit a small document could make a very large report.

A hostile document can still make a large one. The largest document that LoreCite reads has 4 MiB and room for about a million references. When all name one broken target of 1000 letters, the report has about 1.2 GB as JSON or SARIF, and 0.3 GB as text. When each character of the target needs a long escape, SARIF has about 12 GB, JSON 4 to 7 GB and the text 2 GB.

These numbers are for a short path. Each finding repeats the path of its document, in JSON twice and in SARIF with up to three characters for each byte. So a path of 4 KB with letters outside of ASCII can add about 8 GB to JSON and 12 GB to SARIF.

## Old findings

A baseline is a file with the findings that you accept for now. With it, only a new finding fails.

1. Write the file:

   ```sh
   lorecite --config lorecite.yaml check --write-baseline check-baseline.json
   ```

   It prints `baseline: 31 findings` and ends with exit code 0.
2. Read the file and commit it. A person can review it, because it has one entry for each link or field of a document.
3. Run the check with it, in CI and on your computer:

   ```sh
   lorecite --config lorecite.yaml check --baseline check-baseline.json
   ```

The path of the file is relative to the current directory. `check` uses no baseline that you do not name.

### What is new

An entry has the rule, the source, the path of the document, the link or the field, and a count. It has no line, so a text above an old finding does not make it new. The link is compared as the program reads it: in an HTML attribute, `&amp;` and `&#38;` are the same character, so both spellings are the same link. When the report shows a link or a path with other characters than the program read, the entry also has a `digest` of what it read. When a document has more equal findings than the count, the last ones are new.

**After you rename a document or change a broken link, its findings are new.** The same is true after you rename a source.

### What is fixed

An entry is fixed when the documents have fewer such findings than its count, for example after you repaired a link or switched off a rule. A fixed entry never fails the check:

```text
fixed: docs:guide.md: link-target: "setup.md"
documents: 14
unchecked links: 1
known findings: 30
fixed findings: 1
findings of documents not found: 2
findings: 0
Write the baseline again to remove what is fixed or not found.
```

- Only `--write-baseline` changes the file, and no entry expires. As long as a fixed entry is in the file, the same problem can come back without a failure. So write the baseline again after a repair. This also accepts all new findings, so look at them first.
- A fixed entry has the name of the source and the path in it. A number such as `(2)` at the end is the count when it is above 1.
- When the baseline has entries of a document that is missing or [hidden](visibility.md) now, the report only counts their findings as `not found`. It does not name them, and it does not say which of the two is true. The same is true for a document that you renamed.
- The baseline file itself can name a document that you hid later. Write it again, and remember that the history of Git keeps the old file.
- Without a verdict, the report has no fixed entry, because nobody can know what is fixed.

`--json` adds `known`, the number of known findings, `fixed`, the list of the fixed entries, and `not_found`, the number of findings of documents that are missing or hidden now. Without `--baseline`, all three are absent. `--sarif` has only the new findings: **the log does not show in any way that there are known ones**, so a tool that reads it can take them as solved.

### Writing the file

- `--write-baseline` does not go together with `--baseline`, `--json` or `--sarif`.
- It replaces only a baseline. It refuses another file, a link and a directory. When a merge broke the baseline, remove the file and write it again.
- It writes nothing when there is no verdict, or when the file would be larger than 16 MiB. When the file cannot be written, the old one is unchanged.
- On Linux and macOS, only its owner can read and write the new file.

## Rules

| Rule | Finding |
|---|---|
| `link-target` | A Markdown link, an image or an HTML link names a path that no visible document and no other file has. |
| `link-anchor` | The target exists, but it has no such heading, anchor or block. |
| `link-ambiguous` | More than one document has the name in the link. |
| `wikilink-target` | No visible document and no other file has the name in the wikilink. |
| `field-required` | A required field of the [front matter](#front-matter) is missing or empty. |
| `field-value` | A field of the front matter has a value that its rule does not allow. |

Each source can switch rules off, and can ignore the links to some paths:

```yaml
sources:
  - name: docs
    path: .
    include: ["docs/**", "README.md"]
    check:
      rules:
        link-anchor: false
      ignore_links: ["generated/**"]
```

- These settings count for the documents of the source with the link, and not for the source of the target.
- A pattern of `ignore_links` is compared with the path of the target in its source, see [patterns](configuration.md#include-and-exclude-patterns). For a wikilink that leads to no document, it is compared with the name in the link, or with the path from the root of the source when the name starts with `./` or `../`. A path that leaves the source is compared as it is written.
- **Use the root of the repository as `path`, and choose the documents with `include`.** A link to a file outside of all sources cannot be checked.

## Links

| Checked | Not checked |
|---|---|
| `[text](path)`, `[text][name]` with its definition, `![image](path)` | Web addresses, `mailto:` and every other scheme of two or more characters, `//host/path`, `<https://example.com>` |
| `<a href="path">`, `<img src="path">` | Targets with a placeholder of a template: `{{`, `{%`, `${`, or a `{` at the start |
| `[[note]]`, `![[note]]` in a source with [`syntax: obsidian`](configuration.md#obsidian-vaults) | Links in code, in comments and in the front matter, and all links in a `.txt` file |

- The path of a Markdown or an HTML link starts at the folder of the document. A path with a `/` at its start begins at the root of the source.
- The case of letters counts in such a path, also on a system where it does not count for files.
- A wikilink follows the [rules of `get`](reading.md#wikilinks), and can also start at the folder of the note. `[[../Rota]]` and `[[./Rota]]` always start there. They lead only to the file with this path, and never to an `id` or an alias. `[[crew/Rota]]` starts there when nothing fits it from the root. For a name with a folder, the source of the note comes before the other sources, and before an `id` or an alias. A `../` that leaves the source leads to nothing.
- In a source with `syntax: obsidian`, a Markdown link or image whose path does not exist follows the rules of a wikilink: the case of letters does not count, and `[text](../Rota)` opens `Rota.md`. So the check does not find each link that works in Obsidian and is broken on GitHub.
- A link to a hidden document, or to one that `exclude` leaves out, gives the same finding as a link to a missing one. When the link is right, use `ignore_links`.
- A document that no source has gives this finding too, for example `.github/CONTRIBUTING.md`: names that start with `.` are [left out](configuration.md#which-files-are-documents). Add a source with `path: .github` to check it and the links to it.
- A link to another file or to a directory is right when it exists. An empty directory, or one that has only hidden or excluded documents, counts as missing.
- A link out of all sources, through a symbolic link or into a submodule gives no finding, because nobody can know its target. `unchecked links` counts them.

The part after `#` of a wikilink follows the [rules of `get`](reading.md#wikilinks). For a Markdown or an HTML link, the source of the target decides:

| Source of the target | The part after `#` is |
|---|---|
| Without `syntax` | An anchor as GitHub makes it from a heading, also from one in HTML such as `<h2>`, with `-1`, `-2` and so on for a repeated one, or an `id` or `<a name>` in the document. The case of letters does not count. The prefix `user-content-` of GitHub is allowed. |
| `syntax: obsidian` | The same, or a heading or a block as in [`get`](reading.md). |

These are always right: `#`, `#top`, line numbers such as `#L10`, text fragments after `:~:`, and every part after `#` for a file that is not Markdown. The locators of LoreCite are no anchors, because a repeated heading has another number on GitHub.

## Front matter

`check.front_matter` is a list of rules for the fields of documents:

```yaml
sources:
  - name: docs
    path: docs
    check:
      front_matter:
        - include: ["runbooks/**"]
          exclude: ["runbooks/old/**"]
          fields:
            owner: {required: true}
            status: {required: true, allow: [draft, active]}
            reviewed: {pattern: '\d{4}-\d{2}-\d{2}'}
```

`include` and `exclude` choose the documents, as they do for a source. A document has to pass every entry that chooses it. A field needs at least one of these keys:

| Key | The rule |
|---|---|
| `required` | With `true`, the field must have a value. |
| `allow` | Each value must be one of these, with the same case of letters. |
| `pattern` | Each value must match this [Go regular expression](https://pkg.go.dev/regexp/syntax) as a whole. |

- A value is compared as it is written, without spaces around it: `2026-01-31` and `007` need no quotes in the document. In `allow`, write such a value in quotes. Every item of a list is a value.
- A field with a mapping or a list of lists as its value is a `field-value` finding.
- An empty field is right when it is not required.
- The name is the key in the file. A [profile](configuration.md#profiles) changes nothing here. Two keys that differ only in the case of letters, such as `Owner` and `owner`, are one field.
- An entry gives at most one finding for each field. The line is that of the key, or 1 for a missing field.
- A document with front matter that cannot be read has no finding. It makes the check incomplete.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | All documents were read, and there is no finding, or no new one with `--baseline`. With `--write-baseline`: the file was written. |
| 1 | All documents were read, and there is at least one finding, or a new one with `--baseline`. |
| 2 | The command line is wrong. |
| 3 | There is no verdict: a document or a source could not be read, there is no visible document, the configuration or the baseline has an error, the output or the baseline could not be written, or a signal ended the check. |

With an unreadable document, the report still has the findings of the others, and its last line is `status: incomplete`. `index` names the documents that it cannot read. A note with too much text in one block for the parser makes the check incomplete too. `index` does not name it, but `check` does, on the standard error output.

## In CI

A job can run the check for each pull request, because each finding ends it with an error. Add `--baseline` for a repository with [old findings](#old-findings). The example installs LoreCite from PyPI, which works from the first release on.

```yaml
- run: pipx install lorecite
- run: lorecite --config lorecite.yaml check
```

The runners of GitHub have `pipx`. Pin the version of LoreCite with `lorecite==VERSION`, so that a new release does not change the result of the job.

The policy in this configuration has to allow the audiences and the statuses of your documents. Else each link from a visible document to a [hidden](visibility.md) one is a finding.

To give the findings to another tool, write them to a file with `check --sarif > check.sarif`. The step that uploads the file must also run after exit code 1, because the check then ends its own step with an error. After exit code 3, the file can be empty or cut.

This repository checks its own documentation in CI too, with [lorecite.yaml](../lorecite.yaml).

A source with `git: true` is read from the [commit](configuration.md#git-sources) that is checked out. When there are changes that are not committed, also of an image or another file, `check` says so on the standard error output and still reads the commit. A file that Git ignores and a submodule are no such changes. For this it runs `git status`, as `index` does, which can start a filter from your Git configuration, see [Git sources](configuration.md#git-sources). To check a text before you commit it, use a source without `git: true`.
