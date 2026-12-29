package inbox_test

// The open crew notes item carries a merge plan for each scope, and the server keeps the plans current.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost/tmuxtest"
	"github.com/jbuffin/admiral/internal/testexe"
)

type planChange struct {
	ID        string   `json:"id"`
	Action    string   `json:"action"`
	Note      string   `json:"note"`
	Proposals []string `json:"proposals"`
	Saved     []string `json:"saved"`
	CoveredBy string   `json:"covered_by"`
}

type planScope struct {
	ID      string       `json:"id"`
	Member  string       `json:"member"`
	Role    string       `json:"role"`
	Scope   string       `json:"scope"`
	Repo    string       `json:"repo"`
	State   string       `json:"state"`
	Error   string       `json:"error"`
	Basis   string       `json:"basis"`
	Plan    string       `json:"plan"`
	Base    string       `json:"base"`
	Before  int          `json:"before"`
	After   int          `json:"after"`
	Limit   int          `json:"limit"`
	Tidy    bool         `json:"tidy"`
	Changes []planChange `json:"changes"`
}

type planNote struct {
	ID     string `json:"id"`
	Member string `json:"member"`
	Note   string `json:"note"`
	Check  string `json:"check"`
	Status string `json:"status"`
}

type planItem struct {
	ID        string `json:"id"`
	Kind      string `json:"kind"`
	CrewNotes struct {
		Fleet   string      `json:"fleet"`
		Ship    string      `json:"ship"`
		RunDate string      `json:"run_date"`
		Notes   []planNote  `json:"notes"`
		Scopes  []planScope `json:"scopes"`
	} `json:"crew_notes"`
}

func (it planItem) texts() []string {
	out := []string{}
	for _, n := range it.CrewNotes.Notes {
		out = append(out, n.Note)
	}
	slices.Sort(out)
	return out
}

func (it planItem) noteID(t *testing.T, text string) string {
	t.Helper()
	for _, n := range it.CrewNotes.Notes {
		if n.Note == text {
			return n.ID
		}
	}
	t.Fatalf("no note %q among %q", text, it.texts())
	return ""
}

type fakeClock struct {
	mu    sync.Mutex
	at    time.Time
	waits chan armed
}

func newFakeClock() *fakeClock {
	return &fakeClock{at: time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC), waits: make(chan armed, 64)}
}

func (c *fakeClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.at
}

func (c *fakeClock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.at = c.at.Add(d)
}

type armed struct {
	d    time.Duration
	fire chan time.Time
}

// after hands the test each timer the service arms, to fire by hand.
func (c *fakeClock) after(d time.Duration) <-chan time.Time {
	ch := make(chan time.Time, 1)
	c.waits <- armed{d, ch}
	return ch
}

type planCall struct {
	member, where, prompt string
	call                  judge.Call
}

var (
	planHeader = regexp.MustCompile(`Member "([^"]*)", scope "([^"]*)"`)
	planLine   = regexp.MustCompile(`(?m)^- ([ps][0-9]+): (.*)$`)
)

// planJudge stands in for the fleet's model: it adds each proposal as written unless reply says otherwise.
type planJudge struct {
	mu     sync.Mutex
	calls  []planCall
	reply  func(planCall) (judge.Reply, error)
	during func(planCall)
}

func addAll(c planCall) (judge.Reply, error) {
	keep := []any{}
	for _, m := range planLine.FindAllStringSubmatch(c.prompt, -1) {
		if strings.HasPrefix(m[1], "p") {
			keep = append(keep, map[string]any{"from": []any{m[1]}, "note": "", "replaces": false, "reason": "new"})
		}
	}
	return judge.Reply{Fields: map[string]any{"keep": keep, "leave_out": []any{}}}, nil
}

// combineSaved is addAll, and combines the saved notes into one.
func combineSaved(c planCall) (judge.Reply, error) {
	reply, err := addAll(c)
	var from []any
	for _, m := range planLine.FindAllStringSubmatch(c.prompt, -1) {
		if strings.HasPrefix(m[1], "s") {
			from = append(from, m[1])
		}
	}
	if len(from) > 1 {
		reply.Fields["keep"] = append(reply.Fields["keep"].([]any), map[string]any{"from": from, "note": "both facts", "replaces": false, "reason": "same"})
	}
	return reply, err
}

func (j *planJudge) judge(_ context.Context, _ judge.Choice, c judge.Call) (judge.Reply, error) {
	pc := planCall{call: c, prompt: c.Prompt}
	if m := planHeader.FindStringSubmatch(c.Prompt); m != nil {
		pc.member, pc.where = m[1], m[2]
	}
	j.mu.Lock()
	j.calls = append(j.calls, pc)
	reply, during := j.reply, j.during
	j.during = nil
	j.mu.Unlock()
	if during != nil {
		during(pc)
	}
	return reply(pc)
}

// made is the scopes the model was called for since the last call of made, as "member/where".
func (j *planJudge) made() []string {
	j.mu.Lock()
	defer j.mu.Unlock()
	out := []string{}
	for _, c := range j.calls {
		out = append(out, c.member+"/"+c.where)
	}
	j.calls = nil
	slices.Sort(out)
	return out
}

type planRig struct {
	*crewRig
	clock  *fakeClock
	judge  *planJudge
	report int
}

func newPlanRig(t *testing.T) *planRig {
	t.Helper()
	r := &planRig{crewRig: newCrewRig(t), clock: newFakeClock(), judge: &planJudge{reply: addAll}}
	r.wire(r.s)
	return r
}

func (r *planRig) wire(s *inbox.Service) {
	s.Now = r.clock.now
	s.Choose = func(string) (judge.Choice, error) { return judge.Choice{Name: "claude"}, nil }
	s.Judge = r.judge.judge
}

// run is the next ship of the fleet, ending now by the fake clock.
func (r *planRig) run() inbox.CrewRun {
	r.report++
	run := crewRun(r.home)
	names := []string{"Saltpaw", "Brine", "Kelp", "Reef", "Gale", "Squall", "Tern", "Skua"}
	run.Ship = names[(r.report-1)%len(names)]
	run.Session = strings.ToLower(run.Ship) + strings.Repeat("-2", (r.report-1)/len(names))
	run.Now = r.clock.now
	return run
}

