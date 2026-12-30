# Configuration

The program reads `knowledge-guard.yaml` in the current directory, or the file after `--config`:

```yaml
index: index.db
sources:
  - name: handbook
    path: ../handbook
    git: true
  - name: vault
    path: ./notes
policy:
  allow_audiences: [crew]
  status: {allow: [active], required: false}
  sensitivity: {allow: [public], required: true}
  source_class: {allow: [curated]}
```

| Key | Meaning |
|---|---|
| `index` | The index file. The program replaces it with each `index`, so it cannot be a directory, a link, the configuration file or a file that is not a database. |
| `sources` | At least one source of documents. |
| `sources[].name` | The name in citations: `a-z`, `0-9`, `_` and `-`, with a letter or a digit first. Each name is used once. |
| `sources[].path` | A directory. |
| `sources[].git` | `true` reads the documents from Git, see below. The default is `false`. |
| `policy` | Which documents a reader can see, see [visibility](visibility.md). |
| `policy.allow_audiences` | The allowed audiences. The default is none. |
| `policy.status`, `policy.sensitivity`, `policy.source_class` | `allow` is the list of allowed values. With `required: true`, a document without a value is hidden. The defaults are no value and `false`. |

A relative path starts at the directory of the configuration file. A link in the path of the index or of a source is refused when it lies in a Git checkout, because a commit could lead it to other files. Each search checks the path of the index again. Other links are followed. An unknown or repeated key is an error. A list must be written as a list, also with one value. Write a value that looks like a number, a date or a boolean in quotes.

After a change of `sources` or `policy`, run `index` again: a search refuses an index that was built with other values. Then start a running MCP server again, because it reads the configuration only at its start.

The configuration file has no settings for [MCP over HTTP](http.md). Its address, token and origins come from flags and from the environment variable `KNOWLEDGE_GUARD_TOKEN`.

## Which files are documents

- Files that end with `.md`, `.markdown`, `.mdx` or `.txt`, in upper or lower case, in the directory and everything below it. For a source without `git: true`, this includes a submodule or another checkout below the directory.
- Front matter at the start of a file counts in all of these formats, so an audience in a `.txt` file hides it too. A `.txt` file that starts with a line `---` for another reason can be hidden, because the program cannot tell the two apart.
- Files and directories with a name that starts with `.` are left out, and so are symbolic links. A source with `git: true` also leaves out submodules.
- These files are skipped: a file larger than 4 MiB, and a file whose path a citation cannot hold, for example one with `#`, `\` or a control character. `index` prints each skipped file with the reason on the standard error output, and each answer then has `index_incomplete: true`.

## Git sources

With `git: true`, the program reads the documents from the commit that `HEAD` names, and not from the working tree. So each citation names a commit that really holds the text. **A change that you did not commit is not in the index.**

The path must be in a work tree, so a bare repository is refused. It can be a subdirectory of the repository. The paths in citations are then relative to this subdirectory. The program needs `git` in `PATH`. It ignores the environment variables that start with `GIT_`, does not write to the repository and does not use the network. A file whose content is missing in a partial clone is skipped. With a Git version before 2.45, the build ends with an error instead. Repositories with SHA-256 object names are not supported.

## Exit codes

| Code | Meaning |
|---|---|
| 0 | Success. `index` also ends with 0 when it skipped files, and `mcp` when a signal ends it. |
| 1 | Failure. The standard error output has the reason. |
| 2 | The command line is wrong. |
