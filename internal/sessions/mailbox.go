package sessions

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// WhoamiTimeout bounds the mailbox lookup at session start.
const WhoamiTimeout = 2 * time.Second

// Token finds the mailbox bearer token: MAILBOX_TOKEN in the environment, or
// else the line that exports it in the user's zsh secrets file. Hooks may run
// without the user's shell environment, which is why the file is read at all.
//
// The token is returned to the caller and never logged or stored.
func Token(getenv func(string) string) string {
	if t := strings.TrimSpace(getenv("MAILBOX_TOKEN")); t != "" {
		return t
	}
	data, err := os.ReadFile(SecretsPath(getenv))
	if err != nil {
		return ""
	}
	return parseToken(data)
}

// SecretsPath is ${ZDOTDIR:-$HOME/.zsh}/secrets.zsh.
func SecretsPath(getenv func(string) string) string {
	dir := getenv("ZDOTDIR")
	if dir == "" {
		dir = filepath.Join(getenv("HOME"), ".zsh")
	}
	return filepath.Join(dir, "secrets.zsh")
}

// parseToken reads MAILBOX_TOKEN from shell source. It accepts the forms an
// assignment is written in by hand: with or without export, and single,
// double, or no quotes. The last assignment wins, as it would in the shell.
func parseToken(data []byte) string {
	token := ""
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		line = strings.TrimPrefix(line, "export ")
		value, ok := strings.CutPrefix(strings.TrimSpace(line), "MAILBOX_TOKEN=")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		switch {
		case len(value) >= 2 && (value[0] == '\'' || value[0] == '"'):
			if end := strings.IndexByte(value[1:], value[0]); end >= 0 {
				value = value[1 : end+1]
			} else {
				value = ""
			}
		default:
			value, _, _ = strings.Cut(value, " ")
			value, _, _ = strings.Cut(value, "#")
		}
		if value != "" {
			token = value
		}
	}
	return token
}

// MailboxSession is the session id the harness's own Mailbox client sends as
// X-Mailbox-Session, which is the id the address has to be looked up under.
// Codex's client sends $MAILBOX_SESSION, a fresh id per launch, not the
// session id in the hook payload. Claude Code's client sends the payload's id.
func MailboxSession(harness, sessionID string, getenv func(string) string) string {
	if harness == Codex {
		if s := strings.TrimSpace(getenv("MAILBOX_SESSION")); s != "" {
			return s
		}
	}
	return sessionID
}

// Whoami asks the mailbox server for the address that reaches sessionID. A
// nil client uses http.DefaultClient; the call is bounded by WhoamiTimeout
// whatever the client's own settings.
func Whoami(ctx context.Context, client *http.Client, baseURL, token, sessionID string) (string, error) {
	answer, err := whoami(ctx, client, baseURL, token, sessionID)
	if err != nil {
		return "", err
	}
	if answer.Address == "" {
		return "", errors.New(strings.TrimRight(baseURL, "/") + "/v1/whoami returned no address")
	}
	return answer.Address, nil
}

// AgentName asks the mailbox server for the name of the agent acting as
// sessionID. It is empty for a session with no agent or an agent with no name
// yet.
func AgentName(ctx context.Context, client *http.Client, baseURL, token, sessionID string) (string, error) {
	answer, err := whoami(ctx, client, baseURL, token, sessionID)
	if err != nil || answer.Agent == nil {
		return "", err
	}
	return answer.Agent.Name, nil
}

// answerError marks a failure of one session's lookup that the server
// answered, as opposed to a transport failure that will hit every lookup.
type answerError struct{ error }

// AgentNames maps each session id to its agent name. A session whose lookup
// the server answered with an error, or with no name, is left out and the rest
// are still looked up; a transport failure (Mailbox down) stops the loop so it
// costs one timeout. No url or token gives no names.
func AgentNames(ctx context.Context, baseURL, token string, ids []string) map[string]string {
	names := map[string]string{}
	if baseURL == "" || token == "" {
		return names
	}
	for _, id := range ids {
		name, err := AgentName(ctx, nil, baseURL, token, id)
		var ans answerError
		if err != nil && !errors.As(err, &ans) {
			break
		}
		if name != "" {
			names[id] = name
		}
	}
	return names
}

type whoamiAnswer struct {
	Address string `json:"address"`
	Agent   *struct {
		Name string `json:"name"`
	} `json:"agent"`
}

func whoami(ctx context.Context, client *http.Client, baseURL, token, sessionID string) (whoamiAnswer, error) {
	var answer whoamiAnswer
	if client == nil {
		client = http.DefaultClient
	}
	ctx, cancel := context.WithTimeout(ctx, WhoamiTimeout)
	defer cancel()

	url := strings.TrimRight(baseURL, "/") + "/v1/whoami"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return answer, err
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("X-Mailbox-Session", sessionID)
	req.Header.Set("Accept", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return answer, err
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return answer, answerError{fmt.Errorf("%s answered %s", url, resp.Status)}
	}
	if err := json.Unmarshal(body, &answer); err != nil {
		return answer, answerError{fmt.Errorf("%s: %w", url, err)}
	}
	return answer, nil
}
