package ships

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/synctest"
	"time"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/usage"
)

type usageRig struct {
	s   *Service
	dir string
}

func newUsageRig(t *testing.T) *usageRig {
	t.Helper()
	home := t.TempDir()
	r := &usageRig{dir: filepath.Join(home, "outcomes")}
	w := newOutcomes(t, home)
	r.s = &Service{RiskAccepted: acceptAll,
		Host:     newTestHost("tmux", filepath.Join(home, "tmux.sock")),
		Outcomes: w,
		Launcher: &launcher.Launcher{Home: home, Config: func() *config.Config { return &config.Config{} }},
	}
	// Runs before the outcome log closes: a usage read still going would log through a finished test.
	t.Cleanup(r.s.settleWG.Wait)
	return r
}

func (r *usageRig) lines(t *testing.T) []map[string]any {
	t.Helper()
	r.s.Outcomes.Flush()
	files, _ := filepath.Glob(filepath.Join(r.dir, "*.jsonl"))
	var out []map[string]any
	for _, f := range files {
		b, _ := os.ReadFile(f)
		for _, l := range strings.Split(string(b), "\n") {
			if l == "" {
				continue
			}
			var m map[string]any
			if err := json.Unmarshal([]byte(l), &m); err != nil {
				t.Fatal(err)
			}
			out = append(out, m)
		}
	}
	return out
}

func count(recs []map[string]any, event string) int {
	n := 0
	for _, m := range recs {
		if m["event"] == event {
			n++
		}
	}
	return n
}

func (r *usageRig) settledCount(t *testing.T, event string, n int) []map[string]any {
	t.Helper()
	r.s.settleWG.Wait()
	recs := r.lines(t)
	if count(recs, event) < n {
		t.Fatalf("the settled log has %d %s records, want %d: %v", count(recs, event), event, n, recs)
	}
	return recs
}

func (r *usageRig) usageRecord(t *testing.T, recs []map[string]any) map[string]any {
	t.Helper()
	for _, m := range recs {
		if m["event"] == "usage" {
			return m
		}
	}
	t.Fatal("no usage record")
	return nil
}

func exitedShip(name string, opts map[string]string) sessionhost.Session {
	o := map[string]string{"name": name, "fleet": "work", "harness": "claude", "launched": "2026-11-11T10:00:00Z"}
	for k, v := range opts {
		o[k] = v
	}
	return sessionhost.Session{Name: name, Options: o, PaneDead: true, ExitStatus: 0, DeadTime: time.Date(2026, 11, 11, 10, 5, 0, 0, time.UTC)}
}

func ending1(sess sessionhost.Session) ending {
	return ending{sess: sess, end: &endState{}}
}

func figs() *usage.Figures {
	return &usage.Figures{Tokens: usage.Tokens{Input: 100, Output: 40, Reasoning: 10, CacheRead: 300, CacheWrite: 40},
		Money: &usage.Money{Amount: 0.25, Basis: usage.BasisEstimate}}
}

type claudeShipHost struct{ sessionhost.SessionHost }

func (claudeShipHost) Snapshot() ([]sessionhost.Session, map[string]bool) {
	return []sessionhost.Session{{Name: "a-1", Options: map[string]string{"name": "a-1", "fleet": "work", "harness": "claude"},
		Crew: []sessionhost.Crew{{Name: "mate", Harness: "codex"}, {Name: "scribe", Harness: "claude"}}}}, nil
}

