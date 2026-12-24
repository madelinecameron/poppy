package sessions

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/madelinecameron/workplace-protocols/repoid"

	"github.com/madelinecameron/poppy/internal/collect"
	"github.com/madelinecameron/poppy/internal/model"
)

// Place is the repository a directory is in, as other tools name it.
type Place struct {
	Path   string `json:"path"`
	Name   string `json:"name"`
	RepoID string `json:"repoId"`
	// Slug is owner/name from the primary remote, lower case, such as
	// madelinecameron/mailbox. It is empty for a repository with no remote.
	Slug   string `json:"slug,omitempty"`
	Branch string `json:"branch,omitempty"`
}

// PlaceAt returns the repository dir is in. The second return is false when
// dir is in none.
func PlaceAt(ctx context.Context, dir string) (Place, bool, error) {
	top, branch, err := RepoAt(ctx, dir)
	if err != nil || top == "" {
		return Place{}, false, err
	}
	remote := collect.Remote(ctx, top)
	return Place{
		Path: top, Name: filepath.Base(top), Branch: branch,
		RepoID: repoid.RepoID(remote, top), Slug: Slug(remote),
	}, true, nil
}

// Slug turns a remote URL into owner/name, lower case. It is empty for no
// remote or one without a path.
func Slug(remote string) string {
	if remote == "" {
		return ""
	}
	_, path, ok := strings.Cut(repoid.CanonicalRemote(remote), "/")
	if !ok {
		return ""
	}
	return strings.ToLower(path)
}

// NeighbourView is one neighbour as the CLI and the MCP server report it.
type NeighbourView struct {
	Machine     string     `json:"machine"`
	Harness     string     `json:"harness"`
	SessionID   string     `json:"sessionId"`
	Mailbox     string     `json:"mailbox,omitempty"`
	Agent       string     `json:"agent,omitempty"`
	Branch      string     `json:"branch,omitempty"`
	LastSeen    time.Time  `json:"lastSeen"`
	LastSeenAgo string     `json:"lastSeenAgo"`
	Status      string     `json:"status,omitempty"`
	StatusSet   *time.Time `json:"statusSet,omitempty"`
}

// NeighboursResult answers "who else is working where I am?".
type NeighboursResult struct {
	Repo          *Place          `json:"repo"`
	ActiveMinutes int             `json:"activeMinutes"`
	Neighbours    []NeighbourView `json:"neighbours"`
}

// Neighbours lists the sessions other than self working in place's
// repository. A nil place, a directory outside any repository, has none.
func Neighbours(fleet model.Fleet, self string, place *Place, now time.Time, within time.Duration) NeighboursResult {
	res := NeighboursResult{Repo: place, ActiveMinutes: int(within.Minutes()), Neighbours: []NeighbourView{}}
	if place == nil {
		return res
	}
	for _, n := range fleet.Neighbours(self, place.RepoID, place.Name, now, within) {
		v := NeighbourView{
			Machine: n.Session.Machine, Harness: n.Session.Harness, SessionID: n.Session.SessionID,
			Mailbox: n.Session.Mailbox, Branch: n.Repo.Branch,
			LastSeen: n.Session.LastSeen, LastSeenAgo: Ago(now.Sub(n.Session.LastSeen)),
		}
		if st := n.Session.Status; st != nil {
			set := st.Set
			v.Status, v.StatusSet = st.Text, &set
		}
		res.Neighbours = append(res.Neighbours, v)
	}
	return res
}

// Ago renders a duration as "just now", "5m ago", "3h ago" or "2d ago".
func Ago(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}

// MailboxIDs lists the ids of the neighbours that have a mailbox address.
func (r NeighboursResult) MailboxIDs() []string {
	ids := []string{}
	for _, n := range r.Neighbours {
		if n.Mailbox != "" {
			ids = append(ids, n.SessionID)
		}
	}
	return ids
}

// SetAgents fills each neighbour's agent name from names, keyed by session id.
func (r NeighboursResult) SetAgents(names map[string]string) {
	for i := range r.Neighbours {
		r.Neighbours[i].Agent = names[r.Neighbours[i].SessionID]
	}
}
