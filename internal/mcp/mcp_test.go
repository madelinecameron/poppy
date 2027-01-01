package mcp

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/config"
	"github.com/madelinecameron/poppy/internal/model"
	"github.com/madelinecameron/poppy/internal/secrets"
	"github.com/madelinecameron/poppy/internal/sessions"
	"github.com/madelinecameron/poppy/internal/triage"
)

// fakeSource serves a fixed fleet, standing in for the hub store.
type fakeSource struct {
	fleet    model.Fleet
	pullErr  error
	pullSeen int
}

func (f *fakeSource) Fleet() (model.Fleet, error) { return f.fleet, nil }
func (f *fakeSource) Pull(context.Context) error  { f.pullSeen++; return f.pullErr }

func sampleFleet(now time.Time) model.Fleet {
	dirtySince := now.Add(-50 * time.Hour)
	oldSince := now.Add(-2 * time.Hour)
	return model.Fleet{Machines: []model.MachineState{
		{
			Manifest: model.Manifest{Machine: "devbox", OS: "linux", Arch: "amd64", Heartbeat: now.Add(-time.Minute)},
			Deploys:  sampleDeploys(now),
			Repos: []model.Repo{
				{
					RepoID: "p1", Name: "poppy", Machine: "devbox", Path: "/home/mads/code/poppy",
					Head:  model.Head{Branch: "feature/auth"},
					Dirty: model.Dirty{Unstaged: 3, Untracked: 1}, DirtySince: &dirtySince,
					Branches:   []model.Branch{{Name: "feature/auth", SHA: "aaa"}, {Name: "main", SHA: "bbb", Upstream: "origin/main"}},
					Remotes:    map[string]string{"origin": "git@github.com:mads/poppy.git"},
					LastCommit: &model.Commit{SHA: "aaa", Subject: "wip auth refactor", When: now.Add(-51 * time.Hour)},
					Snapshot:   &model.SnapshotRef{SHA: "snap111", Branch: "feature/auth", Taken: now.Add(-30 * time.Minute), Synced: true},
					Secrets:    sampleSecrets(now),
				},
				{
					RepoID: "p2", Name: "api", Machine: "devbox", Path: "/home/mads/code/api",
					Head:     model.Head{Branch: "main"},
					Branches: []model.Branch{{Name: "main", SHA: "ccc", Upstream: "origin/main", Ahead: 2}},
					Remotes:  map[string]string{"origin": "git@github.com:mads/api.git"},
				},
			},
		},
		{
			Manifest: model.Manifest{Machine: "laptop", OS: "darwin", Arch: "arm64", Heartbeat: now.Add(-90 * time.Minute)},
			Sessions: sampleSessions(now),
			Repos: []model.Repo{
				{
					RepoID: "p3", Name: "notes", Machine: "laptop", Path: "/Users/mads/code/notes",
					Head:  model.Head{Branch: "main"},
					Dirty: model.Dirty{Untracked: 2}, DirtySince: &oldSince,
				},
			},
		},
	}}
}

func sampleSecrets(now time.Time) *secrets.Report {
	report := &secrets.Report{Backend: "builtin", ScannedAt: now.Add(-10 * time.Minute)}
	report.Findings = append(report.Findings,
		secrets.Findings(secrets.Location{Origin: secrets.OriginWorktree, Path: "cmd/main.go"},
			[]secrets.Hit{{Rule: secrets.RuleAWSAccessKeyID, Line: 12}})...)
	report.Findings = append(report.Findings,
		secrets.Findings(secrets.Location{Origin: secrets.OriginStash, Ref: "stash@{0}", Path: "deploy/.env"},
			[]secrets.Hit{{Rule: secrets.RuleEnvAssignment, Line: 4}})...)
	report.Note(secrets.SkipUnpushedCommits, 40, 500)
	return report
}

// exchange runs one request through the server and returns the decoded result.
func exchange(t *testing.T, s *Server, method string, params any) json.RawMessage {
	t.Helper()
	req := map[string]any{"jsonrpc": "2.0", "id": 1, "method": method}
	if params != nil {
		req["params"] = params
	}
	line, _ := json.Marshal(req)

	var out bytes.Buffer
	if err := s.Serve(context.Background(), bytes.NewReader(append(line, '\n')), &out); err != nil {
		t.Fatalf("serve: %v", err)
	}

	var resp response
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil {
		t.Fatalf("decode response %q: %v", out.String(), err)
	}
	if resp.Error != nil {
		t.Fatalf("%s returned error: %+v", method, resp.Error)
	}
	raw, _ := json.Marshal(resp.Result)
	return raw
}