func (r *planRig) propose(notes ...any) {
	r.t.Helper()
	endRun(r.t, r.run(), notes...)
}

func (r *planRig) check() { r.s.CheckCrewQueue(context.Background()) }

// quiet lets every waiting scope fall due and plans it.
func (r *planRig) quiet() {
	r.t.Helper()
	r.clock.advance(61 * time.Second)
	r.check()
}

func getInbox(t *testing.T, url string) []planItem {
	t.Helper()
	res, err := http.Get(url + "/api/inbox")
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	b, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/inbox = %d %v %s", res.StatusCode, err, b)
	}
	var list struct{ Items []json.RawMessage }
	if err := json.Unmarshal(b, &list); err != nil {
		t.Fatalf("GET /api/inbox: %v in %s", err, b)
	}
	var out []planItem
	for _, m := range list.Items {
		var head struct{ Kind string }
		if err := json.Unmarshal(m, &head); err != nil {
			t.Fatal(err)
		}
		if head.Kind != "crew_notes" {
			continue
		}
		var it planItem
		if err := json.Unmarshal(m, &it); err != nil {
			t.Fatalf("%v in %s", err, m)
		}
		out = append(out, it)
	}
	return out
}

// open is the one unanswered crew notes item, as the page reads it.
func (r *planRig) open() planItem {
	r.t.Helper()
	r.s.Refresh()
	return r.reread()
}

// reread reads the list without looking at the inbox again first.
func (r *planRig) reread() planItem {
	r.t.Helper()
	var open []planItem
	for _, it := range getInbox(r.t, r.srv.URL) {
		if _, err := os.Stat(answerFile(r.home, it.ID)); errors.Is(err, os.ErrNotExist) {
			open = append(open, it)
		}
	}
	if len(open) != 1 {
		r.t.Fatalf("open crew notes items = %d, want 1: %+v", len(open), open)
	}
	return open[0]
}

func scopeOf(t *testing.T, it planItem, member, repo string) planScope {
	t.Helper()
	var found []planScope
	for _, s := range it.CrewNotes.Scopes {
		if s.Member == member && s.Repo == repo {
			found = append(found, s)
		}
	}
	if len(found) != 1 {
		t.Fatalf("scopes of %s %q = %d, want 1: %+v", member, repo, len(found), it.CrewNotes.Scopes)
	}
	return found[0]
}

func (r *planRig) scope(member, repo string) planScope {
	r.t.Helper()
	return scopeOf(r.t, r.open(), member, repo)
}

func (r *planRig) wantState(member, repo, state string) planScope {
	r.t.Helper()
	s := r.scope(member, repo)
	if s.State != state {
		r.t.Fatalf("%s %q is %q (error %q), want %q", member, repo, s.State, s.Error, state)
	}
	return s
}

// addedNotes is the text of each change that adds a note.
func addedNotes(s planScope) []string {
	out := []string{}
	for _, c := range s.Changes {
		if c.Action == "add" {
			out = append(out, c.Note)
		}
	}
	slices.Sort(out)
	return out
}

const savedFact = "- 2026-09-01 (run-old): make builds it"

// saveOne gives bosun a saved note, so planning even one proposal takes a model call.
func (r *planRig) saveOne() {
	r.t.Helper()
	r.fillScope("bosun", "", []string{savedFact})
}

func TestAReportsScopesShowWorkingAndThenAPlanEach(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.fillScope("bosun", "acme/widgets", []string{savedFact})
	r.propose(proposed("bosun", "", "tests need tmux"), proposed("bosun", "acme/widgets", "the map lives in docs"))

	it := r.open()
	if len(it.CrewNotes.Scopes) != 2 {
		t.Fatalf("scopes = %+v, want two", it.CrewNotes.Scopes)
	}
	fleet, repo := scopeOf(t, it, "bosun", ""), scopeOf(t, it, "bosun", "acme/widgets")
	if fleet.ID == "" || repo.ID == "" || fleet.ID == repo.ID {
		t.Errorf("scope ids = %q %q, want two different ones", fleet.ID, repo.ID)
	}
	if fleet.Scope != "fleet" || repo.Scope != "repo" || fleet.Role != "implementer" {
		t.Errorf("scope, scope, role = %q %q %q", fleet.Scope, repo.Scope, fleet.Role)
	}
	if fleet.State != "working" || repo.State != "working" {
		t.Errorf("states = %q %q, want working before the quiet time", fleet.State, repo.State)
	}
	if got := r.judge.made(); len(got) != 0 {
		t.Errorf("model calls before the quiet time = %v", got)
	}

	r.quiet()

	if got, want := r.judge.made(), []string{"bosun/fleet", "bosun/repo acme/widgets"}; !slices.Equal(got, want) {
		t.Errorf("model calls = %v, want %v", got, want)
	}
	for repoName, text := range map[string]string{"": "tests need tmux", "acme/widgets": "the map lives in docs"} {
		s := r.wantState("bosun", repoName, "ready")
		if s.Basis != "judge" || s.Error != "" || s.Plan == "" || s.Base == "" || s.Tidy {
			t.Errorf("%q: basis %q, error %q, plan %q, base %q, tidy %v", repoName, s.Basis, s.Error, s.Plan, s.Base, s.Tidy)
		}
		if s.Before != 1 || s.After != 2 || s.Limit != 30 {
			t.Errorf("%q: before, after, limit = %d %d %d, want 1 2 30", repoName, s.Before, s.After, s.Limit)
		}
		if got := addedNotes(s); !slices.Equal(got, []string{text}) {
			t.Errorf("%q: adds %q, want %q", repoName, got, text)
		}
		want := []string{r.open().noteID(t, text)}
		if len(s.Changes) != 1 || s.Changes[0].ID == "" || !slices.Equal(s.Changes[0].Proposals, want) {
			t.Errorf("%q: changes = %+v, want one naming proposal %v", repoName, s.Changes, want)
		}
	}
}

