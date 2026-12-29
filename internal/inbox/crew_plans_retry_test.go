package inbox_test

// Admiral tries a failed plan again by itself, a few times, and logs what failed.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/judge"
	"github.com/jbuffin/admiral/internal/testexe"
)

var retryWaits = []time.Duration{5 * time.Minute, 30 * time.Minute, 2 * time.Hour}

func broken(planCall) (judge.Reply, error) {
	return judge.Reply{}, errors.New("secret harness output")
}

// failing gives bosun the saved notes and one proposal, and lets its first plan fail.
func (r *planRig) failing(saved []string) planScope {
	r.t.Helper()
	r.fillScope("bosun", "", saved)
	r.judge.reply = broken
	r.propose(proposed("bosun", "", "tests need tmux"))
	r.quiet()
	r.judge.made()
	return r.scope("bosun", "")
}

// wantTries checks a scope that couldn't run; a wait of zero means Admiral will not try again by itself.
func (r *planRig) wantTries(s planScope, tries int, wait time.Duration) {
	r.t.Helper()
	if s.Cause != "not_run" || s.Tries != tries {
		r.t.Fatalf("cause %q tries %d, want not_run %d", s.Cause, s.Tries, tries)
	}
	switch {
	case wait == 0 && s.RetryAt != nil:
		r.t.Fatalf("retry_at = %v, want none", s.RetryAt)
	case wait != 0 && (s.RetryAt == nil || !s.RetryAt.Equal(r.clock.now().Add(wait))):
		r.t.Fatalf("retry_at = %v, want %v from now (%v)", s.RetryAt, wait, r.clock.now())
	}
}

// calls advances the clock, runs a pass and gives the model calls it made.
func (r *planRig) calls(after time.Duration) []string {
	r.clock.advance(after)
	r.check()
	return r.judge.made()
}

func TestAFailedPlanIsTriedAgainByItselfAndStopsAfterTheFourth(t *testing.T) {
	for _, c := range []struct {
		name, state string
		saved       []string
	}{
		{"with a text plan", "ready", []string{savedFact}},
		{"with no plan", "failed", fullScope(30)},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			first := r.failing(c.saved)
			r.wantTries(first, 1, retryWaits[0])

			for i, wait := range retryWaits {
				if got := r.calls(wait - time.Second); len(got) != 0 {
					t.Fatalf("try %d: model calls a second early = %v", i+2, got)
				}
				var during planScope
				r.judge.during = func(planCall) { during = scopeOf(t, r.reread(), "bosun", "") }
				if got := r.calls(time.Second); !slices.Equal(got, []string{"bosun/fleet"}) {
					t.Fatalf("try %d: model calls after %v = %v, want one", i+2, wait, got)
				}
				if during.State != c.state || during.Error != notRunSentence || during.Plan != first.Plan {
					t.Errorf("try %d, while it ran: %q %q plan %q, want %q and plan %q kept", i+2, during.State, during.Error, during.Plan, c.state, first.Plan)
				}
				var next time.Duration
				if i+1 < len(retryWaits) {
					next = retryWaits[i+1]
				}
				s := r.wantState("bosun", "", c.state)
				r.wantTries(s, i+2, next)
				if s.Plan != first.Plan {
					t.Errorf("try %d: plan = %q, want %q kept", i+2, s.Plan, first.Plan)
				}
			}
			if got := r.calls(24 * time.Hour); len(got) != 0 {
				t.Errorf("model calls a day after the fourth failure = %v", got)
			}
		})
	}
}

func TestAnAutomaticTryThatSucceedsEndsTheRetrying(t *testing.T) {
	r := newPlanRig(t)
	r.wantTries(r.failing([]string{savedFact}), 1, retryWaits[0])
	r.judge.reply = addAll

	if got := r.calls(retryWaits[0]); len(got) != 1 {
		t.Fatalf("model calls = %v, want one", got)
	}

	s := r.wantState("bosun", "", "ready")
	if s.Basis != "judge" || s.Error != "" || s.Cause != "" || s.Tries != 0 || s.RetryAt != nil {
		t.Errorf("basis %q error %q cause %q tries %d retry_at %v", s.Basis, s.Error, s.Cause, s.Tries, s.RetryAt)
	}
	if got := r.calls(24 * time.Hour); len(got) != 0 {
		t.Errorf("model calls after the success = %v", got)
	}
}

