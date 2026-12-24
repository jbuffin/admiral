// Tests for `admiral github prs` and `admiral github limit` against a fake gh.
package cli

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode"
)

// linesFor are the lines of out that name url, so pull/1 never matches pull/10.
func linesFor(out, url string) []string {
	re := regexp.MustCompile(regexp.QuoteMeta(url) + `(\D|$)`)
	var found []string
	for _, l := range strings.Split(out, "\n") {
		if re.MatchString(l) {
			found = append(found, l)
		}
	}
	return found
}

func lineFor(t *testing.T, r ghRun, url string) string {
	t.Helper()
	found := linesFor(r.out, url)
	if len(found) != 1 {
		t.Fatalf("%d lines for %s, want 1; exit %d, out %q, said %q", len(found), url, r.code, r.out, r.says())
	}
	return found[0]
}

func nonEmptyLines(s string) []string {
	return slices.DeleteFunc(strings.Split(s, "\n"), func(l string) bool { return strings.TrimSpace(l) == "" })
}

func wantIn(t *testing.T, what, got string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(got, w) {
			t.Errorf("%s does not say %q: %q", what, w, got)
		}
	}
}

func wantNotIn(t *testing.T, what, got string, banned ...string) {
	t.Helper()
	for _, w := range banned {
		if strings.Contains(got, w) {
			t.Errorf("%s says %q: %q", what, w, got)
		}
	}
}

func wantExit(t *testing.T, r ghRun, code int) {
	t.Helper()
	if r.code != code {
		t.Errorf("exit %d, want %d; out %q, said %q", r.code, code, r.out, r.says())
	}
}

func jsonPRs(t *testing.T, r ghRun) []map[string]any {
	t.Helper()
	var got []map[string]any
	if err := json.Unmarshal([]byte(r.out), &got); err != nil {
		t.Fatalf("stdout is not one JSON array: %v; exit %d, out %q, said %q", err, r.code, r.out, r.says())
	}
	return got
}

// wantReads checks how many PRs each batched request asked for.
func wantReads(t *testing.T, f *ghFake, sizes ...int) {
	t.Helper()
	got := []int{}
	for _, urls := range f.asked() {
		got = append(got, len(urls))
	}
	if !slices.Equal(got, sizes) {
		t.Errorf("PRs per request = %v, want %v", got, sizes)
	}
}

func wantWaits(t *testing.T, f *ghFake, want ...time.Duration) {
	t.Helper()
	if got := f.clock.waited(); !slices.Equal(got, want) {
		t.Errorf("waits = %v, want %v", got, want)
	}
}

func wantElapsed(t *testing.T, f *ghFake, low, high time.Duration) {
	t.Helper()
	if got := f.clock.elapsed(); got < low || got > high {
		t.Errorf("waited %v in all (%v), want %v to %v", got, f.clock.waited(), low, high)
	}
}

func TestGitHubPRsReadsAllInOneRequestAndPrintsALineEachInTheOrderGiven(t *testing.T) {
	f := newGHFake(t)
	draft := pendingPR()
	draft.draft, draft.head, draft.base, draft.sha = true, "feat/two", "feat/one", "beefbee0123456789abcdef0123456789abcdef0"
	draft.mergeable = "CONFLICTING"
	draft.mergeState = "DIRTY"
	second, first := f.pr(12, draft), f.pr(7, greenPR())

	r := f.run("prs", second, first)

	wantExit(t, r, 0)
	wantReads(t, f, 2)
	lines := nonEmptyLines(r.out)
	if len(lines) != 2 || len(linesFor(lines[0], second)) != 1 || len(linesFor(lines[1], first)) != 1 {
		t.Fatalf("out = %q, want one line each for %s then %s", r.out, second, first)
	}
	wantIn(t, "the draft's line", lines[0], "OPEN", "draft", "feat/two", "feat/one", "beefbee", "CONFLICTING", "DIRTY", "PENDING", "build")
	wantIn(t, "the ready line", lines[1], "OPEN", "feat/one", "main", "a1b2c3d", "MERGEABLE", "CLEAN", "SUCCESS")
	wantNotIn(t, "the draft's line", lines[0], "beefbee0123456789abcdef0123456789abcdef0")
	wantNotIn(t, "the ready line", lines[1], "draft", "build", "a1b2c3d4e5f60718293a4b5c6d7e8f9001122334")
}

