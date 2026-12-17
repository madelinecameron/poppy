//go:build linux

package cli

import (
	"errors"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

func fakeSystemd(t *testing.T, mainPID string) {
	t.Helper()
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	path := systemdUnitPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(renderUnit("/usr/bin/poppy")), 0o644); err != nil {
		t.Fatal(err)
	}
	old := systemctlMainPID
	systemctlMainPID = func() ([]byte, error) { return []byte(mainPID + "\n"), nil }
	t.Cleanup(func() { systemctlMainPID = old })
}

func TestStatusReportsSystemdDaemonWithoutPidfile(t *testing.T) {
	isolate(t)
	fakeSystemd(t, "4242")
	out := captureStdout(t, daemonStatus)
	if !strings.Contains(out, "running under systemd (pid 4242)") {
		t.Errorf("status = %q", out)
	}
}

func TestStatusReportsStoppedSystemdService(t *testing.T) {
	isolate(t)
	fakeSystemd(t, "0")
	out := captureStdout(t, daemonStatus)
	if !strings.Contains(out, "installed under systemd but not running") {
		t.Errorf("status = %q", out)
	}
}

func TestStatusWithoutServiceReadsPidfile(t *testing.T) {
	isolate(t)
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	old := systemctlMainPID
	systemctlMainPID = func() ([]byte, error) { return nil, errors.New("systemctl must not be asked") }
	t.Cleanup(func() { systemctlMainPID = old })
	out := captureStdout(t, daemonStatus)
	if !strings.Contains(out, "not running") || strings.Contains(out, "systemd") {
		t.Errorf("status = %q", out)
	}
}

func TestStopRefusesAnInstalledService(t *testing.T) {
	isolate(t)
	fakeSystemd(t, "4242")
	err := stopDaemon()
	if err == nil || !strings.Contains(err.Error(), "--uninstall") {
		t.Fatalf("stop = %v, want a pointer to --uninstall", err)
	}
}

// With no user bus systemctl fails; status must not call a daemon that the
// pidfile shows alive stopped.
func TestStatusFallsBackToPidfileWhenSystemctlFails(t *testing.T) {
	dir := isolate(t)
	fakeSystemd(t, "0")
	systemctlMainPID = func() ([]byte, error) { return nil, errors.New("Failed to connect to bus") }
	if err := os.WriteFile(filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := captureStdout(t, daemonStatus)
	if want := "running under systemd (pid " + strconv.Itoa(os.Getpid()) + ")"; !strings.Contains(out, want) {
		t.Errorf("status = %q, want %q", out, want)
	}
}

func TestStatusReportsStoppedWhenSystemctlFailsWithoutPidfile(t *testing.T) {
	isolate(t)
	fakeSystemd(t, "0")
	systemctlMainPID = func() ([]byte, error) { return nil, errors.New("Failed to connect to bus") }
	out := captureStdout(t, daemonStatus)
	if !strings.Contains(out, "installed under systemd but not running") {
		t.Errorf("status = %q", out)
	}
}
