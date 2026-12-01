package sessions

import (
	"strings"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/model"
)

func TestSetStatusCreatesUpdatesAndClears(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2026, 12, 1, 6, 0, 0, 0, time.UTC)

	rec, err := SetStatus(dir, Claude, "s1", "  adding presence\nto the   hint ", now)
	if err != nil {
		t.Fatal(err)
	}
	if rec.Status == nil || rec.Status.Text != "adding presence to the hint" {
		t.Fatalf("status = %+v, want the folded line", rec.Status)
	}
	if rec.Harness != Claude || !rec.FirstSeen.Equal(now) {
		t.Errorf("new record = %+v, want harness claude first seen now", rec)
	}
	if Changed(dir).IsZero() {
		t.Error("setting a status did not mark the store changed")
	}

	later := now.Add(time.Minute)
	if _, err := SetStatus(dir, Codex, "s1", "reviewing", later); err != nil {
		t.Fatal(err)
	}
	got, _, _ := Load(dir, "s1")
	if got.Status.Text != "reviewing" || !got.Status.Set.Equal(later) || got.Harness != Claude {
		t.Errorf("after update = %+v, want reviewing set later, harness kept", got)
	}

	if _, err := SetStatus(dir, Claude, "s1", "", later); err != nil {
		t.Fatal(err)
	}
	got, _, _ = Load(dir, "s1")
	if got.Status != nil {
		t.Errorf("status = %+v after clearing, want none", got.Status)
	}
}

func TestSetStatusRefusesTooLong(t *testing.T) {
	_, err := SetStatus(t.TempDir(), Claude, "s1", strings.Repeat("x", MaxStatus+1), time.Now())
	if err == nil {
		t.Fatal("want an error for a status over the limit")
	}
}

func TestStatusChangeIsMaterial(t *testing.T) {
	before := model.Session{SessionID: "s"}
	after := before
	after.Status = &model.SessionStatus{Text: "x"}
	if !material(before, after) {
		t.Error("a new status should publish at once")
	}
}

func TestSessionFromEnv(t *testing.T) {
	env := map[string]string{"MAILBOX_SESSION": "codex-1"}
	if id, h := SessionFromEnv(func(k string) string { return env[k] }); id != "codex-1" || h != Codex {
		t.Errorf("got %q %q, want codex-1 codex", id, h)
	}
	env["CLAUDE_CODE_SESSION_ID"] = "claude-1"
	if id, h := SessionFromEnv(func(k string) string { return env[k] }); id != "claude-1" || h != Claude {
		t.Errorf("got %q %q, want claude-1 claude", id, h)
	}
}

func TestSlug(t *testing.T) {
	for remote, want := range map[string]string{
		"git@github.com:MadelineCameron/Mailbox.git":   "madelinecameron/mailbox",
		"https://github.com/madelinecameron/poppy":     "madelinecameron/poppy",
		"ssh://git@gitlab.example:2222/group/sub/repo": "group/sub/repo",
		"": "",
	} {
		if got := Slug(remote); got != want {
			t.Errorf("Slug(%q) = %q, want %q", remote, got, want)
		}
	}
}
