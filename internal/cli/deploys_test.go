package cli

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestRequireFreshDeploys(t *testing.T) {
	ctx := context.Background()
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("POPPY_CONFIG", filepath.Join(dir, "config.json"))
	t.Setenv("POPPY_DATA_DIR", dir)
	t.Setenv("POPPY_HUB_DIR", "")
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if data, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %s %v", args, data, err)
		}
	}
	git("init", "-b", "state", "hub")
	git("-C", "hub", "-c", "user.name=fixture", "-c", "user.email=fixture@example.invalid", "commit", "--allow-empty", "-m", "initial")
	check := func(want string, args ...string) {
		t.Helper()
		err := runDeploys(ctx, append([]string{"--json"}, args...))
		if want == "" && err != nil || want != "" && (err == nil || !strings.Contains(err.Error(), want)) {
			t.Fatalf("args %v: got %v, want %q", args, err, want)
		}
	}
	check("cannot be used", "--no-pull", "--require-fresh")
	check("direct remote", "--require-fresh")
	if err := os.WriteFile(os.Getenv("POPPY_CONFIG"), []byte(`{"hubRemote":"../upstream"}`), 0600); err != nil {
		t.Fatal(err)
	}
	git("-C", "hub", "remote", "add", "origin", "../upstream")
	check("refresh hub", "--require-fresh")
	check("")
	git("clone", "--bare", "hub", "upstream")
	check("", "--require-fresh")
	t.Setenv("POPPY_HUB_DIR", filepath.Join(dir, "hub"))
	check("direct remote", "--require-fresh")
}
