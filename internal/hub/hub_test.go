package hub

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/gittest"
	"github.com/madelinecameron/poppy/internal/gitx"
	"github.com/madelinecameron/poppy/internal/model"
)

func manifestFor(machine string, repos int) model.Manifest {
	return model.Manifest{
		Schema:    model.SchemaVersion,
		Machine:   machine,
		OS:        "linux",
		Arch:      "arm64",
		Version:   "test",
		RepoCount: repos,
		Heartbeat: time.Now().UTC(),
	}
}

func repoFor(machine, name string, dirty int) model.Repo {
	r := model.Repo{
		Schema:  model.SchemaVersion,
		RepoID:  "repo-" + name,
		PathID:  machine + "-" + name,
		Machine: machine,
		Name:    name,
		Path:    "/code/" + name,
		Head:    model.Head{Branch: "main"},
	}
	if dirty > 0 {
		now := time.Now().UTC()
		r.Dirty = model.Dirty{Unstaged: dirty}
		r.DirtySince = &now
	}
	return r
}

func openStore(t *testing.T, dir, remote string) *Store {
	t.Helper()
	s, err := Open(context.Background(), dir, remote)
	if err != nil {
		t.Fatalf("open store %s: %v", dir, err)
	}
	return s
}

func machineNames(f model.Fleet) []string {
	var out []string
	for _, m := range f.Machines {
		out = append(out, m.Manifest.Machine)
	}
	return out
}

func TestPublishAndReadRoundTripLocalOnly(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")

	repos := []model.Repo{repoFor("laptop", "poppy", 3), repoFor("laptop", "api", 0)}
	if _, err := s.Publish(context.Background(), manifestFor("laptop", len(repos)), repos); err != nil {
		t.Fatalf("publish: %v", err)
	}

	fleet, err := s.Fleet()
	if err != nil {
		t.Fatalf("fleet: %v", err)
	}
	if len(fleet.Machines) != 1 {
		t.Fatalf("machines = %v, want [laptop]", machineNames(fleet))
	}
	if got := len(fleet.Machines[0].Repos); got != 2 {
		t.Errorf("repos = %d, want 2", got)
	}
}

// Each machine owns its own directory, so two machines publishing to one hub
// must both survive rather than the later push replacing the earlier state.
func TestTwoMachinesConverge(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()

	laptop := openStore(t, filepath.Join(root, "laptop"), remote)
	devbox := openStore(t, filepath.Join(root, "devbox"), remote)

	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 2)}); err != nil {
		t.Fatalf("laptop publish: %v", err)
	}
	if _, err := devbox.Publish(ctx, manifestFor("devbox", 1), []model.Repo{repoFor("devbox", "api", 5)}); err != nil {
		t.Fatalf("devbox publish: %v", err)
	}

	if err := laptop.Pull(ctx); err != nil {
		t.Fatalf("laptop pull: %v", err)
	}
	fleet, err := laptop.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if got := machineNames(fleet); len(got) != 2 {
		t.Fatalf("machines = %v, want laptop and devbox", got)
	}
	for _, m := range fleet.Machines {
		if len(m.Repos) != 1 {
			t.Errorf("%s has %d repos, want 1", m.Manifest.Machine, len(m.Repos))
		}
	}
}

