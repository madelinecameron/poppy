package mcp

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/madelinecameron/poppy/internal/model"
	"github.com/madelinecameron/poppy/internal/secrets"
	"github.com/madelinecameron/poppy/internal/sessions"
	"github.com/madelinecameron/poppy/internal/snapshot"
	"github.com/madelinecameron/poppy/internal/triage"
)

// registry lists the tools the server exposes. All but set_status only read.
func registry() []tool {
	noArgs := map[string]any{"type": "object", "properties": map[string]any{}}
	readOnly := func() *toolAnnotations {
		return &toolAnnotations{ReadOnlyHint: true, IdempotentHint: true}
	}

	return []tool{
		{
			descriptor: toolDescriptor{
				Name:        "fleet_status",
				Description: "Overview of every machine in the fleet: last seen, and how many repositories are dirty, unpushed, or have off-machine snapshots. Includes whether the shared hub repository has been checked for corruption, and by whom.",
				InputSchema: noArgs,
				Annotations: readOnly(),
			},
			handle: fleetStatus,
		},
		{
			descriptor: toolDescriptor{
				Name:        "dirty_trees",
				Description: "Every working tree with uncommitted changes anywhere in the fleet, oldest first, with which machine holds it and whether it is backed up.",
				InputSchema: noArgs,
				Annotations: readOnly(),
			},
			handle: dirtyTrees,
		},
		{
			descriptor: toolDescriptor{
				Name:        "triage",
				Description: "One proposed next action for each repository holding stranded work (back-up, push, drop-copy, and so on), with the reason and the exact commands. Proposes only; changes nothing.",
				InputSchema: noArgs,
				Annotations: readOnly(),
			},
			handle: triageWork,
		},
		{
			descriptor: toolDescriptor{
				Name:        "find_work",
				Description: "Locate a repository or branch across the fleet by name or keyword. Answers 'where is this branch?' and 'which machine has this project?'.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"query": map[string]any{
							"type":        "string",
							"description": "Repository name, branch name, or keyword to search for.",
						},
					},
					"required": []string{"query"},
				},
				Annotations: readOnly(),
			},
			handle: findWork,
		},
		{
			descriptor: toolDescriptor{
				Name:        "repo_state",
				Description: "The full recorded state of one repository on one machine: branches, tracking, dirty files, stashes, and latest snapshot.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"machine": map[string]any{"type": "string", "description": "Machine name."},
						"repo":    map[string]any{"type": "string", "description": "Repository name."},
					},
					"required": []string{"machine", "repo"},
				},
				Annotations: readOnly(),
			},
			handle: repoState,
		},
		{
			descriptor: toolDescriptor{
				Name:        "snapshot_history",
				Description: "Time-machine listing of captured snapshots for a repository. Full history is available for repositories checked out on this machine.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"machine": map[string]any{"type": "string", "description": "Machine name."},
						"repo":    map[string]any{"type": "string", "description": "Repository name."},
						"branch":  map[string]any{"type": "string", "description": "Optional branch to restrict to."},
					},
					"required": []string{"machine", "repo"},
				},
				Annotations: readOnly(),
			},
			handle: snapshotHistory,
		},
		{
			descriptor: toolDescriptor{
				Name: "secret_findings",
				Description: "Credentials detected across the fleet, as locations only — repository, path, rule, and line. " +
					"Includes findings in stashes and in commits on branches no remote has, which exist on one machine and are invisible to a pre-commit hook. " +
					"The matched value is never recorded and cannot be retrieved.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"machine": map[string]any{"type": "string", "description": "Optional machine to restrict to."},
						"rule":    map[string]any{"type": "string", "description": "Optional rule id to restrict to, such as github-token."},
						"origin": map[string]any{
							"type":        "string",
							"description": "Optional origin to restrict to: worktree, stash, or commit.",
						},
					},
				},
				Annotations: readOnly(),
			},
			handle: secretFindings,
		},
		{
			descriptor: toolDescriptor{
				Name: "sessions",
				Description: "Claude Code and Codex sessions across the fleet: which machine, which repositories and branches each worked in and when, and the mailbox address that reaches it. " +
					"Each repository has its slug, owner/name in lower case, when it has a remote. " +
					"Answers 'who else is working on this branch?' and 'which sessions touched this repository?'. Most recently seen first.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"repo":   map[string]any{"type": "string", "description": "Optional repository name or repo id the session worked in."},
						"branch": map[string]any{"type": "string", "description": "Optional branch the session worked on. With repo, both must match the same entry."},
						"session_ids": map[string]any{
							"type":        "array",
							"items":       map[string]any{"type": "string"},
							"minItems":    1,
							"maxItems":    maxSessionIDs,
							"description": "Optional 1 to 200 session ids; only sessions whose sessionId or nativeSessionId is listed are returned. An unknown id is left out.",
						},
						"origin":  map[string]any{"type": "string", "description": "Optional origin: human, factory, operator, automation or unknown."},
						"machine": map[string]any{"type": "string", "description": "Optional machine to restrict to."},
						"active": map[string]any{
							"type":        "boolean",
							"description": "Only sessions that have not ended and were seen within activeMinutes.",
						},
						"activeMinutes": map[string]any{
							"type":        "integer",
							"description": "How recently an active session was seen. Default 30.",
						},
					},
				},
				Annotations: readOnly(),
			},
			handle: sessionsTool,
		},
		{
			descriptor: toolDescriptor{
				Name: "neighbours",
				Description: "Other Claude Code and Codex sessions working in the same repository as you right now, on any machine, with their branch, the mailbox address that reaches them, " +
					"and the status line each set to say what it is doing. Check it when you start work, and before changing something another session may be relying on.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"cwd": map[string]any{"type": "string", "description": "The directory to look from. Default: where this server started, normally your project."},
						"activeMinutes": map[string]any{
							"type":        "integer",
							"description": "How recently a neighbour was seen. Default 30.",
						},
					},
				},
				Annotations: readOnly(),
			},
			handle: neighboursTool,
		},
		{
			descriptor: toolDescriptor{
				Name: "set_status",
				Description: "Say in one line what this session is working on, such as \"adding presence to the mailbox inbox hint\". " +
					"Other sessions see it in sessions and neighbours, so they can tell whether your work overlaps theirs. " +
					"Set it when you start a task and when the task changes. An empty text clears it. At most 200 characters.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"text": map[string]any{"type": "string", "description": "What you are working on, one line."},
					},
					"required": []string{"text"},
				},
				Annotations: &toolAnnotations{IdempotentHint: true},
			},
			handle: setStatusTool,
		},
		{
			descriptor: toolDescriptor{
				Name: "deploys",
				Description: "Deploys houseparty recorded on any machine, most recent first: which service, whether it worked, the revision it ran, who ran it and from where. " +
					"Answers 'when did this service last deploy?' and 'what failed to deploy this week?'.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"project": map[string]any{"type": "string", "description": "Optional project to restrict to."},
						"env":     map[string]any{"type": "string", "description": "Optional env to restrict to, such as prod."},
						"service": map[string]any{"type": "string", "description": "Optional service to restrict to."},
						"machine": map[string]any{"type": "string", "description": "Optional machine the deploy ran from."},
						"failed":  map[string]any{"type": "boolean", "description": "Only deploys that failed."},
						"sinceHours": map[string]any{
							"type":        "integer",
							"description": "How far back to look. Default 720 (30 days).",
						},
						"limit": map[string]any{
							"type":        "integer",
							"description": "Most deploys to return. Default 50.",
						},
					},
				},
				Annotations: readOnly(),
			},
			handle: deploysTool,
		},
		{
			descriptor: toolDescriptor{
				Name:        "where_was_i",
				Description: "A narrative digest of recent activity across the fleet: what was touched, what advanced, and what is still uncommitted. Answers 'what was I working on?'.",
				InputSchema: map[string]any{
					"type": "object",
					"properties": map[string]any{
						"machine": map[string]any{"type": "string", "description": "Optional machine to focus on."},
					},
				},
				Annotations: readOnly(),
			},
			handle: whereWasI,
		},
	}
}

