# Connect a client

An MCP client can start the server itself and talk to it on standard input and output. This is the simple way for one computer. Many clients can also use one server [over HTTP](http.md).

Build the index first, because the server does not build it. A running server uses a new index at once. Use absolute paths: a client starts the server in a directory that you do not choose. In each entry below, replace

- `/path/to/lorecite` with the program. `command -v lorecite` prints its path when it is installed.
- `/path/to/lorecite.yaml` with your configuration.

For HTTP, each client takes the token from the environment variable `LORECITE_TOKEN`, so the token is in no file of settings. Set the variable before you start the client:

```sh
export LORECITE_TOKEN="$(cat ~/.lorecite-token)"
```

## Claude Code and Visual Studio Code

Both read `.mcp.json` in the root of a project, see the documentation of [Claude Code](https://code.claude.com/docs/en/mcp) and of [Visual Studio Code](https://code.visualstudio.com/docs/agents/reference/mcp-configuration):

```json
{
  "mcpServers": {
    "lorecite": {
      "type": "stdio",
      "command": "/path/to/lorecite",
      "args": ["--config", "/path/to/lorecite.yaml", "mcp"]
    }
  }
}
```

In Claude Code, this command adds the same server, without a file in the project:

```sh
claude mcp add lorecite -- /path/to/lorecite --config /path/to/lorecite.yaml mcp
```

Run it in the directory of the project where you use Claude Code, because the server is added only for this project. With `claude mcp add --scope user` and the same rest, it is there in all your projects. When the project already has an entry with this name, for example the one of the quickstart, remove it first with `claude mcp remove lorecite`.

Over HTTP:

```json
{
  "mcpServers": {
    "lorecite": {
      "type": "http",
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {"Authorization": "Bearer ${LORECITE_TOKEN}"}
    }
  }
}
```

## Cursor

[Cursor](https://cursor.com/docs/context/mcp) reads `.cursor/mcp.json` in a project. The entry for standard input and output is the same as above. Over HTTP, the variable has another form:

```json
{
  "mcpServers": {
    "lorecite": {
      "url": "http://127.0.0.1:8080/mcp",
      "headers": {"Authorization": "Bearer ${env:LORECITE_TOKEN}"}
    }
  }
}
```

## Codex

[Codex](https://learn.chatgpt.com/docs/extend/mcp) reads the file `config.toml` in `~/.codex`:

```toml
[mcp_servers.lorecite]
command = "/path/to/lorecite"
args = ["--config", "/path/to/lorecite.yaml", "mcp"]
```

Over HTTP:

```toml
[mcp_servers.lorecite]
url = "http://127.0.0.1:8080/mcp"
bearer_token_env_var = "LORECITE_TOKEN"
```

## OpenCode

[OpenCode](https://opencode.ai/docs/mcp-servers/) reads `opencode.json` in the root of a project. This is the form of its version 2:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "lorecite": {
        "type": "local",
        "command": ["/path/to/lorecite", "--config", "/path/to/lorecite.yaml", "mcp"]
      }
    }
  }
}
```

Over HTTP:

```json
{
  "$schema": "https://opencode.ai/config.json",
  "mcp": {
    "servers": {
      "lorecite": {
        "type": "remote",
        "url": "http://127.0.0.1:8080/mcp",
        "oauth": false,
        "headers": {"Authorization": "Bearer {env:LORECITE_TOKEN}"}
      }
    }
  }
}
```

## Test the server without a client

The [MCP Inspector](https://github.com/modelcontextprotocol/inspector) needs Node.js. This command starts the server and lists its tools:

```sh
npx @modelcontextprotocol/inspector --cli --method tools/list -- /path/to/lorecite --config /path/to/lorecite.yaml mcp
```

Keep the `--`: without it, the Inspector takes `--config` as its own option.

## When it does not work

- **The client shows an error, or no server.** Run the command of the entry in a shell. It must wait for input and print no error. Ctrl-C ends it.
- **The tools answer that the index is not ready.** Run `lorecite --config /path/to/lorecite.yaml doctor`. It says what is wrong and what to do next.
- **A document is missing.** The policy can hide it, see [visibility](visibility.md), or the document changed after the last `index`.
- **Status 401 over HTTP.** The client did not send the right token. Start the client again after you set the variable.

Then give the agent [the skill](skill.md). It tells the agent to search first and to read only one section.
