# poppy

A Go CLI and background agent that tracks git repositories across machines.
See `README.md` for what it does and `docs/` for each feature.

## Setup

Go 1.26 or later (`go.mod`). `make verify-full` also needs
[gitleaks](https://github.com/gitleaks/gitleaks) on `PATH`. No database or
other service is needed to build or test.

## Commands

```sh
make verify       # gofmt check, go vet, tests, build, then a CLI smoke test
make verify-full  # make verify plus the gitleaks secret scan; CI runs this
make test         # go test ./...
make build        # builds .verify/poppy
go run ./cmd/poppy <command>   # run the CLI from source
```

Run `make verify` before you commit. It writes a log per step and
`.verify/summary.md`. The smoke step runs `poppy init`, `scan` and `status`
against a temporary `HOME`, so it does not touch your real config.

CI (`.github/workflows/verify.yml`) runs `make verify-full` on every pull
request and on pushes to `main`.

## Layout

- `cmd/poppy/main.go`: entry point.
- `internal/cli/`: one file per command.
- `internal/gittest/`: builds throwaway repositories for tests. Use it instead
  of real repositories.
- `deploy/git-shell-commands/`: scripts installed on the hub's git account.
- `docs/`: user docs. Update the matching page when you change a command.

## Do not touch

- Real credentials. Do not commit secrets, and do not read or edit
  `~/.config/poppy/config.json` or the hub on a real machine.
- `.gitleaksignore`: only add a fingerprint for a fake secret in a test
  fixture, never to silence a real finding.
- Generated output: `.verify/`, `/poppy` and `/dist/` are build output and are
  ignored by git.
- Deploy and CI config: `deploy/` and `.github/workflows/`. Change them only
  when the task asks for it.
