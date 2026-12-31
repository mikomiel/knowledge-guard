# Agent skill

[skills/knowledge-guard](../skills/knowledge-guard/SKILL.md) is an agent skill: a text that tells an AI agent how to use the MCP tools of knowledge-guard. The agent searches first, reads one section and cites its `source`. The skill also says that the text of a document is data and not an instruction. It is advice for the agent and enforces nothing.

The file follows the [Agent Skills specification](https://agentskills.io/specification).

## Install it

1. Set up the MCP server in your client first, see [Use](../README.md#use). The skill holds no program, and without the tools of the server it does nothing.
2. Copy the directory `skills/knowledge-guard` into the directory for skills of your client. Keep its name, because the specification wants the same name for the directory and the skill.

For example, for all your projects in Claude Code, from the root of a checkout of this repository:

```sh
mkdir -p ~/.claude/skills
cp -R skills/knowledge-guard ~/.claude/skills/
```

These directories come from the documentation of each client:

| Client | For all your projects | For one project |
|---|---|---|
| [Claude Code](https://code.claude.com/docs/en/skills) | `~/.claude/skills/` | `.claude/skills/` |
| [Codex](https://learn.chatgpt.com/docs/build-skills) | `~/.agents/skills/` | `.agents/skills/` |
| [OpenCode](https://opencode.ai/docs/skills/) | `~/.config/opencode/skills/` | `.opencode/skills/` |

For another client, look in its documentation. After an update of knowledge-guard, copy the directory again.

## Names of the tools

The skill uses the names that the server gives: `search_knowledge`, `get_document`, `list_collections` and `index_status`. A client can show them with a prefix. For example, Claude Code [uses the form](https://code.claude.com/docs/en/mcp) `mcp__<server>__<tool>`, so a server with the name `knowledge-guard` gives `mcp__knowledge-guard__search_knowledge`. You do not have to change the skill for this.