func TestGitHubPRsPrintsTheSameAsAJSONArray(t *testing.T) {
	f := newGHFake(t)
	p := redPR()
	p.draft = true
	p.checks = []ghCheck{checkRun("lint", "CANCELLED"), checkRun("e2e", "QUEUED")}
	red, green := f.pr(7, p), f.pr(8, greenPR())

	r := f.run("prs", "--json", red, green)

	wantExit(t, r, 0)
	got := jsonPRs(t, r)
	if len(got) != 2 {
		t.Fatalf("got %d entries, want 2: %s", len(got), r.out)
	}
	for key, want := range map[string]any{"url": red, "state": "OPEN", "isDraft": true, "headRefName": "feat/one", "baseRefName": "main",
		"mergeable": "MERGEABLE", "mergeStateStatus": "BLOCKED", "statusCheckRollup": "FAILURE"} {
		if got[0][key] != want {
			t.Errorf("%s = %v, want %v", key, got[0][key], want)
		}
	}
	if sha, _ := got[0]["headRefOid"].(string); !strings.HasPrefix(sha, "a1b2c3d") {
		t.Errorf("headRefOid = %v, want the head commit", got[0]["headRefOid"])
	}
	wantIn(t, "failingChecks", fmt.Sprint(got[0]["failingChecks"]), "lint", "CANCELLED")
	wantIn(t, "pendingChecks", fmt.Sprint(got[0]["pendingChecks"]), "e2e")
	if got[1]["url"] != green || got[1]["statusCheckRollup"] != "SUCCESS" {
		t.Errorf("second entry = %v, want %s with SUCCESS", got[1], green)
	}
}

func TestGitHubPRsReadsFreshEveryTime(t *testing.T) {
	f := newGHFake(t)
	u := f.pr(7, pendingPR(), greenPR())

	first := f.run("prs", u)
	second := f.run("prs", u)

	wantIn(t, "the first read", lineFor(t, first, u), "PENDING")
	wantIn(t, "the second read", lineFor(t, second, u), "SUCCESS")
	wantReads(t, f, 1, 1)
}

func TestGitHubPRsSplitsOnlyPastThirty(t *testing.T) {
	for _, c := range []struct {
		prs   int
		sizes []int
	}{{30, []int{30}}, {31, []int{30, 1}}} {
		t.Run(fmt.Sprint(c.prs), func(t *testing.T) {
			f := newGHFake(t)
			args := []string{"prs"}
			for n := 1; n <= c.prs; n++ {
				args = append(args, f.pr(n, greenPR()))
			}

			r := f.run(args...)

			wantExit(t, r, 0)
			wantReads(t, f, c.sizes...)
			lines := nonEmptyLines(r.out)
			if len(lines) != c.prs {
				t.Fatalf("%d lines, want %d: %q", len(lines), c.prs, r.out)
			}
			for i, u := range args[1:] {
				if len(linesFor(lines[i], u)) != 1 {
					t.Errorf("line %d = %q, want %s", i, lines[i], u)
				}
			}
		})
	}
}

func TestGitHubPRsGivesAPRGitHubCannotFindItsOwnLineAndStillPrintsTheOthers(t *testing.T) {
	f := newGHFake(t)
	gonePR := f.pr(1, ghPR{missing: "pr"})
	goneRepo := f.pr(2, ghPR{missing: "repo"})
	good := f.pr(3, greenPR())

	r := f.run("prs", gonePR, goneRepo, good)

	wantExit(t, r, 1)
	wantIn(t, "the missing PR's line", lineFor(t, r, gonePR), "not found")
	wantIn(t, "the missing repository's line", lineFor(t, r, goneRepo), "not found")
	wantIn(t, "the good line", lineFor(t, r, good), "SUCCESS")
}

func TestGitHubPRsPrintsAnotherErrorOnItsPRsLine(t *testing.T) {
	for _, at := range []string{"", "statusCheckRollup"} {
		t.Run("at "+at, func(t *testing.T) {
			f := newGHFake(t)
			p := greenPR()
			p.refused, p.refusedAt = "Resource not accessible by integration", at
			bad, good := f.pr(1, p), f.pr(2, greenPR())

			r := f.run("prs", bad, good)

			wantExit(t, r, 1)
			line := lineFor(t, r, bad)
			wantIn(t, "the refused PR's line", line, "Resource not accessible by integration")
			wantNotIn(t, "the refused PR's line", line, "SUCCESS")
			wantIn(t, "the good line", lineFor(t, r, good), "SUCCESS")
			wantWaits(t, f)
		})
	}
}

