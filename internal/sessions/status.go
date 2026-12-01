package sessions

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/madelinecameron/poppy/internal/model"
)

// MaxStatus is the longest status line a session may set, in characters.
const MaxStatus = 200

// CleanStatus folds a status onto one line and trims it. It refuses one
// longer than MaxStatus rather than cutting it, so a session never publishes
// half a sentence.
func CleanStatus(text string) (string, error) {
	text = strings.Join(strings.Fields(text), " ")
	if n := utf8.RuneCountInString(text); n > MaxStatus {
		return "", fmt.Errorf("status is %d characters; keep it to %d", n, MaxStatus)
	}
	return text, nil
}

// SetStatus records what a session says it is working on. An empty text
// clears it. A session with no record yet gets one, so a status set before
// the first hook event is not lost.
func SetStatus(dir, harness, sessionID, text string, now time.Time) (model.Session, error) {
	if strings.TrimSpace(sessionID) == "" {
		return model.Session{}, errors.New("no session id")
	}
	text, err := CleanStatus(text)
	if err != nil {
		return model.Session{}, err
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return model.Session{}, err
	}
	unlock, err := lock(dir, sessionID)
	if err != nil {
		return model.Session{}, err
	}
	defer unlock()

	now = now.UTC()
	rec, found, err := Load(dir, sessionID)
	if err != nil || !found {
		rec = model.Session{SessionID: sessionID, FirstSeen: now, LastSeen: now}
	}
	rec.Schema = model.SchemaVersion
	if rec.Harness == "" && ValidHarness(harness) {
		rec.Harness = harness
	}
	if text == "" {
		rec.Status = nil
	} else {
		rec.Status = &model.SessionStatus{Text: text, Set: now}
	}
	if err := save(dir, rec); err != nil {
		return rec, err
	}
	return rec, markChanged(dir, now)
}

// SessionFromEnv finds the session the caller runs in, from what the harness
// exports: Claude Code's CLAUDE_CODE_SESSION_ID, else MAILBOX_SESSION, which
// the codex shell function sets for each launch. It also names the harness.
func SessionFromEnv(getenv func(string) string) (id, harness string) {
	if id := getenv("CLAUDE_CODE_SESSION_ID"); id != "" {
		return id, Claude
	}
	if id := getenv("MAILBOX_SESSION"); id != "" {
		return id, Codex
	}
	return "", ""
}
