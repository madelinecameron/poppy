# MCP server

`poppy mcp` serves fleet state over the Model Context Protocol, so an AI agent
on any machine can answer questions about all of them. The server is read-only.

| Tool | Returns |
|------|---------|
| `fleet_status` | Every machine, when it last reported, and its dirty, unpushed, at-risk, and backed-up counts |
| `dirty_trees` | Uncommitted work across all machines, oldest first |
| `triage` | One proposed next action per repository with stranded work, with the reason and the commands to run. Proposes only |
| `find_work` | Where a repository or branch exists |
| `repo_state` | The full state of one repository |
| `snapshot_history` | Saved snapshots of a repository |
| `secret_findings` | Credential locations, including in stashes and unpushed commits |
| `where_was_i` | A summary of recent activity across machines, or on one |
| `deploys` | houseparty deploys recorded on any machine, newest first. Filter by `project`, `env`, `service`, `machine`, `failed`, `sinceHours` (default 720) and `limit` (default 50) |
| `sessions` | Claude Code and Codex sessions: machine, mailbox address, last seen, transcript path, and every repository (with its `owner/name` slug) and branch each worked in. Filter by `session_ids` (1 to 200 ids), `repo` (name or id), `branch`, `machine`, and `active` (seen within `activeMinutes`, default 30) |

## Setup

For Claude Code:

```sh
claude mcp add poppy -- poppy mcp
```

For any client that reads `.mcp.json`:

```json
{
  "mcpServers": {
    "poppy": { "command": "poppy", "args": ["mcp"] }
  }
}
```

To serve over HTTP instead of stdio, pass `--addr`:

```sh
poppy mcp --addr 127.0.0.1:8801
```

Clients post JSON-RPC messages to `http://127.0.0.1:8801/mcp`; `GET /healthz`
answers 200. See `internal/mcp/http.go`.

Each tool call fetches the latest state from the hub first. If the hub is
unreachable, the tool answers from the last state this machine has.