func TestGitHubPRsNamesEveryCheckThatKeepsGitHubFromGreen(t *testing.T) {
	f := newGHFake(t)
	p := redPR()
	p.checks = []ghCheck{
		checkRun("unit", "FAILURE"), checkRun("canceled-run", "CANCELLED"), checkRun("old-run", "STALE"),
		checkRun("approval", "ACTION_REQUIRED"), checkRun("slow", "TIMED_OUT"), checkRun("boot", "STARTUP_FAILURE"),
		commitStatus("ci/legacy", "ERROR"), checkRun("twice", "SUCCESS"), checkRun("twice", "CANCELLED"),
		checkRun("quiet", "NEUTRAL"), checkRun("skipper", "SKIPPED"), checkRun("fine", "SUCCESS"), commitStatus("ci/ok", "SUCCESS"),
		checkRun("running", "IN_PROGRESS"), checkRun("waiting-run", "WAITING"), commitStatus("ci/slow", "PENDING"), commitStatus("ci/expected", "EXPECTED"),
	}
	u := f.pr(7, p)

	r := f.run("prs", u)

	wantExit(t, r, 0)
	line := lineFor(t, r, u)
	wantIn(t, "the line", line, "FAILURE", "unit", "canceled-run", "CANCELLED", "old-run", "STALE", "approval", "ACTION_REQUIRED",
		"slow", "TIMED_OUT", "boot", "STARTUP_FAILURE", "ci/legacy", "ERROR", "twice", "running", "waiting-run", "ci/slow", "ci/expected")
	wantNotIn(t, "the line", line, "quiet", "skipper", "fine", "ci/ok")
}

func TestGitHubPRsSaysWhenCheckNamesAreCut(t *testing.T) {
	f := newGHFake(t)
	many := redPR()
	many.checks = nil
	for i := range 100 {
		many.checks = append(many.checks, checkRun(fmt.Sprintf("job-%03d", i), "SUCCESS"))
	}
	whole := many
	whole.rollup, whole.mergeState = "SUCCESS", "CLEAN"
	many.checks = append(slices.Clone(many.checks), checkRun("job-100", "FAILURE"))
	long, exact := f.pr(1, many), f.pr(2, whole)

	r := f.run("prs", long, exact)

	wantExit(t, r, 0)
	wantIn(t, "the long PR's line", lineFor(t, r, long), "FAILURE", "cut")
	wantNotIn(t, "the line of a PR with 100 checks", lineFor(t, r, exact), "cut")

	got := jsonPRs(t, f.run("prs", "--json", long, exact))
	if got[0]["checkNamesCut"] != true || got[1]["checkNamesCut"] == true {
		t.Errorf("checkNamesCut = %v and %v, want true and false", got[0]["checkNamesCut"], got[1]["checkNamesCut"])
	}
}

func TestGitHubPRsRemovesControlCharactersFromGitHubsText(t *testing.T) {
	f := newGHFake(t)
	p := redPR()
	p.head, p.base = "feat/\x1b[31mred", "main\r\x07"
	p.checks = []ghCheck{checkRun("build\n\x1b]0;owned\x07\u009b2J", "FAILURE")}
	refused := greenPR()
	refused.refused = "no\naccess\x1b[2J"
	a, b := f.pr(1, p), f.pr(2, refused)

	r := f.run("prs", a, b)

	wantExit(t, r, 1)
	if lines := nonEmptyLines(r.out); len(lines) != 2 {
		t.Fatalf("%d lines, want one per PR: %q", len(lines), r.out)
	}
	clean := func(s string) bool {
		return !strings.ContainsFunc(s, func(c rune) bool { return c != '\n' && c != '\t' && unicode.IsControl(c) })
	}
	if !clean(r.out) || !clean(r.errOut) {
		t.Errorf("control characters printed: out %q, stderr %q", r.out, r.errOut)
	}
	wantIn(t, "the line", lineFor(t, r, a), "red", "build", "owned")

	for _, pr := range jsonPRs(t, f.run("prs", "--json", a, b)) {
		for key, v := range pr {
			if s := fmt.Sprint(v); strings.ContainsFunc(s, unicode.IsControl) {
				t.Errorf("JSON %s holds control characters: %q", key, s)
			}
		}
	}
}