func TestPlanningIsTheFleetsSmallModelCallWithTheJudgeTimeout(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()

	if len(r.judge.calls) != 1 {
		t.Fatalf("model calls = %d, want 1", len(r.judge.calls))
	}
	if c := r.judge.calls[0].call; c.Kind != judge.Lookout || c.Timeout != inbox.CrewJudgeTimeout {
		t.Errorf("kind, timeout = %v %v, want the small model and %v", c.Kind, c.Timeout, inbox.CrewJudgeTimeout)
	}
	if got := r.wantState("bosun", "", "ready"); got.Basis != "judge" {
		t.Errorf("basis = %q, want the plan made from that call", got.Basis)
	}
}

func TestReportsCloseTogetherArePlannedOnceFifteenSecondsAfterTheLastOfTheFleet(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.fillScope("lookout", "", []string{savedFact})
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.clock.advance(10 * time.Second)
	r.propose(proposed("lookout", "", "reviews start with the diff"))
	r.clock.advance(6 * time.Second)
	r.check()

	// Sixteen seconds after bosun's note, but six after the fleet's last.
	if got := r.judge.made(); len(got) != 0 {
		t.Fatalf("model calls = %v, want none while notes still arrive", got)
	}
	r.wantState("bosun", "", "working")

	r.clock.advance(8 * time.Second)
	r.check()
	if got := r.judge.made(); len(got) != 0 {
		t.Fatalf("model calls 14s after the last note = %v, want none", got)
	}
	r.clock.advance(time.Second)
	r.check()

	if got, want := r.judge.made(), []string{"bosun/fleet", "lookout/fleet"}; !slices.Equal(got, want) {
		t.Errorf("model calls = %v, want one for each scope %v", got, want)
	}
	r.wantState("bosun", "", "ready")
	r.wantState("lookout", "", "ready")
}

func TestASteadyStreamOfReportsIsPlannedSixtySecondsAfterItsFirstNote(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	for i := range 6 {
		r.propose(proposed("bosun", "", "stream fact "+string(rune('a'+i))))
		r.clock.advance(10 * time.Second)
		if i == 5 {
			break
		}
		r.check()
	}
	// The sixth note came at 50s and the clock reads 60s.
	r.clock.advance(-time.Second)
	r.check()
	if got := r.judge.made(); len(got) != 0 {
		t.Fatalf("model calls 59s after the first note = %v, want none", got)
	}
	r.clock.advance(time.Second)
	r.check()

	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want one for bosun", got)
	}
	if got := addedNotes(r.wantState("bosun", "", "ready")); len(got) != 6 {
		t.Errorf("planned notes = %q, want all six", got)
	}
}

func TestANewNoteReplansOnlyItsOwnScope(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.fillScope("lookout", "", []string{savedFact})
	r.propose(proposed("bosun", "", "tests need tmux"), proposed("lookout", "", "reviews start with the diff"))
	r.quiet()
	bosun, lookout := r.wantState("bosun", "", "ready"), r.wantState("lookout", "", "ready")
	r.judge.made()

	r.propose(proposed("bosun", "", "the logs are in /var/log"))
	r.wantState("bosun", "", "working")
	if got := r.wantState("lookout", "", "ready"); got.Plan != lookout.Plan {
		t.Errorf("lookout's revision changed before planning: %q, was %q", got.Plan, lookout.Plan)
	}
	r.quiet()

	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want only bosun's", got)
	}
	if got := r.wantState("lookout", "", "ready"); got.Plan != lookout.Plan || got.ID != lookout.ID {
		t.Errorf("lookout = %q %q, want its plan %q and id %q kept", got.Plan, got.ID, lookout.Plan, lookout.ID)
	}
	got := r.wantState("bosun", "", "ready")
	if got.Plan == bosun.Plan || got.ID != bosun.ID {
		t.Errorf("bosun = plan %q id %q, want a new revision under the same id %q", got.Plan, got.ID, bosun.ID)
	}
}

func TestAPlanFinishedAfterItsNotesChangedIsThrownAwayAndTheScopeIsPlannedAgain(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.judge.during = func(planCall) { r.propose(proposed("bosun", "", "the logs are in /var/log")) }

	r.quiet()

	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Fatalf("model calls = %v, want one", got)
	}
	r.wantState("bosun", "", "working")

	r.quiet()

	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want the scope planned again", got)
	}
	if got := addedNotes(r.wantState("bosun", "", "ready")); !slices.Equal(got, []string{"tests need tmux", "the logs are in /var/log"}) {
		t.Errorf("plan adds %q, want both notes", got)
	}
}

func TestANotesFileChangedSinceThePlanServesTheScopeAsWorkingAndPlansItAgain(t *testing.T) {
	for _, c := range []struct {
		name string
		edit func(r *planRig)
	}{
		{"by hand", func(r *planRig) {
			r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): written by hand"})
		}},
		{"on the Crew page", func(r *planRig) {
			err := crewapi.ApplyNotes(r.home, "work", []crewapi.NoteWrite{{Member: "bosun", Line: "- 2026-09-02 (run-old): written on the Crew page"}})
			if err != nil {
				r.t.Fatal(err)
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			r.fillScope("lookout", "", []string{savedFact})
			r.propose(proposed("bosun", "", "tests need tmux"), proposed("lookout", "", "reviews start with the diff"))
			r.quiet()
			old, lookout := r.wantState("bosun", "", "ready"), r.wantState("lookout", "", "ready")
			r.judge.made()

			c.edit(r)

			got := r.reread()
			if s := scopeOf(t, got, "bosun", ""); s.State != "working" {
				t.Errorf("the next read serves %q, want working", s.State)
			}
			if s := scopeOf(t, got, "lookout", ""); s.State != "ready" || s.Plan != lookout.Plan {
				t.Errorf("the untouched scope = %q %q, want its plan kept", s.State, s.Plan)
			}
			r.quiet()
			if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
				t.Errorf("model calls = %v, want bosun's", got)
			}
			s := r.wantState("bosun", "", "ready")
			if s.Before != 2 || s.Base == old.Base || s.Plan == old.Plan {
				t.Errorf("new plan: before %d base %q plan %q; old base %q plan %q", s.Before, s.Base, s.Plan, old.Base, old.Plan)
			}
		})
	}
}

const notRunSentence = "The fleet's model couldn't run. Check that its harness is installed and signed in."

