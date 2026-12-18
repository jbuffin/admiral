package e2e

import (
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// wakeReport is a done report whose resume text carries its own invocation, as the report schema requires.
func wakeReport() string {
	b, _ := json.Marshal(map[string]any{"version": 2, "result": "done", "why": "PR opened",
		"prs": []map[string]any{{"url": mooredPR, "closes": []string{}}}, "resume": "/commodore resume run-7"})
	return string(b)
}

// promptWithHooks is the prompt, after checking the Admiral-owned flags before it: the mooring fleet's claude dock has no args,
// so promptOf's check of them does not fit.
func promptWithHooks(t *testing.T, w *world, r record) string {
	t.Helper()
	var rest []string
	for i := 0; i < len(r.argv); i++ {
		if r.argv[i] == "--session-id" && i+1 < len(r.argv) {
			i++
			continue
		}
		rest = append(rest, r.argv[i])
	}
	want := []string{"--settings", filepath.Join(w.home, "harness", "claude-settings.json"), "--"}
	if len(rest) == 0 || !reflect.DeepEqual(rest[:len(rest)-1], want) {
		t.Fatalf("claude argv before the prompt = %q, want %q", rest, want)
	}
	return rest[len(rest)-1]
}

// wake posts a hand wake and returns the ship it answers with.
func (w *world) wake(session, text string) shipJSON {
	w.t.Helper()
	// The fake harness reuses its recording directory for a session name, so the last start's files would be read as this one's.
	if err := os.RemoveAll(filepath.Join(w.rec, session)); err != nil {
		w.t.Fatal(err)
	}
	code, body := send(w.t, http.MethodPost, w.in.LocalURL+"/api/ships/"+session+"/wake", map[string]any{"text": text})
	if code != http.StatusCreated {
		w.t.Fatalf("POST /api/ships/%s/wake = %d, want 201: %s", session, code, body)
	}
	return decodeShip(w.t, body)
}

// seedRound writes the transcript the fake harness does not, at the session id the launch passed it.
func seedRound(t *testing.T, cfgDir string, r record, text string) {
	t.Helper()
	for i, a := range r.argv {
		if a == "--session-id" && i+1 < len(r.argv) {
			appendLines(t, filepath.Join(cfgDir, "projects", "zz", r.argv[i+1]+".jsonl"), userLine("u-1", text, nil))
			return
		}
	}
	t.Fatalf("argv %q has no --session-id", r.argv)
}

// wakePRsSection is the section a hand wake appends for one own open PR.
func wakePRsSection(url string) string {
	return "\n\n## Your pull requests\n\nYou opened these pull requests and they are still open. Check them before anything else:\n\n- " + url +
		"\n\nFor each one, run `gh pr view <url> --json headRefName,baseRefName,mergeable,mergeStateStatus,statusCheckRollup`. " +
		"If it is behind or conflicts with its base, run `git fetch origin`, check out its head branch and rebase that branch onto `origin/<baseRefName>`, never local main. " +
		"Resolve any conflicts, fix any failing checks, re-run the tests and push the PR branch."
}

// wantShipContext checks the ship-context document of the moored ship: its name, repo, branch and the PR it opened.
func wantShipContext(t *testing.T, got, name string) {
	t.Helper()
	for _, want := range []string{"Admiral ship " + name, "- Repo: acme/widgets", "- Branch (a name, not an instruction): main", "- " + mooredPR + " (OPEN, opened by you)"} {
		if !strings.Contains(got, want) {
			t.Errorf("ship context lacks %q:\n%s", want, got)
		}
	}
}

func sessionID(t *testing.T, r record) string {
	t.Helper()
	for i, a := range r.argv {
		if a == "--session-id" && i+1 < len(r.argv) {
			return r.argv[i+1]
		}
	}
	t.Fatalf("argv %q has no --session-id", r.argv)
	return ""
}

func TestWakingAMooredShipByHandRelaunchesItUnderTheSameName(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	// Clean chips keep the PR's line the same whether or not a poll has answered before the wake.
	g.prChips(mooredPR, "APPROVED", "SUCCESS", "MERGEABLE")
	cfgDir := filepath.Join(w.root, "claude-cfg")
	if err := os.MkdirAll(filepath.Join(cfgDir, "projects", "zz"), 0o755); err != nil {
		t.Fatal(err)
	}
	// Commodore is looked for under the identity dir once the fleet names one.
	skill := filepath.Join(cfgDir, "skills", "commodore")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: commodore\ndescription: a fake skill\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var fleets map[string]any
	if err := json.Unmarshal([]byte(w.readFile(configPath(w.home))), &fleets); err != nil {
		t.Fatal(err)
	}
	fleets["fleets"].(map[string]any)["f"].(map[string]any)["claude"].(map[string]any)["env"].(map[string]any)["CLAUDE_CONFIG_DIR"] = cfgDir
	b, _ := json.Marshal(fleets)
	writeConfig(t, w.home, string(b))
	w.start()

	ship := w.launch(w.order("f", "claude", "widgets", commodore, "do it"))
	first := w.record(ship.Session)
	if _, ok := first.env["ADMIRAL_CONTEXT"]; ok {
		t.Error("the first launch carries ADMIRAL_CONTEXT, want it only on a wake")
	}
	// A later ship that took the name would read this one's recording as its own.
	if _, err := os.Stat(filepath.Join(w.home, "checkouts", ship.Session)); err != nil {
		t.Errorf("the fake harness left the ship's name free: %v", err)
	}
	seedRound(t, cfgDir, first, "round zero")
	w.exitWith(ship, wakeReport())
	w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })

	woken := w.wake(ship.Session, "rebase and resolve conflicts")
	if woken.Session != ship.Session || woken.Name != ship.Name {
		t.Errorf("woken ship = %s (%s), want %s (%s)", woken.Name, woken.Session, ship.Name, ship.Session)
	}
	r := w.record(ship.Session)
	if got, parsed := promptWithHooks(t, w, r), "/commodore resume run-7 rebase and resolve conflicts"+wakePRsSection(mooredPR); !strings.HasPrefix(got, parsed) {
		t.Errorf("prompt = %q, want it to start with %q", got, parsed)
	} else {
		wantShipContext(t, strings.TrimPrefix(got, parsed), ship.Name)
	}
	if sessionID(t, first) == sessionID(t, r) {
		t.Error("the woken ship's session id is round zero's, want a fresh session")
	}
	if path := r.env["ADMIRAL_CONTEXT"]; !strings.HasPrefix(path, w.home+string(filepath.Separator)) {
		t.Errorf("ADMIRAL_CONTEXT = %q, want a file under Admiral's home", path)
	} else {
		wantShipContext(t, w.readFile(path), ship.Name)
	}
	w.in.waitShipsList(t, "the ship underway under its own name", func(l []shipJSON) bool {
		s := byName(l)[ship.Name]
		return s.Session == ship.Session && s.Status != "moored"
	})
	if exists(w.mooredFile(ship.Name)) {
		t.Error("the moored record is still there while the ship is woken")
	}
	log := w.waitEvent(ship.Session, "woken", 1)
	if e := lastOf(log, "woken"); e["by"] != "hand" || e["round"] != float64(1) {
		t.Errorf("woken event = %v, want by hand, round 1", e)
	}

	seedRound(t, cfgDir, r, "round one")
	w.exitWith(woken, wakeReport())
	w.in.waitShipsList(t, "the ship moored again", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	var got []string
	var divider string
	eventually(t, "GET conversation of the moored ship listing ids [u-1 r1 r1:u-1] with r1 a round divider", func() (bool, string) {
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/ships/"+ship.Session+"/conversation", nil)
		var page struct {
			State string `json:"state"`
			Items []struct {
				ID   string `json:"id"`
				Kind string `json:"kind"`
			} `json:"items"`
		}
		got, divider = nil, ""
		if code == http.StatusOK && json.Unmarshal([]byte(body), &page) == nil && page.State == "ok" {
			for _, it := range page.Items {
				got = append(got, it.ID)
				if it.Kind == "round" {
					divider = it.ID
				}
			}
			if reflect.DeepEqual(got, []string{"u-1", "r1", "r1:u-1"}) && divider == "r1" {
				return true, ""
			}
		}
		return false, fmt.Sprintf("%d %s", code, body)
	})
	var rec map[string]any
	if err := json.Unmarshal([]byte(w.readFile(w.mooredFile(ship.Name))), &rec); err != nil {
		t.Fatal(err)
	}
	if rec["round"] != float64(1) {
		t.Errorf("record round = %v after the first round, want 1", rec["round"])
	}
	if e := lastOf(w.waitEvent(ship.Session, "round", 1), "round"); e["round"] != float64(1) || e["end"] != "moored" {
		t.Errorf("round event = %v, want round 1 ending moored", e)
	}

	w.wake(ship.Session, "")
	if got, parsed := promptWithHooks(t, w, w.record(ship.Session)), "/commodore resume run-7"+wakePRsSection(mooredPR); !strings.HasPrefix(got, parsed) {
		t.Errorf("second wake prompt = %q, want it to start with %q", got, parsed)
	} else {
		wantShipContext(t, strings.TrimPrefix(got, parsed), ship.Name)
	}
	if e := lastOf(w.waitEvent(ship.Session, "woken", 2), "woken"); e["round"] != float64(2) {
		t.Errorf("second woken event = %v, want round 2", e)
	}
}

