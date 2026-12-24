package deploys

import (
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/madelinecameron/poppy/internal/model"
)

var t0 = time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)

const valid = `{"id":"abc123","time":"2026-11-01T12:00:00Z","project":"workplace","env":"prod","service":"mailbox","ok":true,"revision":"0123456789abcdef"}`

func TestParseRequiresWhatWasDeployed(t *testing.T) {
	if _, err := Parse([]byte(valid)); err != nil {
		t.Fatalf("valid record refused: %v", err)
	}
	_, err := Parse([]byte(`{"project":"workplace"}`))
	if err == nil || !strings.Contains(err.Error(), "env, id, service, time") {
		t.Errorf("err = %v, want every missing field named", err)
	}
	if _, err := Parse([]byte("not json")); err == nil {
		t.Error("garbage parsed")
	}
}

func TestSaveListPrune(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "deploys")
	d, _ := Parse([]byte(valid))
	if err := Save(dir, d, t0); err != nil {
		t.Fatal(err)
	}
	if err := Save(dir, d, t0); err != nil {
		t.Fatal(err)
	}
	old := d
	old.ID, old.Time = "old", t0.Add(-100*24*time.Hour)
	if err := Save(dir, old, t0); err != nil {
		t.Fatal(err)
	}

	got, err := List(dir)
	if err != nil || len(got) != 2 || got[0].ID != "old" || got[1].Revision != "0123456789abcdef" {
		t.Fatalf("list = %+v, %v; want the old one then the resaved one", got, err)
	}
	if !Changed(dir).Equal(t0) {
		t.Errorf("changed = %v, want %v", Changed(dir), t0)
	}
	if n, err := Prune(dir, t0, PruneAfter); err != nil || n != 1 {
		t.Fatalf("pruned %d, %v", n, err)
	}
	if got, _ := List(dir); len(got) != 1 || got[0].ID != "abc123" {
		t.Errorf("after prune = %+v", got)
	}
}

func TestFileNameCannotLeaveTheDirectory(t *testing.T) {
	if got := FileName("../../etc/passwd"); strings.Contains(got, "/") || strings.Count(got, ".") != 1 {
		t.Errorf("FileName = %q", got)
	}
}

func TestListSkipsDamagedRecords(t *testing.T) {
	dir := t.TempDir()
	os.WriteFile(filepath.Join(dir, "bad.json"), []byte("{"), 0o644)
	os.WriteFile(filepath.Join(dir, "ok.json"), []byte(valid), 0o644)
	if got, err := List(dir); err != nil || len(got) != 1 {
		t.Errorf("list = %+v, %v", got, err)
	}
}

func TestWatchSnapshotsRetainBothAttemptsAndOriginalLinks(t *testing.T) {
	attempt, err := Parse([]byte(valid))
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	issue := "https://github.com/example/service/issues/31"
	pr := "https://github.com/example/service/pull/43"
	attempt.WorkRef, attempt.PRURL = issue, pr
	attempt.Watch = &model.DeployWatch{State: model.DeployWatching, Until: t0.Add(15 * time.Minute)}
	finishedAt := t0.Add(2 * time.Minute)
	finished := attempt
	finished.Watch = &model.DeployWatch{
		State: model.DeployWatchDone, Until: attempt.Watch.Until, FinishedAt: &finishedAt,
		Result: "rollback_failed", RolledBackTo: "good",
	}
	second := attempt
	second.ID, second.Time = "newer-deploy", t0.Add(3*time.Minute)
	secondAt := second.Time.Add(time.Minute)
	second.Watch = &model.DeployWatch{
		State: model.DeployWatchDone, Until: second.Time.Add(15 * time.Minute),
		FinishedAt: &secondAt, Result: "passed",
	}
	incomplete := attempt
	incomplete.WorkRef, incomplete.PRURL = "", ""
	incomplete.Watch = nil
	stale := finished
	earlier := finishedAt.Add(-time.Minute)
	stale.Watch = &model.DeployWatch{
		State: model.DeployWatchDone, Until: attempt.Watch.Until,
		FinishedAt: &earlier, Result: "failed",
	}

	for _, input := range []model.Deploy{attempt, finished, second, incomplete, stale, attempt} {
		if err := Save(dir, input, t0); err != nil {
			t.Fatal(err)
		}
	}
	got, err := List(dir)
	if err != nil || len(got) != 2 || got[0].Watch.Result != "rollback_failed" ||
		got[0].Watch.RolledBackTo != "good" || !got[0].OK || got[0].WorkRef != issue ||
		got[0].PRURL != pr || got[1].ID != second.ID || got[1].Watch.Result != "passed" {
		t.Fatalf("attempts = %+v, %v", got, err)
	}
}

