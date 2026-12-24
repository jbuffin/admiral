package ships

// The risk acceptance gate in admit: a Codex or Copilot ship launches or wakes only where the fleet's acceptance counts.

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/usage"
)

type riskRig struct {
	*mooredFixture
	risk  *riskaccept.Service
	store *riskaccept.Store
	asked []string
}

// riskFixture is a station that knows its host, with acceptance read from a real riskaccept service on the given platform.
func riskFixture(t *testing.T, platform string) *riskRig {
	t.Helper()
	r := &riskRig{mooredFixture: claimRig(t)}
	docks := []config.Harness{{Name: "claude"}, {Name: "codex"}, {Name: "copilot"}}
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Name: "Work", Harnesses: docks}, {Key: "home", Name: "Home", Harnesses: docks}}}
	r.s.Launcher.Config = func() *config.Config { return cfg }
	r.store = &riskaccept.Store{Home: r.home, Proven: func(string, string) bool { return true }}
	r.risk = &riskaccept.Service{Store: r.store, Platform: platform}
	r.s.RiskAccepted = func(fleet, harness string) (string, bool, error) {
		r.asked = append(r.asked, fleet+"/"+harness)
		st, err := r.risk.State(fleet, harness)
		return platform, st.Counts, err
	}
	return r
}

func (r *riskRig) accept(t *testing.T, fleet, harness string) {
	t.Helper()
	ids := []string{}
	for _, k := range riskaccept.Risks(harness, r.risk.Platform) {
		ids = append(ids, k.ID)
	}
	if _, err := r.store.Accept(fleet, harness, r.risk.Platform, ids, "1.0.0"); err != nil {
		t.Fatalf("Accept(%s, %s): %v", fleet, harness, err)
	}
}

// items are the risk_unaccepted items the Inbox shows, whichever way a close is stored.
func (r *riskRig) items(t *testing.T) []string {
	t.Helper()
	in := &inbox.Service{Home: r.home, Hub: server.NewHub()}
	in.Refresh()
	b, _ := json.Marshal(in.List())
	var all []struct{ ID, Kind string }
	if err := json.Unmarshal(b, &all); err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, it := range all {
		if it.Kind == "risk_unaccepted" {
			out = append(out, it.ID)
		}
	}
	return out
}

func (r *riskRig) launch(harness string, bot bool) *httptest.ResponseRecorder {
	body := `{"fleet":"work","harness":"` + harness + `","dir":` + strconv.Quote(r.home) + `,"skill":{"kind":"none"}}`
	req := httptest.NewRequest("POST", "/api/ships", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	if bot {
		req = req.WithContext(actor.WithFleet(context.Background(), "work"))
	}
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	return rec
}

func (r *riskRig) moorRisky(t *testing.T, name, harness, via string) string {
	t.Helper()
	session := strings.ToLower(name)
	rec := moor.Record{Name: name, Session: session, Fleet: "work", Harness: harness, Checkout: r.home, PRs: []string{prSeven},
		Via: via, Resume: resumeText, MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := moor.Write(r.home, rec); err != nil {
		t.Fatal(err)
	}
	return session
}

func wantRisk(t *testing.T, rec *httptest.ResponseRecorder, harness, platform, msg string) {
	t.Helper()
	wantRefusalBody(t, rec, map[string]string{"error": msg, "cause": "risk_unaccepted", "fleet": "work", "harness": harness, "platform": platform})
}

func notRisk(t *testing.T, rec *httptest.ResponseRecorder) {
	t.Helper()
	var got map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &got)
	if got["cause"] == "risk_unaccepted" {
		t.Errorf("response = %d %s, want a launch the gate let through", rec.Code, rec.Body)
	}
}

const (
	copilotMac = "Nobody has accepted Copilot's risks on this Mac in this fleet"
	codexMac   = "Nobody has accepted Codex's risks on this Mac in this fleet"
)

func TestAHandLaunchOfCopilotOrCodexWithoutAcceptanceIsRefusedWithTheRecordItNeedsAndLeavesNoItem(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	wantRisk(t, r.launch("copilot", false), "copilot", "darwin", copilotMac)
	wantRisk(t, r.launch("codex", false), "codex", "darwin", codexMac)
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v after hand launches, want none", got)
	}
	if got := r.records(t); len(got) != 0 {
		t.Errorf("moored records = %v, want nothing launched", got)
	}
}

func TestTheWindowsRefusalNamesThePC(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "windows")
	wantRisk(t, r.launch("copilot", false), "copilot", "windows", "Nobody has accepted Copilot's risks on this Windows PC in this fleet")
}

func TestAHandLaunchWithAcceptanceGetsPastTheGate(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.accept(t, "work", "copilot")
	notRisk(t, r.launch("copilot", false))
	if len(r.asked) == 0 || r.asked[0] != "work/copilot" {
		t.Errorf("the gate asked %v, want it to ask for work/copilot", r.asked)
	}
	wantRisk(t, r.launch("codex", false), "codex", "darwin", codexMac) // the acceptance is per harness
}