func TestGitHubRefusesBadArgumentsBeforeAskingGitHub(t *testing.T) {
	const good = "https://github.com/acme/widgets/pull/7"
	for name, args := range map[string][]string{
		"no subcommand":       {},
		"unknown subcommand":  {"merge", good},
		"no URL":              {"prs"},
		"another host":        {"prs", good, "https://github.example.com/acme/widgets/pull/8"},
		"a quote in owner":    {"prs", good, `https://github.com/ac"me/widgets/pull/8`},
		"a brace in the repo": {"prs", good, "https://github.com/acme/widg{ets/pull/8"},
		"an issue URL":        {"prs", good, "https://github.com/acme/widgets/issues/8"},
		"a tail":              {"prs", good, "https://github.com/acme/widgets/pull/8) { x"},
		"a short interval":    {"prs", "--watch", "--interval", "29", good},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			f.pr(7, greenPR())

			r := f.run(args...)

			wantExit(t, r, 2)
			if n := len(f.ghCalls()); n != 0 {
				t.Errorf("gh was called %d times, want 0", n)
			}
		})
	}
}

func TestGitHubRunsGhWithItsOwnSignInAndOnlyReads(t *testing.T) {
	f := newGHFake(t)
	signIn := []string{"GH_TOKEN=fake-token-work-2", "GITHUB_TOKEN=fake-token-work-3", "GH_ENTERPRISE_TOKEN=fake-token-work-4"}
	for _, kv := range signIn {
		name, value, _ := strings.Cut(kv, "=")
		t.Setenv(name, value)
	}
	f.prRefusals = []ghRefusal{hourly}
	u := f.pr(7, greenPR())

	r := f.run("prs", u)

	wantExit(t, r, 0)
	calls := f.ghCalls()
	if len(calls) < 3 {
		t.Fatalf("%d gh calls, want the refused read, the limit and the read again", len(calls))
	}
	for _, c := range calls {
		for _, kv := range signIn {
			if !slices.Contains(c.Env, kv) {
				t.Errorf("gh %v ran without %s", c.Args[:2], strings.Split(kv, "=")[0])
			}
		}
		if c.Args[0] != "api" || c.Args[1] != "graphql" || strings.Contains(strings.Join(c.Args, " "), "mutation") {
			t.Errorf("gh call %v, want only GraphQL reads", c.Args)
		}
	}
}

func TestGitHubWatchRereadsAllTogetherUntilNothingIsPending(t *testing.T) {
	f := newGHFake(t)
	settled, moving := f.pr(1, greenPR()), f.pr(2, pendingPR(), pendingPR(), greenPR())

	r := f.run("prs", "--watch", settled, moving)

	wantExit(t, r, 0)
	wantReads(t, f, 2, 2, 2)
	wantWaits(t, f, time.Minute, time.Minute)
	if n := len(linesFor(r.out, settled)); n < 1 || n > 2 {
		t.Errorf("%d lines for the PR that never changed, want at most its first look and the table: %q", n, r.out)
	}
	if n := len(linesFor(r.out, moving)); n < 2 || n > 3 {
		t.Errorf("%d lines for the PR that changed once, want no line for the unchanged look: %q", n, r.out)
	}
	lines := nonEmptyLines(r.out)
	if len(lines) < 2 {
		t.Fatalf("out = %q, want a final table", r.out)
	}
	for i, u := range []string{settled, moving} {
		last := lines[len(lines)-2+i]
		if len(linesFor(last, u)) != 1 || !strings.Contains(last, "SUCCESS") {
			t.Errorf("final table line %d = %q, want %s with SUCCESS", i, last, u)
		}
	}
}

func TestGitHubWatchTakesAnIntervalOfThirtyOrMore(t *testing.T) {
	f := newGHFake(t)
	u := f.pr(1, pendingPR(), greenPR())

	r := f.run("prs", "--watch", "--interval", "30", u)

	wantExit(t, r, 0)
	wantWaits(t, f, 30*time.Second)
}