// A machine that publishes while the hub is unreachable must keep its state
// locally and converge with the fleet once the hub returns, without losing
// updates that other machines published in the meantime.
func TestOfflineMachineConvergesOnReconnect(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()
	laptopDir := filepath.Join(root, "laptop")

	laptop := openStore(t, laptopDir, remote)
	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 1)}); err != nil {
		t.Fatalf("initial publish: %v", err)
	}

	offline := openStore(t, laptopDir, filepath.Join(root, "gone"))
	pushed, _ := offline.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 9)})
	if pushed {
		t.Fatal("publish reported success against an unreachable hub")
	}
	fleet, err := offline.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet.Machines) != 1 || fleet.Machines[0].Repos[0].Dirty.Unstaged != 9 {
		t.Errorf("offline state not retained locally: %+v", fleet.Machines)
	}

	devbox := openStore(t, filepath.Join(root, "devbox"), remote)
	if _, err := devbox.Publish(ctx, manifestFor("devbox", 1), []model.Repo{repoFor("devbox", "api", 4)}); err != nil {
		t.Fatalf("devbox publish: %v", err)
	}

	reconnected := openStore(t, laptopDir, remote)
	pushed, err = reconnected.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 9)})
	if err != nil {
		t.Fatalf("reconnect publish: %v", err)
	}
	if !pushed {
		t.Fatal("reconnect publish did not reach the hub")
	}

	fleet, err = reconnected.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if got := machineNames(fleet); len(got) != 2 {
		t.Fatalf("machines = %v, want laptop and devbox", got)
	}
	for _, m := range fleet.Machines {
		if m.Manifest.Machine == "laptop" && m.Repos[0].Dirty.Unstaged != 9 {
			t.Errorf("laptop state lost on reconnect: %+v", m.Repos[0].Dirty)
		}
		if m.Manifest.Machine == "devbox" && m.Repos[0].Dirty.Unstaged != 4 {
			t.Errorf("devbox state lost: %+v", m.Repos[0].Dirty)
		}
	}
}

// A repository that is deleted or moved must disappear from the fleet view
// rather than lingering as a phantom entry.
func TestPublishRemovesVanishedRepos(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")

	both := []model.Repo{repoFor("laptop", "poppy", 0), repoFor("laptop", "api", 0)}
	if _, err := s.Publish(ctx, manifestFor("laptop", 2), both); err != nil {
		t.Fatal(err)
	}
	one := []model.Repo{repoFor("laptop", "poppy", 0)}
	if _, err := s.Publish(ctx, manifestFor("laptop", 1), one); err != nil {
		t.Fatal(err)
	}

	fleet, err := s.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	repos := fleet.Machines[0].Repos
	if len(repos) != 1 || repos[0].Name != "poppy" {
		t.Errorf("repos = %+v, want only poppy", repos)
	}
}

func TestNextSeqAdvancesPerMachine(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")

	if got := s.NextSeq("laptop"); got != 1 {
		t.Errorf("first seq = %d, want 1", got)
	}
	m := manifestFor("laptop", 0)
	m.Seq = s.NextSeq("laptop")
	if _, err := s.Publish(ctx, m, nil); err != nil {
		t.Fatal(err)
	}
	if got := s.NextSeq("laptop"); got != 2 {
		t.Errorf("second seq = %d, want 2", got)
	}
	if got := s.NextSeq("devbox"); got != 1 {
		t.Errorf("unknown machine seq = %d, want 1", got)
	}
}

func TestReadMachineReturnsPreviousStateByPathID(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")

	r := repoFor("laptop", "poppy", 4)
	if _, err := s.Publish(ctx, manifestFor("laptop", 1), []model.Repo{r}); err != nil {
		t.Fatal(err)
	}

	prev := s.ReadMachine("laptop")
	got, ok := prev[r.PathID]
	if !ok {
		t.Fatalf("path id %q missing from %v", r.PathID, prev)
	}
	if got.Dirty.Unstaged != 4 {
		t.Errorf("dirty = %+v, want 4 unstaged", got.Dirty)
	}
	if len(s.ReadMachine("nonexistent")) != 0 {
		t.Error("unknown machine returned state")
	}
}

func TestOpenSucceedsAgainstEmptyRemote(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)

	s := openStore(t, filepath.Join(t.TempDir(), "hub"), remote)
	pushed, err := s.Publish(ctx, manifestFor("laptop", 0), nil)
	if err != nil {
		t.Fatalf("publish to fresh hub: %v", err)
	}
	if !pushed {
		t.Error("first publish to an empty hub did not reach it")
	}
}