func TestAFailedRunKeepsTheNotesAndSaysWhyAndRetryPlansAtOnce(t *testing.T) {
	for _, c := range []struct {
		name         string
		saved        []string
		state, basis string
		added        int
		noChoice     bool
	}{
		{"the notes fit", []string{savedFact}, "ready", "text", 1, false},
		{"the notes don't fit", fullScope(30), "failed", "", 0, false},
		{"the fleet has no model to choose", []string{savedFact}, "ready", "text", 1, true},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.fillScope("bosun", "", c.saved)
			r.fillScope("lookout", "", []string{savedFact})
			r.propose(proposed("lookout", "", "reviews start with the diff"))
			r.quiet()
			lookout := r.wantState("lookout", "", "ready")
			choose := r.s.Choose
			r.judge.reply = func(planCall) (judge.Reply, error) { return judge.Reply{}, errors.New("secret harness output") }
			if c.noChoice {
				r.s.Choose = func(string) (judge.Choice, error) { return judge.Choice{}, errors.New("secret settings path") }
			}
			r.propose(proposed("bosun", "", "tests need tmux"))
			r.quiet()

			it := r.open()
			s := scopeOf(t, it, "bosun", "")
			if s.State != c.state || s.Error != notRunSentence || c.basis != "" && s.Basis != c.basis {
				t.Fatalf("state %q basis %q error %q, want %q %q and the sentence", s.State, s.Basis, s.Error, c.state, c.basis)
			}
			if got := addedNotes(s); len(got) != c.added {
				t.Errorf("adds %q, want %d", got, c.added)
			}
			if got := it.texts(); !slices.Contains(got, "tests need tmux") {
				t.Errorf("notes = %q, want the proposal still waiting", got)
			}
			r.judge.made()
			r.s.Choose = choose
			r.judge.reply = func(planCall) (judge.Reply, error) {
				return judge.Reply{Fields: map[string]any{
					"keep":      []any{map[string]any{"from": []any{"p1"}, "note": "", "replaces": false, "reason": "new"}},
					"leave_out": []any{map[string]any{"from": []any{"s1"}, "covered_by": "s2", "reason": "old"}},
				}}, nil
			}
			if len(c.saved) == 1 {
				r.judge.reply = addAll
			}

			code, body := r.postJSON("/api/inbox/_admiral/"+it.ID+"/crew-notes/retry", nil)
			if code != 200 {
				t.Fatalf("retry = %d %v", code, body)
			}
			if ids, _ := body["scopes"].([]any); body["id"] != it.ID || len(ids) != 1 || len(body) != 2 {
				t.Errorf("retry answered %v, want the item's id and the one scope", body)
			}
			r.check()

			if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
				t.Errorf("model calls = %v, want only the scope that had an error, without waiting", got)
			}
			if s := r.wantState("bosun", "", "ready"); s.Basis != "judge" || s.Error != "" {
				t.Errorf("after retry: basis %q error %q", s.Basis, s.Error)
			}
			if got := r.wantState("lookout", "", "ready"); got.Plan != lookout.Plan {
				t.Errorf("retry replanned a clean scope: %q, was %q", got.Plan, lookout.Plan)
			}
		})
	}
}

func TestRetryOfAnUnknownItemIs404AndOfAnAnsweredOne409(t *testing.T) {
	r := newPlanRig(t)
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	id := r.open().ID

	if code, body := r.postJSON("/api/inbox/_admiral/crew-notes-0000000000000000/crew-notes/retry", nil); code != 404 || body["error"] == nil {
		t.Errorf("retry of an unknown item = %d %v, want 404 with a sentence", code, body)
	}
	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/retry", nil); code != 409 {
		t.Errorf("retry of an answered item = %d %v, want 409", code, body)
	}
}

func (r *planRig) tidy() (int, string) {
	r.t.Helper()
	code, body := r.postJSON("/api/fleets/work/crew/notes/consolidate", map[string]any{})
	id, _ := body["id"].(string)
	return code, id
}

func TestTidyOpensAnItemWithNoShipAndPlansEveryScopeWithTwoSavedNotes(t *testing.T) {
	r := newPlanRig(t)
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", fullScope(2))
	r.fillScope("bosun", "acme/widgets", fullScope(3))
	r.fillScope("lookout", "", fullScope(1))

	code, id := r.tidy()

	if code != 200 || id == "" {
		t.Fatalf("tidy = %d %q", code, id)
	}
	r.check()
	if got, want := r.judge.made(), []string{"bosun/fleet", "bosun/repo acme/widgets"}; !slices.Equal(got, want) {
		t.Errorf("model calls = %v, want %v at once", got, want)
	}
	it := r.open()
	if it.ID != id || it.CrewNotes.Fleet != "work" || it.CrewNotes.Ship != "" || it.CrewNotes.RunDate != "" || len(it.CrewNotes.Scopes) != 2 {
		t.Fatalf("item = %+v, want %s for work with two scopes and no ship", it, id)
	}
	for _, repo := range []string{"", "acme/widgets"} {
		if s := r.wantState("bosun", repo, "ready"); !s.Tidy {
			t.Errorf("%q: tidy = false", repo)
		}
	}

	r.propose(proposed("bosun", "", "tests need tmux"))
	if got := r.open(); got.ID != id || !slices.Equal(got.texts(), []string{"tests need tmux"}) {
		t.Errorf("a report after the tidy = %s %q, want it on the tidy's item", got.ID, got.texts())
	}
}

func TestATidyThatFindsNothingLeavesNoItem(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(2))
	r.fillScope("lookout", "", fullScope(2))
	_, id := r.tidy()

	r.check()

	for _, it := range getInbox(t, r.srv.URL) {
		if _, err := os.Stat(answerFile(r.home, it.ID)); err != nil {
			t.Errorf("item %s is still open: %+v", it.ID, it.CrewNotes.Scopes)
		}
	}
	r.propose(proposed("bosun", "", "tests need tmux"))
	if got := r.open(); got.ID == id || len(got.CrewNotes.Scopes) != 1 {
		t.Errorf("the next report's item = %s with %d scopes, want a new one with its own scope", got.ID, len(got.CrewNotes.Scopes))
	}
}