func TestGitHubWatchFinishes(t *testing.T) {
	unknown := greenPR()
	unknown.mergeable, unknown.mergeState = "UNKNOWN", "UNKNOWN"
	failingButRunning := redPR()
	failingButRunning.checks = []ghCheck{checkRun("unit", "FAILURE"), checkRun("e2e", "IN_PROGRESS")}
	hidden := redPR()
	hidden.checks = []ghCheck{checkRun("unit", "FAILURE")}
	for i := range 99 {
		hidden.checks = append(hidden.checks, checkRun(fmt.Sprintf("job-%02d", i), "SUCCESS"))
	}
	hiddenDone := hidden
	hidden.checks = append(slices.Clone(hidden.checks), checkRun("late", "QUEUED"))
	hiddenDone.checks = append(slices.Clone(hiddenDone.checks), checkRun("late", "SUCCESS"))
	hiddenStatus := hiddenDone
	hiddenStatus.checks = append(slices.Clone(hiddenDone.checks[:100]), commitStatus("ci/late", "PENDING"))
	merged := redPR()
	merged.state, merged.mergeable = "MERGED", "UNKNOWN"
	merged.checks = []ghCheck{checkRun("e2e", "IN_PROGRESS")}
	closed := barePR()
	closed.state = "CLOSED"

	for _, c := range []struct {
		name  string
		looks []ghPR
		reads int
		code  int
		says  string
	}{
		{"all green at once", []ghPR{greenPR()}, 1, 0, "SUCCESS"},
		{"a failed check", []ghPR{pendingPR(), redPR()}, 2, 1, "FAILURE"},
		{"a failure with a check still running", []ghPR{failingButRunning, redPR()}, 2, 1, "FAILURE"},
		{"a check run pending past the first 100", []ghPR{hidden, hiddenDone}, 2, 1, "FAILURE"},
		{"a status pending past the first 100", []ghPR{hiddenStatus, hiddenDone}, 2, 1, "FAILURE"},
		{"no checks, ever", []ghPR{barePR()}, 3, 0, "MERGEABLE"},
		{"checks that turn up after the first look", []ghPR{barePR(), pendingPR(), greenPR()}, 3, 0, "SUCCESS"},
		{"checks that turn up on the third look", []ghPR{barePR(), barePR(), redPR()}, 3, 1, "FAILURE"},
		{"mergeability GitHub never works out", []ghPR{unknown}, 6, 0, "UNKNOWN"},
		{"mergeability worked out on the second look", []ghPR{unknown, greenPR()}, 2, 0, "MERGEABLE"},
		{"a merged PR, whatever its checks", []ghPR{merged}, 1, 0, "MERGED"},
		{"a closed PR", []ghPR{closed}, 1, 0, "CLOSED"},
		{"a PR GitHub cannot find", []ghPR{{missing: "pr"}}, 1, 1, "not found"},
		{"a PR GitHub refuses", []ghPR{{refused: "Resource not accessible"}}, 1, 1, "Resource not accessible"},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGHFake(t)
			u := f.pr(1, c.looks...)

			r := f.run("prs", "--watch", u)

			wantExit(t, r, c.code)
			if n := len(f.asked()); n != c.reads {
				t.Errorf("%d reads, want %d", n, c.reads)
			}
			lines := linesFor(r.out, u)
			if len(lines) == 0 || !strings.Contains(lines[len(lines)-1], c.says) {
				t.Errorf("last line = %q, want it to say %q", lines, c.says)
			}
		})
	}
}

func TestGitHubWatchExitsOneWhenAnyPRFailedOrIsMissing(t *testing.T) {
	for name, other := range map[string]ghPR{"failed": redPR(), "missing": {missing: "pr"}} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			bad, slow := f.pr(1, other), f.pr(2, pendingPR(), greenPR())

			r := f.run("prs", "--watch", bad, slow)

			wantExit(t, r, 1)
			wantReads(t, f, 2, 2)
			lines := linesFor(r.out, slow)
			if len(lines) == 0 || !strings.Contains(lines[len(lines)-1], "SUCCESS") {
				t.Errorf("the other PR's lines = %q, want it watched to SUCCESS", lines)
			}
		})
	}
}