func TestFleetOnEmptyStore(t *testing.T) {
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")
	fleet, err := s.Fleet()
	if err != nil {
		t.Fatalf("fleet on empty store: %v", err)
	}
	if len(fleet.Machines) != 0 {
		t.Errorf("machines = %v, want none", machineNames(fleet))
	}
}

// readOnly makes dir unwritable for the rest of the test, restoring the mode
// afterwards so the temporary directory can still be removed.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permissions")
	}
	info, err := os.Stat(dir)
	if err != nil {
		t.Fatalf("stat %s: %v", dir, err)
	}
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatalf("chmod %s: %v", dir, err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, info.Mode()) })
}

func TestOpenReadCreatesNothingWhereOpenWouldFail(t *testing.T) {
	parent := t.TempDir()
	readOnly(t, parent)
	dir := filepath.Join(parent, "hub")

	if _, err := Open(context.Background(), dir, ""); err == nil {
		t.Fatal("Open on an unwritable parent succeeded; the test no longer covers the failure")
	}

	s := OpenRead(dir, "")
	if s.Exists() {
		t.Error("Exists() = true for a hub that was never created")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("OpenRead created %s; a read must leave nothing behind", dir)
	}
}

func TestOpenReadServesFleetFromAnUnwritableHub(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "hub")
	s := openStore(t, dir, "")
	repos := []model.Repo{repoFor("laptop", "poppy", 3)}
	if _, err := s.Publish(context.Background(), manifestFor("laptop", len(repos)), repos); err != nil {
		t.Fatalf("publish: %v", err)
	}

	// Both the work tree and the git directory: pinning an identity rewrites
	// .git/config through a lock file beside it.
	readOnly(t, filepath.Join(dir, ".git"))
	readOnly(t, dir)

	if _, err := Open(context.Background(), dir, ""); err == nil {
		t.Fatal("Open succeeded on an unwritable hub; it is expected to write")
	}

	r := OpenRead(dir, "")
	if !r.Exists() {
		t.Fatal("Exists() = false for a hub that is present")
	}
	fleet, err := r.Fleet()
	if err != nil {
		t.Fatalf("fleet: %v", err)
	}
	if got := machineNames(fleet); len(got) != 1 || got[0] != "laptop" {
		t.Fatalf("machines = %v, want [laptop]", got)
	}
	if got := len(fleet.Machines[0].Repos); got != 1 {
		t.Fatalf("repos = %d, want 1", got)
	}
}

func sessionFor(machine, id string) model.Session {
	now := time.Now().UTC()
	return model.Session{
		Schema: model.SchemaVersion, Machine: machine, Harness: "claude", SessionID: id,
		Mailbox: "key." + id, FirstSeen: now, LastSeen: now,
		Repos: []model.SessionRepo{{Path: "/code/poppy", Name: "poppy", RepoID: "repo-poppy", Branch: "main", FirstSeen: now, LastSeen: now}},
	}
}

func commitCount(t *testing.T, bare string) string {
	t.Helper()
	return (&gittest.Repo{T: t, Path: bare}).Git("rev-list", "--count", Branch)
}

// Sessions published by one machine reach another without disturbing either
// machine's repositories.
func TestSessionsConvergeAcrossMachines(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()
	laptop := openStore(t, filepath.Join(root, "laptop"), remote)
	devbox := openStore(t, filepath.Join(root, "devbox"), remote)

	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 0)}); err != nil {
		t.Fatal(err)
	}
	pushed, err := laptop.PublishSessions(ctx, "laptop", []model.Session{sessionFor("laptop", "s1"), sessionFor("laptop", "s2")})
	if err != nil || !pushed {
		t.Fatalf("publish sessions: pushed=%v err=%v", pushed, err)
	}
	// A later scan rewrites repos and must leave sessions alone.
	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 1)}); err != nil {
		t.Fatal(err)
	}

	if err := devbox.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	fleet, err := devbox.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if len(fleet.Machines) != 1 {
		t.Fatalf("machines = %v", machineNames(fleet))
	}
	m := fleet.Machines[0]
	if len(m.Sessions) != 2 || len(m.Repos) != 1 {
		t.Fatalf("laptop has %d sessions and %d repos, want 2 and 1", len(m.Sessions), len(m.Repos))
	}
	if m.Sessions[0].Mailbox == "" || m.Sessions[0].Repos[0].RepoID != "repo-poppy" {
		t.Errorf("session = %+v", m.Sessions[0])
	}
}

