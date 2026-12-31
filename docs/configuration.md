# Configuration

The program reads `knowledge-guard.yaml` in the current directory, or the file after `--config`:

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
  - name: vault
    path: ./notes
    profile: vault
    include: ["**/*.md"]
    exclude: ["templates/**", "**/private/**"]
    policy:
      allow_audiences: [office]
      status: {allow: [active]}
      sensitivity: {allow: [public]}
policy:
  allow_audiences: [crew]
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
| `sources[].include`, `sources[].exclude` | Patterns that choose the files of the source, see [patterns](#include-and-exclude-patterns). |
| `sources[].policy` | A policy for this source only, see [a policy for one source](#a-policy-for-one-source). The default is `policy`. |
| `policy` | Which documents a reader can see in each source without its own policy, see [visibility](visibility.md). |
| `policy.allow_audiences` | The allowed audiences. The default is none. |
| `policy.status`, `policy.sensitivity`, `policy.source_class` | `allow` is the list of allowed values. With `required: true`, a document without a value is hidden. The defaults are no value and `false`. |

A relative path starts at the directory of the configuration file. A link in the path of the index or of a source is refused when it lies in a Git checkout, because a commit could lead it to other files. Each search and each read checks the path of the index again. Other links are followed. An unknown or repeated key is an error. A list must be written as a list, also with one value. Write a value that looks like a number, a date or a boolean in quotes.

After a change of `sources`, `policy`, `sources[].policy` or the profile of a source, run `index` again: a search or a read refuses an index that was built with other values. Then start a running MCP server again, because it reads the configuration only at its start.

The configuration file has no settings for [MCP over HTTP](http.md). Its address, token and origins come from flags and from the environment variable `KNOWLEDGE_GUARD_TOKEN`.

## A policy for one source

A source without the key `policy` uses the policy of the file. A source with the key has its own policy, with the same keys. It replaces that of the file. What it leaves out never shows more:

| Left out in the source | Effect |
|---|---|
| `allow_audiences`, or `allow` of a filter | No value is allowed. The list of the file is **not** inherited. |
| `required` of a filter, or the whole filter | `required: true` of the file **stays**. Only a written `required: false` removes it. |

In the example above, the source `vault` shows documents for `office` and not for `crew`. Its policy has no `source_class`, so it hides a document that has one. A document without a `sensitivity` stays hidden, because the file requires the value. `policy: {}` is valid and allows no value at all. `policy:` without a value is an error.

## Which files are documents

- Files that end with `.md`, `.markdown`, `.mdx` or `.txt`, in upper or lower case, in the directory and everything below it. For a source without `git: true`, this includes a submodule or another checkout below the directory.
- Front matter at the start of a file counts in all of these formats, so an audience in a `.txt` file hides it too. A `.txt` file that starts with a line `---` for another reason can be hidden, because the program cannot tell the two apart.
- Files and directories with a name that starts with `.` are left out, and so are symbolic links. A source with `git: true` also leaves out submodules.
- These files are skipped: a file larger than 4 MiB, a file whose `id` has the form of a citation of a configured source, such as `handbook:index.md`, and a file whose path a citation cannot hold, for example one with `#`, `\` or a control character. `index` prints each skipped file with the reason on the standard error output, and each answer then has `index_incomplete: true`.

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

The mapped name follows the same rules as the default name. A value of a wrong type, a repeated key, an empty value of a policy field and front matter that cannot be read hide the document. For `audience`, `status`, `sensitivity` and `source_class`, a key that differs from the mapped name only in the case of letters, in invisible characters or in the Unicode form of an accented letter, such as `Visibility`, hides the document too.

Two fields cannot have the same name, also not two names that differ only in one of these three ways. This includes the default name of a field that is not listed: `title: status` is an error unless `status` has another name. An unknown field, an empty name, a profile without fields, an unknown profile and a profile that no source uses are errors.

## Git sources

With `git: true`, the program reads the documents from the commit that `HEAD` names, and not from the working tree. So each citation names a commit that really holds the text. **A change that you did not commit is not in the index.**

The path must be in a work tree, so a bare repository is refused. It can be a subdirectory of the repository. The paths in citations are then relative to this subdirectory. The program needs `git` in `PATH`. It ignores the environment variables that start with `GIT_`, does not write to the repository itself and does not use the network. A file whose content is missing in a partial clone is skipped. With a Git version before 2.45, the build ends with an error instead. Repositories with SHA-256 object names are not supported.

`index` prints the commit of each Git source. It also writes to the standard error output how many documents of the source have changes that are not committed: changed, new and deleted ones, also hidden ones. Files that Git ignores and symbolic links do not count. A change of only the file mode does not count. A check that fails, or in which Git writes a warning, is a note there too and does not change the exit code. The check runs `git status`, so it can start a `clean` filter from your Git configuration or from `.git/config` of the repository, for example the one of Git LFS. Such a filter can write below `.git`.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. `index` also ends with 0 when it skipped files, and `mcp` when a signal ends it. |
| 1 | Failure. The standard error output has the reason. |
| 2 | The command line is wrong. |
