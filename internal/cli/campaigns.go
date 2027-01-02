package cli

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unicode"

	"github.com/jbuffin/admiral/internal/campaigns"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/github"
	"github.com/jbuffin/admiral/internal/home"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// followTimeout covers a first follow, which reads the whole issue tree from GitHub before answering.
const followTimeout = 60 * time.Second

// Campaigns follows an existing issue as a campaign, or prints the Make campaign link for a new parent.
func Campaigns(args []string, std IO) error {
	if len(args) == 0 {
		return usagef("%s", Usage("campaigns"))
	}
	switch args[0] {
	case "follow":
		return campaignsFollow(args[1:], std)
	case "link":
		return campaignsLink(args[1:], std)
	}
	return usagef("%s", Usage("campaigns"))
}

func campaignsFollow(args []string, std IO) error {
	fs := newFlags("campaigns follow")
	fleet := fs.String("fleet", "", "the fleet (default: the ship's)")
	port := fs.String("port", defaultPort(), "the server's port")
	rest, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(rest) != 1 {
		return usagef("%s", Usage("campaigns"))
	}
	if os.Getenv("ADMIRAL_SCOUT") != "" {
		return errors.New("a scout changes nothing, so it can't follow a campaign")
	}
	dir, shipFleetKey, err := campaignHome()
	if err != nil {
		return err
	}
	if *fleet == "" {
		*fleet = shipFleetKey
	}
	base, _, err := serverFor(*port, dir)
	if err != nil {
		return err
	}
	body := map[string]string{"reference": rest[0]}
	if *fleet != "" {
		body["fleet"] = *fleet
	}
	status, b, err := postFollow(base, body)
	if err != nil {
		return err
	}
	if status/100 != 2 {
		if msg := titleLine(errorText(b)); msg != "" {
			return errors.New(msg)
		}
		return fmt.Errorf("POST /api/campaigns: %d %s", status, http.StatusText(status))
	}
	var view struct {
		URL       string `json:"url"`
		Fleet     string `json:"fleet"`
		Title     string `json:"title"`
		Ended     bool   `json:"ended"`
		EndReason string `json:"end_reason"`
	}
	if err := json.Unmarshal(b, &view); err != nil {
		return fmt.Errorf("POST /api/campaigns: %v", err)
	}
	link, fleetKey, title := titleLine(view.URL), titleLine(view.Fleet), titleLine(view.Title)
	switch reason := titleLine(view.EndReason); {
	// A closed issue's end_reason is the word ended, which would only repeat the line.
	case view.Ended && (reason == "" || strings.EqualFold(reason, "ended")):
		fmt.Fprintf(std.Out, "%s has ended: %s\n", link, title)
	case view.Ended:
		fmt.Fprintf(std.Out, "%s has ended (%s): %s\n", link, reason, title)
	case status == http.StatusCreated:
		fmt.Fprintf(std.Out, "Followed %s in fleet %s: %s\n", link, fleetKey, title)
	default:
		fmt.Fprintf(std.Out, "Following %s in fleet %s: %s\n", link, fleetKey, title)
	}
	return nil
}

// postFollow keeps the status, which sendJSON drops, because 201 and 200 print different lines.
func postFollow(base string, body any) (int, []byte, error) {
	raw, err := json.Marshal(body)
	if err != nil {
		return 0, nil, err
	}
	resp, err := (&http.Client{Timeout: followTimeout}).Post(base+"/api/campaigns", "application/json", bytes.NewReader(raw))
	if err != nil {
		return 0, nil, err
	}
	defer resp.Body.Close()
	b, err := io.ReadAll(io.LimitReader(resp.Body, 64<<20))
	return resp.StatusCode, b, err
}

func campaignsLink(args []string, std IO) error {
	fs := newFlags("campaigns link")
	fleet := fs.String("fleet", "", "the fleet (default: the ship's)")
	rest, err := parseInterleaved(fs, args)
	if err != nil {
		return err
	}
	if len(rest) == 0 {
		return usagef("%s", Usage("campaigns"))
	}
	urls := make([]string, len(rest))
	for i, s := range rest {
		ref, err := campaigns.ParseIssueRef(s)
		if err != nil {
			return usagef("%s: %v", s, err)
		}
		host := strings.ToLower(ref.Host)
		if host == "" {
			host = github.DefaultHost
		}
		urls[i] = fmt.Sprintf("https://%s/%s/%s/issues/%d", host, ref.Owner, ref.Repo, ref.Number)
	}
	if *fleet == "" {
		if dir, ship := shipDir(); dir != "" {
			if f, ok := shipFleet(dir, ship); ok {
				*fleet = f.Key
			} else if err := codexRefusal(dir); err != nil {
				return err
			}
		}
	}
	if *fleet == "" {
		return usagef("no fleet: pass --fleet <key>")
	}
	q := url.Values{"fleet": {*fleet}, "newCampaign": {strings.Join(urls, ",")}}
	fmt.Fprintln(std.Out, "/app/orders?"+q.Encode())
	return nil
}

// shipDir is the ship's Admiral home, read the way advise reads it; "" outside a ship.
func shipDir() (dir, ship string) {
	ship, dir = os.Getenv("ADMIRAL_SHIP"), os.Getenv("ADMIRAL_HOME")
	if report := os.Getenv("ADMIRAL_REPORT"); report != "" {
		dir = filepath.Dir(filepath.Dir(report))
	}
	if ship == "" || dir == "." {
		return "", ""
	}
	return dir, ship
}