func TestATidyThatFindsNothingKeepsOnlyTheScopesWithProposals(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(2))
	r.fillScope("lookout", "", fullScope(2))
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	r.tidy()

	r.check()

	got := r.open().CrewNotes.Scopes
	if len(got) != 1 || got[0].Member != "bosun" || got[0].State != "ready" {
		t.Errorf("scopes = %+v, want bosun's alone", got)
	}
}

func TestTidyMarksTheOpenItemAndKeepsItsProposals(t *testing.T) {
	r := newPlanRig(t)
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", fullScope(2))
	r.fillScope("lookout", "", fullScope(2))
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	open := r.open()
	r.judge.made()

	code, id := r.tidy()

	if code != 200 || id != open.ID {
		t.Fatalf("tidy = %d %q, want the open item %s", code, id, open.ID)
	}
	r.check()
	if got, want := r.judge.made(), []string{"bosun/fleet", "lookout/fleet"}; !slices.Equal(got, want) {
		t.Errorf("model calls = %v, want %v", got, want)
	}
	if s := r.wantState("bosun", "", "ready"); !s.Tidy || !slices.Equal(addedNotes(s), []string{"tests need tmux"}) {
		t.Errorf("bosun = tidy %v adds %q", s.Tidy, addedNotes(s))
	}
	if s := r.wantState("lookout", "", "ready"); !s.Tidy {
		t.Errorf("lookout: tidy = false")
	}
}

func TestATidyWithNoRoomOnTheItemRunsOnceThereIsRoom(t *testing.T) {
	r := newPlanRig(t)
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", fullScope(2))
	id := r.seedFleetItem(fleetNote("n1", strings.Repeat("a", 1<<20-500), "checked", source("run-a", "Opener", "2026-11-10")))
	before := r.itemBytes(id)

	code, got := r.tidy()

	if code != 200 || got != id {
		t.Fatalf("tidy = %d %q, want it queued for %s", code, got, id)
	}
	if now := r.itemBytes(id); now != before {
		t.Errorf("the item changed: %d bytes, was %d", len(now), len(before))
	}
	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/n1/dismiss", nil); code != 200 {
		t.Fatalf("dismiss = %d %v", code, body)
	}
	r.check()
	if s := r.wantState("bosun", "", "ready"); !s.Tidy {
		t.Errorf("bosun: tidy = false")
	}
}

func TestTidyWithNoScopeOfTwoSavedNotesReturnsNoItem(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(1))

	code, body := r.postJSON("/api/fleets/work/crew/notes/consolidate", map[string]any{})

	if code != 200 || body["id"] != "" {
		t.Errorf("tidy = %d %v, want an empty id", code, body)
	}
	r.s.Refresh()
	if got := getInbox(t, r.srv.URL); len(got) != 0 {
		t.Errorf("items = %+v, want none", got)
	}

	r.propose(proposed("bosun", "", "tests need tmux"))
	code, body = r.postJSON("/api/fleets/work/crew/notes/consolidate", map[string]any{})

	if code != 200 || body["id"] != "" {
		t.Errorf("tidy with a note waiting = %d %v, want an empty id", code, body)
	}
	if s := r.scope("bosun", ""); s.Tidy {
		t.Errorf("a scope of one saved note was marked to tidy")
	}
}

func TestTidyingAtOnceOrAgainKeepsOneItemAndAnUnknownFleetIs404(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(2))
	if code, _ := r.postJSON("/api/fleets/nowhere/crew/notes/consolidate", map[string]any{}); code != 404 {
		t.Errorf("tidy of an unknown fleet = %d, want 404", code)
	}
	ids := make([]string, 8)
	var wg sync.WaitGroup
	for i := range ids {
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := http.Post(r.srv.URL+"/api/fleets/work/crew/notes/consolidate", "application/json", strings.NewReader("{}"))
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			var body struct{ ID string }
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != 200 {
				t.Errorf("tidy = %d %v", res.StatusCode, err)
			}
			ids[i] = body.ID
		}()
	}
	wg.Wait()
	_, again := r.tidy()

	it := r.open()
	if want := slices.Repeat([]string{it.ID}, 8); !slices.Equal(ids, want) || again != it.ID {
		t.Errorf("ids = %q then %q, want %s every time", ids, again, it.ID)
	}
	if s := scopeOf(t, it, "bosun", ""); !s.Tidy {
		t.Errorf("tidy = false")
	}
}

func TestTidyingAScopeWithMoreThanThirtySavedNotesPlansItDownToThirty(t *testing.T) {
	r := newPlanRig(t)
	r.fillScope("bosun", "", fullScope(35))
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{"keep": []any{}, "leave_out": []any{map[string]any{
			"from": []any{"s31", "s32", "s33", "s34", "s35"}, "covered_by": "s1", "reason": "said by the first"}}}}, nil
	}

	code, id := r.tidy()
	if code != 200 || id == "" {
		t.Fatalf("tidy = %d %q", code, id)
	}
	r.check()

	s := r.wantState("bosun", "", "ready")
	left := 0
	for _, c := range s.Changes {
		left += len(c.Saved)
	}
	if s.Before != 35 || s.After != 30 || left != 5 {
		t.Errorf("before %d after %d saved lines changed %d, want 35 30 5", s.Before, s.After, left)
	}
}

// wideNotes is three proposals of each member, about 3.5KB each on an item: "<" is six bytes once encoded.
func wideNotes(prefix string, members int) []any {
	wide := strings.Repeat("<", 280)
	var out []any
	for i := range members * 3 {
		member := "m" + string(rune('a'+i/3/26)) + string(rune('a'+i/3%26))
		out = append(out, noteOf(member, "implementer", "fleet", "", prefix+" "+strings.Repeat("0", i%3+1)+" "+wide,
			"2026-10-01 (old): "+wide, false))
	}
	return out
}

