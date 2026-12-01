package model

import (
	"testing"
	"time"
)

func TestNeighbours(t *testing.T) {
	now := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)
	ago := func(m int) time.Time { return now.Add(-time.Duration(m) * time.Minute) }
	ended := ago(1)
	fleet := Fleet{Machines: []MachineState{
		{Sessions: []Session{
			{SessionID: "self", LastSeen: ago(0), Repos: []SessionRepo{{Name: "mailbox", RepoID: "r1", LastSeen: ago(0)}}},
			{SessionID: "two-branches", LastSeen: ago(2), Repos: []SessionRepo{
				{Name: "mailbox", RepoID: "r1", Branch: "main", LastSeen: ago(20)},
				{Name: "mailbox", RepoID: "r1", Branch: "feat/x", LastSeen: ago(2)},
			}},
			{SessionID: "moved-away", LastSeen: ago(1), Repos: []SessionRepo{
				{Name: "mailbox", RepoID: "r1", LastSeen: ago(90)},
				{Name: "poppy", RepoID: "r2", LastSeen: ago(1)},
			}},
			{SessionID: "ended", LastSeen: ago(1), Ended: &ended, Repos: []SessionRepo{{Name: "mailbox", RepoID: "r1", LastSeen: ago(1)}}},
		}},
		{Sessions: []Session{
			{SessionID: "quiet-but-here", LastSeen: ago(5), Repos: []SessionRepo{{Name: "mailbox", RepoID: "r1", LastSeen: ago(45)}}},
			{SessionID: "stale", LastSeen: ago(60), Repos: []SessionRepo{{Name: "mailbox", RepoID: "r1", LastSeen: ago(60)}}},
			{SessionID: "other-repo-same-name", LastSeen: ago(1), Repos: []SessionRepo{{Name: "mailbox", RepoID: "r9", LastSeen: ago(1)}}},
		}},
	}}

	got := fleet.Neighbours("self", "r1", "mailbox", now, 30*time.Minute)
	var ids []string
	for _, n := range got {
		ids = append(ids, n.Session.SessionID)
	}
	want := []string{"two-branches", "quiet-but-here"}
	if len(ids) != len(want) || ids[0] != want[0] || ids[1] != want[1] {
		t.Fatalf("neighbours = %v, want %v", ids, want)
	}
	if got[0].Repo.Branch != "feat/x" {
		t.Errorf("branch = %q, want the latest, feat/x", got[0].Repo.Branch)
	}

	byName := fleet.Neighbours("self", "", "MAILBOX", now, 30*time.Minute)
	if len(byName) != 3 {
		t.Errorf("by name found %d, want 3 (including the same-named repo)", len(byName))
	}
}
