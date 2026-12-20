package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/hubcheck"
)

func TestHubCheckTargetTakesTheRepositoryFromTheHubRemote(t *testing.T) {
	// The account in the hub remote runs git-shell and can answer nothing but
	// git commands, so the shell account comes from the mirror, which is the
	// same host and one poppy already reaches every cycle.
	cfg := Config{
		HubRemote: "ssh://fleet@backoffice.example.ts.net/opt/fleet/poppy-hub.git",
		Snapshot: Snapshot{
			Mirror: Mirror{Enabled: true, Host: "mads@backoffice.example.ts.net", Dir: "/opt/fleet/poppy-mirrors"},
		},
	}

	opts, reason := cfg.HubCheckTarget()

	if reason != "" {
		t.Fatalf("unexpected reason %q", reason)
	}
	if opts.Repo != "/opt/fleet/poppy-hub.git" {
		t.Errorf("repo = %q", opts.Repo)
	}
	if opts.Host != "mads@backoffice.example.ts.net" {
		t.Errorf("host = %q, want the mirror's shell account", opts.Host)
	}
}

func TestAHubOnAnotherHostWithNoShellAccountSaysSo(t *testing.T) {
	cfg := Config{HubRemote: "ssh://fleet@backoffice.example.ts.net/opt/fleet/poppy-hub.git"}

	_, reason := cfg.HubCheckTarget()

	if reason == "" {
		t.Fatal("no reason given; the check would go quiet with nothing to explain it")
	}
	if !strings.Contains(reason, "hubCheck.host") {
		t.Errorf("reason %q does not name the setting to change", reason)
	}
}

func TestALocalOnlyMachineSaysItHasNoHubToCheck(t *testing.T) {
	_, reason := Config{}.HubCheckTarget()

	if reason == "" {
		t.Fatal("a machine with no hub reports nothing about why it checked nothing")
	}
}

func TestAHubOnThisMachineIsCheckedWithoutSSH(t *testing.T) {
	cfg := Config{HubRemote: "/opt/fleet/poppy-hub.git"}

	opts, reason := cfg.HubCheckTarget()

	if reason != "" {
		t.Fatalf("unexpected reason %q", reason)
	}
	if opts.Host != "" {
		t.Errorf("host = %q, want the check to run here", opts.Host)
	}
	if opts.Repo != "/opt/fleet/poppy-hub.git" {
		t.Errorf("repo = %q", opts.Repo)
	}
}

func TestExplicitSettingsWinOverWhatIsDerived(t *testing.T) {
	cfg := Config{
		HubRemote: "ssh://fleet@backoffice.example.ts.net/opt/fleet/poppy-hub.git",
		HubCheck:  HubCheck{Host: "ops@backoffice", Repo: "/srv/other.git"},
	}

	opts, reason := cfg.HubCheckTarget()

	if reason != "" {
		t.Fatalf("unexpected reason %q", reason)
	}
	if opts.Repo != "/srv/other.git" || opts.Host != "ops@backoffice" {
		t.Errorf("opts = %+v, want the configured overrides", opts)
	}
}

func TestTheCheckIsOnByDefault(t *testing.T) {
	if !Defaults().HubCheck.Enabled {
		t.Error("a fleet that has to opt in to noticing corruption will not notice it")
	}
	if Defaults().HubCheck.FullTimeoutSeconds != 600 {
		t.Errorf("default fullTimeoutSeconds = %d, want the documented 600", Defaults().HubCheck.FullTimeoutSeconds)
	}
	if Defaults().HubCheck.FsckIntervalSeconds != 0 {
		t.Error("the default fsck cadence is not poppy's own scan cadence")
	}
}

func TestAConfigWrittenBeforeTheFullBoundGetsItsDefault(t *testing.T) {
	// What poppy init wrote before fullTimeoutSeconds existed.
	path := filepath.Join(t.TempDir(), "config.json")
	old := `{"machine": "laptop", "hubCheck": {"enabled": true, "timeoutSeconds": 120}}`
	if err := os.WriteFile(path, []byte(old), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("POPPY_CONFIG", path)

	cfg, err := Load()
	if err != nil {
		t.Fatal(err)
	}

	if cfg.HubCheck.TimeoutSeconds != 120 || cfg.HubCheck.FullTimeoutSeconds != 600 {
		t.Errorf("timeoutSeconds %d, fullTimeoutSeconds %d, want 120 and 600",
			cfg.HubCheck.TimeoutSeconds, cfg.HubCheck.FullTimeoutSeconds)
	}
}

func TestHubCheckBoundsReachTheCheck(t *testing.T) {
	for name, c := range map[string]struct {
		in          HubCheck
		sweep, full time.Duration
	}{
		"overridden":       {HubCheck{TimeoutSeconds: 45, FullTimeoutSeconds: 1800}, 45 * time.Second, 30 * time.Minute},
		"unset":            {HubCheck{}, hubcheck.DefaultTimeout, hubcheck.DefaultFullTimeout},
		"negative":         {HubCheck{TimeoutSeconds: -1, FullTimeoutSeconds: -600}, hubcheck.DefaultTimeout, hubcheck.DefaultFullTimeout},
		"beyond the limit": {HubCheck{TimeoutSeconds: 1 << 62, FullTimeoutSeconds: 1 << 62}, hubcheck.MaxTimeout, hubcheck.MaxTimeout},
	} {
		t.Run(name, func(t *testing.T) {
			cfg := Config{HubRemote: "/srv/hub.git", HubCheck: c.in}.withDefaults()

			opts, _ := cfg.HubCheckTarget()

			if opts.Timeout != c.sweep || opts.FullTimeout != c.full {
				t.Errorf("timeout %s, full %s, want %s and %s", opts.Timeout, opts.FullTimeout, c.sweep, c.full)
			}
		})
	}
}