func TestACodexBoatsKeyResolvesToItsShipsCodexLogin(t *testing.T) {
	t.Parallel()
	cfg := &config.Config{Fleets: []config.Fleet{{Key: "work", Harnesses: []config.Harness{
		{Name: "claude", Env: map[string]string{"CLAUDE_CONFIG_DIR": "/srv/claude"}},
		{Name: "codex", Env: map[string]string{"CODEX_HOME": "/srv/codex"}}}}}}
	s := &Service{Host: claudeShipHost{}, State: &state.Store{}, Launcher: &launcher.Launcher{Config: func() *config.Config { return cfg }}}
	for name, want := range map[string]string{
		"a-1/crew/mate":   config.IdentityDir("codex", map[string]string{"CODEX_HOME": "/srv/codex"}),
		"a-1/crew/scribe": config.IdentityDir("claude", map[string]string{"CLAUDE_CONFIG_DIR": "/srv/claude"}),
		"a-1/crew/gone":   "",
	} {
		if got := s.Login(name); got != want {
			t.Errorf("Login(%s) = %q, want the boat's own harness login %q", name, got, want)
		}
	}
}

func TestExitWritesOneUsageRecordBesideEnded(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{Own: figs()} }
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	recs := r.settledCount(t, "usage", 1)
	r.settledCount(t, "ended", 1)

	u := r.usageRecord(t, recs)
	if u["ship"] != "a-1" || u["fleet"] != "work" || u["harness"] != "claude" {
		t.Errorf("usage = %v, want ship a-1, fleet work, harness claude", u)
	}
	want := map[string]any{"input": 100.0, "output": 40.0, "reasoning": 10.0, "cache_read": 300.0, "cache_write": 40.0}
	if got, _ := u["tokens"].(map[string]any); len(got) != len(want) || got["input"] != want["input"] || got["output"] != want["output"] ||
		got["reasoning"] != want["reasoning"] || got["cache_read"] != want["cache_read"] || got["cache_write"] != want["cache_write"] {
		t.Errorf("tokens = %v, want %v", u["tokens"], want)
	}
	if m, _ := u["money"].(map[string]any); m["amount"] != 0.25 || m["basis"] != "estimate" || m["incomplete"] != false {
		t.Errorf("money = %v, want 0.25 estimate, not incomplete", u["money"])
	}
	if _, has := u["round"]; has {
		t.Errorf("usage = %v, a ship that was never woken has no round", u)
	}
}

func TestMooredRoundCarriesItsRoundNumber(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{Own: figs()} }
	r.s.queueEnded(ending1(exitedShip("a-1", map[string]string{"round": "2"})))
	if got := r.usageRecord(t, r.settledCount(t, "usage", 1))["round"]; got != 2.0 {
		t.Errorf("round = %v, want 2", got)
	}
}

// A retry of `ended` (a failed write, or a kill that queues it again) is the same exit.
func TestRetryOfEndedWritesNoSecondUsage(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	reads := make(chan struct{}, 8)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage {
		reads <- struct{}{}
		return ExitUsage{Own: figs()}
	}
	e := ending1(exitedShip("a-1", nil))
	r.s.queueEnded(e)
	r.s.queueEnded(e)
	r.settledCount(t, "ended", 2)
	if n := count(r.settledCount(t, "usage", 1), "usage"); n != 1 {
		t.Errorf("%d usage records after a retried ended, want 1", n)
	}
}

// Another exit of the same name (a new round, a relaunch) is a new exit with its own record.
func TestNextExitOfTheSameNameWritesItsOwnUsage(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{Own: figs()} }
	r.s.queueEnded(ending1(exitedShip("a-1", map[string]string{"round": "1"})))
	r.s.queueEnded(ending1(exitedShip("a-1", map[string]string{"round": "2", "launched": "2026-11-11T11:00:00Z"})))
	r.settledCount(t, "usage", 2)
}