func TestPublishSessionsRemovesPrunedSessions(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")

	s.PublishSessions(ctx, "laptop", []model.Session{sessionFor("laptop", "s1"), sessionFor("laptop", "s2")})
	s.PublishSessions(ctx, "laptop", []model.Session{sessionFor("laptop", "s2")})

	got := s.ReadSessions("laptop")
	if len(got) != 1 || got[0].SessionID != "s2" {
		t.Errorf("sessions = %+v, want only s2", got)
	}
}

// The agent calls PublishSessions on a timer; an unchanged set must not put a
// commit in the hub each time.
func TestPublishSessionsPushesNothingWhenUnchanged(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), remote)
	list := []model.Session{sessionFor("laptop", "s1")}

	if pushed, err := s.PublishSessions(ctx, "laptop", list); err != nil || !pushed {
		t.Fatalf("first publish: pushed=%v err=%v", pushed, err)
	}
	before := commitCount(t, remote)
	pushed, err := s.PublishSessions(ctx, "laptop", list)
	if err != nil {
		t.Fatal(err)
	}
	if pushed {
		t.Error("an unchanged set was pushed")
	}
	if after := commitCount(t, remote); after != before {
		t.Errorf("hub went from %s to %s commits", before, after)
	}
}

func deployFor(id string, at time.Time) model.Deploy {
	return model.Deploy{ID: id, Time: at, Project: "workplace", Env: "prod", Service: "mailbox", OK: true, Revision: "abc"}
}

// Deploys published by one machine reach another, newest first, and survive
// the next scan rewriting that machine's repositories.
func TestDeploysConvergeAcrossMachines(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()
	laptop := openStore(t, filepath.Join(root, "laptop"), remote)
	devbox := openStore(t, filepath.Join(root, "devbox"), remote)
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 0)}); err != nil {
		t.Fatal(err)
	}
	if pushed, err := laptop.PublishDeploys(ctx, "laptop", []model.Deploy{deployFor("d1", at), deployFor("d2", at.Add(time.Hour))}); err != nil || !pushed {
		t.Fatalf("publish deploys: pushed=%v err=%v", pushed, err)
	}
	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 1)}); err != nil {
		t.Fatal(err)
	}

	if err := devbox.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	fleet, err := devbox.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	got := fleet.Deploys(at.Add(-time.Minute))
	if len(got) != 2 || got[0].ID != "d2" || got[0].Machine != "laptop" {
		t.Fatalf("deploys = %+v, want d2 then d1 from laptop", got)
	}
	if recent := fleet.Deploys(at.Add(time.Minute)); len(recent) != 1 {
		t.Errorf("since filter kept %d, want 1", len(recent))
	}
}

func TestPublishDeploysRemovesPrunedDeploys(t *testing.T) {
	ctx := context.Background()
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), "")
	at := time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

	s.PublishDeploys(ctx, "laptop", []model.Deploy{deployFor("d1", at), deployFor("d2", at)})
	s.PublishDeploys(ctx, "laptop", []model.Deploy{deployFor("d2", at)})

	if got := s.ReadDeploys("laptop"); len(got) != 1 || got[0].ID != "d2" {
		t.Errorf("deploys = %+v, want only d2", got)
	}
}

