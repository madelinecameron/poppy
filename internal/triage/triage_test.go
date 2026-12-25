package triage

import (
	"strings"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/model"
)

var now = time.Date(2026, 12, 1, 12, 0, 0, 0, time.UTC)

func ago(d time.Duration) *time.Time { t := now.Add(-d); return &t }

const day = 24 * time.Hour

var origin = map[string]string{"origin": "git@x:a/b.git"}

func repo(f func(*model.Repo)) model.Repo {
	r := model.Repo{
		Name: "r", Path: "/code/r", Remotes: origin,
		Head:       model.Head{Branch: "main", SHA: "a"},
		Branches:   []model.Branch{{Name: "main", SHA: "a", Upstream: "origin/main"}},
		LastCommit: &model.Commit{When: *ago(day)},
		UpdatedAt:  now,
	}
	f(&r)
	return r
}

func one(t *testing.T, r model.Repo) Proposal {
	t.Helper()
	ps := Propose(model.Fleet{Machines: []model.MachineState{{
		Manifest: model.Manifest{Machine: "m", Heartbeat: now},
		Repos:    []model.Repo{r},
	}}}, now, time.Hour)
	if len(ps) != 1 {
		t.Fatalf("got %d proposals, want 1", len(ps))
	}
	return ps[0]
}

var dirty = model.Dirty{Unstaged: 1}
var synced = &model.SnapshotRef{Synced: true}
var goneBranches = []model.Branch{{Name: "old", SHA: "b", Upstream: "origin/old", Gone: true}}

func TestRules(t *testing.T) {
	cases := []struct {
		name string
		mod  func(*model.Repo)
		want string
	}{
		{"1 broken", func(r *model.Repo) { r.Broken, r.Error = true, "boom" }, Inspect},
		{"1 over 2", func(r *model.Repo) { r.Broken = true; r.Dirty = dirty }, Inspect},
		{"2 dirty no snapshot", func(r *model.Repo) { r.Dirty = dirty }, BackUp},
		{"2 dirty unsynced snapshot", func(r *model.Repo) {
			r.Dirty = dirty
			r.Snapshot = &model.SnapshotRef{}
			r.DirtySince = ago(30 * day)
		}, BackUp},
		{"2 over 3", func(r *model.Repo) { r.Dirty = dirty; r.Claim = &model.Claim{By: "x"} }, BackUp},
		{"3 claim", func(r *model.Repo) { r.Dirty = dirty; r.Snapshot = synced; r.Claim = &model.Claim{By: "x"} }, DropCopy},
		{"3 over 4", func(r *model.Repo) {
			r.Claim = &model.Claim{By: "x"}
			r.Branches[0].Ahead = 1
		}, DropCopy},
		{"4 push", func(r *model.Repo) { r.Branches[0].Ahead = 1 }, Push},
		{"4 over 5", func(r *model.Repo) {
			r.Dirty, r.Snapshot, r.DirtySince = dirty, synced, ago(20*day)
			r.Branches[0].Ahead = 1
		}, Push},
		{"5 long dirty", func(r *model.Repo) { r.Dirty, r.Snapshot, r.DirtySince = dirty, synced, ago(20*day) }, FinishOrArchive},
		{"5 over 6", func(r *model.Repo) {
			r.Dirty, r.Snapshot, r.DirtySince, r.Stashes = dirty, synced, ago(20*day), 1
		}, FinishOrArchive},
		{"5 short dirty stays put", func(r *model.Repo) { r.Dirty, r.Snapshot, r.DirtySince = dirty, synced, ago(day) }, Leave},
		{"6 stashes", func(r *model.Repo) { r.Stashes = 2 }, ReviewStashes},
		{"6 over 7", func(r *model.Repo) {
			r.Remotes, r.Stashes = nil, 1
			r.LastCommit.When = *ago(200 * day)
		}, ReviewStashes},
		{"7 archive", func(r *model.Repo) { r.Remotes = nil; r.LastCommit.When = *ago(100 * day) }, Archive},
		{"7 over 8", func(r *model.Repo) { r.Remotes = nil; r.LastCommit.When = *ago(91 * day) }, Archive},
		{"8 add remote", func(r *model.Repo) { r.Remotes = nil }, AddRemote},
		{"8 over 9", func(r *model.Repo) { r.Remotes = nil; r.Branches = append(r.Branches, goneBranches...) }, AddRemote},
		{"9 delete branch", func(r *model.Repo) { r.Branches = append(r.Branches, goneBranches...) }, DeleteBranch},
		{"9 not when dirty", func(r *model.Repo) {
			r.Branches = append(r.Branches, goneBranches...)
			r.Dirty, r.Snapshot, r.DirtySince = dirty, synced, ago(day)
		}, Leave},
		{"10 leave", func(r *model.Repo) { r.Branches = append(r.Branches, goneBranches...); r.Head.Branch = "old" }, Leave},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := one(t, repo(c.mod)).Action; got != c.want {
				t.Errorf("action = %s, want %s", got, c.want)
			}
		})
	}
}