// A transcript read that hangs must not hold `ended` back, and ended is not lost when it ends.
func TestSlowTranscriptReadDoesNotDelayEnded(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newUsageRig(t)
		release := make(chan struct{})
		r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { <-release; return ExitUsage{Own: figs()} }
		queued := make(chan struct{})
		go func() { r.s.queueEnded(ending1(exitedShip("a-1", nil))); close(queued) }()
		synctest.Wait()
		select {
		case <-queued:
		default:
			close(release)
			<-queued
			t.Fatal("queueEnded waited on the transcript read")
		}
		recs := r.lines(t)
		if n := count(recs, "ended"); n != 1 {
			t.Errorf("%d ended records while the transcript read is held, want 1", n)
		}
		if n := count(recs, "usage"); n != 0 {
			t.Errorf("usage written before its read returned: %d", n)
		}
		close(release)
		synctest.Wait() // the usage read has returned and its record is queued
		r.settledCount(t, "usage", 1)
	})
}

// settleWG is what Run and a test wait on for the work an exit started.
func TestSettlingWaitsForTheUsageRecordOfAnExit(t *testing.T) {
	t.Parallel()
	synctest.Test(t, func(t *testing.T) {
		r := newUsageRig(t)
		release := make(chan struct{})
		r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { <-release; return ExitUsage{Own: figs()} }
		r.s.queueEnded(ending1(exitedShip("a-1", nil)))
		settled := make(chan struct{})
		go func() { r.s.settleWG.Wait(); close(settled) }()
		synctest.Wait()
		select {
		case <-settled:
			close(release)
			synctest.Wait()
			t.Fatal("the service settled while the exit's usage read was still held")
		default:
		}
		close(release)
		<-settled
		if n := count(r.lines(t), "usage"); n != 1 {
			t.Errorf("%d usage records once settled, want 1", n)
		}
	})
}

func TestNoFiguresWritesNullsSoTheExitIsCounted(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{} }
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	u := r.usageRecord(t, r.settledCount(t, "usage", 1))
	if v, has := u["tokens"]; !has || v != nil {
		t.Errorf("tokens = %v, want null", v)
	}
	if v, has := u["money"]; !has || v != nil {
		t.Errorf("money = %v, want null", v)
	}
	if u["fleet"] != "work" || u["harness"] != "claude" {
		t.Errorf("usage = %v, want fleet and harness even without figures", u)
	}
}

func TestNoFiguresAsksTheLastLiveFigures(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{} }
	var asked string
	r.s.LastLive = func(session string) (usage.Figures, bool) {
		asked = session
		return usage.Figures{Tokens: usage.Tokens{Input: 7}, Money: &usage.Money{Amount: 0.5, Basis: usage.BasisEstimate}}, true
	}
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	u := r.usageRecord(t, r.settledCount(t, "usage", 1))
	if asked != "a-1" {
		t.Errorf("LastLive asked for %q, want a-1", asked)
	}
	if tk, _ := u["tokens"].(map[string]any); tk["input"] != 7.0 {
		t.Errorf("tokens = %v, want the live figures", u["tokens"])
	}
	if m, _ := u["money"].(map[string]any); m["amount"] != 0.5 {
		t.Errorf("money = %v, want the live figures", u["money"])
	}
}

func TestLastLiveIsNotAskedWhenTheTranscriptHasFigures(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{Own: figs()} }
	r.s.LastLive = func(string) (usage.Figures, bool) {
		t.Error("LastLive asked although the transcript had figures")
		return usage.Figures{}, false
	}
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	r.settledCount(t, "usage", 1)
}

func TestLastLiveWithNothingStillWritesNulls(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{} }
	r.s.LastLive = func(string) (usage.Figures, bool) { return usage.Figures{}, false }
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	if u := r.usageRecord(t, r.settledCount(t, "usage", 1)); u["tokens"] != nil || u["money"] != nil {
		t.Errorf("usage = %v, want null tokens and money", u)
	}
}