func TestGitHubWatchRetriesAFailedReadAtTheNextInterval(t *testing.T) {
	bad := ghRefusal{"-", "HTTP 502: Bad Gateway"}
	through := ghRefusal{}
	for _, c := range []struct {
		name     string
		refusals []ghRefusal
		code     int
		reads    int
	}{
		{"a good read starts the count again", []ghRefusal{through, bad, bad, through, bad, bad}, 0, 7},
		{"the third failure in a row ends the watch", []ghRefusal{through, bad, bad, bad}, 1, 4},
		{"a limit refusal is not one of the three", []ghRefusal{through, bad, bad, hourly}, 0, 5},
	} {
		t.Run(c.name, func(t *testing.T) {
			f := newGHFake(t)
			f.prRefusals = c.refusals
			looks := []ghPR{pendingPR(), greenPR()}
			if c.name == "a good read starts the count again" {
				looks = []ghPR{pendingPR(), pendingPR(), greenPR()}
			}
			u := f.pr(1, looks...)

			r := f.run("prs", "--watch", u)

			wantExit(t, r, c.code)
			if n := len(f.asked()); n != c.reads {
				t.Errorf("%d reads, want %d; said %q", n, c.reads, r.says())
			}
			wantIn(t, "stderr", r.errOut, "502")
			wantNotIn(t, "stdout", r.out, "502")
		})
	}
}

func TestGitHubWatchWithJSONPrintsOnlyTheFinalArray(t *testing.T) {
	f := newGHFake(t)
	u := f.pr(1, pendingPR(), greenPR())
	f.prRefusals = []ghRefusal{{}, hourly}

	r := f.run("prs", "--watch", "--json", u)

	wantExit(t, r, 0)
	got := jsonPRs(t, r)
	if len(got) != 1 || got[0]["url"] != u || got[0]["statusCheckRollup"] != "SUCCESS" {
		t.Errorf("array = %v, want the last look at %s", got, u)
	}
}

func TestGitHubLimitPrintsUsedRemainingAndReset(t *testing.T) {
	f := newGHFake(t)
	f.limit = func(time.Time) (int, int, time.Time) { return 1234, 3766, f.clock.start.Add(20 * time.Minute) }

	r := f.run("limit")

	wantExit(t, r, 0)
	wantIn(t, "the output", r.out, "1234", "3766", "2026-01-05T12:20:00Z")
	wantWaits(t, f)
}

func TestGitHubLimitWaitReturnsAtOnceWithBudgetLeft(t *testing.T) {
	f := newGHFake(t)

	r := f.run("limit", "--wait")

	wantExit(t, r, 0)
	wantWaits(t, f)
	if n := f.limitReads(); n != 1 {
		t.Errorf("%d limit reads, want 1", n)
	}
}

func TestGitHubLimitWaitSleepsUntilTheResetAndChecksAgain(t *testing.T) {
	for _, resets := range [][]time.Duration{{20 * time.Minute}, {20 * time.Minute, 40 * time.Minute}} {
		t.Run(fmt.Sprint(len(resets), " resets"), func(t *testing.T) {
			f := newGHFake(t)
			f.limit = func(now time.Time) (int, int, time.Time) {
				for _, d := range resets {
					if reset := f.clock.start.Add(d); now.Before(reset) {
						return 5000, 0, reset
					}
				}
				return 0, 5000, now.Add(time.Hour)
			}

			r := f.run("limit", "--wait")

			wantExit(t, r, 0)
			last := resets[len(resets)-1]
			wantElapsed(t, f, last, last+2*time.Minute)
			if n := f.limitReads(); n < len(resets)+1 {
				t.Errorf("%d limit reads, want another after each wait", n)
			}
		})
	}
}

func TestGitHubLimitWaitAsksAgainAnIntervalAfterTheLimitQueryIsRefused(t *testing.T) {
	f := newGHFake(t)
	f.limitRefusals = []ghRefusal{hourly}

	r := f.run("limit", "--wait")

	wantExit(t, r, 0)
	wantWaits(t, f, time.Minute)
	if n := f.limitReads(); n != 2 {
		t.Errorf("%d limit reads, want 2", n)
	}
}