func TestProposalsTheItemHasNoRoomForAreKeptAndJoinWhenThereIsRoom(t *testing.T) {
	r := newPlanRig(t)
	// Room for about three of the proposals before the item reaches the size where they stop.
	r.nearlyFull(inbox.MaxItem/2 + 12<<10)
	notes := wideNotes("fact", 2)
	sent := []string{"bosun|the deck is oak"}
	for _, n := range notes {
		m := n.(map[string]any)
		sent = append(sent, m["member"].(string)+"|"+m["note"].(string))
	}
	slices.Sort(sent)

	if err := inbox.WriteCrewItems(r.run(), reportOf(map[string]any{"notes": notes})); err != nil {
		t.Fatalf("a report past the item's room was refused: %.300v", err)
	}
	if held := len(r.open().CrewNotes.Notes); held < 2 || r.moreWaiting() == 0 {
		t.Fatalf("item holds %d and %d wait, want some of each", held, r.moreWaiting())
	}
	seen := map[string]bool{}
	ids := map[string]bool{}
	for round := 0; len(seen) < len(sent); round++ {
		r.quiet()
		it := r.open()
		raw, err := os.ReadFile(itemFile(r.home, it.ID))
		if err != nil {
			t.Fatal(err)
		}
		if len(raw) > inbox.MaxItem {
			t.Fatalf("the item is %d bytes, past the read cap", len(raw))
		}
		fresh := 0
		for _, n := range it.CrewNotes.Notes {
			key := n.Member + "|" + n.Note
			if !seen[key] {
				fresh++
			}
			seen[key] = true
			if ids[n.ID] {
				t.Errorf("proposal id %s was used twice", n.ID)
			}
			ids[n.ID] = true
		}
		if fresh == 0 {
			t.Fatalf("round %d brought no new proposal: %d of %d seen", round, len(seen), len(sent))
		}
		if code, body := r.postJSON("/api/inbox/_admiral/"+it.ID+"/remove", map[string]any{}); code != 200 {
			t.Fatalf("remove = %d %v", code, body)
		}
	}
	got := []string{}
	for k := range seen {
		got = append(got, k)
	}
	slices.Sort(got)
	if !slices.Equal(got, sent) {
		t.Errorf("proposals seen = %d, want the %d sent", len(got), len(sent))
	}
}

func TestARestartPlansTheScopesStillWorking(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))

	s := &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet}
	r.wire(s)
	r.clock.advance(61 * time.Second)
	s.CheckCrewQueue(context.Background())

	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want the waiting scope's", got)
	}
	r.wantState("bosun", "", "ready")
}

func TestTheRunningServicePlansAScopeWhenItsWaitEnds(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	_, id := openItemOf(t, r.home, "work")
	changes := make(chan struct{}, 1)
	s := &inbox.Service{Home: r.home, Hub: server.NewHub(), Fleet: workFleet, After: r.clock.after, OnChange: func() {
		select {
		case changes <- struct{}{}:
		default:
		}
	}}
	r.wire(s)
	tmuxtest.Go(t, s.Run)

	// The first timer shows the start-up pass found nothing due.
	wait := <-r.clock.waits
	if wait.d <= 0 || wait.d > 15*time.Second {
		t.Errorf("first wait = %v, want the 15s quiet time at most", wait.d)
	}
	r.clock.advance(61 * time.Second)
	wait.fire <- r.clock.now()

	for {
		var got planItem
		for _, it := range s.List() {
			b, err := json.Marshal(it)
			if err != nil {
				t.Fatal(err)
			}
			var p planItem
			if err := json.Unmarshal(b, &p); err != nil {
				t.Fatal(err)
			}
			if p.ID == id {
				got = p
			}
		}
		if len(got.CrewNotes.Scopes) == 1 && got.CrewNotes.Scopes[0].State == "ready" {
			return
		}
		select {
		case wait = <-r.clock.waits:
			wait.fire <- r.clock.now()
		case <-changes:
		}
	}
}

func (r *planRig) migrate() {
	r.t.Helper()
	if err := r.s.MigrateCrewPlans(); err != nil {
		r.t.Fatal(err)
	}
}

