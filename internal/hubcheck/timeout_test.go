//go:build !windows

package hubcheck

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// fakeTools puts stand-ins for git, find or ssh first on PATH. Each one
// appends a line to calls.log and runs the given body. The real git is found
// before PATH changes, so scratchHub still builds a real repository.
func fakeTools(t *testing.T, bodies map[string]string) (calls string) {
	t.Helper()
	dir := t.TempDir()
	calls = filepath.Join(dir, "calls.log")
	for name, body := range bodies {
		script := "#!/bin/sh\necho \"" + name + " $*\" >>'" + calls + "'\n" + body + "\n"
		if err := os.WriteFile(filepath.Join(dir, name), []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return calls
}

// slowGit answers rev-parse at once and makes fsck take the given number of
// seconds, recording the fsck's pid so a test can see whether it was stopped.
func slowGit(seconds int, pidFile string) string {
	return `case "$*" in
  *fsck*) echo $$ >'` + pidFile + `'; exec sleep ` + strconv.Itoa(seconds) + ` ;;
  *) exit 0 ;;
esac`
}

// countCalls counts the runs of one fake tool; for git, only its fsck runs.
func countCalls(t *testing.T, calls, prefix string) int {
	t.Helper()
	data, _ := os.ReadFile(calls)
	n := 0
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, prefix+" ") && (prefix != "git" || strings.Contains(line, " fsck ")) {
			n++
		}
	}
	return n
}

func alive(pid int) bool {
	return syscall.Kill(pid, 0) == nil
}

func TestASlowFsckInsideTheFullBoundRunsOnceAndIsClean(t *testing.T) {
	repo := scratchHub(t)
	calls := fakeTools(t, map[string]string{"git": slowGit(1, filepath.Join(t.TempDir(), "pid"))})

	r := Run(context.Background(), Options{Repo: repo, Fsck: true, Timeout: time.Second, FullTimeout: 10 * time.Second})

	if r.Verdict() != StatusClean || r.TimedOut {
		t.Fatalf("verdict %s, timedOut %v (%s): a check that finished inside its bound is a real answer",
			r.Verdict(), r.TimedOut, r.Reason)
	}
	if n := countCalls(t, calls, "git"); n != 1 {
		t.Errorf("git fsck ran %d times, want exactly once", n)
	}
}

