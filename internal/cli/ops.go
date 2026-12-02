package cli

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/madelinecameron/poppy/internal/agent"
	"github.com/madelinecameron/poppy/internal/config"
	"github.com/madelinecameron/poppy/internal/deploys"
	"github.com/madelinecameron/poppy/internal/hubcheck"
	"github.com/madelinecameron/poppy/internal/sessions"
	"github.com/madelinecameron/workplace-protocols/discovery"
	"github.com/madelinecameron/workplace-protocols/tailnet"
)

func runScan(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("scan", flag.ContinueOnError)
	quiet := fs.Bool("quiet", false, "suppress the summary line")
	if err := fs.Parse(args); err != nil {
		return err
	}

	cfg, store, err := setup(ctx)
	if err != nil {
		return err
	}

	a := agent.New(cfg, store, slog.New(slog.NewTextHandler(os.Stderr, nil)))
	a.SessionsDir = sessions.Dir()
	a.DeploysDir = deploys.Dir()
	report, err := a.Cycle(ctx)
	if err != nil {
		return err
	}

	if !*quiet {
		secrets := ""
		if report.Findings > 0 {
			secrets = " · " + paint(bold+red, plural(report.Findings, "secret"))
		}
		fmt.Printf("%s  %s · %s · %d dirty · %d unpushed%s · %s\n",
			paint(bold, "SCAN"),
			paint(cyan, cfg.Machine),
			plural(report.Repos, "repo"),
			report.Dirty,
			report.Unpushed,
			secrets,
			paint(dim, report.Duration.Round(time.Millisecond).String()),
		)
		switch {
		case cfg.HubRemote == "":
			fmt.Println(paint(dim, "local-only: set hubRemote in "+config.Path()+" to share with the fleet"))
		case report.Pushed:
			fmt.Println(paint(green, "published to hub"))
		default:
			fmt.Println(paint(yellow, "hub unreachable; queued locally"))
			if report.Err != nil {
				fmt.Println(paint(dim, "  "+report.Err.Error()))
			}
		}
		if report.Hub.Verdict() != hubcheck.StatusNotConfigured {
			printHubResult(os.Stdout, report.Hub)
		}
	}
	return nil
}

func runDaemon(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("daemon", flag.ContinueOnError)
	interval := fs.Duration("interval", 0, "override the configured scan interval")
	foreground := fs.Bool("foreground", false, "run the loop in this process instead of detaching")
	stop := fs.Bool("stop", false, "stop the running daemon")
	status := fs.Bool("status", false, "report whether the daemon is running")
	install := fs.Bool("install", false, "install a service that starts poppy at login/boot")
	uninstall := fs.Bool("uninstall", false, "remove the login/boot service")
	if err := fs.Parse(args); err != nil {
		return err
	}

	switch {
	case *install:
		return installService()
	case *uninstall:
		return uninstallService()
	case *stop:
		return stopDaemon()
	case *status:
		return daemonStatus()
	case *foreground:
		return runAgentLoop(ctx, *interval)
	default:
		return startDaemon(*interval)
	}
}

// startDaemon launches a detached background copy of poppy running the agent
// loop, then returns so the invoking shell is free. The child re-executes with
// --foreground and inherits a log file in place of the terminal.
func startDaemon(interval time.Duration) error {
	if pid, ok := runningDaemon(); ok {
		return fmt.Errorf("daemon already running (pid %d)", pid)
	}
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		return err
	}
	exe, err := os.Executable()
	if err != nil {
		return err
	}
	logFile, err := os.OpenFile(daemonLogPath(), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return err
	}
	defer logFile.Close()
	devnull, err := os.Open(os.DevNull)
	if err != nil {
		return err
	}
	defer devnull.Close()

	childArgs := []string{"daemon", "--foreground"}
	if interval > 0 {
		childArgs = append(childArgs, "--interval", interval.String())
	}
	cmd := exec.Command(exe, childArgs...)
	cmd.Stdin = devnull
	cmd.Stdout = logFile
	cmd.Stderr = logFile
	cmd.SysProcAttr = detachedProcAttr()
	if err := cmd.Start(); err != nil {
		return err
	}
	if err := os.WriteFile(daemonPidPath(), []byte(strconv.Itoa(cmd.Process.Pid)+"\n"), 0o644); err != nil {
		return err
	}
	fmt.Printf("%s poppy daemon started (pid %d)\n", paint(green, "ok"), cmd.Process.Pid)
	fmt.Printf("  logs: %s\n", daemonLogPath())
	fmt.Println(paint(dim, "stop with: poppy daemon --stop"))
	return cmd.Process.Release()
}

