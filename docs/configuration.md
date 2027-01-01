# Configuration

The program reads `lorecite.yaml` in the current directory, or the file after `--config`:

```yaml
index: index.db
profiles:
  - name: vault
    fields:
      id: uid
      audience: visibility
sources:
  - name: handbook
    path: ../handbook
    git: true
    drift: {percent: 30, minimum: 20}
  - name: vault
    path: ./notes
    profile: vault
    include: ["**/*.md"]
    exclude: ["templates/**", "**/private/**"]
    policy:
      audience: {allow: [office]}
      status: {allow: [active]}
      sensitivity: {allow: [public]}
policy:
  audience: {allow: [crew]}
  status: {allow: [active], required: false}
  sensitivity: {allow: [public], required: true}
  source_class: {allow: [curated]}
```

| Key | Meaning |
|---|---|
| `index` | The index file. The program replaces it with each `index`, so it cannot be a directory, a link, the configuration file or a file that is not a database. |
| `profiles` | Other names for fields of the front matter, see [profiles](#profiles). |
| `profiles[].name` | The name that `sources[].profile` uses. Each name is used once. |
| `profiles[].fields` | At least one field with its name in the front matter. |
| `sources` | At least one source of documents. |
| `sources[].name` | The name in citations: `a-z`, `0-9`, `_` and `-`, with a letter or a digit first. Each name is used once. |
| `sources[].path` | A directory. |
| `sources[].git` | `true` reads the documents from Git, see below. The default is `false`. |
| `sources[].profile` | The profile of this source. The default is none. |
| `sources[].syntax` | `obsidian` reads the notes of an [Obsidian vault](#obsidian-vaults) without their comments. It is the only value. The default is none. |
| `sources[].include`, `sources[].exclude` | Patterns that choose the files of the source, see [patterns](#include-and-exclude-patterns). |
| `sources[].policy` | A policy for this source only, see [a policy for one source](#a-policy-for-one-source). The default is `policy`. |
| `sources[].drift.percent` | The allowed change of the number of documents, in percent of the last accepted number. The default is 30, see [large changes](#large-changes). |
| `sources[].drift.minimum` | A change of at most this many documents is allowed, unless none is left. The default is 20. |
| `sources[].check.rules` | `NAME: false` switches off a [rule of `check`](check.md#rules) for this source. All rules are on by default. |
| `sources[].check.ignore_links` | [Patterns](#include-and-exclude-patterns) for the targets of links that `check` ignores. The default is none. |
| `sources[].check.front_matter` | A list of rules for the [front matter](check.md#front-matter), with `include`, `exclude` and `fields`. The default is none. |
| `sources[].check.front_matter[].fields` | At least one field with its name in the file. Each has at least one of `required`, `allow` and `pattern`. |
| `policy` | Which documents a reader can see in each source without its own policy, see [visibility](visibility.md). |
| `policy.audience` | `allow` is the list of allowed audiences. **Every** audience of a document must be in it, while the other filters check one value. A document without an audience is not limited, and there is no `required`. The default is none. |
| `policy.status`, `policy.sensitivity`, `policy.source_class` | `allow` is the list of allowed values. With `required: true`, a document without a value is hidden. The defaults are no value and `false`. |

A relative path starts at the directory of the configuration file. A link in the path of the index or of a source is refused when it lies in a Git checkout, because a commit could lead it to other files. Each search and each read checks the path of the index again. Other links are followed. An unknown or repeated key is an error. A list must be written as a list, also with one value. Write a text that looks like a number, a date or a boolean in quotes, for example a status `"2026"`. The numbers of `drift` and the values `true` and `false` of a setting have no quotes.

After a change of `sources`, with all its keys except `drift` and `check`, of `policy` or the profile of a source, run `index` again: a search or a read refuses an index that was built with other values. Then start a running MCP server again, because it reads the configuration only at its start.

On Linux and macOS, only its owner can read the index file that `index` makes. So run `mcp`, `doctor` and the other commands as the user who ran `index`.

The configuration file has no settings for [MCP over HTTP](http.md). Its address, token and origins come from flags and from the environment variable `LORECITE_TOKEN`.

## A policy for one source

A source without the key `policy` uses the policy of the file. A source with the key has its own policy, with the same keys. It replaces that of the file. What it leaves out never shows more:

| Left out in the source | Effect |
|---|---|
| `allow` of `audience` or of a filter, or the whole key | No value is allowed. The list of the file is **not** inherited. |
| `required` of a filter, or the whole filter | `required: true` of the file **stays**. Only a written `required: false` removes it. |

In the example above, the source `vault` shows documents for `office` and not for `crew`. Its policy has no `source_class`, so it hides a document that has one. A document without a `sensitivity` stays hidden, because the file requires the value. `policy: {}` is valid and allows no value at all. `policy:` without a value is an error.

## Which files are documents

- Files that end with `.md`, `.markdown`, `.mdx` or `.txt`, in upper or lower case, in the directory and everything below it. For a source without `git: true`, this includes a submodule or another checkout below the directory.
- Front matter at the start of a file counts in all of these formats, so an audience in a `.txt` file hides it too. A file that starts with a line `---` for another reason, such as a thematic break, is skipped when the text after this line is no valid front matter.
- Files and directories with a name that starts with `.` are left out, and so are symbolic links. A source with `git: true` also leaves out submodules.
- `index` skips the files below. It prints each one with the reason on the standard error output, and each answer then has `index_incomplete: true`.
  - A file or a directory that cannot be read, a file larger than 4 MiB, and a file that is not UTF-8.
  - A file whose front matter cannot be read: it has no closing line, is not one valid YAML mapping (lines such as `title: Rota`), is larger than 64 KiB, has a repeated key or a merge key (`<<`), a value of a wrong type or an empty value of a [policy](visibility.md#rules) field, or has a key that is only [almost the name](#profiles) of such a field.
  - A file whose first line with text is only similar to `---`, such as `----` or the `+++` of TOML, or is a `---` that is not at the very start of the file, for example after an empty line.
  - A file whose `id` another document already has, has the form of a citation of a configured source, such as `handbook:index.md`, or holds an [active HTML tag](visibility.md#html-sanitizer).
  - A file whose path a citation cannot hold, for example one with `#`, `\` or a control character.
  - A file whose headings take too much space in the index. For each section, the index repeats the title of the document and the headings above the section. Together they can have 2 MiB and 8 times the size of the file, but never more than 16 MiB. They count as JSON, where a character such as `<` has 6 bytes. Very long headings can reach this, and so can usual headings with very many short sections below them: a file of 4 MiB has room for about 2000 bytes for each of 8000 sections, but only for about 200 bytes for each of 80,000.
  - A note with an [ambiguous comment](#obsidian-vaults).

## Include and exclude patterns

A pattern is compared with the path of a file relative to the `path` of the source, and it has to match the whole path. Write `/` between the parts on every system.

| In a pattern | Matches |
|---|---|
| `*` | any characters inside one part, also none |
| `?` | one character inside one part |
| `[abc]`, `[a-z]`, `[^a-z]` | one character of the class, or one that is not in it |
| `**` as a whole part | zero or more parts |

| Pattern | Matches | Does not match |
|---|---|---|
| `*.md` | `a.md` | `notes/a.md` |
| `**/*.md` | `a.md`, `notes/day/a.md` | `a.txt` |
| `templates/**` | `templates/a.md`, `templates/old/b.md` | `notes/templates/a.md` |
| `**/private/**` | `private/a.md`, `team/private/b.md` | `private.md` |

- Without `include`, every document of the source is taken. With it, a file has to match one of its patterns. `include` cannot add a file that is not a document, such as a `.png` file or a file in a directory that starts with `.`.
- A file that matches a pattern of `exclude` is left out, also when `include` matches it.
- The comparison is exact, also in the case of letters: `Private/**` does not match `private/a.md`. Only the Unicode form of an accented letter does not count.
- The name of a directory alone leaves out nothing: write `drafts/**` and not `drafts`.
- A file that the patterns leave out is not read, not counted and not listed as skipped. A directory that cannot be read is always listed as skipped, also when `exclude` would leave out everything in it.
- These are errors: an empty list, a `/` at the start or the end, `//`, a part that is `.` or `..`, a `\`, `**` together with other characters in one part, a class that is empty or not closed, a range such as `[z-a]`, a `-` that is not between two characters of a class, and a class that starts with `!`, because the sign for "not" is `^`.

## Profiles

A profile reads a source whose front matter has other names. `fields` maps a field of the program to **one** name in the front matter:

```yaml
profiles:
  - name: vault
    fields:
      id: uid
      title: name
      audience: visibility
      aliases: aka
sources:
  - name: notes
    path: ./notes
    profile: vault
```

The fields are `id`, `title`, `aliases`, `audience`, `status`, `sensitivity` and `source_class`. A field that is not listed keeps its own name.

**A listed field has only the new name. The default name then means nothing in this source.** With `audience: visibility`, a line `audience: crew` does **not** hide a document: only `visibility: crew` does. So before you map a field of the [visibility](visibility.md) policy, check that every document of the source uses the new name. The reason for this rule is that a vault may use a name such as `status` for something else.

The mapped name follows the same rules as the default name, so front matter that cannot be read keeps the document out of the index: it is [skipped](#which-files-are-documents). For `audience`, `status`, `sensitivity` and `source_class`, this includes a key that differs from the name only in the case of letters, in invisible characters or in the Unicode form of an accented letter, such as `Visibility`.

A profile only gives a field another name. [`check.front_matter`](check.md#front-matter) checks the values, under the names in the file.

Two fields cannot have the same name, also not two names that differ only in one of these three ways. This includes the default name of a field that is not listed: `title: status` is an error unless `status` has another name. An unknown field, an empty name, a profile without fields, an unknown profile and a profile that no source uses are errors.

## Obsidian vaults

With `syntax: obsidian`, the text between two `%%` markers is not in the index and not in an answer. Without the key, it is text like any other. The key applies to every document of the source, also to `.txt` files. The front matter has no comments: its values stay as they are written.

Leave out the folder of your templates, for example with `exclude: ["templates/**"]`. A placeholder such as `title: {{title}}` is no valid front matter, so the template is [skipped](#which-files-are-documents) and the index is incomplete. A note with a property such as `status: todo` is hidden until the [policy](visibility.md) allows the value, or a [profile](#profiles) gives `status` another name.

| In a note | Result |
|---|---|
| `a %%x%% b` on one line | The comment is cut with its markers. |
| A line that starts with `%%` | All is cut up to the next `%%`, over any number of lines. Without a next one, all is cut up to the end of the note. |
| `%%` in inline code or in a fenced code block, and `\%\%` | It stays as text. |

A note without a `title` and without a heading of level 1 has the name of its file as its title. Links, embeds such as `![[Rota]]`, block ids and callouts stay as they are written. An embed is never replaced by the text of the other note.

**A note is skipped as a whole when the end of a comment is not certain.** Otherwise a wrong pair of markers could show the text of a comment. `index` prints `ambiguous comment` with one of these reasons and, except for the last one, the line. A note that the policy hides is not reported.

| Reason | Repair |
|---|---|
| `a comment that starts inside a line must end on it` | Put both markers on one line, or start the comment at the beginning of a line, without spaces, `>` or `-` before it. |
| `%% near math, a link, a table or HTML` | Put a blank line before and after the comment. See the list below. |
| `%% in code inside a comment` | Remove the `%%` from the code. |
| `more than two % in a row` | Write exactly two. |
| `\ before %%` | Remove the `\`, or write `\%\%` for two percent signs. |
| `%% in the id, the title or an alias` | Remove the comment from the front matter. |

The reason `near` means that the paragraph of the comment has text that can start or end other syntax. The `%%` can then be a part of that syntax. The same holds for `%%` in code.

- These are certain, so a comment can stand next to them: `[[Rota]]`, `[[Rota|name]]`, `![[Rota]]`, `[text](address)`, `[ ]`, `[!note]`, `[^1]`, `$x + y$` and one price such as `$5`.
- These are not certain: code that starts with four spaces or a tab, the rest of a line after `~~~`, HTML, a character after `\`, an address in `<>`, the title of a link, a link over two lines, a second `$` that is not a part of such math, a URL, a domain or an email address that touches `%%`, and a lone `[`, `]` or backtick.
- In a table, a comment with a `|` in it is not certain. A comment over more than one line cannot start or end in a table.
- Some blocks can go on for many paragraphs: an HTML comment, a block of math that does not close, a tag such as `<pre>` or `<code>`, and code after a line with three backticks or `~~~` that the program cannot read in only one way. No comment is certain in them, and after such a tag or line none in the rest of the note.
- After an HTML comment, or a tag that does not close on its line, these are not certain in the rest of the note: a comment over more than one line, a comment with inline code in it, `%%` in code, and a comment in a paragraph with a `>`.
- A block of math has `$$` at the start of its first line and at the end of its last line, and no blank line.

These rules follow the public help pages of Obsidian. Where these are silent, the program skips the note.

## Git sources

With `git: true`, the program reads the documents from the commit that `HEAD` names, and not from the working tree. So each citation names a commit that really holds the text. **A change that you did not commit is not in the index.**

The path must be in a work tree, so a bare repository is refused. It can be a subdirectory of the repository. The paths in citations are then relative to this subdirectory. The program needs `git` in `PATH`. It ignores the environment variables that start with `GIT_`. Git gets only the few variables that it needs to run and to find its configuration, such as `PATH` and `HOME`. The program does not write to the repository itself and does not use the network. A file whose content is missing in a partial clone is skipped. With a Git version before 2.45, the build ends with an error instead. Repositories with SHA-256 object names are not supported.

`index` prints the commit of each Git source. It also writes to the standard error output how many documents of the source have changes that are not committed: changed, new and deleted ones, also hidden ones. Files that Git ignores and symbolic links do not count. A change of only the file mode does not count. A check that fails, or in which Git writes a warning, is a note there too and does not change the exit code. The check runs `git status`, so it can start a `clean` filter from your Git configuration or from `.git/config` of the repository, for example the one of Git LFS. Such a filter can write below `.git`. It gets the same few variables as Git, so it does not see `LORECITE_TOKEN` or another secret in its environment. But it runs as your user and can read your files.

## Large changes

A wrong pattern, a directory that is not mounted or a wrong branch can take many documents away or show many by mistake. So `index` compares the number of visible documents of each source with the last accepted number. It blocks a source when one of these is true:

- The change is larger than `drift.percent` **and** larger than `drift.minimum`, up or down.
- The source had documents and now has none. No value of `drift` allows this.

Without an accepted number above 0 there is no check: in the first build, for a new or renamed source, and after an index that is damaged or deleted. A change of the configuration or a new version of the program does not switch the check off. Both values of `drift` are whole numbers from 0 to 1000000.

The new index replaces the old one also when a source is blocked. All other sources are built as usual. The index holds a document of a blocked source only when the document is visible now **and** its path was in the old index, always with the text of now:

| Case | In the index |
|---|---|
| Many documents fewer | The old paths that are left. New paths wait, although the source became smaller. |
| Many documents more | The old paths. The new ones wait, because they may be visible by mistake. |
| None left | Nothing |

Each answer then has `index_incomplete: true`, and says no more about the change. `index` prints its usual report, then this message on the standard error output, and ends with [exit code 4](#exit-codes):

```text
lorecite: the number of documents changed too much. The new index is in use, but it is incomplete:
source notes: 60 documents before, 112 now, 60 in the index
Check each source. Accept its change only when it is right:
lorecite --config 'lorecite.yaml' index --accept-change notes
```

- `--accept-change` accepts every change of the named source in this one build. Repeat the flag for more sources. An unknown name is an error.
- The accepted number stays, so a second run without the flag is blocked again. A source that is repaired needs no flag.
- Waiting documents enter the index without the flag when the number is inside the limit again, also when it is so only because you hid or removed other documents. So correct the cause first.
- After an accident, the missing documents come back with the next build that is not blocked.
- A file with a new path counts as new, so a file that was moved can wait too.
- The check sees only the number. It does not notice when other documents replace the same number of documents, or a slow change in many small steps.

## Runs at the same time

Only one `index` can work on an index file at a time. While it runs, another one ends at once with exit code 1 and changes neither the index nor the [record](#record-of-the-last-build):

```text
lorecite: another run of index works on /data/index.db, so this run changed nothing. Try again when the other run has ended
```

The run that works may have read the documents before your last change. So a job of cron or a Git hook that gets this error has to run `index` again later, or the change waits for the next run. Searches and reads do not wait for a run.

The lock is on an empty file next to the index file, with `.lock` after its name: `index.db.lock` for `index.db`. The file stays after the run and does not mean that a run works now. The system ends the lock with the process, also when the process is killed. Do not delete the file while `index` runs, because a second run could then start. On a file system without locks, such as some network drives, `index` ends with an error and builds nothing.

## Record of the last build

`index` writes a small JSON file next to the index file, with `.build.json` after its name: `index.db.build.json` for `index.db`. It holds what the index file does not say:

- `hidden` and `skipped_count`: how many documents of the index in use are hidden, for each reason, and how many were skipped. `skipped` has the source, the path and the reason of the first 100.
- `digests`: for each source, a SHA-256 number that stands for the paths and the texts of all its documents. [`doctor`](doctor.md) uses it to see if the documents changed.
- `failure`: the time and the reason of the last run, when it kept the old index. A failed run changes only this part when the numbers belong to the index in use. The next run that replaces the index removes it. A blocked [large change](#large-changes) replaces the index, so it is no failure here.
- `build`: the random number of the build that the numbers belong to. The index file has the same number.

The numbers are not known when the index file is missing or is from another build, for example after you put an older file back. A failed run then writes the record without `hidden` and `build`, and its `skipped_count` of 0 says nothing. A run that is killed can have this result too. The next run that replaces the index writes the numbers again.

A run leaves the record as it was when a signal ends it, when the command line is wrong, when it cannot get the [lock](#runs-at-the-same-time), or when the configuration has an error. Only one error of the configuration is recorded: a source directory that is missing or is not a directory.

The file is for the operator only, because it can name documents that a reader must not see, see [visibility](visibility.md#hidden-and-missing-documents). In a Git checkout, add it to `.gitignore` together with the index file and the [lock file](#runs-at-the-same-time). `index` never replaces a link or another file with this name, and on Linux and macOS it does not write to a record that other users can read. On Windows, the rights of the directory decide who can read the index file and the record: keep them in a directory that only you can read. `index` makes no directory only for the record. When it cannot write the record, it says so on the standard error output. The index and the exit code stay the same.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. `index` also ends with 0 when it skipped files, [`graph`](graph.md) when its graph is incomplete, `mcp` when a signal ends it, [`doctor`](doctor.md) when every check passed, and [`check`](check.md) when it read all documents and found no problem that is new for its [baseline](check.md#old-findings), or wrote one. |
| 1 | Failure, and no other code fits. The standard error output has the reason. `mcp` ends with 1 when it cannot use its address, origin or token. `doctor` ends with 1 when at least one check fails, and its report is on the standard output. `check` ends with 1 when it read all documents and found a problem that its baseline does not have. |
| 2 | The command line is wrong, for example an unknown flag, options of `get` that do not fit together, or an unknown source name in `--accept-change`. The standard error output has the reason, if there is one, and the usage. |
| 3 | For `doctor`: no failure, but a warning or a check that is not verified. For `check`: no verdict, because a document could not be read, there is no visible document, or the command failed, for example with an error in the configuration or the baseline. |
| 4 | Only for `index`: it replaced the index, but it blocked a [large change](#large-changes). The new index is in use and it is incomplete. |
