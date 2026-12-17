//go:build darwin

package cli

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/madelinecameron/poppy/internal/config"
)

// launchd gives agents a minimal PATH, so poppy would fail to find git or ssh.
// Prepend the usual Homebrew and local locations to the default.
const servicePATH = "/opt/homebrew/bin:/usr/local/bin:/usr/bin:/bin:/usr/sbin:/sbin"

func launchAgentPath() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, "Library", "LaunchAgents", serviceLabel+".plist")
}

func installService() error {
	exe, err := servicePath()
	if err != nil {
		return err
	}
	if pid, ok := runningDaemon(); ok && !serviceInstalled() {
		fmt.Printf("%s a manually started daemon (pid %d) is running; stopping it\n", paint(yellow, "note"), pid)
		if err := stopDaemon(); err != nil {
			return err
		}
	}
	if err := os.MkdirAll(config.DataDir(), 0o755); err != nil {
		return err
	}

	path := launchAgentPath()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	if err := os.WriteFile(path, []byte(renderPlist(exe, daemonLogPath())), 0o644); err != nil {
		return err
	}

	if err := reloadService("gui/"+strconv.Itoa(os.Getuid()), path); err != nil {
		return err
	}

	fmt.Printf("%s poppy service installed\n", paint(green, "ok"))
	fmt.Printf("  plist: %s\n", path)
	fmt.Printf("  logs:  %s\n", daemonLogPath())
	fmt.Println(paint(dim, "starts at login and restarts on failure; remove with: poppy daemon --uninstall"))
	return nil
}

// launchctl runs launchctl and returns its combined output. Tests replace it.
var launchctl = func(args ...string) ([]byte, error) {
	return exec.Command("launchctl", args...).CombinedOutput()
}

// launchdWait bounds how long a reinstall waits for launchd, and launchdPoll is
// how often it asks.
var (
	launchdWait = 10 * time.Second
	launchdPoll = 100 * time.Millisecond
)

// serviceDaemon reports whether the launchd agent is installed and the pid
// launchd runs it as, or 0 when it is not running. When launchctl print fails
// it falls back to the pidfile the daemon writes.
func serviceDaemon() (manager string, pid int, installed bool) {
	if _, err := os.Stat(launchAgentPath()); err != nil {
		return "", 0, false
	}
	out, err := launchctl("print", "gui/"+strconv.Itoa(os.Getuid())+"/"+serviceLabel)
	if err != nil {
		pid, _ = runningDaemon()
		return "launchd", pid, true
	}
	return "launchd", launchdPid(out), true
}

// launchdPid reads the job's "pid = N" line from launchctl print output.
func launchdPid(out []byte) int {
	for line := range strings.Lines(string(out)) {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "pid = "); ok {
			pid, _ := strconv.Atoi(v)
			return pid
		}
	}
	return 0
}

func serviceLoaded(service string) bool {
	_, err := launchctl("print", service)
	return err == nil
}

// reloadService replaces the job in the launchd domain target with the plist at
// path, and returns only once launchd reports it loaded.
//
// bootout returns before the old job is gone. A bootstrap issued in that window
// fails, and the old code then fell back to `launchctl load -w`, which exits 0
// even when it loads nothing: the install reported success and left the agent
// down until someone noticed.
func reloadService(target, path string) error {
	service := target + "/" + serviceLabel
	if serviceLoaded(service) {
		out, _ := launchctl("bootout", service)
		if !waitUntil(func() bool { return !serviceLoaded(service) }) {
			return fmt.Errorf("launchctl bootout: %s still loaded after %s: %s", service, launchdWait, strings.TrimSpace(string(out)))
		}
	}
	var (
		out []byte
		err error
	)
	if !waitUntil(func() bool {
		out, err = launchctl("bootstrap", target, path)
		return err == nil
	}) {
		return fmt.Errorf("launchctl bootstrap: %v: %s", err, strings.TrimSpace(string(out)))
	}
	if !serviceLoaded(service) {
		return fmt.Errorf("launchctl bootstrap reported success but %s is not loaded", service)
	}
	return nil
}

// waitUntil calls done until it reports true or launchdWait passes.
func waitUntil(done func() bool) bool {
	deadline := time.Now().Add(launchdWait)
	for {
		if done() {
			return true
		}
		if time.Now().After(deadline) {
			return false
		}
		time.Sleep(launchdPoll)
	}
}

func uninstallService() error {
	path := launchAgentPath()
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return fmt.Errorf("no service installed at %s", path)
	}
	target := "gui/" + strconv.Itoa(os.Getuid())
	if out, err := exec.Command("launchctl", "bootout", target+"/"+serviceLabel).CombinedOutput(); err != nil {
		if uout, uerr := exec.Command("launchctl", "unload", "-w", path).CombinedOutput(); uerr != nil {
			return fmt.Errorf("launchctl bootout: %s; unload: %s",
				strings.TrimSpace(string(out)), strings.TrimSpace(string(uout)))
		}
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	fmt.Printf("%s poppy service removed\n", paint(green, "ok"))
	return nil
}

func renderPlist(exe, logPath string) string {
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>Label</key>
	<string>%s</string>
	<key>ProgramArguments</key>
	<array>
		<string>%s</string>
		<string>daemon</string>
		<string>--foreground</string>
	</array>
	<key>EnvironmentVariables</key>
	<dict>
		<key>PATH</key>
		<string>%s</string>
	</dict>
	<key>RunAtLoad</key>
	<true/>
	<!-- Unconditional, not SuccessfulExit=false. The agent is meant to be
	     always-on; restarting only after a failure meant any clean stop -- a
	     SIGTERM at sleep, an operator stop, a unit reinstall that raced a
	     binary swap -- left it down permanently, because nothing on the
	     converge path reinstalls it. The Mac lost its snapshot agent twice
	     that way, on the machine holding the only off-machine backup. -->
	<key>KeepAlive</key>
	<true/>
	<key>ProcessType</key>
	<string>Background</string>
	<key>StandardOutPath</key>
	<string>%s</string>
	<key>StandardErrorPath</key>
	<string>%s</string>
</dict>
</plist>
`, xmlEscape(serviceLabel), xmlEscape(exe), xmlEscape(servicePATH), xmlEscape(logPath), xmlEscape(logPath))
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;")
	return r.Replace(s)
}