func TestCrewBoatsAreAddedAndListed(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	boat := usage.Figures{Tokens: usage.Tokens{Input: 20}, Money: &usage.Money{Amount: 0.25, Basis: usage.BasisEstimate}}
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage {
		return ExitUsage{Own: figs(), Crew: []usage.Boat{{Name: "scout", Harness: "claude", Figures: &boat}, {Name: "late", Harness: "claude"}}}
	}
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	u := r.usageRecord(t, r.settledCount(t, "usage", 1))
	if tk, _ := u["tokens"].(map[string]any); tk["input"] != 120.0 {
		t.Errorf("tokens = %v, want the crew's input added (120)", u["tokens"])
	}
	if m, _ := u["money"].(map[string]any); m["amount"] != 0.5 {
		t.Errorf("money = %v, want the crew's 0.25 added (0.5)", u["money"])
	}
	crew, _ := u["crew"].([]any)
	if len(crew) != 2 {
		t.Fatalf("crew = %v, want scout and late", u["crew"])
	}
	late := crew[1].(map[string]any)
	if late["name"] != "late" || late["tokens"] != nil || late["money"] != nil {
		t.Errorf("late = %v, want listed with null figures", late)
	}
}

// A ship killed before its transcript has figures still records what the status line last showed.
func TestKilledShipWithNoTranscriptRecordsTheLiveStoresFigures(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{} }
	now := time.Unix(1800000000, 0)
	store := usage.NewStore(func() time.Time { return now })
	store.SetFigures("a-1", "claude-session", usage.Figures{Tokens: usage.Tokens{Input: 7}, Money: &usage.Money{Amount: 0.5, Basis: usage.BasisEstimate}}, now)
	store.SetFigures("a-2", "other-session", usage.Figures{Tokens: usage.Tokens{Input: 99}, Money: &usage.Money{Amount: 9, Basis: usage.BasisEstimate}}, now)
	r.s.LastLive = store.LastLive
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	u := r.usageRecord(t, r.settledCount(t, "usage", 1))
	if tk, _ := u["tokens"].(map[string]any); tk["input"] != 7.0 {
		t.Errorf("tokens = %v, want this ship's live figures", u["tokens"])
	}
	if m, _ := u["money"].(map[string]any); m["amount"] != 0.5 {
		t.Errorf("money = %v, want this ship's live figures", u["money"])
	}
}

// Moored rounds and a new ship of an ended ship's name share the name: a record takes the live figures once.
func TestSecondRoundKilledWithNoFiguresRecordsNothingFromRoundOne(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{} }
	now := time.Unix(1800000000, 0)
	store := usage.NewStore(func() time.Time { return now })
	r.s.LastLive, r.s.ForgetLive = store.LastLive, store.Forget
	store.SetFigures("a-1", "round-1", usage.Figures{Tokens: usage.Tokens{Input: 7}, Money: &usage.Money{Amount: 0.5, Basis: usage.BasisEstimate}}, now)

	r.s.queueEnded(ending1(exitedShip("a-1", map[string]string{"round": "1"})))
	r.settledCount(t, "usage", 1)
	r.s.queueEnded(ending1(exitedShip("a-1", map[string]string{"round": "2"})))
	recs := r.settledCount(t, "usage", 2)

	var got []map[string]any
	for _, m := range recs {
		if m["event"] == "usage" {
			got = append(got, m)
		}
	}
	if m, _ := got[0]["money"].(map[string]any); m["amount"] != 0.5 {
		t.Errorf("round 1 money = %v, want its live figures", got[0]["money"])
	}
	if got[1]["money"] != nil || got[1]["tokens"] != nil {
		t.Errorf("round 2 = %v, want null figures, not round 1's", got[1])
	}
}

func TestEndedShipsLiveFiguresAreForgottenEvenWhenTheTranscriptHadFigures(t *testing.T) {
	t.Parallel()
	r := newUsageRig(t)
	r.s.UsageRead = func(context.Context, sessionhost.Session) ExitUsage { return ExitUsage{Own: figs()} }
	now := time.Unix(1800000000, 0)
	store := usage.NewStore(func() time.Time { return now })
	r.s.LastLive, r.s.ForgetLive = store.LastLive, store.Forget
	store.SetFigures("a-1", "s1", usage.Figures{Money: &usage.Money{Amount: 4, Basis: usage.BasisEstimate}}, now)
	r.s.queueEnded(ending1(exitedShip("a-1", nil)))
	r.settledCount(t, "usage", 1)
	if _, ok := store.LastLive("a-1"); ok {
		t.Error("the ended ship's live figures stayed for the next ship of the name")
	}
}