func TestTheCountOfTriesStartsOver(t *testing.T) {
	for _, c := range []struct {
		name   string
		change func(r *planRig)
		quiet  time.Duration
	}{
		{"with a new note", func(r *planRig) {
			r.propose(proposed("bosun", "", "the logs are in /var/log"))
			if s := r.wantState("bosun", "", "working"); s.Cause != "" || s.Tries != 0 || s.RetryAt != nil {
				r.t.Errorf("after the new note: cause %q tries %d retry_at %v", s.Cause, s.Tries, s.RetryAt)
			}
		}, 15 * time.Second},
		{"with a changed saved note", func(r *planRig) {
			r.fillScope("bosun", "", []string{savedFact, "- 2026-09-02 (run-old): edited by hand"})
			r.wantState("bosun", "", "working")
		}, 15 * time.Second},
		{"with Retry", func(r *planRig) {
			if code, body := r.postJSON("/api/inbox/_admiral/"+r.open().ID+"/crew-notes/retry", nil); code != 200 {
				r.t.Fatalf("retry = %d %v", code, body)
			}
			if s := r.wantState("bosun", "", "working"); s.Cause != "" || s.Tries != 0 || s.RetryAt != nil {
				r.t.Errorf("after Retry: cause %q tries %d retry_at %v", s.Cause, s.Tries, s.RetryAt)
			}
		}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.failing([]string{savedFact})
			r.calls(retryWaits[0])
			r.wantTries(r.scope("bosun", ""), 2, retryWaits[1])

			c.change(r)

			if got := r.calls(c.quiet); len(got) != 1 {
				t.Fatalf("model calls = %v, want one without waiting for the retry time", got)
			}
			r.wantTries(r.scope("bosun", ""), 1, retryWaits[0])
		})
	}
}

func TestANewNoteJustBeforeTheRetryTimeStillWaitsItsQuietTime(t *testing.T) {
	r := newPlanRig(t)
	r.wantTries(r.failing([]string{savedFact}), 1, retryWaits[0])
	r.clock.advance(retryWaits[0] - 5*time.Second)
	r.propose(proposed("bosun", "", "the logs are in /var/log"))

	if got := r.calls(5 * time.Second); len(got) != 0 {
		t.Fatalf("model calls at the old retry time = %v, want none", got)
	}
	if got := r.calls(10 * time.Second); len(got) != 1 {
		t.Errorf("model calls after the quiet time = %v, want one", got)
	}
}