func TestRetireRemovesOneMachineEverywhereInOneCommit(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()

	laptop := openStore(t, filepath.Join(root, "laptop"), remote)
	gone := openStore(t, filepath.Join(root, "gone"), remote)
	if _, err := laptop.Publish(ctx, manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", 0)}); err != nil {
		t.Fatal(err)
	}
	if _, err := gone.Publish(ctx, manifestFor("Mac.localdomain", 1), []model.Repo{repoFor("Mac.localdomain", "api", 1)}); err != nil {
		t.Fatal(err)
	}
	if _, err := gone.PublishDeploys(ctx, "Mac.localdomain", []model.Deploy{{ID: "d1", Time: time.Now(), Project: "p", Env: "e", Service: "s"}}); err != nil {
		t.Fatal(err)
	}
	if err := laptop.Pull(ctx); err != nil {
		t.Fatal(err)
	}

	files, err := laptop.MachineFiles("Mac.localdomain")
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 3 {
		t.Fatalf("files = %v, want manifest, repo and deploy", files)
	}
	before, _ := laptop.git.Run(ctx, "rev-list", "--count", "HEAD")

	pushed, err := laptop.Retire(ctx, "Mac.localdomain")
	if err != nil || !pushed {
		t.Fatalf("retire: pushed=%v err=%v", pushed, err)
	}
	after, _ := laptop.git.Run(ctx, "rev-list", "--count", "HEAD")
	if before == after {
		t.Error("retire made no commit")
	}
	if subject, _ := laptop.git.Run(ctx, "log", "-1", "--format=%s"); len(subject) < 7 || subject[:7] != "retire(" {
		t.Errorf("commit subject = %q", subject)
	}

	if err := gone.Pull(ctx); err != nil {
		t.Fatal(err)
	}
	fleet, err := gone.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if got := machineNames(fleet); len(got) != 1 || got[0] != "laptop" {
		t.Errorf("machines after retire = %v, want only laptop", got)
	}
}

func TestRetireRefusesANameThatIsAPath(t *testing.T) {
	s := openStore(t, t.TempDir(), "")
	for _, name := range []string{"", ".", "..", "../x", "a/b", `a\b`} {
		if _, err := s.Retire(context.Background(), name); err == nil {
			t.Errorf("retire %q succeeded", name)
		}
		if _, err := s.MachineFiles(name); err == nil {
			t.Errorf("machine files %q succeeded", name)
		}
	}
}

func TestDeployWatchRepublishKeepsCompletedAttempt(t *testing.T) {
	ctx := context.Background()
	remote := gittest.NewBare(t, Branch)
	root := t.TempDir()
	writer := openStore(t, filepath.Join(root, "writer"), remote)
	stale := openStore(t, filepath.Join(root, "stale"), remote)
	now := time.Now().UTC()
	deploy := deployFor("attempt-1", now)
	deploy.OK = true
	deploy.WorkRef = "https://github.com/example/service/issues/31"
	deploy.PRURL = "https://github.com/example/service/pull/43"
	deploy.Watch = &model.DeployWatch{State: model.DeployWatching, Until: now.Add(time.Minute)}
	completed := deploy
	end := now.Add(time.Minute)
	completed.Watch = &model.DeployWatch{
		State: model.DeployWatchDone, Until: deploy.Watch.Until, FinishedAt: &end,
		Result: "rollback_failed",
	}
	second := deployFor("attempt-2", now.Add(time.Second))
	second.OK = true

	if _, err := writer.PublishDeploys(ctx, "worker", []model.Deploy{completed, second}); err != nil {
		t.Fatal(err)
	}
	deploy.WorkRef, deploy.PRURL = "", ""
	if _, err := stale.PublishDeploys(ctx, "worker", []model.Deploy{deploy, second}); err != nil {
		t.Fatal(err)
	}
	got := stale.ReadDeploys("worker")
	if len(got) != 2 || got[0].ID != second.ID || got[1].ID != deploy.ID ||
		got[1].Watch.Result != "rollback_failed" || got[1].WorkRef != completed.WorkRef ||
		got[1].PRURL != completed.PRURL || !got[1].Failed() {
		t.Fatalf("published attempts = %+v", got)
	}
}

