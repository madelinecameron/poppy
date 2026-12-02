# poppy — spec

Read this before working on poppy. It says what the project is, who uses it,
what it does, and what it is not. Details live in the linked docs and the code.

## What it is

poppy is one Go binary (`cmd/poppy`, commands in `internal/cli`) that tracks
every git repository on every machine one person uses. It shows the work that
exists in only one place: uncommitted changes, unpushed commits and stashes. It
snapshots dirty working trees and, when a mirror is configured, pushes those
snapshots to another machine. A snapshot's first parent is HEAD, so unpushed
commits on a dirty branch travel with it. Unpushed commits on a clean branch
and stashes are only reported.

Each machine runs a background agent (`poppy daemon`) that scans its configured
roots, records each working tree's state, and publishes it to a shared bare git
repository, the hub, over SSH. Any machine reads fleet state from the hub. The
hub stores one directory per machine on a `state` branch, so machines never
write the same file (`internal/hub`).

## Who uses it

- One person, across their own machines: a laptop, a desktop, a dev server.
  The machines reach each other over SSH, usually on a Tailscale network.
- AI coding agents (Claude Code, Codex) on those machines. They read fleet
  state through the MCP server and use session records to find each other.
- Other fleet tools: houseparty pipes deploy records in; a fleet manifest
  (`workplace-protocols.yaml`) can configure poppy; read-only services can read
  a hub copy another poppy keeps.

## What it does

| Area | Commands | Docs | Code |
|------|----------|------|------|
| Fleet state | `status`, `dirty`, `find`, `machines`, `scan`, `daemon` | [README](../README.md), [configuration](configuration.md), [status JSON](status-json.md) | `internal/scan`, `internal/collect`, `internal/agent`, `internal/hub`, `internal/model` |
| Snapshots and backup | `snapshot`, `timeline`, `restore`, `grab` | [snapshots](snapshots.md) | `internal/snapshot`, `internal/mirror`, `internal/grab` |
| Secret scanning | `secrets`, `hooks` | [secrets](secrets.md) | `internal/secretscan`, `internal/secrets`, `internal/hooks` |
| Hub integrity | `hub-check` | [hub check](hub-check.md) | `internal/hubcheck` |
| Agent sessions | `sessions`, `session-hook`, `session-status`, `neighbours` | [sessions](sessions.md) | `internal/sessions` |
| Deploys | `deploys`, `deploy-record` | [deploys](deploys.md) | `internal/deploys` |
| Agent access | `mcp` | [MCP server](mcp.md) | `internal/mcp` |
| Setup | `init`, `machines retire` | [configuration](configuration.md) | `internal/config`, `internal/cli` |

In short:

- **Fleet state.** Each scan records branches, ahead/behind counts, dirty
  files, stashes and worktrees for every repository under the roots. Repos are
  matched across machines by a hash of the remote URL. `status` shows each
  machine, when it last reported, and the work at risk on it.
- **Snapshots.** Each scan saves every dirty working tree as a stash-format
  commit under `refs/poppy/*`. It never touches HEAD, the index, the working
  tree, or real branches. `restore` brings a snapshot back. With a mirror
  configured, snapshots are pushed to one bare repository per project on
  another machine, and `grab` applies another machine's snapshot here.
- **Secret scanning.** Scans look for credentials in working trees, stashes
  and unpushed commits. A repository whose git state has not changed reuses
  its last report for up to `secrets.intervalSeconds` (default one hour), so a
  secret added to an already-dirty file can go unseen until then. Findings
  record a location only, never the value. A pre-commit hook can be installed across repositories.
- **Hub integrity.** Each scan checks the hub repository's files for
  zero-length objects and runs `git fsck`. A check that could not run is
  reported as not checked, never as clean.
- **Agent sessions.** Harness hooks record which repositories and branches
  each Claude Code or Codex session worked in, its mailbox address, and a
  one-line status. `neighbours` lists other sessions in the same repository.
- **Deploys.** poppy carries houseparty deploy records to the hub. It does not
  run or inspect deploys.
- **MCP server.** `poppy mcp` serves the same views to agents. All its tools
  read, except `set_status`, which sets the calling session's status line.

The agent runs under launchd on macOS and a systemd user unit on Linux
(`internal/cli/service_*.go`). The binary also builds for Windows, where
`daemon --install` is not supported.

## What it is not

- Not a git host and not a file sync tool. It does not copy working trees
  between machines; `grab` applies a snapshot only when asked.
- Snapshot capture does not write to your branches or history. Snapshot refs
  live under `refs/poppy/*`.
- Single user. One person's machines on one network; no accounts or
  permissions beyond SSH access to the hub.
- Not a coordinator. Session records report who is where; poppy does no
  locking and does not read transcripts.
- Not a deploy tool. It records deploys houseparty ran.
- State documents hold paths and file names, not file contents. Contents exist
  only as git objects in snapshots.

## Working on it

```sh
make verify       # gofmt check, go vet, go test, build, CLI smoke in a throwaway home
make verify-full  # verify plus the gitleaks scan CI runs
```

Both write `.verify/summary.md` with each step's log beside it. Tests run
against real git repositories in temporary directories (`internal/gittest`).

Design records are in `docs/plans/`.

## Open questions

- [The original design](plans/2026-07-20-poppy-design.md) describes pieces not
  in the code: a tsnet HTTP API for live peer queries, a TUI, filesystem-event
  snapshot triggers, a GitHub mirror of the hub, and a shell-prompt claim. Are
  these still planned, or dropped?
- Is Windows meant to be a supported platform? The binary builds there, but the
  README lists macOS and Linux only.
- [The MCP doc](mcp.md) table does not list the `neighbours` and `set_status`
  tools that `internal/mcp/tools.go` registers. Is that table meant to be
  complete?