// storeScopes rewrites the open item's scopes on disk, as an older Admiral would have left them.
func (r *planRig) storeScopes(errorOf map[string]string) {
	r.t.Helper()
	path := itemFile(r.home, r.open().ID)
	b, err := os.ReadFile(path)
	if err != nil {
		r.t.Fatal(err)
	}
	var item map[string]any
	if err := json.Unmarshal(b, &item); err != nil {
		r.t.Fatal(err)
	}
	for _, v := range item["crew_notes"].(map[string]any)["scopes"].([]any) {
		sc := v.(map[string]any)
		delete(sc, "cause")
		delete(sc, "tries")
		delete(sc, "retry_at")
		if why := errorOf[sc["member"].(string)]; why != "" {
			sc["error"] = why
		}
	}
	if b, err = json.Marshal(item); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, b, 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func TestAScopeThatFailedBeforeTriesWereCountedIsDueAtOnce(t *testing.T) {
	for name, saved := range map[string][]string{"with a text plan": {savedFact}, "with no plan": fullScope(30)} {
		t.Run(name, func(t *testing.T) {
			r := newPlanRig(t)
			r.failing(saved)
			r.storeScopes(nil)

			if got := r.calls(0); !slices.Equal(got, []string{"bosun/fleet"}) {
				t.Fatalf("model calls = %v, want one at once", got)
			}
			if s := r.scope("bosun", ""); s.Cause != "not_run" || s.RetryAt == nil {
				t.Errorf("cause %q retry_at %v, want not_run and a next try", s.Cause, s.RetryAt)
			}
		})
	}
}

func TestAStoredTooBigScopeIsNotTriedByItself(t *testing.T) {
	r := newPlanRig(t)
	var notes []any
	for _, m := range []string{"bosun", "cooper", "lookout"} {
		r.fillScope(m, "", []string{savedFact})
		notes = append(notes, proposed(m, "", "tests need tmux"))
	}
	r.judge.reply = broken
	r.propose(notes...)
	r.quiet()
	r.judge.made()
	r.storeScopes(map[string]string{
		"bosun":  "These notes are too many to plan together. Remove some saved notes on the Crew page, then Retry.",
		"cooper": "This note is too large to plan. Remove this item from the inbox to clear it.",
	})

	if got := r.calls(0); !slices.Equal(got, []string{"lookout/fleet"}) {
		t.Fatalf("model calls = %v, want only the scope that is not too big", got)
	}
	if got := r.calls(24 * time.Hour); !slices.Equal(got, []string{"lookout/fleet"}) {
		t.Errorf("model calls a day later = %v, want only lookout's", got)
	}
}

func TestARestartKeepsTheRetryTimeAndWakesForItByItself(t *testing.T) {
	r := newPlanRig(t)
	r.failing([]string{savedFact})
	// A scope due much later, so the loop arms a timer whether or not it waits for the retry.
	r.clock.advance(10 * time.Hour)
	r.propose(proposed("lookout", "", "reviews start with the diff"))
	r.clock.advance(-10 * time.Hour)
	r.judge.reply = addAll

	l := r.loop()

	w := <-r.clock.waits
	if w.d != retryWaits[0] {
		t.Fatalf("first wait after the restart = %v, want %v", w.d, retryWaits[0])
	}
	if len(l.called) != 0 {
		t.Fatal("the model was called before the retry time")
	}
	r.fire(w)
	if got := <-l.called; got != "bosun" {
		t.Errorf("model call for %q, want bosun", got)
	}
	l.waitReady(t, "bosun")
}

func TestTheTextPlanCanBeAcceptedWhileAnAutomaticTryRuns(t *testing.T) {
	r := newPlanRig(t)
	s := r.failing([]string{savedFact})
	id := r.open().ID
	r.judge.reply = addAll
	code := 0
	var body map[string]any
	r.judge.during = func(planCall) { code, body = r.accept(id, map[string]any{s.ID: s.Plan}, nil) }

	r.calls(retryWaits[0])

	if code == 0 {
		t.Fatal("no automatic try was made")
	}
	if code != 200 || body["answered"] != id {
		t.Errorf("accept = %d %v, want %s answered", code, body, id)
	}
}

func TestAcceptingThePlanARetryReplacedIsRefusedAndKeepsTheNewPlan(t *testing.T) {
	r := newPlanRig(t)
	old := r.failing([]string{savedFact})
	id := r.open().ID
	r.judge.reply = func(planCall) (judge.Reply, error) {
		return judge.Reply{Fields: map[string]any{"leave_out": []any{}, "keep": []any{map[string]any{
			"from": []any{"p1"}, "note": "tmux runs the tests", "replaces": false, "reason": "shorter"}}}}, nil
	}
	if code, body := r.postJSON("/api/inbox/_admiral/"+id+"/crew-notes/retry", nil); code != 200 {
		t.Fatalf("retry = %d %v", code, body)
	}
	r.check()
	r.judge.made()
	fresh := r.wantState("bosun", "", "ready")
	if fresh.Plan == old.Plan {
		t.Fatalf("the retry gave the same revision %q", fresh.Plan)
	}

	if code, body := r.accept(id, map[string]any{old.ID: old.Plan}, nil); code != 409 {
		t.Fatalf("accept of the old plan = %d %v, want 409", code, body)
	}

	if got := r.wantState("bosun", "", "ready"); got.Plan != fresh.Plan {
		t.Errorf("plan = %q, want the new %q kept", got.Plan, fresh.Plan)
	}
	if got := r.calls(time.Hour); len(got) != 0 {
		t.Errorf("model calls after the refusal = %v, want none", got)
	}
}

// unsavedTry makes bosun's automatic try with the inbox directory read-only, and leaves it so.
func (r *planRig) unsavedTry(reply func(planCall) (judge.Reply, error)) (dir string) {
	r.t.Helper()
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		r.t.Skip("a read-only directory does not stop this writer")
	}
	r.wantTries(r.failing([]string{savedFact}), 1, retryWaits[0])
	dir = filepath.Join(r.home, "inbox", inbox.AdmiralSession)
	r.t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })
	r.judge.reply = reply
	r.judge.during = func(planCall) {
		if err := testexe.ChmodDir(dir, 0o500); err != nil {
			r.t.Error(err)
		}
	}
	if got := r.calls(retryWaits[0]); len(got) != 1 {
		r.t.Fatalf("model calls = %v, want one", got)
	}
	return dir
}