func seededRemote(t *testing.T) string {
	t.Helper()
	bare := gittest.NewBare(t, Branch)
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), bare)
	for _, dirty := range []int{1, 2, 3} {
		if pushed, err := s.Publish(context.Background(), manifestFor("laptop", 1), []model.Repo{repoFor("laptop", "poppy", dirty)}); err != nil || !pushed {
			t.Fatalf("seed publish: pushed=%v err=%v", pushed, err)
		}
	}
	return bare
}

func requireJoined(t *testing.T, s *Store, remote string) {
	t.Helper()
	ctx := context.Background()
	for range 2 {
		if pushed, err := s.Publish(ctx, manifestFor("desktop", 0), nil); err != nil || !pushed {
			t.Fatalf("publish: pushed=%v err=%v", pushed, err)
		}
	}
	if out, err := s.git.Run(ctx, "rev-parse", "--is-shallow-repository"); err != nil || out != "true" {
		t.Errorf("is-shallow-repository = %q, %v; want true", out, err)
	}
	reader := openStore(t, filepath.Join(t.TempDir(), "hub"), remote)
	fleet, err := reader.Fleet()
	if err != nil {
		t.Fatal(err)
	}
	if got := machineNames(fleet); len(got) != 2 {
		t.Errorf("machines on the remote = %v, want desktop and laptop", got)
	}
}

func TestNewMachineFetchesOnlyTheLatestState(t *testing.T) {
	remote := "file://" + seededRemote(t)
	s := openStore(t, filepath.Join(t.TempDir(), "hub"), remote)

	if out, err := s.git.Run(context.Background(), "rev-list", "--count", "HEAD"); err != nil || out != "1" {
		t.Errorf("commits fetched = %q, %v; want 1", out, err)
	}
	requireJoined(t, s, remote)
}

func TestInterruptedCloneRecovers(t *testing.T) {
	remote := "file://" + seededRemote(t)
	dir := t.TempDir()
	if _, err := gitx.New(dir).Run(context.Background(), "init", "-b", "main", "."); err != nil {
		t.Fatal(err)
	}
	requireJoined(t, openStore(t, dir, remote), remote)
}

func TestMachineStartedOfflineJoinsWithAShallowFetch(t *testing.T) {
	remote := "file://" + seededRemote(t)
	dir := filepath.Join(t.TempDir(), "hub")
	offline := openStore(t, dir, "file://"+filepath.Join(t.TempDir(), "absent"))
	if pushed, err := offline.Publish(context.Background(), manifestFor("desktop", 0), nil); err == nil || pushed {
		t.Fatalf("offline publish: pushed=%v err=%v", pushed, err)
	}
	requireJoined(t, openStore(t, dir, remote), remote)
}

// A push of a few objects arrives loose, and git leaves loose objects to the
// kernel's own schedule unless told otherwise.
func TestOpenFlushesObjectsToDisk(t *testing.T) {
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "hub")
	openStore(t, dir, "")
	git := gitx.New(dir)
	if _, err := git.Run(ctx, "config", "--unset", "core.fsync"); err != nil {
		t.Fatal(err)
	}

	openStore(t, dir, "")
	trace := filepath.Join(t.TempDir(), "trace")
	git.Extra = []string{"GIT_TRACE2_EVENT=" + trace}
	if _, err := git.Run(ctx, "commit", "--allow-empty", "--quiet", "-m", "x"); err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(trace)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"name":"hardware-flush"`) {
		t.Error("a commit in an existing hub copy was not flushed to disk")
	}
}