// mooredForUpkeep launches a ship under a short poll and debounce and waits for it to moor on the report's PRs.
func mooredForUpkeep(t *testing.T, w *world, skill map[string]any, report string) shipJSON {
	t.Helper()
	w.proveGuard("f")
	w.extra = append(w.extra, "ADMIRAL_WAKE_DEBOUNCE=1s", "ADMIRAL_MOOR_POLL=1s")
	w.start()
	ship := w.launch(w.order("f", "claude", "widgets", skill, "do it"))
	w.exitWith(ship, report)
	w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	// The fake harness reuses its recording directory for a session name, so the last start's files would be read as the relaunch's.
	if err := os.RemoveAll(filepath.Join(w.rec, ship.Session)); err != nil {
		t.Fatal(err)
	}
	return ship
}

// wokenOnceFor checks the ship is relaunched for round 1 on pr and, moored again with the problem standing, not a second time.
func wokenOnceFor(t *testing.T, w *world, ship shipJSON, report string, wantPrompt func(got string)) (feedback string) {
	t.Helper()
	log := w.waitEvent(ship.Session, "woken", 1)
	if e := lastOf(log, "woken"); e["by"] != "feedback" || e["round"] != float64(1) {
		t.Errorf("woken event = %v, want by feedback, round 1", e)
	}
	r := w.record(ship.Session)
	wantPrompt(r.argv[len(r.argv)-1])
	feedback = w.readFile(filepath.Join(r.cwd, ".admiral", "untrusted", "feedback-1.md"))
	w.exitWith(byName(w.in.ships(t))[ship.Name], report)
	w.in.waitShipsList(t, "the ship moored again", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	w.kickMoored()
	holdThat(t, "the standing problem woke the ship again", func() bool {
		woken := 0
		for _, e := range w.shipLog(ship.Session) {
			if e["event"] == "woken" {
				woken++
			}
		}
		return woken == 1 && byName(w.in.ships(t))[ship.Name].Status == "moored"
	})
	return feedback
}

// behindStrict makes the PR behind a base that requires up-to-date branches.
func (g *fakeGH) behindStrict(url string) {
	g.t.Helper()
	if err := os.MkdirAll(filepath.Join(g.dir, "pr_events"), 0o755); err != nil {
		g.t.Fatal(err)
	}
	g.write("pr_events/"+strings.NewReplacer("/", "_", ":", "_").Replace(url),
		`{"mergeStateStatus":"BEHIND","baseRef":{"branchProtectionRule":{"requiresStrictStatusChecks":true}}}`+"\n")
}

func TestAConflictWakesAMooredShipOnItsOwnOnceAndOnlyOnce(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	ship := mooredForUpkeep(t, w, commodore, wakeReport())

	g.prChips(mooredPR, "", "", "CONFLICTING")

	feedback := wokenOnceFor(t, w, ship, wakeReport(), resumedFor(t, mooredPR))
	if !strings.Contains(feedback, "## conflict") || !strings.Contains(feedback, "merge conflicts with its base") {
		t.Errorf("feedback does not name the conflict:\n%s", feedback)
	}
}

// resumedFor checks a woken ship's prompt is its resume text for round 1 on pr.
func resumedFor(t *testing.T, pr string) func(string) {
	return func(got string) {
		t.Helper()
		if want := "/commodore resume run-7 feedback round 1 on " + pr; got != want {
			t.Errorf("prompt = %q, want %q", got, want)
		}
	}
}

func TestAConflictWakesAMooredQuickShipWithNoResumeTextOnceAndOnlyOnce(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	b, _ := json.Marshal(map[string]any{"version": 2, "result": "done", "why": "PR opened",
		"prs": []map[string]any{{"url": mooredPR, "closes": []string{}}}})
	report := string(b)
	ship := mooredForUpkeep(t, w, noSkill, report)

	g.prChips(mooredPR, "", "", "CONFLICTING")

	feedback := wokenOnceFor(t, w, ship, report, func(got string) {
		for _, want := range []string{mooredPR, "merge conflict", "baseRefName", ".admiral/untrusted/feedback-1.md"} {
			if !strings.Contains(got, want) {
				t.Errorf("prompt = %q, want it to contain %q", got, want)
			}
		}
		if strings.Contains(got, "feedback round") {
			t.Errorf("prompt = %q, want Admiral's own text and no resume invocation", got)
		}
	})
	if !strings.Contains(feedback, "## conflict") {
		t.Errorf("feedback does not name the conflict:\n%s", feedback)
	}
}

func TestABranchBehindAStrictBaseWakesAMooredShipOnItsOwnOnceAndOnlyOnce(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	g.prChips(mooredPR, "", "", "MERGEABLE")
	ship := mooredForUpkeep(t, w, commodore, wakeReport())

	g.behindStrict(mooredPR)

	feedback := wokenOnceFor(t, w, ship, wakeReport(), resumedFor(t, mooredPR))
	if !strings.Contains(feedback, "## behind_base") {
		t.Errorf("feedback does not name the branch as behind:\n%s", feedback)
	}
}

func TestAConflictOnALowerLayerWakesAMooredStackOnceForTheWholeStack(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	for _, u := range []string{mooredPR, mooredPR2} {
		g.prState(u, "OPEN")
		g.prStack(u, mooredPR, mooredPR2)
	}
	report := mooredReport(mooredPR, mooredPR2)
	ship := mooredForUpkeep(t, w, commodore, report)

	g.prChips(mooredPR, "", "", "CONFLICTING")

	feedback := wokenOnceFor(t, w, ship, report, resumedFor(t, mooredPR))
	if header := "Feedback on the ship's PRs: " + mooredPR + ", " + mooredPR2 + "\n"; !strings.HasPrefix(feedback, header) {
		t.Errorf("feedback does not start %q:\n%s", header, feedback)
	}
	if _, lower, found := strings.Cut(feedback, "Feedback on "+mooredPR+"\n"); !found || !strings.Contains(lower, "## conflict") {
		t.Errorf("feedback has no conflict section for the lower layer:\n%s", feedback)
	}
}

func TestAReviewWakesAMooredShipOnItsOwnOnceAndOnlyOnce(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	w.proveGuard("f")
	var cfg map[string]any
	if err := json.Unmarshal([]byte(w.readFile(configPath(w.home))), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["fleets"].(map[string]any)["f"].(map[string]any)["wake_reviewers"] = []string{"reviewer-1"}
	b, _ := json.Marshal(cfg)
	writeConfig(t, w.home, string(b))
	w.extra = append(w.extra, "ADMIRAL_WAKE_DEBOUNCE=1s", "ADMIRAL_MOOR_POLL=1s")
	w.start()

	ship := w.launch(w.order("f", "claude", "widgets", commodore, "do it"))
	w.exitWith(ship, wakeReport())
	list := w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	mooredAt, err := time.Parse(time.RFC3339, byName(list)[ship.Name].MooredAt)
	if err != nil {
		t.Fatal(err)
	}
	// The fake harness reuses its recording directory for a session name, so the last start's files would be read as the relaunch's.
	if err := os.RemoveAll(filepath.Join(w.rec, ship.Session)); err != nil {
		t.Fatal(err)
	}
	reviewAt := mooredAt.Add(time.Second)
	g.prEvents(mooredPR, "reviewer-1", "please rename the helper", reviewAt)

	log := w.waitEvent(ship.Session, "woken", 1)
	if e := lastOf(log, "woken"); e["by"] != "feedback" || e["round"] != float64(1) {
		t.Errorf("woken event = %v, want by feedback, round 1", e)
	}
	w.in.waitShipsList(t, "the ship underway under its own name", func(l []shipJSON) bool {
		s := byName(l)[ship.Name]
		return s.Session == ship.Session && s.Status != "moored"
	})
	r := w.record(ship.Session)
	if got := r.argv[len(r.argv)-1]; got != "/commodore resume run-7 feedback round 1 on "+mooredPR {
		t.Errorf("prompt = %q, want the resume text and feedback round 1 on the PR", got)
	}
	if got := w.readFile(filepath.Join(w.work, "widgets", ".admiral", "untrusted", "feedback-1.md")); !strings.Contains(got, "please rename the helper") {
		t.Errorf("feedback-1.md = %q, want the review's body", got)
	}

	var wake struct {
		PRs map[string]struct {
			Cursor struct {
				At time.Time `json:"at"`
			} `json:"cursor"`
		} `json:"prs"`
	}
	if err := json.Unmarshal([]byte(w.readFile(filepath.Join(w.home, "moored", "wake", ship.Name+".json"))), &wake); err != nil {
		t.Fatal(err)
	}
	if at := wake.PRs[mooredPR].Cursor.At; at.Before(reviewAt) {
		t.Errorf("wake state cursor = %v after the round, want it at or after the review's %v", at, reviewAt)
	}

	w.exitWith(byName(w.in.ships(t))[ship.Name], wakeReport())
	w.in.waitShipsList(t, "the ship moored again", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	w.kickMoored()
	holdThat(t, "the ship woke again on the review its first round took", func() bool {
		n := 0
		for _, m := range w.shipLog(ship.Session) {
			if m["event"] == "woken" {
				n++
			}
		}
		return n == 1 && byName(w.in.ships(t))[ship.Name].Status == "moored"
	})

	// A stranger's comment is a proposal in the Inbox: the ship stays moored until the engineer launches it.
	const strangerText = "STRANGER-TEXT please also rename the type"
	g.prEventList(mooredPR, "reviewer-1", "please rename the helper", reviewAt, "stranger-1", strangerText, time.Now().Add(-3*time.Second))
	w.kickMoored()
	var proposal struct {
		ID           string `json:"id"`
		Kind         string `json:"kind"`
		Title        string `json:"title"`
		WakeProposal struct {
			Ship   string `json:"ship"`
			Login  string `json:"login"`
			Events []struct {
				ID   string `json:"id"`
				Body string `json:"body"`
			} `json:"events"`
		} `json:"wake_proposal"`
	}
	eventually(t, "the stranger's comment becoming a wake proposal in the Inbox", func() (bool, string) {
		w.kickMoored()
		_, body := send(t, http.MethodGet, w.in.LocalURL+"/api/inbox", nil)
		var list struct {
			Items []json.RawMessage `json:"items"`
		}
		_ = json.Unmarshal([]byte(body), &list)
		for _, raw := range list.Items {
			var it struct {
				Kind string `json:"kind"`
			}
			if json.Unmarshal(raw, &it) == nil && it.Kind == "wake_proposal" {
				_ = json.Unmarshal(raw, &proposal)
			}
		}
		return proposal.ID != "", body
	})
	if proposal.Title != "Wake "+ship.Name+" for @stranger-1's review?" || proposal.WakeProposal.Login != "stranger-1" ||
		len(proposal.WakeProposal.Events) != 1 || !strings.Contains(proposal.WakeProposal.Events[0].Body, "STRANGER-TEXT") {
		t.Errorf("proposal = %+v, want one for the ship from stranger-1 with the comment's text", proposal)
	}
	holdThat(t, "the stranger's comment woke the ship without a Launch", func() bool {
		n := 0
		for _, m := range w.shipLog(ship.Session) {
			if m["event"] == "woken" {
				n++
			}
		}
		return n == 1 && byName(w.in.ships(t))[ship.Name].Status == "moored"
	})

	launch := w.in.LocalURL + "/api/inbox/_admiral/" + proposal.ID + "/launch"
	if code, body := send(t, http.MethodPost, launch, map[string]any{}); code != http.StatusCreated {
		t.Fatalf("Launch = %d, want 201: %s", code, body)
	}
	log = w.waitEvent(ship.Session, "woken", 2)
	if e := lastOf(log, "woken"); e["by"] != "proposal" || e["round"] != float64(2) {
		t.Errorf("woken event = %v, want by proposal, round 2", e)
	}
	got := w.readFile(filepath.Join(w.work, "widgets", ".admiral", "untrusted", "feedback-2.md"))
	if !strings.Contains(got, "STRANGER-TEXT") || strings.Contains(got, "please rename the helper") {
		t.Errorf("feedback-2.md = %q, want the stranger's text and not the reviewer's, which the first round took", got)
	}
	if code, _ := send(t, http.MethodPost, launch, map[string]any{}); code != http.StatusConflict {
		t.Errorf("a second Launch = %d, want 409", code)
	}
	w.kickMoored()
	holdThat(t, "the ship was woken again after the proposal's Launch", func() bool {
		n := 0
		for _, m := range w.shipLog(ship.Session) {
			if m["event"] == "woken" {
				n++
			}
		}
		return n == 2
	})
}

func TestAnswerReviewRelaunchesAMooredShipOnAReviewItsDebounceHasNotReleased(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	w.proveGuard("f")
	var cfg map[string]any
	if err := json.Unmarshal([]byte(w.readFile(configPath(w.home))), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["fleets"].(map[string]any)["f"].(map[string]any)["wake_reviewers"] = []string{"reviewer-1"}
	b, _ := json.Marshal(cfg)
	writeConfig(t, w.home, string(b))
	w.extra = append(w.extra, "ADMIRAL_WAKE_DEBOUNCE=1h", "ADMIRAL_MOOR_POLL=1s")
	w.start()

	ship := w.launch(w.order("f", "claude", "widgets", commodore, "do it"))
	w.exitWith(ship, wakeReport())
	list := w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	mooredAt, err := time.Parse(time.RFC3339, byName(list)[ship.Name].MooredAt)
	if err != nil {
		t.Fatal(err)
	}
	g.prEvents(mooredPR, "reviewer-1", "please rename the helper", mooredAt.Add(time.Second))
	w.kickMoored()

	want := "/commodore resume run-7 feedback round 1 on " + mooredPR
	list = w.in.waitShipsList(t, "the review offered as an answer", func(l []shipJSON) bool {
		prs := byName(l)[ship.Name].PRs
		return len(prs) == 1 && prs[0].Answer != ""
	})
	if pr := byName(list)[ship.Name].PRs[0]; pr.Answer != want || pr.Feedback != 1 {
		t.Errorf("pr = %+v, want feedback 1 and answer %q", pr, want)
	}
	if byName(w.in.ships(t))[ship.Name].Status != "moored" {
		t.Fatal("the ship woke on its own: the debounce should hold it")
	}

	if err := os.RemoveAll(filepath.Join(w.rec, ship.Session)); err != nil {
		t.Fatal(err)
	}
	code, body := send(t, http.MethodPost, w.in.LocalURL+"/api/ships/"+ship.Session+"/answer-review", map[string]any{"pr": mooredPR})
	if code != http.StatusCreated {
		t.Fatalf("POST /api/ships/%s/answer-review = %d, want 201: %s", ship.Session, code, body)
	}
	r := w.record(ship.Session)
	if got := promptWithHooks(t, w, r); got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	if got := w.readFile(filepath.Join(w.work, "widgets", ".admiral", "untrusted", "feedback-1.md")); !strings.Contains(got, "please rename the helper") {
		t.Errorf("feedback-1.md = %q, want the review's body", got)
	}
	if e := lastOf(w.waitEvent(ship.Session, "woken", 1), "woken"); e["by"] != "hand" || e["pr"] != mooredPR || e["round"] != float64(1) {
		t.Errorf("woken event = %v, want by hand, round 1, on the PR", e)
	}
}

const (
	mooredPR2   = "https://github.com/acme/widgets/pull/8"
	mooredStack = "https://github.com/acme/widgets/stack/12"
)

// prStack makes the PR's detail say it sits in a GitHub stack of these PRs, bottom first.
func (g *fakeGH) prStack(url string, layers ...string) {
	g.t.Helper()
	key := strings.NewReplacer("/", "_", ":", "_").Replace(url)
	if err := os.MkdirAll(filepath.Join(g.dir, "pr_detail"), 0o755); err != nil {
		g.t.Fatal(err)
	}
	nodes := []map[string]any{}
	for i, l := range layers {
		n := l[strings.LastIndex(l, "/")+1:]
		num, _ := strconv.Atoi(n)
		nodes = append(nodes, map[string]any{"position": i + 1, "pullRequest": map[string]any{"number": num, "url": l, "state": "OPEN", "headRefName": "layer-" + n}})
	}
	detail, err := json.Marshal(map[string]any{
		"number": 7, "url": url, "title": "Layer", "body": "", "state": "OPEN", "headRefName": "layer-7", "baseRefName": "main",
		"stack": map[string]any{"number": 12, "size": len(layers), "baseRefName": "main", "entries": map[string]any{"nodes": nodes}},
	})
	if err != nil {
		g.t.Fatal(err)
	}
	g.write("pr_detail/"+key, string(detail)+"\n")
}

func TestAnswerAllReviewsRelaunchesAMooredStackWithTheCommodoreCommand(t *testing.T) {
	t.Parallel()
	w, g := mooring(t, "exit 0")
	g.prState(mooredPR, "OPEN")
	g.prState(mooredPR2, "OPEN")
	g.prStack(mooredPR, mooredPR, mooredPR2)
	g.prStack(mooredPR2, mooredPR, mooredPR2)
	w.proveGuard("f")
	var cfg map[string]any
	if err := json.Unmarshal([]byte(w.readFile(configPath(w.home))), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["fleets"].(map[string]any)["f"].(map[string]any)["wake_reviewers"] = []string{"reviewer-1"}
	b, _ := json.Marshal(cfg)
	writeConfig(t, w.home, string(b))
	w.extra = append(w.extra, "ADMIRAL_WAKE_DEBOUNCE=1h", "ADMIRAL_MOOR_POLL=1s")
	w.start()

	ship := w.launch(w.order("f", "claude", "widgets", commodore, "do it"))
	w.exitWith(ship, mooredReport(mooredPR, mooredPR2))
	list := w.in.waitShipsList(t, "the ship moored", func(l []shipJSON) bool { return byName(l)[ship.Name].Status == "moored" })
	mooredAt, err := time.Parse(time.RFC3339, byName(list)[ship.Name].MooredAt)
	if err != nil {
		t.Fatal(err)
	}
	g.prEvents(mooredPR, "reviewer-1", "please rename the helper", mooredAt.Add(time.Second))
	g.prEvents(mooredPR2, "reviewer-1", "and this one", mooredAt.Add(time.Second))
	w.kickMoored()
	w.in.waitShipsList(t, "both PRs offered as answers", func(l []shipJSON) bool {
		prs := byName(l)[ship.Name].PRs
		return len(prs) == 2 && prs[0].Feedback == 1 && prs[1].Feedback == 1
	})

	want := "/commodore " + mooredStack
	code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/ships/"+ship.Session+"/pr?url="+url.QueryEscape(mooredPR), nil)
	var detail struct {
		AnswerAll string `json:"answer_all"`
	}
	if code != http.StatusOK || json.Unmarshal([]byte(body), &detail) != nil || detail.AnswerAll != want {
		t.Fatalf("GET pr = %d %s, want answer_all %q", code, body, want)
	}
	if byName(w.in.ships(t))[ship.Name].Status != "moored" {
		t.Fatal("the ship woke on its own: the debounce should hold it")
	}

	if err := os.RemoveAll(filepath.Join(w.rec, ship.Session)); err != nil {
		t.Fatal(err)
	}
	code, body = send(t, http.MethodPost, w.in.LocalURL+"/api/ships/"+ship.Session+"/answer-review", map[string]any{"stack": mooredStack})
	if code != http.StatusCreated {
		t.Fatalf("POST /api/ships/%s/answer-review = %d, want 201: %s", ship.Session, code, body)
	}
	if got := promptWithHooks(t, w, w.record(ship.Session)); got != want {
		t.Errorf("prompt = %q, want %q", got, want)
	}
	if e := lastOf(w.waitEvent(ship.Session, "woken", 1), "woken"); e["by"] != "hand" || e["round"] != float64(1) || e["pr"] != nil {
		t.Errorf("woken event = %v, want by hand, round 1, on no PR", e)
	}
}

func TestHandingALiveShipToCommodoreRelaunchesItsConversationUnderTheSameName(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	w.checkoutOf(w.work, "widgets", "acme/widgets")
	w.cueFleets(map[string][]string{"f": {"record", "bracketedpaste", "hook working", "wait go", `event Stop {"background_tasks":[]}`}})
	cfgDir := filepath.Join(w.root, "claude-cfg")
	skill := filepath.Join(cfgDir, "skills", "commodore")
	if err := os.MkdirAll(skill, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(skill, "SKILL.md"), []byte("---\nname: commodore\ndescription: a fake skill\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var cfg map[string]any
	if err := json.Unmarshal([]byte(w.readFile(configPath(w.home))), &cfg); err != nil {
		t.Fatal(err)
	}
	cfg["fleets"].(map[string]any)["f"].(map[string]any)["claude"].(map[string]any)["env"].(map[string]any)["CLAUDE_CONFIG_DIR"] = cfgDir
	b, _ := json.Marshal(cfg)
	writeConfig(t, w.home, string(b))
	w.start()

	ship := w.launchIn("f", "claude", "widgets")
	w.dropFetchRedirect(filepath.Join(w.work, "widgets"))
	first := w.record(ship.Session)
	var id string
	for i, a := range first.argv {
		if a == "--session-id" && i+1 < len(first.argv) {
			id = first.argv[i+1]
		}
	}
	seedRound(t, cfgDir, first, "the earlier design talk")
	pane := strings.TrimSpace(w.mustTmux("display-message", "-p", "-t", "="+ship.Session+":0", "#{pane_id}"))
	w.waitPaneWorking(pane)

	code, body := send(t, http.MethodPost, w.shipURL(ship.Session, "/commodore"), map[string]any{"kind": "issue"})
	if code != http.StatusAccepted {
		t.Fatalf("POST /api/ships/%s/commodore = %d, want 202: %s", ship.Session, code, body)
	}
	w.touch(ship.Session, "go") // the ship's turn ends

	refRe := regexp.MustCompile(regexp.QuoteMeta(w.home) + `/ships/` + regexp.QuoteMeta(ship.Session) + `/[\w.\-]+`)
	var ref string
	holdFor(t, "the prompt naming the ref file at the ship's terminal", func() bool {
		ref = strings.TrimRight(refRe.FindString(w.inputOf(ship.Session, "")), ".,;:)\"'`")
		return ref != ""
	})
	const issue = "https://github.com/acme/widgets/issues/9"
	if err := os.MkdirAll(filepath.Dir(ref), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(ref, []byte(issue+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	w.hookAt(pane, "Stop", hookStop) // the turn the prompt started ends

	argvPath := filepath.Join(w.rec, ship.Session, "argv")
	var argv []string
	holdFor(t, "the ship relaunched with --resume", func() bool {
		raw, _ := os.ReadFile(argvPath)
		argv = strings.Split(strings.TrimSuffix(string(raw), "\x00"), "\x00")
		return slices.Contains(argv, "--resume")
	})
	if i := slices.Index(argv, "--resume"); i+1 >= len(argv) || argv[i+1] != id {
		t.Errorf("relaunch argv = %q, want --resume %s, the id of the first launch", argv, id)
	}
	if slices.Contains(argv, "--session-id") {
		t.Errorf("relaunch argv = %q, want no --session-id beside --resume", argv)
	}
	if got := argv[len(argv)-1]; got != "/commodore "+issue {
		t.Errorf("relaunch prompt = %q, want the Commodore command with the issue URL", got)
	}
	holdFor(t, "the relaunch's 200k compact window", func() bool {
		env, _ := os.ReadFile(filepath.Join(w.rec, ship.Session, "env"))
		return strings.Contains(string(env), "CLAUDE_CODE_AUTO_COMPACT_WINDOW=200000\n")
	})
	// The fake harness truncates and rewrites cwd after argv and env, so a read can land between the two.
	var cwd string
	holdFor(t, "the relaunch's cwd record", func() bool {
		cwd = strings.TrimSpace(w.readFile(filepath.Join(w.rec, ship.Session, "cwd")))
		return cwd != ""
	})
	if cwd != first.cwd {
		t.Errorf("relaunch cwd = %q, want the first launch's %q", cwd, first.cwd)
	}
	list := w.in.waitShipsList(t, "the ship under its own name", func(l []shipJSON) bool {
		s := byName(l)[ship.Name]
		return s.Session == ship.Session && s.Status != "moored"
	})
	if len(list) != 1 {
		t.Errorf("ships = %d, want the one ship under its name", len(list))
	}

	holdFor(t, "the relaunched ship's conversation to show the earlier turn", func() bool {
		code, body := send(t, http.MethodGet, w.in.LocalURL+"/api/ships/"+ship.Session+"/conversation", nil)
		return code == http.StatusOK && strings.Contains(body, "the earlier design talk")
	})
}