// exitReplaced is EX_TEMPFAIL: the daemon stopped only so the new binary can
// start.
const exitReplaced = 75

// runAgentLoop runs the scan loop in the current process until interrupted.
func runAgentLoop(ctx context.Context, interval time.Duration) error {
	cfg, store, err := setup(ctx)
	if err != nil {
		return err
	}
	if interval > 0 {
		cfg.ScanIntervalSeconds = int(interval.Seconds())
	}

	ctx, stop := signal.NotifyContext(ctx, os.Interrupt, syscall.SIGTERM)
	defer stop()

	log := slog.New(slog.NewTextHandler(os.Stderr, nil))
	if release, err := claimPidfile(); err != nil {
		log.Warn("cannot write the pidfile; daemon --status will not see this daemon", "err", err)
	} else {
		defer release()
	}
	log.Info("poppy daemon starting",
		"machine", cfg.Machine,
		"roots", cfg.Roots,
		"interval", time.Duration(cfg.ScanIntervalSeconds)*time.Second,
		"hub", hubLabel(cfg))

	a := agent.New(cfg, store, log)
	a.SessionsDir = sessions.Dir()
	a.DeploysDir = deploys.Dir()
	if replaced, err := agent.WatchExecutable(); err == nil {
		a.Replaced = replaced
	} else {
		log.Warn("cannot watch the poppy binary; a new version needs a manual restart", "err", err)
	}
	err = a.Run(ctx)
	if ctx.Err() != nil {
		log.Info("poppy daemon stopped")
		return nil
	}
	if errors.Is(err, agent.ErrBinaryReplaced) {
		// Non-zero on purpose: units installed before Restart=always only
		// restart on failure, and a clean exit would leave them down.
		log.Info("poppy binary replaced; exiting so the service manager starts the new one", "exit", exitReplaced)
		return exitCode(exitReplaced)
	}
	return err
}

// claimPidfile records this process in the pidfile, unless the pidfile names
// another live daemon. release removes the file if it still names this process.
func claimPidfile() (release func(), err error) {
	self := os.Getpid()
	if pid, ok := runningDaemon(); ok && pid != self {
		return nil, fmt.Errorf("pidfile names another running daemon (pid %d)", pid)
	}
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		return nil, err
	}
	if err := os.WriteFile(daemonPidPath(), []byte(strconv.Itoa(self)+"\n"), 0o644); err != nil {
		return nil, err
	}
	return func() {
		if pid, ok := runningDaemon(); ok && pid == self {
			os.Remove(daemonPidPath())
		}
	}, nil
}

func stopDaemon() error {
	if manager, _, installed := serviceDaemon(); installed {
		return fmt.Errorf("poppy daemon runs under %s, which would restart it; remove the service with: poppy daemon --uninstall", manager)
	}
	pid, ok := runningDaemon()
	if !ok {
		os.Remove(daemonPidPath())
		return errors.New("no daemon running")
	}
	if err := terminate(pid); err != nil {
		return err
	}
	os.Remove(daemonPidPath())
	fmt.Printf("%s stopped poppy daemon (pid %d)\n", paint(green, "ok"), pid)
	return nil
}

func daemonStatus() error {
	if manager, pid, installed := serviceDaemon(); installed {
		if pid > 0 {
			fmt.Printf("%s running under %s (pid %d)\n", paint(green, "poppy daemon"), manager, pid)
		} else {
			fmt.Printf("%s installed under %s but not running\n", paint(yellow, "poppy daemon"), manager)
		}
		return nil
	}
	if pid, ok := runningDaemon(); ok {
		fmt.Printf("%s running (pid %d)\n", paint(green, "poppy daemon"), pid)
		return nil
	}
	fmt.Printf("%s not running\n", paint(yellow, "poppy daemon"))
	return nil
}

// runningDaemon reports the pid recorded in the pidfile when that process is
// still alive, so a stale pidfile left by a failed daemon reads as stopped.
func runningDaemon() (int, bool) {
	data, err := os.ReadFile(daemonPidPath())
	if err != nil {
		return 0, false
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(data)))
	if err != nil || pid <= 0 {
		return 0, false
	}
	if !alive(pid) {
		return 0, false
	}
	return pid, true
}

func daemonPidPath() string { return filepath.Join(config.DataDir(), "daemon.pid") }
func daemonLogPath() string { return filepath.Join(config.DataDir(), "daemon.log") }