// homeFiles is every file of Admiral's inbox and the queue, by path under the home.
func homeFiles(t *testing.T, home string) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range []string{"inbox", "crew-check"} {
		err := filepath.WalkDir(filepath.Join(home, dir), func(path string, d os.DirEntry, err error) error {
			if errors.Is(err, os.ErrNotExist) {
				return nil
			}
			if err != nil || d.IsDir() {
				return err
			}
			b, err := os.ReadFile(path)
			out[path] = string(b)
			return err
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return out
}

func TestAnOpenItemFromBeforeGetsScopesKeepsItsNotesAndASecondStartChangesNothing(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	item := crewNotesItem("crew-notes-aaaaaaaaaaaaaaaa", "work", "Brine", []map[string]any{
		crewNote("n1", "bosun", "fleet", "", "tests need tmux", nil),
		crewNote("n2", "bosun", "repo", "acme/widgets", "the map lives in docs", nil),
		crewNote("n3", "lookout", "fleet", "", "dismissed already", nil),
	})
	obj := item["crew_notes"].(map[string]any)
	obj["notes"], obj["dismissed"] = obj["notes"].([]map[string]any)[:2], obj["notes"].([]map[string]any)[2:]
	r.seed(item)

	r.migrate()

	it := r.open()
	if it.ID != "crew-notes-aaaaaaaaaaaaaaaa" || !slices.Equal(it.texts(), []string{"tests need tmux", "the map lives in docs"}) {
		t.Fatalf("item = %s %q, want the same item with both notes", it.ID, it.texts())
	}
	if len(it.CrewNotes.Scopes) != 2 {
		t.Fatalf("scopes = %+v, want bosun's two and none for the dismissed note", it.CrewNotes.Scopes)
	}
	for _, repo := range []string{"", "acme/widgets"} {
		if s := scopeOf(t, it, "bosun", repo); s.State != "working" {
			t.Errorf("%q is %q, want working", repo, s.State)
		}
	}
	was := homeFiles(t, r.home)
	r.migrate()
	if got := homeFiles(t, r.home); !reflect.DeepEqual(got, was) {
		t.Errorf("a second start changed files:\nwas %v\nnow %v", was, got)
	}
	r.quiet()
	if s := r.wantState("bosun", "", "ready"); !slices.Equal(addedNotes(s), []string{"tests need tmux"}) {
		t.Errorf("plan adds %q", addedNotes(s))
	}
}

func TestAnOpenConsolidationItemIsClosedAndItsScopesAreTidied(t *testing.T) {
	r := newPlanRig(t)
	r.judge.reply = combineSaved
	r.fillScope("bosun", "", fullScope(2))
	const id = "consolidation-0123456789abcdef"
	writeItem(t, shipDir(t, r.home, inbox.AdmiralSession), id+".json", map[string]any{
		"version": 1, "id": id, "kind": "consolidation", "created": "2026-11-10T10:00:00Z", "title": "Consolidate crew notes",
		"consolidation": map[string]any{"fleet": "work", "changes": []any{}},
	})
	r.s.Refresh()

	r.migrate()

	if _, err := os.Stat(answerFile(r.home, id)); err != nil {
		t.Errorf("the consolidation item was not closed: %v", err)
	}
	it := r.open()
	if s := scopeOf(t, it, "bosun", ""); !s.Tidy || s.State != "working" {
		t.Errorf("bosun = tidy %v state %q, want a scope to tidy", s.Tidy, s.State)
	}
	was := homeFiles(t, r.home)
	r.migrate()
	if got := homeFiles(t, r.home); !reflect.DeepEqual(got, was) {
		t.Errorf("a second start changed files:\nwas %v\nnow %v", was, got)
	}
	r.quiet()
	r.wantState("bosun", "", "ready")
}

func TestAProposalKeepsItsIdWhenItMovesAndNoIdIsUsedAgain(t *testing.T) {
	r := newPlanRig(t)
	used := map[string]string{}
	note := func(it planItem, text string) {
		id := it.noteID(t, text)
		if other, ok := used[id]; ok && other != text {
			t.Errorf("id %q of %q was %q's", id, text, other)
		}
		used[id] = text
	}
	r.propose(proposed("bosun", "", "first fact"))
	first := r.open()
	note(first, "first fact")
	if code, body := r.postJSON("/api/inbox/_admiral/"+first.ID+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	// Removed before its plan, so the proposal moves to a new item.
	moved := r.open()
	if moved.ID == first.ID || moved.noteID(t, "first fact") != first.noteID(t, "first fact") {
		t.Errorf("moved = %s id %q, want a new item and id %q", moved.ID, moved.noteID(t, "first fact"), first.noteID(t, "first fact"))
	}
	r.quiet()
	if code, body := r.postJSON("/api/inbox/_admiral/"+moved.ID+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}
	r.propose(proposed("bosun", "", "second fact"))
	note(r.open(), "second fact")
}

func TestTheOldFieldsStillServeTheCurrentPageAndItsPerNoteAnswers(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"), proposed("bosun", "", "Make builds it."))
	r.quiet()

	it := r.open()
	if it.CrewNotes.Fleet != "work" || it.CrewNotes.Ship != "Saltpaw" || it.CrewNotes.RunDate != "2026-11-10" {
		t.Errorf("fleet, ship, run_date = %q %q %q", it.CrewNotes.Fleet, it.CrewNotes.Ship, it.CrewNotes.RunDate)
	}
	want := map[string]string{"tests need tmux": "new", "Make builds it.": "covered"}
	for _, n := range it.CrewNotes.Notes {
		if n.Check != want[n.Note] || n.Status != "checked" {
			t.Errorf("%q: check %q status %q, want %q checked", n.Note, n.Check, n.Status, want[n.Note])
		}
	}
	scopeOf(t, it, "bosun", "")
	code, body := r.answerNotes(it.ID, map[string]any{"notes": map[string]any{
		it.noteID(t, "tests need tmux"): map[string]any{"decision": "keep"},
		it.noteID(t, "Make builds it."): map[string]any{"decision": "drop"},
	}})
	if code != 200 {
		t.Fatalf("per-note answer = %d %v", code, body)
	}
}

func TestAnAdHocMembersNotesGetNoScopeOnTheCrewNotesItem(t *testing.T) {
	r := newPlanRig(t)
	putAdHoc(t, r.home, "scout", adHocDefinition)
	endRun(t, r.run(), noteOf("scout", "scout", "fleet", "", "the map lives in docs", nil, true), proposed("bosun", "", "tests need tmux"))
	r.quiet()

	it := r.open()
	if len(it.CrewNotes.Scopes) != 1 || it.CrewNotes.Scopes[0].Member != "bosun" {
		t.Errorf("scopes = %+v, want bosun's only", it.CrewNotes.Scopes)
	}
	items := crewItems(t, r.home)["crew_member"]
	if len(items) != 1 || !slices.Equal(texts(notesIn(t, items[0], "crew_member")), []string{"the map lives in docs"}) {
		t.Errorf("crew_member items = %v, want scout's note there", items)
	}
}

func TestAPlanRunCutShortByAdmiralStoppingLeavesTheScopeWorkingForTheNextStart(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.clock.advance(61 * time.Second)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	r.judge.reply = func(planCall) (judge.Reply, error) {
		stop()
		return judge.Reply{}, &judge.Failure{Kind: judge.KindError, Detail: "the call was canceled"}
	}

	r.s.CheckCrewQueue(ctx)

	r.wantState("bosun", "", "working")
	r.judge.made()
	r.judge.reply = addAll
	r.check()
	if got := r.judge.made(); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Errorf("model calls = %v, want the scope planned again", got)
	}
	r.wantState("bosun", "", "ready")
}

func TestAnItemClosedDuringItsPlanRunStaysAsClosedAndItsNoteMovesOn(t *testing.T) {
	for name, closeIt := range map[string]func(*planRig, string) (int, map[string]any){
		"removed": func(r *planRig, id string) (int, map[string]any) {
			return r.postJSON("/api/inbox/_admiral/"+id+"/remove", map[string]any{})
		},
		"answered": func(r *planRig, id string) (int, map[string]any) {
			return r.answerNotes(id, map[string]any{"notes": map[string]any{}})
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			r.propose(proposed("bosun", "", "tests need tmux"))
			first := r.open().ID
			var item, answer snapshot
			r.judge.during = func(planCall) {
				if code, body := closeIt(r, first); code != 200 {
					t.Errorf("closing during the plan run = %d %v", code, body)
					return
				}
				item, answer = snap(t, itemFile(r.home, first)), snap(t, answerFile(r.home, first))
			}

			r.quiet()

			if answer.info == nil {
				t.Fatal("the item was not closed during a model call")
			}
			assertUntouched(t, itemFile(r.home, first), item)
			assertUntouched(t, answerFile(r.home, first), answer)
			r.quiet()
			next := r.open()
			if next.ID == first || !slices.Equal(next.texts(), []string{"tests need tmux"}) {
				t.Fatalf("open item = %s %q, want the note on a new one", next.ID, next.texts())
			}
			r.wantState("bosun", "", "ready")
		})
	}
}

func TestAPlanThatReplacesASavedNoteLeavesThePerNoteAnswerAdding(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{"leave_out": []any{}, "keep": []any{map[string]any{
			"from": []any{"s1", "p1"}, "note": "make build builds it", "replaces": true, "reason": "newer"}}}}, nil
	}
	r.propose(proposed("bosun", "", "make build builds it"))
	r.quiet()
	it := r.open()
	if s := scopeOf(t, it, "bosun", ""); len(s.Changes) != 1 || s.Changes[0].Action != "replace" {
		t.Fatalf("changes = %+v, want one replace", s.Changes)
	}

	code, body := r.answerNotes(it.ID, map[string]any{"notes": map[string]any{
		it.noteID(t, "make build builds it"): map[string]any{"decision": "keep"}}})

	if code != 200 {
		t.Fatalf("keep = %d %v", code, body)
	}
	got := strings.Join(r.fileLines(r.notesFile("bosun", "")), "\n")
	if !strings.Contains(got, strings.TrimPrefix(savedFact, "- ")) || !strings.Contains(got, "make build builds it") {
		t.Errorf("notes = %q, want the saved line and the kept note", got)
	}
}

