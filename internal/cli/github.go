package cli

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/cadence"
	"github.com/jbuffin/admiral/internal/ships"
)

const (
	githubInterval    = time.Minute
	githubMinInterval = 30 * time.Second
	// One GraphQL point reads this many pull requests.
	githubBatch = 30
	// The third failed read in a row ends a watch.
	githubFailures = 3
	// A push can take a while to get its first check.
	githubBareLooks = 3
	// GitHub works mergeability out in the background, and sometimes never does.
	githubUnknownRereads = 5
)

// GitHub reads pull requests and the GraphQL limit through the gh of whoever runs it.
func GitHub(args []string, std IO) error { return githubCommand(args, std, cadence.Real{}) }

func githubCommand(args []string, std IO, clock cadence.Clock) error {
	if len(args) > 0 {
		r := &githubReader{clock: clock, errOut: std.Err, interval: githubInterval}
		switch args[0] {
		case "prs":
			return githubPRs(args[1:], std, r)
		case "limit":
			return githubLimit(args[1:], std, r)
		}
	}
	return usagef("%s", Usage("github"))
}

func githubLimit(args []string, std IO, r *githubReader) error {
	fs := newFlags("github limit")
	wait := fs.Bool("wait", false, "return once there is budget left")
	rest, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 0 {
		return usagef("%s", Usage("github"))
	}
	for {
		l, err := readLimit()
		if err != nil && (!*wait || !errors.Is(err, errHourlyLimit)) {
			return err
		}
		if err == nil && (!*wait || l.Remaining > 0) {
			fmt.Fprintf(std.Out, "used %d, remaining %d, resets %s\n", l.Used, l.Remaining, l.ResetAt.UTC().Format(time.RFC3339))
			return nil
		}
		if err := r.pause(l.ResetAt); err != nil {
			return err
		}
	}
}

func githubPRs(args []string, std IO, r *githubReader) error {
	fs := newFlags("github prs")
	watch := fs.Bool("watch", false, "reread until the checks finish")
	seconds := fs.Int("interval", int(githubInterval/time.Second), "seconds between reads")
	asJSON := fs.Bool("json", false, "print a JSON array")
	urls, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(urls) == 0 {
		return usagef("%s", Usage("github"))
	}
	for _, u := range urls {
		if !ships.PRURL.MatchString(u) {
			return usagef("%q is not a pull request URL on github.com\n%s", u, Usage("github"))
		}
	}
	if *watch {
		r.interval = time.Duration(*seconds) * time.Second
		if r.interval < githubMinInterval {
			return usagef("--interval is at least %d seconds", int(githubMinInterval/time.Second))
		}
		return watchPRs(urls, *asJSON, std, r)
	}
	prs, err := r.pullRequests(urls)
	if err != nil {
		return err
	}
	if err := printPRs(std.Out, prs, *asJSON); err != nil {
		return err
	}
	for _, p := range prs {
		if p.Error != "" {
			return &ExitError{Code: 1}
		}
	}
	return nil
}

// prLooks is what a watch remembers of one pull request between reads.
type prLooks struct {
	sha, line     string
	bare, unknown int
}

func (s *prLooks) finished(p githubPR) bool {
	if p.Error != "" || p.State == "MERGED" || p.State == "CLOSED" {
		return true
	}
	if p.HeadRefOid != s.sha {
		s.sha, s.bare, s.unknown = p.HeadRefOid, 0, 0
	}
	if p.pending() {
		return false
	}
	if p.StatusCheckRollup == "" {
		if s.bare++; s.bare < githubBareLooks {
			return false
		}
	}
	if p.Mergeable == "UNKNOWN" {
		s.unknown++
		return s.unknown > githubUnknownRereads
	}
	return true
}

func watchPRs(urls []string, asJSON bool, std IO, r *githubReader) error {
	looks := make([]prLooks, len(urls))
	failures := 0
	for {
		prs, err := r.pullRequests(urls)
		if err != nil {
			if failures++; errors.Is(err, errLimitGaveUp) || failures >= githubFailures {
				return err
			}
			fmt.Fprintln(std.Err, "admiral:", err)
			<-r.clock.After(r.interval)
			continue
		}
		failures = 0
		done := true
		for i, p := range prs {
			if line := p.line(); !asJSON && line != looks[i].line {
				looks[i].line = line
				fmt.Fprintln(std.Out, line)
			}
			// Not short-circuited: every pull request counts this look.
			if !looks[i].finished(p) {
				done = false
			}
		}
		if done {
			return endWatch(prs, asJSON, std)
		}
		<-r.clock.After(r.interval)
	}
}

func endWatch(prs []githubPR, asJSON bool, std IO) error {
	if !asJSON {
		fmt.Fprintln(std.Out)
	}
	if err := printPRs(std.Out, prs, asJSON); err != nil {
		return err
	}
	for _, p := range prs {
		open := p.State != "MERGED" && p.State != "CLOSED"
		if p.Error != "" || open && p.StatusCheckRollup != "" && p.StatusCheckRollup != "SUCCESS" {
			return &ExitError{Code: 1}
		}
	}
	return nil
}

func printPRs(w io.Writer, prs []githubPR, asJSON bool) error {
	if asJSON {
		enc := json.NewEncoder(w)
		enc.SetIndent("", "  ")
		return enc.Encode(prs)
	}
	for _, p := range prs {
		fmt.Fprintln(w, p.line())
	}
	return nil
}

func (p githubPR) line() string {
	if p.Error != "" {
		return p.URL + "  " + p.Error
	}
	state := p.State
	if p.IsDraft {
		state += " draft"
	}
	rollup := p.StatusCheckRollup
	if rollup == "" {
		rollup = "none"
	}
	parts := []string{p.URL, state, p.HeadRefName + " -> " + p.BaseRefName, p.HeadRefOid[:min(len(p.HeadRefOid), 8)],
		p.Mergeable, p.MergeStateStatus, "checks " + rollup}
	if len(p.FailingChecks) > 0 {
		parts = append(parts, "failing: "+strings.Join(p.FailingChecks, ", "))
	}
	if len(p.PendingChecks) > 0 {
		parts = append(parts, "pending: "+strings.Join(p.PendingChecks, ", "))
	}
	if p.PendingCheckCount > 0 {
		parts = append(parts, strconv.Itoa(p.PendingCheckCount)+" checks pending")
	}
	if p.CheckNamesCut {
		parts = append(parts, "check names cut at "+strconv.Itoa(githubContexts))
	}
	return strings.Join(parts, "  ")
}