func TestGitHubPRsWaitsOutTheHourlyLimitAndCarriesOn(t *testing.T) {
	for name, refusal := range map[string]ghRefusal{
		"type RATE_LIMIT":   hourly,
		"type RATE_LIMITED": {"RATE_LIMITED", "API rate limit exceeded"},
		"message only":      {"-", hourlyMessage},
	} {
		for _, watch := range []bool{false, true} {
			t.Run(fmt.Sprint(name, " watch ", watch), func(t *testing.T) {
				f := newGHFake(t)
				reset := f.clock.start.Add(20 * time.Minute)
				f.limit = func(now time.Time) (int, int, time.Time) {
					if now.Before(reset) {
						return 5000, 0, reset
					}
					return 0, 5000, reset.Add(time.Hour)
				}
				f.prRefusals = []ghRefusal{refusal, refusal}
				u := f.pr(1, greenPR())
				args := []string{"prs", u}
				if watch {
					args = []string{"prs", "--watch", u}
				}

				r := f.run(args...)

				wantExit(t, r, 0)
				lines := linesFor(r.out, u)
				if len(lines) == 0 || !strings.Contains(lines[len(lines)-1], "SUCCESS") {
					t.Errorf("lines = %q, want the PR read once the limit lifted; said %q", lines, r.says())
				}
				if n := len(f.asked()); n != 3 {
					t.Errorf("%d reads, want 3", n)
				}
				// The second refusal comes after the reset has passed, so it adds one interval.
				wantElapsed(t, f, 21*time.Minute, 23*time.Minute)
				said := nonEmptyLines(r.errOut)
				if len(said) != 1 || !strings.Contains(strings.ToLower(said[0]), "rate limit") {
					t.Errorf("stderr = %q, want one line saying it waits for the rate limit", r.errOut)
				}
			})
		}
	}
}

func TestGitHubPRsWaitsAnIntervalWhenTheLimitQueryShowsBudgetLeft(t *testing.T) {
	f := newGHFake(t)
	f.prRefusals = []ghRefusal{hourly}
	u := f.pr(1, greenPR())

	r := f.run("prs", u)

	wantExit(t, r, 0)
	wantIn(t, "the line", lineFor(t, r, u), "SUCCESS")
	if f.clock.elapsed() < time.Minute {
		t.Errorf("tried again after %v, want at least one interval", f.clock.elapsed())
	}
}

func TestGitHubGivesUpAfterSixtyFiveMinutesOfRefusals(t *testing.T) {
	for name, c := range map[string]struct {
		args    []string
		onlyPRs bool
	}{
		"prs":        {[]string{"prs", "https://github.com/acme/widgets/pull/1"}, false},
		"prs alone":  {[]string{"prs", "https://github.com/acme/widgets/pull/1"}, true},
		"limit wait": {[]string{"limit", "--wait"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			f.pr(1, greenPR())
			f.always, f.onlyPRs = &hourly, c.onlyPRs
			f.limit = func(time.Time) (int, int, time.Time) { return 5000, 0, f.clock.start.Add(time.Hour) }

			r := f.run(c.args...)

			wantExit(t, r, 1)
			wantIn(t, "the reason", strings.ToLower(r.says()), "rate limit")
			wantElapsed(t, f, 60*time.Minute, 70*time.Minute)
		})
	}
}

func TestGitHubFailsAtOnceOnAnyOtherRefusal(t *testing.T) {
	const secondary = "You have exceeded a secondary rate limit. Please wait a few minutes before you try again."
	for name, refusal := range map[string]ghRefusal{
		"a secondary limit":               {"-", secondary},
		"a secondary limit typed limited": {"RATE_LIMITED", secondary},
		"bad credentials":                 {"-", "Bad credentials\x1b[2J (HTTP 401)"},
	} {
		for cmd, args := range map[string][]string{
			"prs":        {"prs", "https://github.com/acme/widgets/pull/1"},
			"limit wait": {"limit", "--wait"},
		} {
			t.Run(name+" on "+cmd, func(t *testing.T) {
				f := newGHFake(t)
				f.pr(1, greenPR())
				f.always = &refusal

				r := f.run(args...)

				wantExit(t, r, 1)
				wantWaits(t, f)
				if n := len(f.ghCalls()); n != 1 {
					t.Errorf("%d gh calls, want 1", n)
				}
				want := "secondary rate limit"
				if refusal.message != secondary {
					want = "Bad credentials"
				}
				wantIn(t, "the reason", r.says()+r.out, want)
				wantNotIn(t, "the reason", r.says()+r.out, "\x1b")
			})
		}
	}
}

func TestGitHubPRsRereadsEveryBatchAfterALimitWait(t *testing.T) {
	for name, args := range map[string][]string{"once": {"prs"}, "watch": {"prs", "--watch"}} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			for n := 1; n <= 31; n++ {
				if n == 1 {
					args = append(args, f.pr(n, greenPR(), redPR()))
				} else {
					args = append(args, f.pr(n, greenPR()))
				}
			}
			f.prRefusals = []ghRefusal{{}, hourly}

			r := f.run(args...)

			wantReads(t, f, 30, 1, 30, 1)
			lines := linesFor(r.out, "https://github.com/acme/widgets/pull/1")
			if len(lines) == 0 {
				t.Fatalf("no line for the first PR in %q", r.out)
			}
			for _, line := range lines {
				wantIn(t, "the first PR's line", line, "FAILURE")
			}
		})
	}
}