func TestAProposalASavedNoteAlreadySaysIsPlannedWithoutTheModel(t *testing.T) {
	r := newPlanRig(t)
	r.saveOne()
	r.propose(proposed("bosun", "", "Make builds it."))
	r.quiet()

	s := r.wantState("bosun", "", "ready")

	if got := r.judge.made(); len(got) != 0 {
		t.Errorf("model calls = %v, want none", got)
	}
	if s.Basis != "text" || s.Error != "" || s.After != 1 || len(s.Changes) != 1 || s.Changes[0].Action != "skip" {
		t.Errorf("basis %q error %q after %d changes %+v, want one skip from the text checks", s.Basis, s.Error, s.After, s.Changes)
	}
}

func TestEachFleetsScopesArePlannedFromItsOwnNotes(t *testing.T) {
	r := newPlanRig(t)
	two := func(key string) (inbox.FleetInfo, bool) {
		return inbox.FleetInfo{Key: key, Name: key}, key == "work" || key == "play"
	}
	r.s.Fleet = two
	r.saveOne()
	play := filepath.Join(r.home, "fleets", "play", "crew", "memory", "bosun", "fleet.md")
	if err := os.MkdirAll(filepath.Dir(play), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(play, []byte("- 2026-09-01 (run-old): play keeps its own\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var chosen []string
	r.s.Choose = func(key string) (judge.Choice, error) {
		chosen = append(chosen, key)
		return judge.Choice{Name: "claude"}, nil
	}
	r.propose(proposed("bosun", "", "tests need tmux"))
	run := r.run()
	run.FleetKey, run.Fleets = "play", two
	endRun(t, run, proposed("bosun", "", "the logs are in /var/log"))
	r.clock.advance(61 * time.Second)

	r.check()

	slices.Sort(chosen)
	if !slices.Equal(chosen, []string{"play", "work"}) {
		t.Errorf("models chosen for %v, want each fleet's own", chosen)
	}
	for _, c := range r.judge.calls {
		own, other := "make builds it", "play keeps its own"
		if strings.Contains(c.prompt, "the logs are in /var/log") {
			own, other = other, own
		}
		if !strings.Contains(c.prompt, own) || strings.Contains(c.prompt, other) {
			t.Errorf("prompt holds another fleet's notes: %s", c.prompt)
		}
	}
	r.s.Refresh()
	items := getInbox(t, r.srv.URL)
	if len(items) != 2 {
		t.Fatalf("items = %d, want one for each fleet", len(items))
	}
	for _, it := range items {
		if s := scopeOf(t, it, "bosun", ""); s.State != "ready" || s.Before != 1 {
			t.Errorf("%s: state %q before %d", it.CrewNotes.Fleet, s.State, s.Before)
		}
	}
}

// claudeScript is a claude that answers structured, with PID read as the prompt's first proposal id.
func claudeScript(t *testing.T, structured string) string {
	t.Helper()
	dir := t.TempDir()
	exe, reply := filepath.Join(dir, "claude"), filepath.Join(dir, "reply")
	body := `{"type":"result","subtype":"success","is_error":false,"result":"","structured_output":` + structured + `,"total_cost_usd":0.001}`
	if err := os.WriteFile(reply, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	script := fmt.Sprintf("#!/bin/sh\nPATH=/usr/bin:/bin\nid=$(sed -n 's/^- \\(p[0-9]*\\): .*/\\1/p' | head -n 1)\nsed \"s/PID/$id/g\" '%s'\n", reply)
	testexe.Write(t, exe, script)
	return exe
}

func TestThePlansSchemaGoesThroughTheRealModelRun(t *testing.T) {
	for _, c := range []struct{ name, reply, basis, sentence string }{
		{"a reply of the schema", `{"keep":[{"from":["PID"],"note":"","replaces":false,"reason":"new"}],"leave_out":[]}`, "judge", ""},
		{"a reply of another shape", `{"labels":[]}`, "text", "The fleet's model gave an answer that could not be used."},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			exe := claudeScript(t, c.reply)
			r.s.Judge = nil
			r.s.Choose = func(string) (judge.Choice, error) {
				return judge.Choice{Name: "claude", Exe: exe, JSONSchema: true}, nil
			}
			r.propose(proposed("bosun", "", "tests need tmux"))
			r.quiet()

			s := r.wantState("bosun", "", "ready")

			if s.Basis != c.basis || s.Error != c.sentence || !slices.Equal(addedNotes(s), []string{"tests need tmux"}) {
				t.Errorf("basis %q error %q adds %q", s.Basis, s.Error, addedNotes(s))
			}
		})
	}
}