// callTool invokes a tool and returns its text content, failing on tool error.
func callTool(t *testing.T, s *Server, name string, args map[string]any) string {
	t.Helper()
	raw := exchange(t, s, "tools/call", map[string]any{"name": name, "arguments": args})
	var res callToolResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("decode call result: %v", err)
	}
	if len(res.Content) == 0 {
		t.Fatalf("%s returned no content", name)
	}
	if res.IsError {
		t.Fatalf("%s reported an error: %s", name, res.Content[0].Text)
	}
	return res.Content[0].Text
}

func newTestServer(now time.Time) (*Server, *fakeSource) {
	src := &fakeSource{fleet: sampleFleet(now)}
	cfg := config.Config{Machine: "laptop", StaleAfterSeconds: 3600}
	return New(cfg, src), src
}

func TestInitializeEchoesClientProtocolVersion(t *testing.T) {
	s, _ := newTestServer(time.Now())
	raw := exchange(t, s, "initialize", map[string]any{"protocolVersion": "2025-06-18"})

	var res initializeResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.ProtocolVersion != "2025-06-18" {
		t.Errorf("protocolVersion = %q, want the client's version echoed", res.ProtocolVersion)
	}
	if res.ServerInfo.Name != "poppy" {
		t.Errorf("serverInfo.name = %q", res.ServerInfo.Name)
	}
	if res.Capabilities.Tools == nil {
		t.Error("server did not advertise tools capability")
	}
}

func TestNotificationsGetNoResponse(t *testing.T) {
	s, _ := newTestServer(time.Now())
	line := []byte(`{"jsonrpc":"2.0","method":"notifications/initialized"}` + "\n")

	var out bytes.Buffer
	if err := s.Serve(context.Background(), bytes.NewReader(line), &out); err != nil {
		t.Fatal(err)
	}
	if out.Len() != 0 {
		t.Errorf("notification produced a response: %q", out.String())
	}
}

func TestToolsListReturnsEverySchema(t *testing.T) {
	s, _ := newTestServer(time.Now())
	raw := exchange(t, s, "tools/list", nil)

	var res toolsListResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	// The value says whether the tool only reads.
	want := map[string]bool{
		"fleet_status": true, "dirty_trees": true, "find_work": true, "triage": true,
		"repo_state": true, "snapshot_history": true, "secret_findings": true,
		"where_was_i": true, "sessions": true, "neighbours": true, "deploys": true,
		"set_status": false,
	}
	if len(res.Tools) != len(want) {
		t.Errorf("listed %d tools, want %d", len(res.Tools), len(want))
	}
	readOnly := 0
	for _, ro := range want {
		if ro {
			readOnly++
		}
	}
	if count := bytes.Count(raw, []byte(`"readOnlyHint":true`)); count != readOnly {
		t.Errorf("wire contract has %d readOnlyHint annotations, want %d", count, readOnly)
	}
	if count := bytes.Count(raw, []byte(`"idempotentHint":true`)); count != len(want) {
		t.Errorf("wire contract has %d idempotentHint annotations, want %d", count, len(want))
	}
	for _, tool := range res.Tools {
		ro, known := want[tool.Name]
		if !known {
			t.Errorf("unexpected tool %q", tool.Name)
		}
		if tool.Description == "" || tool.InputSchema == nil {
			t.Errorf("tool %q missing description or schema", tool.Name)
		}
		if tool.Annotations == nil {
			t.Errorf("tool %q missing annotations", tool.Name)
			continue
		}
		if tool.Annotations.ReadOnlyHint != ro {
			t.Errorf("tool %q readOnlyHint = %v, want %v", tool.Name, tool.Annotations.ReadOnlyHint, ro)
		}
		if !tool.Annotations.IdempotentHint {
			t.Errorf("tool %q is not marked idempotent", tool.Name)
		}
	}
}

