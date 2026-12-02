package cli

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/madelinecameron/poppy/internal/gittest"
)

func newRepoTop(t *testing.T) string {
	t.Helper()
	r := gittest.New(t, "main")
	top, err := filepath.EvalSymlinks(r.Path)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(top, "a", "b"), 0o755); err != nil {
		t.Fatal(err)
	}
	return top
}

func TestRepoArgFromTop(t *testing.T) {
	top := newRepoTop(t)
	t.Chdir(top)
	got, err := repoArg(nil)
	if err != nil || got != top {
		t.Fatalf("repoArg(nil) = %q, %v; want %q", got, err, top)
	}
}

func TestRepoArgFromSubdirectory(t *testing.T) {
	top := newRepoTop(t)
	t.Chdir(filepath.Join(top, "a", "b"))
	got, err := repoArg(nil)
	if err != nil || got != top {
		t.Fatalf("repoArg(nil) = %q, %v; want %q", got, err, top)
	}
}

func TestRepoArgSubdirectoryArgument(t *testing.T) {
	top := newRepoTop(t)
	got, err := repoArg([]string{filepath.Join(top, "a", "b")})
	if err != nil || got != top {
		t.Fatalf("repoArg = %q, %v; want %q", got, err, top)
	}
}

func TestRepoArgLinkedWorktree(t *testing.T) {
	r := gittest.New(t, "main")
	r.Commit("init", "README", "hi")
	wt := filepath.Join(t.TempDir(), "wt")
	r.Git("worktree", "add", "-q", wt)
	wt, err := filepath.EvalSymlinks(wt)
	if err != nil {
		t.Fatal(err)
	}
	got, err := repoArg([]string{wt})
	if err != nil || got != wt {
		t.Fatalf("repoArg = %q, %v; want %q", got, err, wt)
	}
}

func TestRepoArgOutsideRepository(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("GIT_CEILING_DIRECTORIES", filepath.Dir(dir))
	_, err := repoArg([]string{dir})
	if err == nil || !strings.Contains(err.Error(), "is not a git repository") {
		t.Fatalf("repoArg = %v; want not a git repository error", err)
	}
}

func TestCheckLimit(t *testing.T) {
	for _, limit := range []int{-1, 0} {
		err := checkLimit(limit)
		if err == nil || err.Error() != "--limit must be at least 1" {
			t.Errorf("checkLimit(%d) = %v, want --limit must be at least 1", limit, err)
		}
	}
	for _, limit := range []int{1, 30} {
		if err := checkLimit(limit); err != nil {
			t.Errorf("checkLimit(%d) = %v, want nil", limit, err)
		}
	}
}

func TestTimelineRejectsNegativeLimit(t *testing.T) {
	err := runTimeline(context.Background(), []string{"--limit", "-1"})
	if err == nil || err.Error() != "--limit must be at least 1" {
		t.Fatalf("runTimeline --limit -1 = %v, want --limit must be at least 1", err)
	}
}
