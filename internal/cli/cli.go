// Package cli implements poppy's command line.
package cli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"github.com/madelinecameron/poppy/internal/config"
	"github.com/madelinecameron/poppy/internal/hub"
)

const usage = `poppy — fleet-wide git awareness

usage: poppy <command> [flags]

commands:
  status      fleet overview: machines, dirty trees, unpushed work
  dirty       every dirty working tree in the fleet, oldest first
  triage      propose one next action for each repository with stranded work
  find        locate a repository or branch across machines
  machines    agents, versions, and heartbeats
              ("machines retire <name>" drops a dead machine from the hub)
  scan        run one scan of this machine now
  daemon      start the background agent (--stop, --status, --install)

  hub-check   check the hub repository's files on the host that holds them
  secrets     credentials found across the fleet, including in stashes and
              unpushed commits — content no remote has ever seen
  hooks       install / verify the pre-commit secret hook across repositories

  snapshot    capture this repository's uncommitted work now
  timeline    list snapshots recorded for a repository
  restore     restore a snapshot into the working tree
  grab        teleport uncommitted work from another machine

  sessions    Claude Code and Codex sessions, where they worked, how to reach them
  session-hook <claude|codex>
              record a harness hook event read from stdin; prints nothing
  session-status [text]
              say what this session is working on; other sessions see it
  neighbours  other sessions working in this repository, and what they say they are doing
  deploys     houseparty deploys across the fleet, newest first
  deploy-record
              keep one houseparty deploy record read from stdin for the hub

  mcp         serve fleet state to agents over the Model Context Protocol
              (stdio, or HTTP with --addr host:port)
  init        write a starter configuration file
  version     print the agent version

run "poppy <command> -h" for command flags.
`

// Main dispatches a command and returns a process exit code.
func Main(ctx context.Context, args []string) int {
	if len(args) < 1 {
		fmt.Print(usage)
		return 2
	}

	cmd, rest := args[0], args[1:]
	var err error

	switch cmd {
	case "status":
		err = runStatus(ctx, rest)
	case "dirty":
		err = runDirty(ctx, rest)
	case "triage":
		err = runTriage(ctx, rest)
	case "find":
		err = runFind(ctx, rest)
	case "machines":
		err = runMachines(ctx, rest)
	case "scan":
		err = runScan(ctx, rest)
	case "hub-check":
		err = runHubCheck(ctx, rest)
	case "secrets":
		err = runSecrets(ctx, rest)
	case "hooks":
		err = runHooks(ctx, rest)
	case "snapshot":
		err = runSnapshot(ctx, rest)
	case "timeline":
		err = runTimeline(ctx, rest)
	case "restore":
		err = runRestore(ctx, rest)
	case "grab":
		err = runGrab(ctx, rest)
	case "daemon":
		err = runDaemon(ctx, rest)
	case "sessions":
		err = runSessions(ctx, rest)
	case "session-hook":
		err = runSessionHook(ctx, rest)
	case "session-status":
		err = runSessionStatus(ctx, rest)
	case "neighbours", "neighbors":
		err = runNeighbours(ctx, rest)
	case "deploys":
		err = runDeploys(ctx, rest)
	case "deploy-record":
		err = runDeployRecord(ctx, rest)
	case "mcp":
		err = runMCP(ctx, rest)
	case "init":
		err = runInit(ctx, rest)
	case "version":
		err = runVersion(ctx, rest)
	case "help", "-h", "--help":
		fmt.Print(usage)
		return 0
	default:
		fmt.Fprintf(os.Stderr, "poppy: unknown command %q\n\n%s", cmd, usage)
		return 2
	}

	var code exitCode
	switch {
	case errors.As(err, &code):
		return int(code)
	case err != nil:
		fmt.Fprintf(os.Stderr, "poppy: %v\n", err)
		return 1
	}
	return 0
}

// exitCode ends a command with a non-zero status without a further message,
// for one that has already said everything there is to say. The pre-commit
// hook path uses it: git shows the command's own output and nothing else is
// wanted above it.
type exitCode int

func (e exitCode) Error() string { return fmt.Sprintf("exit status %d", int(e)) }

// loadConfigOnly reads configuration without opening the hub, for commands
// that act on the local machine alone. The pre-commit hook runs on every
// commit and has no business touching the shared state repository.
func loadConfigOnly() (config.Config, error) { return config.Load() }

// setup loads configuration and opens the local hub store for writing,
// creating it when absent. Only the commands that record state need this.
func setup(ctx context.Context) (config.Config, *hub.Store, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, nil, err
	}
	if dir := cfg.HubCopy(); dir != "" {
		return cfg, nil, fmt.Errorf("this configuration reads the hub copy at %s and publishes nothing; run this from the poppy that keeps it", dir)
	}
	store, err := hub.Open(ctx, filepath.Join(config.DataDir(), "hub"), cfg.HubRemote)
	if err != nil {
		return cfg, nil, err
	}
	return cfg, store, nil
}

// setupRead loads configuration and opens the hub for reading. Reading has no
// business creating the shared state repository or pinning an identity in it;
// those are the publish path's needs, and making a reader satisfy them means
// every read fails on an account that cannot write. It also means a machine
// that only ever asked a question ends up with a git repository it never used.
//
// A hub that is not there is reported rather than treated as an empty fleet,
// because the two are different answers and only one of them is a number.
func setupRead(ctx context.Context) (config.Config, *hub.Store, error) {
	cfg, err := config.Load()
	if err != nil {
		return cfg, nil, err
	}
	if dir := cfg.HubCopy(); dir != "" {
		store, err := hub.OpenCopy(ctx, dir)
		return cfg, store, err
	}
	dir := filepath.Join(config.DataDir(), "hub")
	store := hub.OpenRead(dir, cfg.HubRemote)
	if !store.Exists() {
		return cfg, nil, fmt.Errorf("no hub at %s — run \"poppy scan\" to record this machine", dir)
	}
	return cfg, store, nil
}
