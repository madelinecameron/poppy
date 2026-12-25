package cli

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/madelinecameron/poppy/internal/triage"
)

func runTriage(ctx context.Context, args []string) error {
	fs := flag.NewFlagSet("triage", flag.ContinueOnError)
	machine := fs.String("machine", "", "only this machine")
	action := fs.String("action", "", "only this action")
	showAll := fs.Bool("all", false, "include repositories that need nothing (action leave)")
	asJSON := fs.Bool("json", false, "emit the proposals as JSON")
	noPull := fs.Bool("no-pull", false, "skip fetching the latest fleet state")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if *action != "" && !contains(triage.Actions, *action) {
		return fmt.Errorf("unknown action %q; valid actions: %s", *action, strings.Join(triage.Actions, ", "))
	}

	cfg, store, err := setupRead(ctx)
	if err != nil {
		return err
	}
	if !*noPull {
		store.Pull(ctx)
	}
	fleet, err := store.Fleet()
	if err != nil {
		return err
	}

	staleAfter := time.Duration(cfg.StaleAfterSeconds) * time.Second
	var picked []triage.Proposal
	proposals := triage.Propose(fleet, time.Now(), staleAfter)
	for _, p := range proposals {
		if (*machine != "" && p.Machine != *machine) || (*action != "" && p.Action != *action) {
			continue
		}
		picked = append(picked, p)
	}
	report := triage.NewReport(picked, *showAll || *action == triage.Leave)

	if *asJSON {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		return enc.Encode(report)
	}
	if report.Count == 0 {
		switch {
		case len(proposals) == 0:
			fmt.Println(paint(green, "No stranded work anywhere in the fleet."))
		case len(picked) == 0:
			fmt.Println("No proposals match --machine/--action.")
		default:
			fmt.Println(paint(green, "Nothing needs action; use --all to list repositories that need nothing."))
		}
		return nil
	}

	var t table
	t.setHeader("ACTION", "AGE", "MACHINE", "REPO", "REASON")
	for _, p := range report.Proposals {
		age := "-"
		if p.AgeHours > 0 {
			age = shortAge(time.Now().Add(-time.Duration(p.AgeHours*float64(time.Hour))), time.Now())
		}
		name := p.Machine
		if p.Stale {
			name += paint(yellow, " (stale)")
		}
		t.add(p.Action, age, paint(cyan, name), p.Repo, p.Reason)
	}
	t.render(os.Stdout, "")

	// Commands, grouped by machine in the order the machines first appear.
	var order []string
	byMachine := map[string][]string{}
	for _, p := range report.Proposals {
		if len(p.Commands) == 0 {
			continue
		}
		if _, ok := byMachine[p.Machine]; !ok {
			order = append(order, p.Machine)
		}
		byMachine[p.Machine] = append(byMachine[p.Machine], p.Commands...)
	}
	for _, m := range order {
		fmt.Println()
		fmt.Println(paint(cyan, "on "+m+":"))
		for _, c := range byMachine[m] {
			fmt.Println("  " + c)
		}
	}
	return nil
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