func fleetStatus(ctx context.Context, s *Server, _ map[string]any) (string, error) {
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	now := time.Now()
	staleAfter := time.Duration(s.cfg.StaleAfterSeconds) * time.Second

	type machineView struct {
		Machine   string    `json:"machine"`
		OS        string    `json:"os"`
		Arch      string    `json:"arch"`
		LastSeen  time.Time `json:"lastSeen"`
		Stale     bool      `json:"stale"`
		Repos     int       `json:"repos"`
		Dirty     int       `json:"dirty"`
		Unpushed  int       `json:"unpushed"`
		AtRisk    int       `json:"atRisk"`
		Snapshots int       `json:"snapshotsSynced"`
		Secrets   int       `json:"secretFindings"`
	}
	type totals struct {
		Machines int `json:"machines"`
		Repos    int `json:"repos"`
		Dirty    int `json:"dirty"`
		Unpushed int `json:"unpushed"`
		AtRisk   int `json:"atRisk"`
		Secrets  int `json:"secretFindings"`
	}
	out := struct {
		Machines []machineView `json:"machines"`
		Totals   totals        `json:"totals"`
		// HubIntegrity says whether the shared hub repository has been looked
		// at and what was found. It carries "nobody checked" as its own
		// answer, so an agent reading this cannot mistake an unchecked hub
		// for a healthy one.
		HubIntegrity model.HubIntegrity `json:"hubIntegrity"`
	}{}

	for _, m := range fleet.Machines {
		sum := m.Summary(now, staleAfter)
		mv := machineView{
			Machine:   m.Manifest.Machine,
			OS:        m.Manifest.OS,
			Arch:      m.Manifest.Arch,
			LastSeen:  m.Manifest.Heartbeat,
			Stale:     sum.Stale,
			Repos:     sum.Repos,
			Dirty:     sum.Dirty,
			Unpushed:  sum.Unpushed,
			AtRisk:    sum.AtRisk,
			Snapshots: sum.Snapshots,
			Secrets:   sum.Secrets,
		}
		out.Machines = append(out.Machines, mv)
		out.Totals.Repos += mv.Repos
		out.Totals.Dirty += mv.Dirty
		out.Totals.Unpushed += mv.Unpushed
		out.Totals.AtRisk += mv.AtRisk
		out.Totals.Secrets += mv.Secrets
	}
	out.Totals.Machines = len(fleet.Machines)
	out.HubIntegrity = fleet.HubIntegrity(now, staleAfter)
	return jsonText(out)
}