func TestWatchDeadlineIsUnfinishedUntilCompletion(t *testing.T) {
	d, _ := Parse([]byte(valid))
	d.Watch = &model.DeployWatch{State: model.DeployWatching, Until: t0.Add(time.Minute)}
	expired := d.At(d.Watch.Until)
	if expired.Watch.State != model.DeployWatchUnfinished || !expired.Failed() ||
		expired.Watch.Result != "" || d.Watch.State != model.DeployWatching {
		t.Fatalf("expiry mutated original or reported a result: %+v and %+v", expired, d)
	}
	finished := d
	finishedAt := d.Watch.Until.Add(time.Minute)
	finished.Watch = &model.DeployWatch{State: model.DeployWatchDone, Until: d.Watch.Until,
		FinishedAt: &finishedAt, Result: "passed"}
	merged, err := Merge(expired, finished)
	if err != nil || merged.Failed() || merged.Watch.Result != "passed" {
		t.Fatalf("late completion: %+v, %v", merged, err)
	}
}

func TestConcurrentWatchPublishKeepsLatestFinish(t *testing.T) {
	dir := t.TempDir()
	deploy, _ := Parse([]byte(valid))
	var group sync.WaitGroup
	for n := range 10 {
		group.Go(func() {
			finishedAt := t0.Add(time.Duration(n+1) * time.Minute)
			record := deploy
			record.Watch = &model.DeployWatch{State: model.DeployWatchDone,
				Until: t0.Add(15 * time.Minute), FinishedAt: &finishedAt, Result: "passed"}
			if err := Save(dir, record, t0); err != nil {
				t.Error(err)
			}
		})
	}
	group.Wait()
	got, err := List(dir)
	want := t0.Add(10 * time.Minute)
	if err != nil || len(got) != 1 || !got[0].Watch.FinishedAt.Equal(want) {
		t.Fatalf("final snapshot = %+v, %v; want finish %v", got, err, want)
	}
}

func TestHistoryFieldsSurviveSaveAndWatchMerge(t *testing.T) {
	dir := t.TempDir()
	attempt, err := Parse([]byte(`{"id":"abc123","time":"2026-11-01T12:00:00Z","project":"workplace","env":"prod","service":"mailbox","ok":true,"revision":"new","previous_revision":"old","commits":["c1","c2"],"health_check":true,"watch":{"state":"watching","until":"2026-11-01T12:15:00Z"}}`))
	if err != nil {
		t.Fatal(err)
	}
	finishedAt := t0.Add(2 * time.Minute)
	rolledBack := attempt
	rolledBack.Watch = &model.DeployWatch{State: model.DeployWatchDone, Until: attempt.Watch.Until,
		FinishedAt: &finishedAt, Result: "rolled_back", RolledBackTo: "old"}
	rolledBack.RolledBack, rolledBack.RolledBackTo, rolledBack.RolledBackAt = true, "old", &finishedAt
	for _, d := range []model.Deploy{attempt, rolledBack} {
		if err := Save(dir, d, t0); err != nil {
			t.Fatal(err)
		}
	}
	got, err := List(dir)
	if err != nil || len(got) != 1 {
		t.Fatalf("list = %+v, %v", got, err)
	}
	d := got[0]
	if d.PreviousRevision != "old" || strings.Join(d.Commits, ",") != "c1,c2" || !d.HealthCheck ||
		!d.RolledBack || d.RolledBackTo != "old" || d.RolledBackAt == nil || !d.RolledBackAt.Equal(finishedAt) {
		t.Fatalf("history fields lost: %+v", d)
	}
}
