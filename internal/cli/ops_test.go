package cli

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/config"
)

func TestForegroundWritesAndRemovesPidfile(t *testing.T) {
	dir := isolate(t)
	t.Setenv("HOME", dir)
	cfg := config.Defaults()
	cfg.Roots = []string{filepath.Join(dir, "code")}
	if err := config.Save(cfg); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- runAgentLoop(ctx, time.Hour) }()

	want := strconv.Itoa(os.Getpid()) + "\n"
	deadline := time.Now().Add(10 * time.Second)
	for {
		data, _ := os.ReadFile(daemonPidPath())
		if string(data) == want {
			break
		}
		if time.Now().After(deadline) {
			cancel()
			t.Fatalf("pidfile = %q, want %q", data, want)
		}
		time.Sleep(10 * time.Millisecond)
	}

	cancel()
	if err := <-done; err != nil {
		t.Fatalf("runAgentLoop: %v", err)
	}
	if _, err := os.Stat(daemonPidPath()); !os.IsNotExist(err) {
		t.Errorf("pidfile left behind after a clean exit: %v", err)
	}
}

func TestClaimPidfileKeepsAnotherLiveDaemon(t *testing.T) {
	isolate(t)
	other := strconv.Itoa(os.Getppid()) + "\n"
	if err := os.WriteFile(daemonPidPath(), []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := claimPidfile(); err == nil {
		t.Fatal("claimed a pidfile that names another live process")
	}
	if data, _ := os.ReadFile(daemonPidPath()); string(data) != other {
		t.Errorf("pidfile = %q, want it left as %q", data, other)
	}
}