var tryReplies = []struct {
	name  string
	reply func(planCall) (judge.Reply, error)
}{{"the model fails again", broken}, {"the model answers", addAll}}

func TestAFailedTryThatCannotBeSavedIsStillCounted(t *testing.T) {
	for _, c := range tryReplies {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			dir := r.unsavedTry(c.reply)
			if err := testexe.ChmodDir(dir, 0o700); err != nil {
				t.Fatal(err)
			}
			r.judge.reply = broken

			if got := r.calls(time.Minute); len(got) != 0 {
				t.Fatalf("model calls a minute after the unsaved try = %v, want none", got)
			}
			if got := r.calls(retryWaits[1] - time.Minute); len(got) != 1 {
				t.Fatalf("model calls at the next retry time = %v, want one", got)
			}
			r.wantTries(r.scope("bosun", ""), 3, retryWaits[2])
		})
	}
}

func TestATryWhoseSaveKeepsFailingStopsAfterTheFourth(t *testing.T) {
	for _, c := range tryReplies {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.unsavedTry(c.reply)

			out := stderrDuring(t, func() {
				for i, wait := range retryWaits[1:] {
					if got := r.calls(time.Minute); len(got) != 0 {
						t.Fatalf("model calls a minute after try %d = %v, want none", i+2, got)
					}
					if got := r.calls(wait - time.Minute); len(got) != 1 {
						t.Fatalf("model calls %v after try %d = %v, want one", wait, i+2, got)
					}
				}
				if got := r.calls(24 * time.Hour); len(got) != 0 {
					t.Errorf("model calls a day after the fourth try = %v", got)
				}
			})

			if !strings.Contains(out, "permission denied") || strings.Contains(out, r.home) {
				t.Errorf("stderr = %q, want the cause and no path", out)
			}
		})
	}
}

func TestASavedPlanIsNotTriedAgainWhenOnlyItsQueueEntryCannotBeWritten(t *testing.T) {
	if runtime.GOOS == "windows" || os.Geteuid() == 0 {
		t.Skip("a read-only directory does not stop this writer")
	}
	r := newPlanRig(t)
	r.failing([]string{savedFact})
	other := heldMembers[1]
	r.fillScope(other, "", []string{savedFact})
	r.clock.advance(retryWaits[0])
	r.propose(proposed(other, "", "tests need tmux"))
	queues, err := filepath.Glob(filepath.Join(r.home, "crew-check", "*"))
	if err != nil || len(queues) != 1 {
		t.Fatalf("queue directories = %v %v, want one", queues, err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(queues[0], 0o700) })
	r.judge.reply = addAll
	r.judge.during = func(planCall) {
		if err := testexe.ChmodDir(queues[0], 0o500); err != nil {
			t.Error(err)
		}
	}
	if got := r.calls(0); !slices.Equal(got, []string{"bosun/fleet"}) {
		t.Fatalf("model calls = %v, want bosun's try alone", got)
	}
	r.wantState("bosun", "", "ready")
	if err := testexe.ChmodDir(queues[0], 0o700); err != nil {
		t.Fatal(err)
	}

	if got := r.calls(retryWaits[1]); !slices.Equal(got, []string{other + "/fleet"}) {
		t.Errorf("model calls = %v, want the new note's scope alone", got)
	}
}