func TestCleanRepoIsNotListed(t *testing.T) {
	f := model.Fleet{Machines: []model.MachineState{{Repos: []model.Repo{repo(func(*model.Repo) {})}}}}
	if ps := Propose(f, now, time.Hour); len(ps) != 0 {
		t.Errorf("got %d proposals for a clean repo", len(ps))
	}
}

func TestPushCommandsAndRemote(t *testing.T) {
	p := one(t, repo(func(r *model.Repo) {
		r.Remotes = map[string]string{"zeta": "z", "alpha": "a"}
		r.Branches = []model.Branch{{Name: "my 'odd' branch", SHA: "a"}}
	}))
	want := `git -C '/code/r' push -u 'alpha' 'my '\''odd'\'' branch'`
	if len(p.Commands) != 1 || p.Commands[0] != want {
		t.Errorf("commands = %q, want %q", p.Commands, want)
	}
	p = one(t, repo(func(r *model.Repo) {
		r.Remotes = map[string]string{"zeta": "z", "origin": "o"}
		r.Branches[0].Ahead = 1
	}))
	if !strings.Contains(p.Commands[0], "push -u 'origin' 'main'") {
		t.Errorf("origin not preferred: %q", p.Commands)
	}
}

func TestPushUsesTheBranchsOwnRemote(t *testing.T) {
	p := one(t, repo(func(r *model.Repo) {
		r.Remotes = map[string]string{"origin": "o", "fork": "f"}
		r.Branches = []model.Branch{
			{Name: "a", SHA: "a", Upstream: "fork/a", Ahead: 1},
			{Name: "b", SHA: "b"},
		}
	}))
	if len(p.Commands) != 2 ||
		!strings.Contains(p.Commands[0], "push -u 'fork' 'a'") ||
		!strings.Contains(p.Commands[1], "push -u 'origin' 'b'") {
		t.Errorf("commands = %q", p.Commands)
	}
}

func TestStaleFollowsTheGivenThreshold(t *testing.T) {
	f := model.Fleet{Machines: []model.MachineState{{
		Manifest: model.Manifest{Machine: "m", Heartbeat: *ago(2 * time.Hour)},
		Repos:    []model.Repo{repo(func(r *model.Repo) { r.Stashes = 1 })},
	}}}
	if ps := Propose(f, now, 3*time.Hour); ps[0].Stale {
		t.Error("marked stale under a 3h threshold")
	}
	if ps := Propose(f, now, time.Hour); !ps[0].Stale {
		t.Error("not marked stale under a 1h threshold")
	}
}

func TestNoCommandCanLoseWork(t *testing.T) {
	bad := []string{" -D", "--force", " -f", "rm ", "reset", "clean", "stash drop", "stash clear", "stash pop"}
	for _, c := range []func(*model.Repo){
		func(r *model.Repo) { r.Broken = true },
		func(r *model.Repo) { r.Dirty = dirty },
		func(r *model.Repo) { r.Branches[0].Ahead = 1 },
		func(r *model.Repo) { r.Stashes = 1 },
		func(r *model.Repo) { r.Branches = append(r.Branches, goneBranches...) },
	} {
		p := one(t, repo(c))
		for _, cmd := range p.Commands {
			for _, b := range bad {
				if strings.Contains(cmd, b) {
					t.Errorf("%s: command %q contains %q", p.Action, cmd, b)
				}
			}
		}
	}
	p := one(t, repo(func(r *model.Repo) { r.Branches = append(r.Branches, goneBranches...) }))
	if p.Commands[0] != "git -C '/code/r' branch -d 'old'" {
		t.Errorf("delete command = %q", p.Commands[0])
	}
}

func TestStaleMachineIsListedAndMarked(t *testing.T) {
	f := model.Fleet{Machines: []model.MachineState{{
		Manifest: model.Manifest{Machine: "old", Heartbeat: *ago(5 * time.Hour)},
		Repos:    []model.Repo{repo(func(r *model.Repo) { r.Stashes = 1 })},
	}}}
	ps := Propose(f, now, time.Hour)
	if len(ps) != 1 || !ps[0].Stale {
		t.Errorf("proposals = %+v, want one marked stale", ps)
	}
}

func TestOrderIsRuleThenOldest(t *testing.T) {
	mk := func(name string, f func(*model.Repo)) model.Repo {
		r := repo(f)
		r.Name = name
		return r
	}
	f := model.Fleet{Machines: []model.MachineState{{Manifest: model.Manifest{Heartbeat: now}, Repos: []model.Repo{
		mk("stash", func(r *model.Repo) { r.Stashes = 1 }),
		mk("new", func(r *model.Repo) { r.Dirty, r.DirtySince = dirty, ago(time.Hour) }),
		mk("old", func(r *model.Repo) { r.Dirty, r.DirtySince = dirty, ago(3*day) }),
	}}}}
	var names []string
	for _, p := range Propose(f, now, time.Hour) {
		names = append(names, p.Repo)
	}
	if got := strings.Join(names, ","); got != "old,new,stash" {
		t.Errorf("order = %s", got)
	}
}