func hubLabel(cfg config.Config) string {
	if cfg.HubRemote == "" {
		return "local-only"
	}
	return cfg.HubRemote
}

func runInit(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("init", flag.ContinueOnError)
	force := fs.Bool("force", false, "overwrite an existing configuration")
	remote := fs.String("hub", "", "git URL of the shared hub repository")
	fromWorkplaceProtocols := fs.Bool("from-workplace-protocols", false, "discover workplace-protocols.yaml over the tailnet to self-configure hub + mirror")
	workplaceProtocolsFile := fs.String("workplace-protocols-file", "", "read a local workplace-protocols.yaml to self-configure hub + mirror")
	if err := fs.Parse(args); err != nil {
		return err
	}

	if config.Exists() && !*force {
		return fmt.Errorf("%s already exists (use --force to overwrite)", config.Path())
	}

	cfg := config.Defaults()
	if *remote != "" {
		cfg.HubRemote = *remote
	}
	if *fromWorkplaceProtocols || *workplaceProtocolsFile != "" {
		m, err := loadWorkplaceProtocols(*workplaceProtocolsFile, *fromWorkplaceProtocols)
		if err != nil {
			return err
		}
		if err := applyWorkplaceProtocols(&cfg, m); err != nil {
			return err
		}
	}
	if err := config.Save(cfg); err != nil {
		return err
	}

	fmt.Printf("%s %s\n", paint(green, "wrote"), config.Path())
	fmt.Printf("  machine: %s\n", cfg.Machine)
	fmt.Printf("  roots:   %v\n", cfg.Roots)
	fmt.Printf("  hub:     %s\n", hubLabel(cfg))
	if cfg.Snapshot.Mirror.Enabled {
		fmt.Printf("  mirror:  %s\n", mirrorLabel(cfg))
	}
	fmt.Println()
	fmt.Println(paint(dim, "next: poppy scan"))
	return nil
}

// loadWorkplaceProtocols reads the workplace protocol manifest from a local
// file, or discovers it over the tailnet.
func loadWorkplaceProtocols(file string, discover bool) (*discovery.Manifest, error) {
	if file != "" {
		return discovery.Load(file)
	}
	if !tailnet.Available() {
		return nil, fmt.Errorf("tailscale CLI not installed; pass --workplace-protocols-file to read a local manifest")
	}
	st, err := tailnet.Fetch()
	if err != nil {
		return nil, err
	}
	return discovery.Resolve(st, "", discovery.SSHReader(""))
}

// applyWorkplaceProtocols fills hub and mirror from the manifest's "hub" and
// "mirror" services, leaving an explicit --hub in place.
func applyWorkplaceProtocols(cfg *config.Config, m *discovery.Manifest) error {
	if hub, ok := m.Service("hub"); ok && cfg.HubRemote == "" {
		cfg.HubRemote = hub.URL
	}
	mirror, ok := m.Service("mirror")
	if !ok {
		return nil
	}
	host, dir, err := mirrorTarget(mirror.URL)
	if err != nil {
		return fmt.Errorf("service mirror: %w", err)
	}
	cfg.Snapshot.Enabled = true
	cfg.Snapshot.Mirror.Enabled = true
	cfg.Snapshot.Mirror.Host = host
	cfg.Snapshot.Mirror.Dir = dir
	return nil
}

// mirrorTarget splits a mirror URL into the SSH target and directory poppy
// pushes to: ssh://user@host/dir becomes "user@host" and "/dir", and
// file:///dir becomes a local "/dir".
func mirrorTarget(raw string) (host, dir string, err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", "", err
	}
	dir = u.Path
	if strings.HasPrefix(dir, "/~") {
		dir = dir[1:]
	}
	switch u.Scheme {
	case "file":
		return "", dir, nil
	case "ssh":
		host = u.Hostname()
		if u.User != nil {
			host = u.User.Username() + "@" + host
		}
		if host == "" || dir == "" {
			return "", "", fmt.Errorf("%q needs a host and a directory", raw)
		}
		return host, dir, nil
	default:
		return "", "", fmt.Errorf("%q: use an ssh:// or file:// URL", raw)
	}
}

func mirrorLabel(cfg config.Config) string {
	m := cfg.Snapshot.Mirror
	if m.Host != "" {
		return m.Host + ":" + m.Dir
	}
	return m.Dir
}

func runVersion(ctx context.Context, args []string) error {
	fmt.Printf("poppy %s\n", agent.Version())
	return nil
}