func TestUnknownMethodIsAnError(t *testing.T) {
	s, _ := newTestServer(time.Now())
	req := []byte(`{"jsonrpc":"2.0","id":7,"method":"does/notExist"}` + "\n")

	var out bytes.Buffer
	if err := s.Serve(context.Background(), bytes.NewReader(req), &out); err != nil {
		t.Fatal(err)
	}
	var resp response
	json.Unmarshal(out.Bytes(), &resp)
	if resp.Error == nil || resp.Error.Code != codeMethodNotFound {
		t.Errorf("expected method-not-found error, got %+v", resp)
	}
}

func TestFleetStatusSummarizesEveryMachine(t *testing.T) {
	s, src := newTestServer(time.Now())
	text := callTool(t, s, "fleet_status", nil)

	if src.pullSeen == 0 {
		t.Error("fleet_status did not refresh from the hub")
	}

	var got struct {
		Machines []struct {
			Machine         string `json:"machine"`
			Dirty           int    `json:"dirty"`
			Unpushed        int    `json:"unpushed"`
			SnapshotsSynced int    `json:"snapshotsSynced"`
			Stale           bool   `json:"stale"`
		} `json:"machines"`
		Totals struct {
			Machines, Repos, Dirty, Unpushed int
		} `json:"totals"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	if got.Totals.Machines != 2 || got.Totals.Repos != 3 {
		t.Errorf("totals = %+v", got.Totals)
	}
	if got.Totals.Dirty != 2 {
		t.Errorf("total dirty = %d, want 2", got.Totals.Dirty)
	}

	byName := map[string]int{}
	for i, m := range got.Machines {
		byName[m.Machine] = i
	}
	devbox := got.Machines[byName["devbox"]]
	// Both count: api is ahead of origin, and poppy's feature/auth branch has
	// no upstream at all, so its work exists only on devbox.
	if devbox.Unpushed != 2 {
		t.Errorf("devbox unpushed = %d, want 2 (api ahead, poppy's feature/auth has no upstream)", devbox.Unpushed)
	}
	if devbox.SnapshotsSynced != 1 {
		t.Errorf("devbox synced snapshots = %d, want 1", devbox.SnapshotsSynced)
	}
	laptop := got.Machines[byName["laptop"]]
	if !laptop.Stale {
		t.Error("laptop should be stale (last seen 90m ago, threshold 60m)")
	}
}

func TestDirtyTreesSortedOldestFirst(t *testing.T) {
	s, _ := newTestServer(time.Now())
	text := callTool(t, s, "dirty_trees", nil)

	var got struct {
		Count int `json:"count"`
		Dirty []struct {
			Machine  string  `json:"machine"`
			Repo     string  `json:"repo"`
			AgeHours float64 `json:"ageHours"`
			BackedUp bool    `json:"backedUp"`
		} `json:"dirty"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	if got.Count != 2 {
		t.Fatalf("dirty count = %d, want 2", got.Count)
	}
	// poppy on devbox is dirty ~50h, notes on laptop ~2h; oldest first.
	if got.Dirty[0].Repo != "poppy" {
		t.Errorf("first dirty = %s, want poppy (oldest)", got.Dirty[0].Repo)
	}
	if !got.Dirty[0].BackedUp {
		t.Error("poppy has a synced snapshot and should read as backed up")
	}
	if got.Dirty[1].BackedUp {
		t.Error("notes has no snapshot and should not read as backed up")
	}
}

func TestFindWorkLocatesBranchAcrossMachines(t *testing.T) {
	s, _ := newTestServer(time.Now())
	text := callTool(t, s, "find_work", map[string]any{"query": "auth"})

	var got struct {
		Matches []struct {
			Machine   string   `json:"machine"`
			Repo      string   `json:"repo"`
			MatchedOn string   `json:"matchedOn"`
			Branches  []string `json:"branches"`
		} `json:"matches"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	if len(got.Matches) != 1 {
		t.Fatalf("matches = %d, want 1", len(got.Matches))
	}
	m := got.Matches[0]
	if m.Machine != "devbox" || m.MatchedOn != "branch" {
		t.Errorf("match = %+v, want the feature/auth branch on devbox", m)
	}
}

func TestFindWorkRequiresQuery(t *testing.T) {
	s, _ := newTestServer(time.Now())
	raw := exchange(t, s, "tools/call", map[string]any{"name": "find_work", "arguments": map[string]any{}})
	var res callToolResult
	json.Unmarshal(raw, &res)
	if !res.IsError {
		t.Error("find_work with no query should report a tool error")
	}
}

func TestRepoStateReturnsFullDocument(t *testing.T) {
	s, _ := newTestServer(time.Now())
	text := callTool(t, s, "repo_state", map[string]any{"machine": "devbox", "repo": "poppy"})

	var r model.Repo
	if err := json.Unmarshal([]byte(text), &r); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	if r.Name != "poppy" || r.Head.Branch != "feature/auth" {
		t.Errorf("repo = %+v", r)
	}
	if r.Snapshot == nil || !r.Snapshot.Synced {
		t.Error("snapshot detail missing from repo_state")
	}
}

func TestRepoStateUnknownRepoErrors(t *testing.T) {
	s, _ := newTestServer(time.Now())
	raw := exchange(t, s, "tools/call", map[string]any{
		"name": "repo_state", "arguments": map[string]any{"machine": "devbox", "repo": "ghost"},
	})
	var res callToolResult
	json.Unmarshal(raw, &res)
	if !res.IsError {
		t.Error("repo_state for a missing repo should report a tool error")
	}
}

func TestWhereWasIProducesNarrative(t *testing.T) {
	s, _ := newTestServer(time.Now())
	text := callTool(t, s, "where_was_i", map[string]any{"machine": "devbox"})

	if !strings.Contains(text, "devbox") {
		t.Errorf("digest missing machine name: %q", text)
	}
	if !strings.Contains(text, "poppy on feature/auth") {
		t.Errorf("digest missing the active branch: %q", text)
	}
	if !strings.Contains(text, "uncommitted") {
		t.Errorf("digest missing dirty summary: %q", text)
	}
}

func TestSnapshotHistoryForRemoteMachineReportsLatest(t *testing.T) {
	s, _ := newTestServer(time.Now())
	// devbox is not this machine (laptop), so only the recorded latest shows.
	text := callTool(t, s, "snapshot_history", map[string]any{"machine": "devbox", "repo": "poppy"})

	var got struct {
		Local     bool   `json:"local"`
		Note      string `json:"note"`
		Snapshots []struct {
			SHA string `json:"sha"`
		} `json:"snapshots"`
	}
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("decode: %v\n%s", err, text)
	}
	if got.Local {
		t.Error("devbox repo should not be reported as local to the laptop server")
	}
	if len(got.Snapshots) != 1 || got.Snapshots[0].SHA != "snap111" {
		t.Errorf("snapshots = %+v, want the recorded latest", got.Snapshots)
	}
	if got.Note == "" {
		t.Error("expected a note explaining full history is elsewhere")
	}
}

func TestMultipleMessagesInSequence(t *testing.T) {
	s, _ := newTestServer(time.Now())
	input := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2024-11-05"}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"fleet_status","arguments":{}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	if err := s.Serve(context.Background(), strings.NewReader(input), &out); err != nil {
		t.Fatal(err)
	}

	// Three requests, one notification → exactly three response lines.
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("got %d response lines, want 3:\n%s", len(lines), out.String())
	}
	for i, line := range lines {
		var resp response
		if err := json.Unmarshal([]byte(line), &resp); err != nil {
			t.Errorf("line %d is not valid JSON: %v", i, err)
		}
		if resp.JSONRPC != "2.0" {
			t.Errorf("line %d missing jsonrpc version", i)
		}
	}
}

func TestSecretFindingsRanksUnreachableContentFirst(t *testing.T) {
	s, _ := newTestServer(time.Now())
	text := callTool(t, s, "secret_findings", nil)

	var out struct {
		Count       int `json:"count"`
		Unreachable int `json:"unreachable"`
		Findings    []struct {
			Origin      string `json:"origin"`
			Ref         string `json:"ref"`
			Path        string `json:"path"`
			Line        int    `json:"line"`
			Rule        string `json:"rule"`
			Unreachable bool   `json:"unreachable"`
		} `json:"findings"`
		NotScanned []string `json:"notScanned"`
	}
	if err := json.Unmarshal([]byte(text), &out); err != nil {
		t.Fatalf("decode %q: %v", text, err)
	}

	if out.Count != 2 || out.Unreachable != 1 {
		t.Fatalf("count = %d, unreachable = %d; want 2 and 1", out.Count, out.Unreachable)
	}
	// A stash finding exists on one machine and no hook can reach it, so it
	// leads regardless of alphabetical order.
	if !out.Findings[0].Unreachable || out.Findings[0].Ref != "stash@{0}" {
		t.Errorf("first finding = %+v, want the stash one", out.Findings[0])
	}
	if len(out.NotScanned) != 1 || !strings.Contains(out.NotScanned[0], "unpushed") {
		t.Errorf("notScanned = %v, want the unpushed-commit bound reported", out.NotScanned)
	}
}

func TestSecretFindingsFilters(t *testing.T) {
	s, _ := newTestServer(time.Now())

	text := callTool(t, s, "secret_findings", map[string]any{"origin": "worktree"})
	if strings.Contains(text, "stash@{0}") {
		t.Errorf("origin filter did not apply: %s", text)
	}
	text = callTool(t, s, "secret_findings", map[string]any{"machine": "laptop"})
	if !strings.Contains(text, `"count": 0`) {
		t.Errorf("machine filter did not apply: %s", text)
	}
}

// TestSecretFindingsNeverCarryValues is the assertion that matters most here:
// the MCP server hands fleet state to an agent, and the state it hands over
// must not be able to contain a credential.
func TestSecretFindingsNeverCarryValues(t *testing.T) {
	s, _ := newTestServer(time.Now())
	for _, tool := range []string{"secret_findings", "repo_state", "fleet_status"} {
		args := map[string]any{}
		if tool == "repo_state" {
			args = map[string]any{"machine": "devbox", "repo": "poppy"}
		}
		text := callTool(t, s, tool, args)
		for _, banned := range []string{"value", "secretValue", "match"} {
			if strings.Contains(text, `"`+banned+`"`) {
				t.Errorf("%s emitted a %q field: %s", tool, banned, text)
			}
		}
	}
}

func sampleSessions(now time.Time) []model.Session {
	return []model.Session{
		{
			Machine: "laptop", Harness: "claude", SessionID: "live", Mailbox: "k1.live",
			TranscriptPath: "/Users/mads/.claude/projects/p/live.jsonl",
			FirstSeen:      now.Add(-2 * time.Hour), LastSeen: now.Add(-4 * time.Minute),
			Repos: []model.SessionRepo{
				{Path: "/Users/mads/code/poppy", Name: "poppy", RepoID: "p1", Slug: "acme/poppy", Branch: "main", FirstSeen: now.Add(-2 * time.Hour), LastSeen: now.Add(-time.Hour)},
				{Path: "/Users/mads/code/poppy", Name: "poppy", RepoID: "p1", Branch: "feature/auth", FirstSeen: now.Add(-time.Hour), LastSeen: now.Add(-4 * time.Minute)},
			},
		},
		{
			Machine: "laptop", Harness: "codex", SessionID: "quiet", NativeSessionID: "native-quiet", Mailbox: "k1.quiet",
			FirstSeen: now.Add(-6 * time.Hour), LastSeen: now.Add(-5 * time.Hour),
			Repos: []model.SessionRepo{{Path: "/Users/mads/code/notes", Name: "notes", RepoID: "p3", Branch: "main"}},
		},
	}
}

type sessionsResult struct {
	Count         int `json:"count"`
	ActiveMinutes int `json:"activeMinutes"`
	Sessions      []struct {
		Machine        string `json:"machine"`
		Harness        string `json:"harness"`
		SessionID      string `json:"sessionId"`
		Mailbox        string `json:"mailbox"`
		Active         bool   `json:"active"`
		TranscriptPath string `json:"transcriptPath"`
		Repos          []struct {
			Repo   string `json:"repo"`
			RepoID string `json:"repoId"`
			Slug   string `json:"slug"`
			Branch string `json:"branch"`
		} `json:"repos"`
	} `json:"sessions"`
}

func callSessions(t *testing.T, s *Server, args map[string]any) sessionsResult {
	t.Helper()
	var res sessionsResult
	if err := json.Unmarshal([]byte(callTool(t, s, "sessions", args)), &res); err != nil {
		t.Fatal(err)
	}
	return res
}

func TestSessionsToolShowsHowToReachEachSession(t *testing.T) {
	s, _ := newTestServer(time.Now())
	res := callSessions(t, s, map[string]any{})

	if res.Count != 2 || res.ActiveMinutes != 30 {
		t.Fatalf("count=%d activeMinutes=%d, want 2 and 30", res.Count, res.ActiveMinutes)
	}
	live := res.Sessions[0]
	if live.SessionID != "live" || live.Machine != "laptop" || live.Harness != "claude" {
		t.Errorf("first session = %+v, want the most recently seen", live)
	}
	if live.Mailbox != "k1.live" || !live.Active || live.TranscriptPath == "" {
		t.Errorf("live session = %+v", live)
	}
	if len(live.Repos) != 2 || live.Repos[1].Branch != "feature/auth" || live.Repos[1].RepoID != "p1" {
		t.Errorf("repos = %+v", live.Repos)
	}
	if live.Repos[0].Slug != "acme/poppy" || res.Sessions[1].Repos[0].Slug != "" {
		t.Errorf("slugs = %q and %q", live.Repos[0].Slug, res.Sessions[1].Repos[0].Slug)
	}
	if res.Sessions[1].Active {
		t.Error("a session quiet for five hours is reported active")
	}
}

func TestSessionsToolFilters(t *testing.T) {
	s, _ := newTestServer(time.Now())
	for name, tc := range map[string]struct {
		args map[string]any
		want []string
	}{
		"repo by name":    {map[string]any{"repo": "poppy"}, []string{"live"}},
		"repo by id":      {map[string]any{"repo": "p3"}, []string{"quiet"}},
		"branch":          {map[string]any{"branch": "main"}, []string{"live", "quiet"}},
		"repo and branch": {map[string]any{"repo": "notes", "branch": "feature/auth"}, nil},
		"machine":         {map[string]any{"machine": "devbox"}, nil},
		"active":          {map[string]any{"active": true}, []string{"live"}},
		"active, wider":   {map[string]any{"active": true, "activeMinutes": 600}, []string{"live", "quiet"}},
	} {
		res := callSessions(t, s, tc.args)
		var got []string
		for _, sess := range res.Sessions {
			got = append(got, sess.SessionID)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}
}

func TestSessionsToolSessionIDs(t *testing.T) {
	now := time.Now()
	s, _ := newTestServer(now)
	ids := func(n int) []any {
		out := make([]any, n)
		for i := range out {
			out[i] = "x"
		}
		return out
	}
	for name, tc := range map[string]struct {
		args map[string]any
		want []string
	}{
		"by session id": {map[string]any{"session_ids": []any{"quiet"}}, []string{"quiet"}},
		"by native id":  {map[string]any{"session_ids": []any{"native-quiet"}}, []string{"quiet"}},
		"both":          {map[string]any{"session_ids": []any{"quiet", "live"}}, []string{"live", "quiet"}},
		"unknown id":    {map[string]any{"session_ids": []any{"quiet", "nope"}}, []string{"quiet"}},
		"with a filter": {map[string]any{"session_ids": []any{"quiet", "live"}, "active": true}, []string{"live"}},
		"200 ids":       {map[string]any{"session_ids": ids(200)}, nil},
	} {
		var got []string
		for _, sess := range callSessions(t, s, tc.args).Sessions {
			got = append(got, sess.SessionID)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
	}

	var res callToolResult
	raw := exchange(t, s, "tools/call", map[string]any{"name": "sessions", "arguments": map[string]any{"session_ids": ids(201)}})
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if !res.IsError || len(res.Content) == 0 || !strings.Contains(res.Content[0].Text, "200") {
		t.Errorf("201 ids: result = %+v, want an error naming the limit of 200", res)
	}
}

func sampleDeploys(now time.Time) []model.Deploy {
	return []model.Deploy{
		{ID: "d1", Time: now.Add(-3 * time.Hour), Project: "workplace", Env: "prod", Service: "mailbox", OK: true, Machine: "devbox", Revision: "abc"},
		{ID: "d2", Time: now.Add(-1 * time.Hour), Project: "workplace", Env: "prod", Service: "operations", OK: false, Error: "compose up failed", Machine: "devbox"},
		{ID: "d3", Time: now.Add(-2 * time.Hour), Project: "hermes", Env: "prod", Service: "hermes", OK: true, Machine: "laptop"},
		{ID: "d4", Time: now.Add(-60 * 24 * time.Hour), Project: "workplace", Env: "prod", Service: "mailbox", OK: true, Machine: "devbox"},
	}
}

func TestDeploysToolListsNewestFirstAndFilters(t *testing.T) {
	s, _ := newTestServer(time.Now())
	for name, tc := range map[string]struct {
		args map[string]any
		want []string
	}{
		"defaults":        {map[string]any{}, []string{"d2", "d3", "d1"}},
		"project":         {map[string]any{"project": "Workplace"}, []string{"d2", "d1"}},
		"env and service": {map[string]any{"env": "prod", "service": "mailbox"}, []string{"d1"}},
		"machine":         {map[string]any{"machine": "laptop"}, []string{"d3"}},
		"failed":          {map[string]any{"failed": true}, []string{"d2"}},
		"limit":           {map[string]any{"limit": 1}, []string{"d2"}},
		"further back":    {map[string]any{"sinceHours": 24 * 90, "service": "mailbox"}, []string{"d1", "d4"}},
		"nothing matches": {map[string]any{"project": "nope"}, nil},
	} {
		var res struct {
			Count   int            `json:"count"`
			Deploys []model.Deploy `json:"deploys"`
		}
		if err := json.Unmarshal([]byte(callTool(t, s, "deploys", tc.args)), &res); err != nil {
			t.Fatal(err)
		}
		var got []string
		for _, d := range res.Deploys {
			got = append(got, d.ID)
		}
		if strings.Join(got, ",") != strings.Join(tc.want, ",") || res.Count != len(tc.want) {
			t.Errorf("%s: got %v (count %d), want %v", name, got, res.Count, tc.want)
		}
	}
}

func TestTriageToolProposesAndMatchesTheCLIShape(t *testing.T) {
	s, _ := newTestServer(time.Now())
	var got triage.Report
	if err := json.Unmarshal([]byte(callTool(t, s, "triage", nil)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Count == 0 || got.Count != len(got.Proposals) {
		t.Fatalf("count = %d with %d proposals", got.Count, len(got.Proposals))
	}
	for _, p := range got.Proposals {
		if p.Action == triage.Leave {
			t.Errorf("%s: leave must be hidden", p.Repo)
		}
	}
	// api has two unpushed commits on devbox.
	found := false
	for _, p := range got.Proposals {
		found = found || (p.Repo == "api" && p.Action == triage.Push && p.Machine == "devbox")
	}
	if !found {
		t.Errorf("no push proposal for api: %+v", got.Proposals)
	}
}

func TestSetStatusUsesEachCodexThread(t *testing.T) {
	t.Setenv("POPPY_DATA_DIR", t.TempDir())
	t.Setenv("CLAUDE_CODE_SESSION_ID", "")
	t.Setenv("MAILBOX_SESSION", "")

	first := "11111111-1111-4111-8111-111111111111"
	second := "22222222-2222-4222-8222-222222222222"
	s := New(config.Defaults(), &fakeSource{})
	set := func(meta map[string]any, text string, wantError bool) {
		t.Helper()
		raw := exchange(t, s, "tools/call", map[string]any{
			"name": "set_status", "arguments": map[string]any{"text": text}, "_meta": meta,
		})
		var got callToolResult
		if err := json.Unmarshal(raw, &got); err != nil || got.IsError != wantError {
			t.Fatalf("set_status result = %s, decode error = %v", raw, err)
		}
	}
	set(map[string]any{"threadId": first}, "First thread", false)
	set(map[string]any{"x-codex-turn-metadata": map[string]any{"thread_id": second}}, "Second thread", false)
	set(map[string]any{"threadId": first, "x-codex-turn-metadata": map[string]any{"thread_id": second}}, "Wrong thread", true)
	set(nil, "Missing identity", true)

	for id, want := range map[string]string{first: "First thread", second: "Second thread"} {
		got, found, err := sessions.Load(sessions.Dir(), id)
		if err != nil || !found || got.Status == nil || got.Status.Text != want || got.Harness != sessions.Codex {
			t.Fatalf("session %s = %+v, found = %v, err = %v", id, got, found, err)
		}
	}
}