func TestGitHubPRsGivesUpWhenALaterBatchIsAlwaysRefused(t *testing.T) {
	f := newGHFake(t)
	args := []string{"prs"}
	for n := 1; n <= 31; n++ {
		args = append(args, f.pr(n, greenPR()))
	}
	for range 10 {
		f.prRefusals = append(f.prRefusals, ghRefusal{}, hourly)
	}
	f.limit = func(now time.Time) (int, int, time.Time) { return 5000, 0, now.Add(20 * time.Minute) }

	r := f.run(args...)

	wantExit(t, r, 1)
	wantIn(t, "the reason", strings.ToLower(r.says()), "rate limit")
	wantElapsed(t, f, 60*time.Minute, 70*time.Minute)
}

func TestGitHubPRsCountsThePendingChecksItCannotName(t *testing.T) {
	f := newGHFake(t)
	cut := redPR()
	cut.checks = []ghCheck{checkRun("job-000", "FAILURE")}
	for i := 1; i < 100; i++ {
		cut.checks = append(cut.checks, checkRun(fmt.Sprintf("job-%03d", i), "SUCCESS"))
	}
	done := cut
	cut.checks = append(slices.Clone(cut.checks), checkRun("job-100", "QUEUED"), commitStatus("job-101", "PENDING"))
	done.checks = append(slices.Clone(done.checks), checkRun("job-100", "SUCCESS"))
	a, b := f.pr(1, cut), f.pr(2, done)

	r := f.run("prs", a, b)

	wantIn(t, "the line with unnamed pending checks", lineFor(t, r, a), "2 checks pending")
	wantNotIn(t, "the line with nothing pending", lineFor(t, r, b), "pending")
	got := jsonPRs(t, f.run("prs", "--json", a, b))
	if got[0]["pendingCheckCount"] != float64(2) || got[1]["pendingCheckCount"] != nil {
		t.Errorf("pendingCheckCount = %v and %v, want 2 and absent", got[0]["pendingCheckCount"], got[1]["pendingCheckCount"])
	}
}

func TestGitHubPRsKeepsAnErrorWithNothingPrintableToSay(t *testing.T) {
	for name, message := range map[string]string{"empty": "", "control characters": "\x01"} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			p := greenPR()
			p.refused, p.refusedAt = message, "statusCheckRollup"
			a := f.pr(1, p)
			// An empty message leaves the fake no words for gh to print, as with GitHub.
			r := f.run("prs", "--watch", a)

			wantExit(t, r, 1)
			wantIn(t, "its line", lineFor(t, ghRun{out: nonEmptyLines(r.out)[0]}, a), "GitHub refused")
		})
	}
}

func TestGitHubPRsNeverPassesAnOlderCommitsChecks(t *testing.T) {
	lagging := greenPR()
	lagging.lastCommit = "0000000000000000000000000000000000000000"
	bare := barePR()
	bare.lastCommit = lagging.lastCommit
	for name, stale := range map[string]ghPR{"green": lagging, "no checks": bare} {
		t.Run(name, func(t *testing.T) {
			f := newGHFake(t)
			a := f.pr(1, stale)
			line := lineFor(t, f.run("prs", a), a)
			wantIn(t, "the line", line, "PENDING")
			wantNotIn(t, "the line", line, "SUCCESS", "checks none")

			b := f.pr(2, stale, stale, stale, stale, redPR())
			r := f.run("prs", "--watch", b)
			wantExit(t, r, 1)
		})
	}
}

func TestGitHubPRsReadsANumberWithLeadingZeros(t *testing.T) {
	f := newGHFake(t)
	a := f.pr(7, greenPR())

	r := f.run("prs", "https://github.com/acme/widgets/pull/007")

	wantExit(t, r, 0)
	wantIn(t, "the line", r.out, "pull/007", "SUCCESS")
	if got := f.asked(); len(got) != 1 || got[0][0] != a {
		t.Errorf("asked for %v, want %s", got, a)
	}
}
