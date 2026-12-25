// Package triage proposes one next action for each repository in the fleet
// that holds work at risk. It reads a fleet and returns proposals; it runs
// nothing and does no input or output.
package triage

import (
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/madelinecameron/poppy/internal/model"
	"github.com/madelinecameron/poppy/internal/shell"
)

// Actions, in rule order.
const (
	Inspect         = "inspect"
	BackUp          = "back-up"
	DropCopy        = "drop-copy"
	Push            = "push"
	FinishOrArchive = "finish-or-archive"
	ReviewStashes   = "review-stashes"
	Archive         = "archive"
	AddRemote       = "add-remote"
	DeleteBranch    = "delete-branch"
	Leave           = "leave"
)

// Actions lists every valid action name, in rule order.
var Actions = []string{
	Inspect, BackUp, DropCopy, Push, FinishOrArchive,
	ReviewStashes, Archive, AddRemote, DeleteBranch, Leave,
}

const (
	longDirty     = 14 * 24 * time.Hour
	longUntouched = 90 * 24 * time.Hour
)

// Proposal is the one next action for one repository.
type Proposal struct {
	Action   string   `json:"action"`
	Reason   string   `json:"reason"`
	Machine  string   `json:"machine"`
	Repo     string   `json:"repo"`
	Path     string   `json:"path"`
	Branches []string `json:"branches,omitempty"`
	AgeHours float64  `json:"ageHours"`
	Stale    bool     `json:"stale,omitempty"`
	Commands []string `json:"commands,omitempty"`

	rule int
	age  time.Time
}

// Report is the shape both `poppy triage --json` and the MCP tool return.
type Report struct {
	Count     int        `json:"count"`
	Proposals []Proposal `json:"proposals"`
}

// NewReport wraps proposals, dropping `leave` unless all is set.
func NewReport(ps []Proposal, all bool) Report {
	out := []Proposal{}
	for _, p := range ps {
		if p.Action == Leave && !all {
			continue
		}
		out = append(out, p)
	}
	return Report{Count: len(out), Proposals: out}
}

// Propose returns one proposal for every repository that is at risk or has a
// branch whose upstream is gone, ordered by rule, then oldest first. A machine
// whose heartbeat is older than staleAfter is marked stale.
func Propose(fleet model.Fleet, now time.Time, staleAfter time.Duration) []Proposal {
	out := []Proposal{}
	for _, m := range fleet.Machines {
		stale := m.Stale(now, staleAfter)
		for _, r := range m.Repos {
			if !r.AtRisk() && !anyGone(r) {
				continue
			}
			p := propose(r, now)
			p.Machine = m.Manifest.Machine
			p.Stale = stale
			if !p.age.IsZero() {
				p.AgeHours = round1(now.Sub(p.age).Hours())
			}
			out = append(out, p)
		}
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].rule != out[j].rule {
			return out[i].rule < out[j].rule
		}
		return out[i].AgeHours > out[j].AgeHours
	})
	return out
}

func propose(r model.Repo, now time.Time) Proposal {
	p := Proposal{Repo: r.Name, Path: r.Path}
	set := func(rule int, action, reason string, cmds ...string) Proposal {
		p.rule, p.Action, p.Reason, p.Commands = rule, action, reason, cmds
		return p
	}

	dirtyStart := r.UpdatedAt
	if r.DirtySince != nil {
		dirtyStart = *r.DirtySince
	}
	switch {
	case r.Dirty.Any():
		p.age = dirtyStart
	case r.LastCommit != nil:
		p.age = r.LastCommit.When
	}

	synced := r.Snapshot != nil && r.Snapshot.Synced
	switch {
	case r.Broken:
		return set(1, Inspect, r.Error)
	case r.Dirty.Any() && !synced:
		return set(2, BackUp, "uncommitted changes with no snapshot off this machine",
			"cd "+shell.Quote(r.Path)+" && poppy snapshot")
	case r.Claim != nil:
		return set(3, DropCopy, fmt.Sprintf("%s now holds this work", r.Claim.By))
	case len(r.UnpushedBranches()) > 0:
		fallback := pickRemote(r.Remotes)
		var cmds []string
		for _, b := range r.UnpushedBranches() {
			p.Branches = append(p.Branches, b.Name)
			remote := branchRemote(b, r.Remotes, fallback)
			cmds = append(cmds, fmt.Sprintf("git -C %s push -u %s %s",
				shell.Quote(r.Path), shell.Quote(remote), shell.Quote(b.Name)))
		}
		return set(4, Push, "commits that no remote has: "+strings.Join(p.Branches, ", "), cmds...)
	case r.Dirty.Any() && now.Sub(dirtyStart) > longDirty:
		return set(5, FinishOrArchive, fmt.Sprintf("uncommitted for %d days", int(now.Sub(dirtyStart).Hours()/24)))
	case r.Stashes > 0:
		return set(6, ReviewStashes, fmt.Sprintf("%s held in stash", plural(r.Stashes, "entry", "entries")),
			"git -C "+shell.Quote(r.Path)+" stash list")
	case r.LocalOnly() && r.LastCommit != nil && now.Sub(r.LastCommit.When) > longUntouched:
		return set(7, Archive, fmt.Sprintf("no remote, last commit %d days ago", int(now.Sub(r.LastCommit.When).Hours()/24)))
	case r.LocalOnly():
		return set(8, AddRemote, "no remote: exists only on this machine")
	}

	if !r.Dirty.Any() {
		var cmds []string
		for _, b := range gone(r) {
			p.Branches = append(p.Branches, b.Name)
			cmds = append(cmds, fmt.Sprintf("git -C %s branch -d %s", shell.Quote(r.Path), shell.Quote(b.Name)))
		}
		if len(cmds) > 0 {
			return set(9, DeleteBranch, "upstream deleted: "+strings.Join(p.Branches, ", "), cmds...)
		}
	}
	return set(10, Leave, "nothing at risk")
}

// gone lists branches whose upstream was deleted, except the checked-out one,
// which git will not delete.
func gone(r model.Repo) []model.Branch {
	var out []model.Branch
	for _, b := range r.Branches {
		if b.Gone && b.Name != r.Head.Branch {
			out = append(out, b)
		}
	}
	return out
}

func anyGone(r model.Repo) bool {
	for _, b := range r.Branches {
		if b.Gone {
			return true
		}
	}
	return false
}

// branchRemote is the remote a branch already tracks, or fallback when it has
// no upstream on a known remote.
func branchRemote(b model.Branch, remotes map[string]string, fallback string) string {
	if name, _, ok := strings.Cut(b.Upstream, "/"); ok {
		if _, known := remotes[name]; known {
			return name
		}
	}
	return fallback
}

func pickRemote(remotes map[string]string) string {
	if _, ok := remotes["origin"]; ok {
		return "origin"
	}
	names := make([]string, 0, len(remotes))
	for n := range remotes {
		names = append(names, n)
	}
	sort.Strings(names)
	return names[0]
}

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}

func round1(f float64) float64 { return float64(int(f*10+0.5)) / 10 }