func TestClaudeIsNotGatedOnAnyPlatform(t *testing.T) {
	t.Parallel()
	for _, platform := range []string{"darwin", "windows", "linux"} {
		notRisk(t, riskFixture(t, platform).launch("claude", false))
	}
}

func TestALinuxLaunchOfCopilotOrCodexIsRefusedUntilTheFleetAcceptsTheLinuxRisks(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "linux")
	wantRisk(t, r.launch("copilot", false), "copilot", "linux", "Nobody has accepted Copilot's risks on this Linux machine in this fleet")
	wantRisk(t, r.launch("codex", false), "codex", "linux", "Nobody has accepted Codex's risks on this Linux machine in this fleet")
	r.accept(t, "work", "codex")
	notRisk(t, r.launch("codex", false))
	wantRisk(t, r.launch("copilot", false), "copilot", "linux", "Nobody has accepted Copilot's risks on this Linux machine in this fleet")
}

func TestWithNoCheckCopilotAndCodexAreRefusedAndClaudeIsNot(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.s.RiskAccepted = nil
	// The platform is the build's own with no check, so only the cause, fleet and harness are fixed here.
	wantRefusalBody(t, r.launch("copilot", false), map[string]string{"cause": "risk_unaccepted", "fleet": "work", "harness": "copilot"})
	wantRefusalBody(t, r.launch("codex", false), map[string]string{"cause": "risk_unaccepted", "fleet": "work", "harness": "codex"})
	notRisk(t, r.launch("claude", false))
}

func TestACheckThatCannotReadRefuses(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.s.RiskAccepted = func(fleet, harness string) (string, bool, error) {
		r.asked = append(r.asked, fleet+"/"+harness)
		return "darwin", true, os.ErrPermission
	}
	wantRisk(t, r.launch("copilot", false), "copilot", "darwin", copilotMac)
}

func TestAHandWakeOfACopilotShipWithoutAcceptanceGetsTheSameBodyAndNoItem(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	wantRisk(t, r.wake(session, `{}`), "copilot", "darwin", copilotMac)
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v after a hand wake, want none", got)
	}
}

func TestAHandWakeOfAShipAdmiralBotLaunchedIsStillAHandWake(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", actor.Via)
	wantRisk(t, r.wake(session, `{}`), "copilot", "darwin", copilotMac)
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v, want none: the engineer asked", got)
	}
}

func TestAHandWakeOfAShipARoutineLaunchedIsStillAHandWake(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	rec := moor.Record{Name: "Saltpaw", Session: session, Fleet: "work", Harness: "copilot", Checkout: r.home, PRs: []string{prSeven},
		Routine: "routine:r1", Commitment: "commitment:c1", Resume: resumeText, MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := moor.Write(r.home, rec); err != nil {
		t.Fatal(err)
	}
	wantRisk(t, r.wake(session, `{}`), "copilot", "darwin", copilotMac)
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v, want none: the engineer asked", got)
	}
}

func TestAnAnswerReviewRefusalCarriesTheBody(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	req := httptest.NewRequest("POST", "/api/ships/"+session+"/answer-review", strings.NewReader(`{"pr":"`+prSeven+`"}`))
	req.Header.Set("Content-Type", "application/json")
	rec := httptest.NewRecorder()
	r.mux.ServeHTTP(rec, req)
	wantRisk(t, rec, "copilot", "darwin", copilotMac)
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v after a hand answer, want none", got)
	}
}

func TestARereviewRefusalCarriesTheBody(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	rec := moor.Record{Name: "Saltpaw", Session: session, Fleet: "work", Harness: "copilot", Checkout: r.home, Skill: moor.Skill{Kind: "commodore"},
		PRs: []string{prSeven}, Reviewing: []string{prSeven}, MooredAt: time.Now().UTC().Truncate(time.Second)}
	if err := moor.Write(r.home, rec); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest("POST", "/api/ships/"+session+"/rereview", strings.NewReader(`{"url":"`+prSeven+`"}`))
	req.Header.Set("Content-Type", "application/json")
	out := httptest.NewRecorder()
	r.mux.ServeHTTP(out, req)
	wantRisk(t, out, "copilot", "darwin", copilotMac)
}

func TestAnAdmiralBotLaunchWithoutAcceptanceIsRefusedWithTheBodyAndPostsOneItemEvenAfterTwoRefusals(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	wantRisk(t, r.launch("copilot", true), "copilot", "darwin", copilotMac)
	wantRisk(t, r.launch("copilot", true), "copilot", "darwin", copilotMac)
	got := r.items(t)
	if len(got) != 1 || !strings.HasSuffix(got[0], "-copilot-darwin") {
		t.Errorf("Inbox items = %v, want exactly one risk_unaccepted item for work/copilot/darwin", got)
	}
}