func dirtyTrees(ctx context.Context, s *Server, _ map[string]any) (string, error) {
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	now := time.Now()

	type entry struct {
		Machine    string     `json:"machine"`
		Repo       string     `json:"repo"`
		Branch     string     `json:"branch"`
		Path       string     `json:"path"`
		DirtySince *time.Time `json:"dirtySince,omitempty"`
		AgeHours   float64    `json:"ageHours"`
		Staged     int        `json:"staged"`
		Unstaged   int        `json:"unstaged"`
		Untracked  int        `json:"untracked"`
		BackedUp   bool       `json:"backedUp"`
	}
	var entries []entry

	for _, m := range fleet.Machines {
		for _, r := range m.Repos {
			if !r.Dirty.Any() {
				continue
			}
			e := entry{
				Machine: m.Manifest.Machine, Repo: r.Name, Branch: r.Head.Branch, Path: r.Path,
				DirtySince: r.DirtySince,
				Staged:     r.Dirty.Staged, Unstaged: r.Dirty.Unstaged, Untracked: r.Dirty.Untracked,
				BackedUp: r.Snapshot != nil && r.Snapshot.Synced,
			}
			if r.DirtySince != nil {
				e.AgeHours = round1(now.Sub(*r.DirtySince).Hours())
			}
			entries = append(entries, e)
		}
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].AgeHours > entries[j].AgeHours })

	return jsonText(struct {
		Count int     `json:"count"`
		Dirty []entry `json:"dirty"`
	}{Count: len(entries), Dirty: entries})
}

func triageWork(ctx context.Context, s *Server, _ map[string]any) (string, error) {
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	return jsonText(triage.NewReport(triage.Propose(fleet, time.Now(), time.Duration(s.cfg.StaleAfterSeconds)*time.Second), false))
}

