package cli

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/madelinecameron/poppy/internal/config"
	"github.com/madelinecameron/poppy/internal/sessions"
)

// neighboursPullEvery bounds how often "poppy neighbours" fetches the hub.
// Hooks run it on every prompt, and a fetch each time would put the network
// in front of the user.
const neighboursPullEvery = time.Minute

// neighboursPullTimeout bounds that fetch; a slow hub leaves the last copy.
const neighboursPullTimeout = 2 * time.Second

func runSessionStatus(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("session-status", flag.ContinueOnError)
	session := fs.String("session", "", "the session; default: this harness session (CLAUDE_CODE_SESSION_ID or MAILBOX_SESSION)")
	clear := fs.Bool("clear", false, "remove the status")
	if err := fs.Parse(args); err != nil {
		return err
	}
	id, harness := sessions.SessionFromEnv(os.Getenv)
	if *session != "" {
		id = *session
	}
	if id == "" {
		return errors.New("no session: run this inside a Claude Code or Codex session, or pass -session")
	}
	text := strings.Join(fs.Args(), " ")
	if text == "" && !*clear {
		rec, found, err := sessions.Load(sessions.Dir(), id)
		if err != nil {
			return err
		}
		if !found || rec.Status == nil {
			fmt.Println("No status set.")
			return nil
		}
		fmt.Println(rec.Status.Text)
		return nil
	}
	if *clear {
		text = ""
	}
	_, err := sessions.SetStatus(sessions.Dir(), harness, id, text, time.Now())
	return err
}

func runNeighbours(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("neighbours", flag.ContinueOnError)
	cwd := fs.String("cwd", "", "the directory to look from; default: the current one")
	session := fs.String("session", "", "the session to leave out; default: this harness session")
	within := fs.Duration("within", 30*time.Minute, "how recently a neighbour was seen")
	noPull := fs.Bool("no-pull", false, "skip fetching the latest fleet state")
	asJSON := fs.Bool("json", false, "print JSON")
	if err := fs.Parse(args); err != nil {
		return err
	}
	dir := *cwd
	if dir == "" {
		var err error
		if dir, err = os.Getwd(); err != nil {
			return err
		}
	}
	self := *session
	if self == "" {
		self, _ = sessions.SessionFromEnv(os.Getenv)
	}

	_, store, err := setupRead(ctx)
	if err != nil {
		return err
	}
	if !*noPull {
		pullThrottled(ctx, store.Pull)
	}
	fleet, err := store.Fleet()
	if err != nil {
		return err
	}
	var place *sessions.Place
	if p, ok, err := sessions.PlaceAt(ctx, dir); err != nil {
		return err
	} else if ok {
		place = &p
	}
	res := sessions.Neighbours(fleet, self, place, time.Now(), *within)
	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(res)
	}
	ids := make([]string, 0, len(res.Neighbours))
	for _, n := range res.Neighbours {
		if n.Mailbox != "" {
			ids = append(ids, n.SessionID)
		}
	}
	printNeighbours(os.Stdout, res, agentNames(ctx, ids))
	return nil
}

// pullThrottled fetches the hub unless it was fetched within
// neighboursPullEvery. A failed fetch leaves the last copy, which is still
// the best answer there is.
func pullThrottled(ctx context.Context, pull func(context.Context) error) {
	stamp := filepath.Join(config.DataDir(), "neighbours.pulled")
	if info, err := os.Stat(stamp); err == nil && time.Since(info.ModTime()) < neighboursPullEvery {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, neighboursPullTimeout)
	defer cancel()
	if pull(ctx) == nil {
		_ = os.MkdirAll(filepath.Dir(stamp), 0o755)
		_ = os.WriteFile(stamp, nil, 0o600)
	}
}

func printNeighbours(w io.Writer, res sessions.NeighboursResult, names map[string]string) {
	if res.Repo == nil {
		fmt.Fprintln(w, "Not in a repository.")
		return
	}
	where := res.Repo.Name
	if res.Repo.Slug != "" {
		where = res.Repo.Slug
	}
	if len(res.Neighbours) == 0 {
		fmt.Fprintf(w, "No other session is working in %s.\n", where)
		return
	}
	fmt.Fprintf(w, "%s  %s in %s\n", paint(bold, "NEIGHBOURS"), plural(len(res.Neighbours), "session"), where)
	for _, n := range res.Neighbours {
		branch := n.Branch
		if branch == "" {
			branch = "(detached)"
		}
		fmt.Fprintf(w, "\n%s %s\n", paint(bold+cyan, n.Machine+":"+n.Harness), paint(dim, n.SessionID))
		var t table
		t.add("branch", branch)
		t.add("seen", n.LastSeenAgo)
		if n.Mailbox != "" {
			t.add("mailbox", n.Mailbox)
		}
		if name := names[n.SessionID]; name != "" {
			t.add("agent", name)
		}
		if n.Status != "" {
			t.add("status", n.Status)
		}
		t.render(w, "  ")
	}
}