func TestAFeedbackWakeWithoutAcceptanceIsRefusedAndPostsTheItem(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	for range 2 {
		_, lerr := r.s.FeedbackRound(context.Background(), session, prSeven, "fix the nit", moor.WakeState{})
		if lerr == nil || lerr.Cause != launcher.CauseRiskUnaccepted || lerr.Status != http.StatusConflict {
			t.Fatalf("FeedbackRound = %+v, want a 409 risk_unaccepted refusal", lerr)
		}
	}
	if got := r.items(t); len(got) != 1 {
		t.Errorf("Inbox items = %v, want exactly one after two refusals", got)
	}
}

func TestAcceptingThenLaunchingClosesTheOpenItem(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	wantRisk(t, r.launch("copilot", true), "copilot", "darwin", copilotMac)
	if len(r.items(t)) != 1 {
		t.Fatalf("Inbox items = %v, want the refusal's item", r.items(t))
	}
	r.accept(t, "work", "copilot")
	notRisk(t, r.launch("copilot", true))
	if got := r.items(t); len(got) != 0 {
		t.Errorf("Inbox items = %v after the launch got through, want the item closed", got)
	}
	if err := r.store.Withdraw("work", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}
	wantRisk(t, r.launch("copilot", true), "copilot", "darwin", copilotMac)
	if got := r.items(t); len(got) != 1 {
		t.Errorf("Inbox items = %v after a later lapse, want a fresh one", got)
	}
}

func TestWithdrawingLeavesTheShipListedAndGatesTheNextLaunchAndWake(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	r.accept(t, "work", "copilot")
	session := r.moorRisky(t, "Saltpaw", "copilot", "")
	if err := r.store.Withdraw("work", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.ship(t, "Saltpaw"); !ok {
		t.Error("the moored ship is gone after the withdrawal, want it listed")
	}
	wantRisk(t, r.launch("copilot", false), "copilot", "darwin", copilotMac)
	wantRisk(t, r.wake(session, `{}`), "copilot", "darwin", copilotMac)
}

func TestTheRiskRefusalComesBeforeAQuotaHold(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 11, 13, 12, 0, 0, 0, time.UTC)
	cfg := &config.Config{Fleets: fleets(t)}
	s := &Service{
		Host:         newTestHost("tmux", t.TempDir()+"/tmux.sock"),
		Launcher:     &launcher.Launcher{Home: guardedHome(t), Config: func() *config.Config { return cfg }},
		RiskAccepted: func(string, string) (string, bool, error) { return "darwin", false, nil },
	}
	s.Quota = usage.NewStore(func() time.Time { return now })
	s.Quota.SetQuota(s.dockConfig("work", "codex"), usage.Quota{
		Primary: &usage.Window{UsedPercent: 99, WindowMinutes: 300, ResetsAt: now.Add(time.Hour).Unix()},
	}, now)
	_, lerr := s.admit(launcher.Request{Fleet: "work", Harness: "codex", Unattended: true, Skill: launcher.Skill{Kind: "none"}})
	if lerr == nil || lerr.Cause != launcher.CauseRiskUnaccepted || lerr.Wait != "" {
		t.Errorf("refusal = %+v, want risk_unaccepted with no Wait, not the quota hold", lerr)
	}
}

func TestAnUnknownFleetOrDockIsNotAskedAboutAndPostsNoItem(t *testing.T) {
	t.Parallel()
	r := riskFixture(t, "darwin")
	for _, body := range []string{
		`{"fleet":"nowhere","harness":"copilot","dir":` + strconv.Quote(r.home) + `,"skill":{"kind":"none"}}`,
		`{"fleet":"work","harness":"/../../victim","dir":` + strconv.Quote(r.home) + `,"skill":{"kind":"none"}}`,
	} {
		req := httptest.NewRequest("POST", "/api/ships", strings.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		req = req.WithContext(actor.WithFleet(context.Background(), "work"))
		rec := httptest.NewRecorder()
		r.mux.ServeHTTP(rec, req)
		notRisk(t, rec)
		if rec.Code < 400 {
			t.Errorf("%s = %d %s, want a refusal for the unknown fleet or dock", body, rec.Code, rec.Body)
		}
	}
	if items := r.items(t); len(items) != 0 || len(r.asked) != 0 {
		t.Errorf("items %v, asked %v, want neither for a fleet or dock the config lacks", items, r.asked)
	}
}

func TestWhatNamesACommitmentLaunchByItsIssueAndCleansCallerText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name string
		req  launcher.Request
		want string
	}{
		{"a campaign child", launcher.Request{CommitmentKey: "commitment:c1", OrderID: "https://github.com/acme/campaign/issues/1/https://github.com/acme/widgets/issues/20"}, "https://github.com/acme/widgets/issues/20"},
		{"an issue with control characters", launcher.Request{Issues: []string{"https://github.com/acme/widgets/issues/20\u202e\nmore"}}, "https://github.com/acme/widgets/issues/20"},
		{"an AdmiralBot launch with only its text", launcher.Request{Text: "Tighten the api limits\nand add a test"}, "Tighten the api limits"},
		{"nothing to name", launcher.Request{}, "a ship"},
	} {
		if got := heldWhat(tc.req); got != tc.want {
			t.Errorf("%s: what = %q, want %q", tc.name, got, tc.want)
		}
	}
}