// secretFindings reports where credentials are, and only where. There is no
// tool that returns a matched value, because no such value is stored: the
// answer to "what is the secret" is "look at the file yourself".
func secretFindings(ctx context.Context, s *Server, args map[string]any) (string, error) {
	machine := argString(args, "machine")
	rule := argString(args, "rule")
	origin := argString(args, "origin")

	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}

	type entry struct {
		Machine  string `json:"machine"`
		Repo     string `json:"repo"`
		RepoPath string `json:"repoPath"`
		Origin   string `json:"origin"`
		Ref      string `json:"ref,omitempty"`
		Path     string `json:"path"`
		Line     int    `json:"line"`
		Rule     string `json:"rule"`
		// Unreachable marks a finding in content no remote has: a stash, or a
		// commit on a branch that was never pushed. It exists on one machine.
		Unreachable bool `json:"unreachable"`
	}
	entries := []entry{}
	skipped := []string{}

	for _, m := range fleet.Machines {
		if machine != "" && m.Manifest.Machine != machine {
			continue
		}
		for _, r := range m.Repos {
			for _, sk := range r.Secrets.Skips() {
				skipped = append(skipped, m.Manifest.Machine+":"+r.Name+" — "+sk.Explain())
			}
			for _, f := range r.Secrets.All() {
				if rule != "" && string(f.Rule()) != rule {
					continue
				}
				if origin != "" && string(f.Origin()) != origin {
					continue
				}
				entries = append(entries, entry{
					Machine: m.Manifest.Machine, Repo: r.Name, RepoPath: r.Path,
					Origin: string(f.Origin()), Ref: f.Ref(), Path: f.Path(),
					Line: f.Line(), Rule: string(f.Rule()),
					Unreachable: f.Origin() == secrets.OriginStash || f.Origin() == secrets.OriginCommit,
				})
			}
		}
	}

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].Unreachable != entries[j].Unreachable {
			return entries[i].Unreachable
		}
		if entries[i].Machine != entries[j].Machine {
			return entries[i].Machine < entries[j].Machine
		}
		return entries[i].Repo < entries[j].Repo
	})

	unreachable := 0
	for _, e := range entries {
		if e.Unreachable {
			unreachable++
		}
	}

	return jsonText(struct {
		Count int `json:"count"`
		// Unreachable is the count that no remote has and no hook can reach.
		Unreachable int      `json:"unreachable"`
		Findings    []entry  `json:"findings"`
		NotScanned  []string `json:"notScanned,omitempty"`
		Note        string   `json:"note"`
	}{
		Count: len(entries), Unreachable: unreachable, Findings: entries,
		NotScanned: skipped,
		Note:       "locations only; poppy never records the matched value",
	})
}

// defaultActiveMinutes is how recently a session must have been seen to count
// as active when the caller does not say.
const defaultActiveMinutes = 30

// maxSessionIDs is the most ids the sessions tool takes in session_ids.
const maxSessionIDs = 200

func sessionsTool(ctx context.Context, s *Server, args map[string]any) (string, error) {
	minutes := defaultActiveMinutes
	if v, ok := args["activeMinutes"].(float64); ok && v > 0 {
		minutes = int(v)
	}
	within := time.Duration(minutes) * time.Minute
	now := time.Now()
	filter := model.SessionFilter{
		Machine: argString(args, "machine"),
		Repo:    argString(args, "repo"),
		Branch:  argString(args, "branch"),
		Origin:  argString(args, "origin"),
		Now:     now,
	}
	if active, _ := args["active"].(bool); active {
		filter.ActiveWithin = within
	}

	var ids map[string]bool
	if raw, ok := args["session_ids"].([]any); ok {
		if len(raw) < 1 || len(raw) > maxSessionIDs {
			return "", fmt.Errorf("session_ids takes 1 to %d ids, got %d", maxSessionIDs, len(raw))
		}
		ids = map[string]bool{}
		for _, v := range raw {
			if id, ok := v.(string); ok {
				ids[id] = true
			}
		}
	}

	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}

	type repoView struct {
		Repo      string    `json:"repo"`
		RepoID    string    `json:"repoId,omitempty"`
		Slug      string    `json:"slug,omitempty"`
		Path      string    `json:"path"`
		Branch    string    `json:"branch,omitempty"`
		FirstSeen time.Time `json:"firstSeen"`
		LastSeen  time.Time `json:"lastSeen"`
	}
	type sessionView struct {
		Machine         string     `json:"machine"`
		Harness         string     `json:"harness"`
		Origin          string     `json:"origin"`
		SessionID       string     `json:"sessionId"`
		NativeSessionID string     `json:"nativeSessionId,omitempty"`
		Mailbox         string     `json:"mailbox,omitempty"`
		Agent           string     `json:"agent,omitempty"`
		Active          bool       `json:"active"`
		FirstSeen       time.Time  `json:"firstSeen"`
		LastSeen        time.Time  `json:"lastSeen"`
		LastSeenAgo     string     `json:"lastSeenAgo"`
		Ended           *time.Time `json:"ended,omitempty"`
		TranscriptPath  string     `json:"transcriptPath,omitempty"`
		Status          string     `json:"status,omitempty"`
		StatusSet       *time.Time `json:"statusSet,omitempty"`
		Repos           []repoView `json:"repos"`
	}
	var picked []model.Session
	var mailboxIDs []string
	for _, sess := range fleet.Sessions(filter) {
		if ids != nil && !ids[sess.SessionID] && !ids[sess.NativeSessionID] {
			continue
		}
		picked = append(picked, sess)
		if sess.Mailbox != "" {
			mailboxIDs = append(mailboxIDs, sess.SessionID)
		}
	}
	names := sessions.AgentNames(ctx, s.cfg.MailboxURL(), sessions.Token(os.Getenv), mailboxIDs)
	views := []sessionView{}
	for _, sess := range picked {
		v := sessionView{
			Machine: sess.Machine, Harness: sess.Harness, Origin: sess.Origin, SessionID: sess.SessionID, NativeSessionID: sess.NativeSessionID,
			Mailbox: sess.Mailbox, Agent: names[sess.SessionID], Active: sess.Active(now, within),
			FirstSeen: sess.FirstSeen, LastSeen: sess.LastSeen,
			LastSeenAgo: relative(now.Sub(sess.LastSeen)),
			Ended:       sess.Ended, TranscriptPath: sess.TranscriptPath,
			Repos: []repoView{},
		}
		if st := sess.Status; st != nil {
			set := st.Set
			v.Status, v.StatusSet = st.Text, &set
		}
		for _, r := range sess.Repos {
			v.Repos = append(v.Repos, repoView{
				Repo: r.Name, RepoID: r.RepoID, Slug: r.Slug, Path: r.Path, Branch: r.Branch,
				FirstSeen: r.FirstSeen, LastSeen: r.LastSeen,
			})
		}
		views = append(views, v)
	}

	return jsonText(struct {
		Count         int           `json:"count"`
		ActiveMinutes int           `json:"activeMinutes"`
		Sessions      []sessionView `json:"sessions"`
	}{Count: len(views), ActiveMinutes: minutes, Sessions: views})
}

