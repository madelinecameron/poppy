# poppy

poppy tracks every git repository on every machine you use and shows you the
work that exists in only one place: uncommitted changes, unpushed commits, and
stashes. It also backs that work up off the machine, so you can recover it or
pick it up somewhere else.

## Requirements

- git and ssh on every machine
- Go 1.26 or later, to build
- An always-on machine the others can reach over SSH, to hold the shared state
  repository. [Tailscale](https://tailscale.com) is the simplest way to connect
  them.
- macOS or Linux. The background agent runs under launchd or systemd.
- Optional: [gitleaks](https://github.com/gitleaks/gitleaks), as a second
  secret scanner

## Install

```sh
go install github.com/madelinecameron/poppy/cmd/poppy@latest
```

## Setup

On the always-on machine, create the shared state repository once:

```sh
git init --bare -b state ~/poppy-hub.git
git -C ~/poppy-hub.git config core.fsync all
```

The second command makes git flush every pushed object to disk. Without it, a
crash or power loss can leave empty object files, and the hub stops working.

On each machine, point poppy at it and start the agent:

```sh
poppy init --hub ssh://hub-host/~/poppy-hub.git
poppy daemon --install
```

`poppy init` writes `~/.config/poppy/config.json`. By default the agent scans
`~/code` every five minutes. Leave out `--hub` to use poppy on a single machine.

## Usage

```sh
poppy status              # every machine and the work at risk on it
poppy dirty               # uncommitted work across all machines, oldest first
poppy triage              # propose one next action per repo with stranded work; changes nothing
poppy find auth-refactor  # which machines have this branch or repository
poppy restore             # recover the last snapshot of this repository
poppy grab laptop:api     # bring uncommitted work from another machine here
poppy secrets             # credentials found in working trees, stashes, and unpushed commits
poppy sessions --active   # Claude Code and Codex sessions, where they work, how to reach them
poppy neighbours          # other sessions in this repository, and what each says it is doing
poppy session-status "…"  # say what this session is working on
poppy sessions --origin human  # only sessions a person started
poppy machines retire --dry-run old-laptop  # list a dead machine's hub records
```

`poppy machines retire <name>` deletes a machine's records from the hub in one
commit. Use it for a machine that is gone or was renamed. It refuses this
machine, and a machine that reported within `staleAfterSeconds` unless you pass
`--force`, because a running poppy would write its records back.

Run `poppy` with no arguments for the full command list.

### MCP over HTTP

`poppy mcp` serves MCP over stdio. `poppy mcp --addr <host:port>` serves the
same tools over HTTP instead: `POST /mcp` takes one JSON-RPC message and
answers with one JSON response (202 and no body for a notification), and
`GET /healthz` answers 200. It is stateless and binds the address you give.

On the core machine it runs next to `poppy.service`, on loopback, for the
foreman-vr world server to read the `sessions` tool:

```sh
poppy mcp --addr 127.0.0.1:8801
# client URL: http://127.0.0.1:8801/mcp
```

## Session origin

A launcher that starts Claude Code or Codex sessions sets
`POPPY_SESSION_ORIGIN` to `factory`, `operator` or `automation`, and the
session hook records it as the session's `origin`. Unset or empty, a session
started from a terminal is `human` and any other is `unknown`, as is any other
value. A subagent keeps its parent session's origin. See
[Agent sessions](docs/sessions.md).

## Documentation

- [Configuration](docs/configuration.md)
- [Snapshots, restore, and grab](docs/snapshots.md)
- [Secret scanning and hooks](docs/secrets.md)
- [Hub integrity check](docs/hub-check.md)
- [Agent sessions](docs/sessions.md)
- [Deploys](docs/deploys.md)
- [`poppy status --json` fields](docs/status-json.md)
- [MCP server](docs/mcp.md)

## Development

```sh
go test ./...
```

Tests run against real git repositories in temporary directories.

`make verify` runs the format check, `go vet`, the tests, the build and a CLI
smoke in a throwaway home. `make verify-full` adds the gitleaks scan. Both
write `.verify/summary.md` with each step's log beside it. CI runs
`make verify-full` on pushes to `main` and on pull requests
(`.github/workflows/verify.yml`) and adds the summary to the job summary.
