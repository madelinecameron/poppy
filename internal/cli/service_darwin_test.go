//go:build darwin

package cli

import (
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

func TestRenderPlistIsValidAndRunsForeground(t *testing.T) {
	plist := renderPlist("/opt/homebrew/bin/poppy", "/tmp/poppy/daemon.log")

	// The service manager supervises the process, so it must run the loop in
	// the foreground rather than the self-detaching default.
	if !strings.Contains(plist, "<string>--foreground</string>") {
		t.Error("plist does not run the daemon in the foreground")
	}
	if !strings.Contains(plist, serviceLabel) {
		t.Errorf("plist missing label %q", serviceLabel)
	}

	if _, err := exec.LookPath("plutil"); err != nil {
		t.Skip("plutil unavailable")
	}
	path := filepath.Join(t.TempDir(), "poppy.plist")
	if err := os.WriteFile(path, []byte(plist), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("plutil", "-lint", path).CombinedOutput(); err != nil {
		t.Fatalf("plutil rejected the plist: %v\n%s", err, out)
	}
}

func TestRenderPlistEscapesPaths(t *testing.T) {
	plist := renderPlist("/opt/A&B/poppy", "/tmp/x.log")
	if strings.Contains(plist, "A&B") {
		t.Error("ampersand in path not XML-escaped; plist would be malformed")
	}
	if !strings.Contains(plist, "A&amp;B") {
		t.Error("expected escaped ampersand in path")
	}
}

// fakeLaunchd keeps a booted-out job around for lingerPrints print calls, and
// fails bootstrap while it is still there, the way launchd does.
type fakeLaunchd struct {
	loaded       bool
	lingering    int
	lingerPrints int
	failBoot     bool
	calls        []string
}

func (f *fakeLaunchd) run(args ...string) ([]byte, error) {
	f.calls = append(f.calls, args[0])
	switch args[0] {
	case "print":
		if f.lingering > 0 {
			f.lingering--
			return nil, nil
		}
		if f.loaded {
			return nil, nil
		}
		return []byte("Could not find service"), errors.New("exit status 113")
	case "bootout":
		f.loaded = false
		f.lingering = f.lingerPrints
		return nil, nil
	case "bootstrap":
		if f.failBoot || f.lingering > 0 {
			return []byte("Bootstrap failed: 5: Input/output error"), errors.New("exit status 5")
		}
		f.loaded = true
		return nil, nil
	}
	return nil, errors.New("unexpected launchctl " + args[0])
}

func useFakeLaunchd(t *testing.T, f *fakeLaunchd) {
	t.Helper()
	run, wait, poll := launchctl, launchdWait, launchdPoll
	launchctl, launchdWait, launchdPoll = f.run, 200*time.Millisecond, time.Millisecond
	t.Cleanup(func() { launchctl, launchdWait, launchdPoll = run, wait, poll })
}

func TestReloadWaitsForTheOldJobToGo(t *testing.T) {
	f := &fakeLaunchd{loaded: true, lingerPrints: 3}
	useFakeLaunchd(t, f)
	if err := reloadService("gui/501", "/tmp/poppy.plist"); err != nil {
		t.Fatalf("reload: %v (calls %v)", err, f.calls)
	}
	if !f.loaded {
		t.Fatal("job not loaded after reload")
	}
}

func TestReloadFailsInsteadOfReportingAFalseSuccess(t *testing.T) {
	f := &fakeLaunchd{loaded: true, failBoot: true}
	useFakeLaunchd(t, f)
	err := reloadService("gui/501", "/tmp/poppy.plist")
	if err == nil || !strings.Contains(err.Error(), "bootstrap") {
		t.Fatalf("err = %v, want a bootstrap failure", err)
	}
}

func TestReloadInstallsWhenNothingIsLoaded(t *testing.T) {
	f := &fakeLaunchd{}
	useFakeLaunchd(t, f)
	if err := reloadService("gui/501", "/tmp/poppy.plist"); err != nil {
		t.Fatal(err)
	}
	for _, c := range f.calls {
		if c == "bootout" {
			t.Fatal("booted out a job that was not loaded")
		}
	}
}

func TestStatusReportsLaunchdDaemonWithoutPidfile(t *testing.T) {
	isolate(t)
	t.Setenv("HOME", t.TempDir())
	path := launchAgentPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(renderPlist("/usr/local/bin/poppy", "/tmp/x.log")), 0o644); err != nil {
		t.Fatal(err)
	}
	old := launchctl
	launchctl = func(args ...string) ([]byte, error) {
		return []byte("gui/501/" + serviceLabel + " = {\n\tactive count = 1\n\tstate = running\n\tpid = 47889\n}\n"), nil
	}
	t.Cleanup(func() { launchctl = old })

	out := captureStdout(t, daemonStatus)
	if !strings.Contains(out, "running under launchd (pid 47889)") {
		t.Errorf("status = %q", out)
	}
}

func TestStatusFallsBackToPidfileWhenLaunchctlFails(t *testing.T) {
	dir := isolate(t)
	t.Setenv("HOME", t.TempDir())
	path := launchAgentPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(renderPlist("/usr/local/bin/poppy", "/tmp/x.log")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "daemon.pid"), []byte(strconv.Itoa(os.Getpid())+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	old := launchctl
	launchctl = func(args ...string) ([]byte, error) { return nil, errors.New("exit status 113") }
	t.Cleanup(func() { launchctl = old })

	out := captureStdout(t, daemonStatus)
	if want := "running under launchd (pid " + strconv.Itoa(os.Getpid()) + ")"; !strings.Contains(out, want) {
		t.Errorf("status = %q, want %q", out, want)
	}
}