func neighboursTool(ctx context.Context, s *Server, args map[string]any) (string, error) {
	minutes := defaultActiveMinutes
	if v, ok := args["activeMinutes"].(float64); ok && v > 0 {
		minutes = int(v)
	}
	dir := argString(args, "cwd")
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return "", err
		}
	}
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	var place *sessions.Place
	if p, ok, err := sessions.PlaceAt(ctx, dir); err != nil {
		return "", err
	} else if ok {
		place = &p
	}
	self, _ := sessions.SessionFromEnv(os.Getenv)
	res := sessions.Neighbours(fleet, self, place, time.Now(), time.Duration(minutes)*time.Minute)
	res.SetAgents(sessions.AgentNames(ctx, s.cfg.MailboxURL(), sessions.Token(os.Getenv), res.MailboxIDs()))
	return jsonText(res)
}

func setStatusTool(ctx context.Context, s *Server, args map[string]any) (string, error) {
	id, harness := sessions.SessionFromEnv(os.Getenv)
	if id == "" {
		return "", fmt.Errorf("this server does not know its session: the harness set neither CLAUDE_CODE_SESSION_ID nor MAILBOX_SESSION")
	}
	rec, err := sessions.SetStatus(sessions.Dir(), harness, id, argString(args, "text"), time.Now())
	if err != nil {
		return "", err
	}
	status := ""
	if rec.Status != nil {
		status = rec.Status.Text
	}
	return jsonText(struct {
		SessionID string `json:"sessionId"`
		Status    string `json:"status"`
	}{id, status})
}

const (
	defaultDeploySinceHours = 30 * 24
	defaultDeployLimit      = 50
)

func deploysTool(ctx context.Context, s *Server, args map[string]any) (string, error) {
	sinceHours := defaultDeploySinceHours
	if v, ok := args["sinceHours"].(float64); ok && v > 0 {
		sinceHours = int(v)
	}
	limit := defaultDeployLimit
	if v, ok := args["limit"].(float64); ok && v > 0 {
		limit = int(v)
	}
	failed, _ := args["failed"].(bool)

	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	list := fleet.FilterDeploys(model.DeployFilter{
		Since:   time.Now().Add(-time.Duration(sinceHours) * time.Hour),
		Project: argString(args, "project"),
		Env:     argString(args, "env"),
		Service: argString(args, "service"),
		Machine: argString(args, "machine"),
		Failed:  failed,
		Limit:   limit,
	})
	return jsonText(struct {
		Count      int            `json:"count"`
		SinceHours int            `json:"sinceHours"`
		Limit      int            `json:"limit"`
		Deploys    []model.Deploy `json:"deploys"`
	}{Count: len(list), SinceHours: sinceHours, Limit: limit, Deploys: list})
}