// codexRefusal is a seam so tests can stand in for Codex's sandbox account.
var codexRefusal = home.CodexRefusal

// campaignHome never falls back to admiralHome inside a ship, which would create ~/.admiral.
func campaignHome() (dir, fleet string, err error) {
	if os.Getenv("ADMIRAL_SHIP") == "" {
		dir, err = admiralHome()
		return dir, "", err
	}
	dir, ship := shipDir()
	if dir == "" {
		return "", "", errors.New("this ship's Admiral home is unknown: ADMIRAL_REPORT is not set")
	}
	// Before the pipe, which refuses that account and whose error shipFleet drops.
	if err := codexRefusal(dir); err != nil {
		return "", "", err
	}
	if f, ok := shipFleet(dir, ship); ok {
		fleet = f.Key
	}
	return dir, fleet, nil
}

// titleLine prints text from the server or GitHub as data: control characters become spaces.
func titleLine(s string) string {
	return strings.Join(strings.Fields(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) || unicode.Is(unicode.Cf, r) {
			return ' '
		}
		return r
	}, s)), " ")
}

const shipNote = `Admiral commands, from inside a ship:
- To track an existing issue as a campaign (for example a tracking issue you just filed), run: admiral campaigns follow <issue URL>
- To make a new parent issue from several issues, run: admiral campaigns link <issue URL>... and give the engineer the link it prints; only the engineer confirms a new parent in Admiral.
- Never call Admiral's campaign API by hand.
- For pull request state and checks, run: admiral github prs [--watch] <url>... (one read for them all), not gh pr view or gh pr checks in a loop.
- When gh says the API rate limit is exceeded, run: admiral github limit --wait
- When you need the engineer to answer, decide or do something before you can go on, ask with your question prompt (AskUserQuestion on Claude, the harness's question form elsewhere).
- If you end your turn waiting on them, set "result": "partial" in the version 2 JSON report at $ADMIRAL_REPORT, keeping its other fields such as prs and resume, and listing in "inbox" only the items you still wait on; if there is no report, create {"version": 2, "result": "partial", "prs": []}. A need written only in your last message shows as Standing by and asks for no attention.
- Once they have answered and you carry on working, remove "result" from the report, and don't set "done" yet.
- Set the result to "done" when you finish and are no longer waiting.`

// ShipNote is a Claude ship's or crew boat's SessionStart hook; it writes no state, so it never rebinds the ship's transcript.
func ShipNote(args []string, std IO) error {
	// SessionStart is the session's first sign of life; Admiral reads this stamp, never the screen, to tell started from not started.
	// A crew boat has no ADMIRAL_SHIP, so the stamp goes first and keys on the pane alone.
	run := startPaneRun()
	defer run.end(std.Err)
	if ops, pane, err := sessionhost.OpenFromEnv(run.open); err == nil {
		ctx, cancel := run.bound(0)
		defer cancel()
		run.note(ops.SetPaneBatches(ctx, []sessionhost.PaneBatch{{Pane: pane, Options: sessionhost.ActivityOptions(time.Now())}}))
	} else {
		warnLocator(std.Err, err)
	}
	if note := shipNoteText(); note != "" {
		writeSessionStartContext(std.Out, note)
	}
	return nil
}

// shipNoteText is shared with Hook, which gives Codex and Copilot ships the same ship note; "" for a scout or outside a ship.
func shipNoteText() string {
	if os.Getenv("ADMIRAL_SHIP") == "" || os.Getenv("ADMIRAL_SCOUT") != "" {
		return ""
	}
	note := shipNote
	if os.Getenv(launcher.EventShipEnv) == "" {
		note += "\n" + launcher.MessageLines
	}
	if c := shipContext(); c != "" {
		note += "\n\n" + c
	}
	return note
}

// writeSessionStartContext prints the shape Claude Code and Codex share; Codex fails the hook on any other key.
func writeSessionStartContext(w io.Writer, context string) {
	raw, err := json.Marshal(map[string]any{"hookSpecificOutput": map[string]string{"hookEventName": "SessionStart", "additionalContext": context}})
	if err != nil {
		return
	}
	_, _ = fmt.Fprintln(w, string(raw))
}

// shipContextCap bounds what a woken ship's context file adds to its session; Admiral's own document is far smaller.
const shipContextCap = 16 << 10

// shipContext is the context document Admiral wrote for this wake, or "" unless ADMIRAL_CONTEXT names a regular file
// that is this ship's own, beside its report: a path in the checkout, another ship's file, a link or an oversized file is never read, so a repo cannot pose as Admiral.
func shipContext() string {
	path := os.Getenv("ADMIRAL_CONTEXT")
	report := os.Getenv("ADMIRAL_REPORT")
	// The same name launcher.ContextFile gives this ship's file.
	if path == "" || report == "" || path != strings.TrimSuffix(report, ".json")+".context.md" {
		return ""
	}
	f, err := fsguard.OpenNoFollow(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return ""
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() || fi.Size() > shipContextCap {
		return ""
	}
	b, err := io.ReadAll(io.LimitReader(f, shipContextCap+1))
	if err != nil || len(b) > shipContextCap {
		return ""
	}
	return strings.TrimSpace(string(b))
}