func TestAnFsckPastItsBoundIsStoppedOnTheHubHostAndIsNotClean(t *testing.T) {
	repo := scratchHub(t)
	pidFile := filepath.Join(t.TempDir(), "pid")
	calls := fakeTools(t, map[string]string{"git": slowGit(30, pidFile)})

	start := time.Now()
	r := Run(context.Background(), Options{Repo: repo, Fsck: true, FullTimeout: 2 * time.Second})
	took := time.Since(start)

	if took > 10*time.Second {
		t.Fatalf("took %s; the bound did not stop the check", took)
	}
	if !r.TimedOut {
		t.Error("timedOut is false; a timeout must not read as a transport failure or a finding")
	}
	if r.Fsck.Status != StatusFailed || r.Verdict() == StatusClean || r.Verdict() == StatusFound {
		t.Errorf("fsck %s, verdict %s; an fsck that was stopped neither passed nor found anything",
			r.Fsck.Status, r.Verdict())
	}
	if r.Sweep.Status != StatusClean {
		t.Errorf("sweep = %s; the sweep finished before the fsck and its answer stands", r.Sweep.Status)
	}
	if !strings.Contains(r.Reason, "fullTimeoutSeconds") {
		t.Errorf("reason %q does not name the setting that bounds the fsck", r.Reason)
	}
	if n := countCalls(t, calls, "git"); n != 1 {
		t.Errorf("git fsck ran %d times, want exactly once", n)
	}
	data, err := os.ReadFile(pidFile)
	if err != nil {
		t.Fatal(err)
	}
	pid, _ := strconv.Atoi(strings.TrimSpace(string(data)))
	for range 20 {
		if !alive(pid) {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Errorf("git fsck (pid %d) is still running after the check gave up; the next cycle would overlap it", pid)
}

func TestZeroLengthFilesStayVisibleWhenTheFsckTimesOut(t *testing.T) {
	repo := scratchHub(t)
	if err := os.WriteFile(filepath.Join(repo, "objects", "pack", "tmp_pack_empty"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	fakeTools(t, map[string]string{"git": slowGit(30, filepath.Join(t.TempDir(), "pid"))})

	r := Run(context.Background(), Options{Repo: repo, Fsck: true, FullTimeout: 2 * time.Second})

	if r.Verdict() != StatusFound || r.ZeroCount != 1 || len(r.Zero) != 1 {
		t.Fatalf("verdict %s, zeroCount %d, zero %v; the timeout hid the finding", r.Verdict(), r.ZeroCount, r.Zero)
	}
	if !r.TimedOut {
		t.Error("timedOut is false while the fsck was stopped")
	}
	if !strings.Contains(r.Reason, "zero-length") {
		t.Errorf("reason %q leads with the timeout rather than the corruption", r.Reason)
	}
}

func TestASweepPastItsBoundIsStoppedAndNotClean(t *testing.T) {
	repo := scratchHub(t)
	fakeTools(t, map[string]string{"find": "exec sleep 3"})

	start := time.Now()
	r := Run(context.Background(), Options{Repo: repo, Timeout: 300 * time.Millisecond, FullTimeout: time.Minute})

	if took := time.Since(start); took > 2*time.Second {
		t.Errorf("took %s; a sweep-only check used more than the sweep's bound", took)
	}
	if !r.TimedOut || r.Verdict() != StatusFailed {
		t.Errorf("timedOut %v, verdict %s, want a timed-out failure", r.TimedOut, r.Verdict())
	}
	if !strings.Contains(r.Reason, "300ms") {
		t.Errorf("reason %q does not say which bound expired", r.Reason)
	}
}

func TestARestartGivesASweepOnlyCheckTheFullBound(t *testing.T) {
	if _, err := os.Stat("/proc/sys/kernel/random/boot_id"); err != nil {
		t.Skip("this host has no boot id to compare")
	}
	repo := scratchHub(t)
	calls := fakeTools(t, map[string]string{"git": slowGit(2, filepath.Join(t.TempDir(), "pid"))})

	r := Run(context.Background(), Options{
		Repo:        repo,
		Fsck:        false,
		PrevBoot:    "a-boot-before-the-restart",
		Timeout:     time.Second,
		FullTimeout: 20 * time.Second,
	})

	if r.Fsck.Status != StatusClean || r.TimedOut {
		t.Fatalf("fsck %s, timedOut %v (%s): the forced fsck was held to the sweep's bound",
			r.Fsck.Status, r.TimedOut, r.Reason)
	}
	if n := countCalls(t, calls, "git"); n != 1 {
		t.Errorf("git fsck ran %d times, want exactly once", n)
	}
}

func TestATransportFailureIsNotATimeout(t *testing.T) {
	calls := fakeTools(t, map[string]string{
		"ssh": "echo 'ssh: connect to host hub.example port 22: Connection refused' >&2; exit 255",
	})

	r := Run(context.Background(), Options{Repo: "/srv/hub.git", Host: "ops@hub.example", Fsck: true})

	if r.Verdict() != StatusFailed || r.TimedOut {
		t.Errorf("verdict %s, timedOut %v, want a failure that is not a timeout", r.Verdict(), r.TimedOut)
	}
	if !strings.Contains(r.Reason, "Connection refused") {
		t.Errorf("reason %q does not carry what ssh said", r.Reason)
	}
	data, _ := os.ReadFile(calls)
	for _, want := range []string{"BatchMode=yes", "StrictHostKeyChecking=accept-new", "ConnectTimeout=10"} {
		if !strings.Contains(string(data), want) {
			t.Errorf("ssh was run without %s: %s", want, data)
		}
	}
	if n := countCalls(t, calls, "ssh"); n != 1 {
		t.Errorf("ssh ran %d times, want exactly once", n)
	}
}

func TestACutOffReportKeepsZeroLengthFindingsOnly(t *testing.T) {
	var found Result
	parse(&found, "poppy-hubcheck 1\nzero-count 2\nsweep found\nzero objects/pack/a.pack\n")
	if found.Verdict() != StatusFound || found.ZeroCount != 2 || !found.Sweep.Truncated {
		t.Errorf("verdict %s, zeroCount %d, truncated %v; a finding was dropped with the rest of the report",
			found.Verdict(), found.ZeroCount, found.Sweep.Truncated)
	}

	var clean Result
	parse(&clean, "poppy-hubcheck 1\nzero-count 0\nsweep clean\n")
	if clean.Sweep.Status != StatusFailed || clean.Verdict() != StatusFailed {
		t.Errorf("a cut-off clean sweep parsed to sweep %s, verdict %s", clean.Sweep.Status, clean.Verdict())
	}
}

func TestBoundsHaveDefaultsAndLimits(t *testing.T) {
	for name, c := range map[string]struct {
		opts        Options
		sweep, full time.Duration
	}{
		"unset":                   {Options{}, DefaultTimeout, DefaultFullTimeout},
		"negative":                {Options{Timeout: -time.Second, FullTimeout: -time.Second}, DefaultTimeout, DefaultFullTimeout},
		"overridden":              {Options{Timeout: 30 * time.Second, FullTimeout: 15 * time.Minute}, 30 * time.Second, 15 * time.Minute},
		"beyond the limit":        {Options{Timeout: 1000 * time.Hour, FullTimeout: 1000 * time.Hour}, MaxTimeout, MaxTimeout},
		"full shorter than sweep": {Options{Timeout: 5 * time.Minute, FullTimeout: time.Minute}, time.Minute, time.Minute},
	} {
		sweep, full := c.opts.bounds()
		if sweep != c.sweep || full != c.full {
			t.Errorf("%s: bounds = %s, %s, want %s, %s", name, sweep, full, c.sweep, c.full)
		}
	}
	if got := fsckBudget(DefaultFullTimeout); got != 580 {
		t.Errorf("fsck budget for the default bound = %ds, want 580", got)
	}
	if got := fsckBudget(time.Second); got != 1 {
		t.Errorf("fsck budget for a one-second bound = %ds, want 1", got)
	}
}