func findWork(ctx context.Context, s *Server, args map[string]any) (string, error) {
	query := strings.ToLower(strings.TrimSpace(argString(args, "query")))
	if query == "" {
		return "", fmt.Errorf("find_work needs a non-empty query")
	}
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}

	type match struct {
		Machine   string   `json:"machine"`
		Repo      string   `json:"repo"`
		Path      string   `json:"path"`
		MatchedOn string   `json:"matchedOn"`
		Branches  []string `json:"branches,omitempty"`
		Dirty     bool     `json:"dirty"`
		Head      string   `json:"head"`
	}
	matches := []match{}

	for _, m := range fleet.Machines {
		for _, r := range m.Repos {
			var branchHits []string
			for _, b := range r.Branches {
				if strings.Contains(strings.ToLower(b.Name), query) {
					branchHits = append(branchHits, b.Name)
				}
			}
			matchedOn := ""
			switch {
			case strings.Contains(strings.ToLower(r.Name), query):
				matchedOn = "repo"
			case len(branchHits) > 0:
				matchedOn = "branch"
			case containsRemote(r, query):
				matchedOn = "remote"
			}
			if matchedOn == "" {
				continue
			}
			matches = append(matches, match{
				Machine: m.Manifest.Machine, Repo: r.Name, Path: r.Path,
				MatchedOn: matchedOn, Branches: branchHits,
				Dirty: r.Dirty.Any(), Head: r.Head.Branch,
			})
		}
	}

	return jsonText(struct {
		Query   string  `json:"query"`
		Count   int     `json:"count"`
		Matches []match `json:"matches"`
	}{Query: query, Count: len(matches), Matches: matches})
}

func repoState(ctx context.Context, s *Server, args map[string]any) (string, error) {
	machine := argString(args, "machine")
	repo := argString(args, "repo")
	if machine == "" || repo == "" {
		return "", fmt.Errorf("repo_state needs both machine and repo")
	}
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	r, ok := findRepo(fleet, machine, repo)
	if !ok {
		return "", fmt.Errorf("no repository named %q on machine %q", repo, machine)
	}
	return jsonText(r)
}

func snapshotHistory(ctx context.Context, s *Server, args map[string]any) (string, error) {
	machine := argString(args, "machine")
	repo := argString(args, "repo")
	branch := argString(args, "branch")
	if machine == "" || repo == "" {
		return "", fmt.Errorf("snapshot_history needs both machine and repo")
	}
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	r, ok := findRepo(fleet, machine, repo)
	if !ok {
		return "", fmt.Errorf("no repository named %q on machine %q", repo, machine)
	}

	type snapView struct {
		SHA      string    `json:"sha"`
		Branch   string    `json:"branch"`
		Taken    time.Time `json:"taken"`
		AgeHours float64   `json:"ageHours"`
	}
	now := time.Now()
	out := struct {
		Machine   string     `json:"machine"`
		Repo      string     `json:"repo"`
		Local     bool       `json:"local"`
		Note      string     `json:"note,omitempty"`
		Snapshots []snapView `json:"snapshots"`
	}{Machine: machine, Repo: repo, Snapshots: []snapView{}}

	// Full history lives inside the repository. When the repository is checked
	// out on this machine, list it directly; otherwise the fleet state records
	// only the latest snapshot, so report that and say why.
	if machine == s.cfg.Machine {
		snaps, err := snapshot.List(ctx, r.Path, machine, branch)
		if err != nil {
			return "", fmt.Errorf("read snapshots: %w", err)
		}
		out.Local = true
		for _, snap := range snaps {
			out.Snapshots = append(out.Snapshots, snapView{
				SHA: snap.SHA, Branch: snap.Branch, Taken: snap.Taken,
				AgeHours: round1(now.Sub(snap.Taken).Hours()),
			})
		}
		return jsonText(out)
	}

	out.Note = "full history is only available on " + machine + "; showing the latest snapshot recorded in fleet state"
	if r.Snapshot != nil {
		out.Snapshots = append(out.Snapshots, snapView{
			SHA: r.Snapshot.SHA, Branch: r.Snapshot.Branch, Taken: r.Snapshot.Taken,
			AgeHours: round1(now.Sub(r.Snapshot.Taken).Hours()),
		})
	}
	return jsonText(out)
}