func TestAutomaticTriesComeAfterEveryOtherDueScope(t *testing.T) {
	r := newPlanRig(t)
	r.failing([]string{savedFact})
	r.clock.advance(retryWaits[0])
	h := &heldPlans{planRig: r, started: make(chan string, 8), gates: map[string]chan struct{}{"bosun": make(chan struct{})}}
	var notes []any
	for _, m := range heldMembers[1:] {
		h.fillScope(m, "", []string{savedFact})
		h.gates[m] = make(chan struct{})
		notes = append(notes, proposed(m, "", "tests need tmux"))
	}
	h.propose(notes...)
	h.hold()
	h.clock.advance(15 * time.Second)
	done := h.pass(context.Background())

	first := []string{<-h.started, <-h.started, <-h.started}
	for _, g := range h.gates {
		close(g)
	}
	<-done

	slices.Sort(first)
	if !slices.Equal(first, heldMembers[1:]) {
		t.Errorf("first three calls = %v, want the new notes' %v", first, heldMembers[1:])
	}
	select {
	case m := <-h.started:
		if m != "bosun" {
			t.Errorf("fourth call for %q, want bosun's automatic try", m)
		}
	default:
		t.Error("no automatic try was made")
	}
}

func TestEachFailedCallAndEachFailedScopeIsLoggedWithoutAnyNoteText(t *testing.T) {
	failure := func(kind judge.FailureKind) func(planCall) (judge.Reply, error) {
		return func(planCall) (judge.Reply, error) {
			return judge.Reply{}, &judge.Failure{Kind: kind, Detail: "secret detail"}
		}
	}
	for _, c := range []struct {
		name, kind, cause string
		reply             func(planCall) (judge.Reply, error)
		noChoice          bool
		lines             int
	}{
		{"the call timed out", "timeout", "timeout", failure(judge.KindTimeout), false, 2},
		{"the budget ran out", "budget spent", "budget", failure(judge.KindBudgetSpent), false, 2},
		{"the model couldn't run", "not run", "not_run", broken, false, 2},
		{"there is no model to choose", "not run", "not_run", broken, true, 2},
		{"three replies could not be parsed", "bad reply", "unusable", failure(judge.KindBadReply), false, 4},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newPlanRig(t)
			r.saveOne()
			r.judge.reply = c.reply
			if c.noChoice {
				r.s.Choose = func(string) (judge.Choice, error) { return judge.Choice{}, errors.New("secret settings path") }
			}
			r.propose(proposed("bosun", "", "tests need tmux"))
			id, scope := r.open().ID, r.scope("bosun", "").ID

			out := stderrDuring(t, r.quiet)

			lines := strings.Split(strings.TrimSuffix(out, "\n"), "\n")
			if out == "" || len(lines) != c.lines {
				t.Fatalf("stderr = %q, want %d lines", out, c.lines)
			}
			for i, line := range lines {
				want := "model call failed: " + c.kind
				if i == len(lines)-1 {
					want = "no plan: " + c.cause
				}
				if !strings.HasPrefix(line, "admiral: ") || !strings.Contains(line, id) || !strings.Contains(line, scope) || !strings.Contains(line, want) {
					t.Errorf("line %q, want the item %s, the scope %s and %q", line, id, scope, want)
				}
				for _, private := range []string{"secret", "tests need tmux", "make builds it"} {
					if strings.Contains(line, private) {
						t.Errorf("line %q holds %q", line, private)
					}
				}
			}
		})
	}
}