func TestAShipTmuxCollectedOnlyAfterAdmiralCameBackEndsAtItsLastSignOfLife(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		late     bool
		activity time.Time
		seen     string
		want     any
	}{
		"dated by tmux":                   {false, time.Date(2026, 11, 11, 10, 0, 2, 0, time.UTC), "", 300.0},
		"collected late":                  {true, time.Date(2026, 11, 11, 10, 0, 2, 0, time.UTC), "", 2.0},
		"collected late, no signs":        {true, time.Time{}, "", nil},
		"activity after the signal":       {true, time.Date(2026, 11, 11, 10, 9, 0, 0, time.UTC), "", 300.0},
		"seen alive and no hook":          {true, time.Time{}, "2026-11-11T10:00:07.5Z", 7.5},
		"seen alive after the last hook":  {true, time.Date(2026, 11, 11, 10, 0, 2, 0, time.UTC), "2026-11-11T10:00:07Z", 7.0},
		"seen alive before the last hook": {true, time.Date(2026, 11, 11, 10, 0, 9, 0, time.UTC), "2026-11-11T10:00:07Z", 9.0},
		"seen alive after the signal":     {true, time.Time{}, "2026-11-11T10:09:00Z", 300.0},
		"a seen stamp that is no time":    {true, time.Time{}, "soon", nil},
		"seen alive and tmux dated it":    {false, time.Time{}, "2026-11-11T10:00:07Z", 300.0},
	} {
		r := newUsageRig(t)
		sess := exitedShip("a-1", map[string]string{sessionhost.OptSeenAlive: c.seen})
		sess.ReapedLate, sess.Activity = c.late, c.activity
		r.s.queueEnded(ending1(sess))
		var got any = "no ended record"
		for _, m := range r.settledCount(t, "ended", 1) {
			if m["event"] == "ended" {
				got = m["duration_s"]
			}
		}
		if got != c.want {
			t.Errorf("%s: duration_s = %v, want %v", name, got, c.want)
		}
	}
}

func TestASeenAliveStampMovesOnlyWhenASecondHasPassedAndNeverOnADeadPane(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	for name, c := range map[string]struct {
		prev time.Time
		dead bool
		now  time.Time
		want time.Time
	}{
		"never stamped":             {time.Time{}, false, at, at},
		"under a second later":      {at, false, at.Add(900 * time.Millisecond), at},
		"a second later":            {at, false, at.Add(time.Second), at.Add(time.Second)},
		"a dead pane keeps it":      {at, true, at.Add(time.Minute), at},
		"a dead pane never stamped": {time.Time{}, true, at, time.Time{}},
	} {
		if got := seenAlive(c.prev, c.dead, c.now); !got.Equal(c.want) {
			t.Errorf("%s: seenAlive = %v, want %v", name, got, c.want)
		}
	}
}

func TestAPaneTmuxHasNotCollectedYetIsNotSeenRunning(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 11, 11, 10, 0, 0, 0, time.UTC)
	running := sessionhost.Session{Name: "a-1", Options: map[string]string{"launched": "2026-11-11T10:00:00Z"}}
	unreaped := running
	unreaped.Unreaped = true
	if got := baseline(running, at).Seen; !got.Equal(at) {
		t.Errorf("a running pane's Seen = %v, want %v", got, at)
	}
	if got := baseline(unreaped, at).Seen; !got.IsZero() {
		t.Errorf("an unreaped pane's Seen = %v, want none: it died before Admiral came back", got)
	}
}