func whereWasI(ctx context.Context, s *Server, args map[string]any) (string, error) {
	focus := argString(args, "machine")
	fleet, err := s.fleet(ctx)
	if err != nil {
		return "", err
	}
	now := time.Now()

	var b strings.Builder
	wrote := false
	for _, m := range fleet.Machines {
		if focus != "" && m.Manifest.Machine != focus {
			continue
		}
		active := recentlyActive(m.Repos, now)
		if len(active) == 0 {
			continue
		}
		wrote = true
		fmt.Fprintf(&b, "On %s (last seen %s):\n", m.Manifest.Machine, relative(now.Sub(m.Manifest.Heartbeat)))
		for _, r := range active {
			fmt.Fprintf(&b, "  %s\n", describeActivity(r, now))
		}
		b.WriteString("\n")
	}

	if !wrote {
		if focus != "" {
			return fmt.Sprintf("No recent activity recorded on %s.", focus), nil
		}
		return "No recent activity recorded across the fleet.", nil
	}
	return strings.TrimRight(b.String(), "\n"), nil
}

// recentlyActive returns a machine's repositories that hold work in progress or
// were committed to recently, most recent first, capped so the digest stays
// readable.
func recentlyActive(repos []model.Repo, now time.Time) []model.Repo {
	type scored struct {
		repo model.Repo
		when time.Time
	}
	var items []scored
	for _, r := range repos {
		if r.Broken {
			continue
		}
		when := time.Time{}
		if r.DirtySince != nil {
			when = *r.DirtySince
		}
		if r.LastCommit != nil && r.LastCommit.When.After(when) {
			when = r.LastCommit.When
		}
		if r.Dirty.Any() || r.Unpushed() || (r.LastCommit != nil && now.Sub(r.LastCommit.When) < 7*24*time.Hour) {
			items = append(items, scored{r, when})
		}
	}
	sort.Slice(items, func(i, j int) bool { return items[i].when.After(items[j].when) })

	const maxRepos = 10
	if len(items) > maxRepos {
		items = items[:maxRepos]
	}
	out := make([]model.Repo, len(items))
	for i, it := range items {
		out[i] = it.repo
	}
	return out
}

func describeActivity(r model.Repo, now time.Time) string {
	parts := []string{r.Name}
	if r.Head.Branch != "" {
		parts[0] = fmt.Sprintf("%s on %s", r.Name, r.Head.Branch)
	}

	var notes []string
	if r.Dirty.Any() {
		age := ""
		if r.DirtySince != nil {
			age = " for " + relative(now.Sub(*r.DirtySince))
		}
		notes = append(notes, fmt.Sprintf("%d uncommitted change(s)%s", r.Dirty.Total(), age))
	}
	if n := countUnpushed(r); n > 0 {
		notes = append(notes, fmt.Sprintf("%d unpushed commit(s)", n))
	}
	if r.LastCommit != nil {
		notes = append(notes, fmt.Sprintf("last commit %q %s", r.LastCommit.Subject, relative(now.Sub(r.LastCommit.When))))
	}
	if len(notes) == 0 {
		return parts[0]
	}
	return parts[0] + " — " + strings.Join(notes, ", ")
}

func countUnpushed(r model.Repo) int {
	total := 0
	for _, b := range r.UnpushedBranches() {
		total += b.Ahead
	}
	return total
}

func findRepo(fleet model.Fleet, machine, repo string) (model.Repo, bool) {
	want := strings.ToLower(repo)
	for _, m := range fleet.Machines {
		if m.Manifest.Machine != machine {
			continue
		}
		for _, r := range m.Repos {
			if strings.ToLower(r.Name) == want {
				return r, true
			}
		}
	}
	return model.Repo{}, false
}

func containsRemote(r model.Repo, query string) bool {
	for _, url := range r.Remotes {
		if strings.Contains(strings.ToLower(url), query) {
			return true
		}
	}
	return false
}

func round1(f float64) float64 {
	if f < 0 {
		f = 0
	}
	return float64(int(f*10+0.5)) / 10
}

func relative(d time.Duration) string {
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
