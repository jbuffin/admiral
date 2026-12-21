// Which PRs hold a ship back from mooring, what it is told, and how often.
package moor

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

const (
	resolveLower = "https://github.com/acme/widgets/pull/7"
	resolveUpper = "https://github.com/acme/widgets/pull/8"
)

func TestOnlyAConflictIsAConflict(t *testing.T) {
	failing := []CheckContext{{Kind: "CheckRun", Name: "unit", State: "FAILURE", Required: true}}
	for name, c := range map[string]struct {
		st   Status
		want bool
	}{
		"conflicting":                {Status{State: "OPEN", Mergeable: "CONFLICTING"}, true},
		"conflicts with its base":    {Status{State: "OPEN", Mergeable: "MERGEABLE", ConflictsWithBase: "main"}, true},
		"mergeable":                  {Status{State: "OPEN", Mergeable: "MERGEABLE"}, false},
		"not computed yet":           {Status{State: "OPEN", Mergeable: "UNKNOWN"}, false},
		"behind a strict base":       {Status{State: "OPEN", Mergeable: "MERGEABLE", MergeState: "BEHIND", StrictBase: true}, false},
		"failing its own check":      {Status{State: "OPEN", Mergeable: "MERGEABLE", Contexts: failing}, false},
		"merged with an old verdict": {Status{State: "MERGED", Mergeable: "CONFLICTING"}, false},
	} {
		t.Run(name, func(t *testing.T) {
			got := Conflicts([]string{resolveLower}, map[string]Status{resolveLower: c.st})

			var urls []string
			for _, p := range got {
				urls = append(urls, p.PR)
			}
			var want []string
			if c.want {
				want = []string{resolveLower}
			}
			if !reflect.DeepEqual(urls, want) {
				t.Errorf("conflicting PRs = %v, want %v", urls, want)
			}
		})
	}
}

func TestConflictingPRsKeepTheShipsOrderAndSkipThoseWithNoAnswer(t *testing.T) {
	conflicting := Status{State: "OPEN", Mergeable: "CONFLICTING"}
	third := "https://github.com/acme/widgets/pull/9"

	got := Conflicts([]string{resolveUpper, third, resolveLower},
		map[string]Status{resolveLower: conflicting, resolveUpper: conflicting})

	if len(got) != 2 || got[0].PR != resolveUpper || got[1].PR != resolveLower || !got[0].Conflicts || !got[1].Conflicts {
		t.Errorf("conflicts = %+v, want %s then %s, each marked conflicting", got, resolveUpper, resolveLower)
	}
}

// wantResolvePrompt checks what every resolve prompt holds and never holds.
func wantResolvePrompt(t *testing.T, got string, want ...string) {
	t.Helper()
	low := strings.ToLower(got)
	for _, w := range append([]string{"conflict", "push", "report", "turn"}, want...) {
		if !strings.Contains(low, strings.ToLower(w)) {
			t.Errorf("prompt lacks %q: %q", w, got)
		}
	}
	for _, w := range []string{"feedback round", "sentinel-check-name"} {
		if strings.Contains(low, w) {
			t.Errorf("prompt holds %q: %q", w, got)
		}
	}
}

// linesNaming is the prompt's lines that hold url.
func linesNaming(prompt, url string) []string {
	return slices.DeleteFunc(strings.Split(prompt, "\n"), func(l string) bool { return !strings.Contains(l, url) })
}

func saysConflict(l string) bool { return strings.Contains(strings.ToLower(l), "conflict") }

func TestThePromptForOnePRNamesItAndItsConflictAndNothingFromGitHub(t *testing.T) {
	got := ResolvePrompt([]string{resolveLower},
		[]PRProblems{{PR: resolveLower, Conflicts: true, FailingChecks: []string{"sentinel-check-name"}}})

	wantResolvePrompt(t, got, resolveLower)
	if !slices.ContainsFunc(linesNaming(got, resolveLower), saysConflict) {
		t.Errorf("no line says %s conflicts: %q", resolveLower, got)
	}
}

func TestThePromptForAStackListsEveryPRMarksTheConflictingOneAndAsksToRebaseAbove(t *testing.T) {
	got := ResolvePrompt([]string{resolveLower, resolveUpper},
		[]PRProblems{{PR: resolveLower, Conflicts: true, FailingChecks: []string{"sentinel-check-name"}}})

	wantResolvePrompt(t, got, resolveLower, resolveUpper, "rebase")
	if !slices.ContainsFunc(linesNaming(got, resolveLower), saysConflict) {
		t.Errorf("no line says %s conflicts: %q", resolveLower, got)
	}
	if slices.ContainsFunc(linesNaming(got, resolveUpper), saysConflict) {
		t.Errorf("a line marks the clean %s as conflicting: %q", resolveUpper, got)
	}
}

func TestThePromptForAStackThatConflictsWithItsBaseNamesTheBase(t *testing.T) {
	got := ResolvePrompt([]string{resolveLower, resolveUpper},
		[]PRProblems{{PR: resolveUpper, ConflictsWithBase: "release-7"}})

	wantResolvePrompt(t, got, resolveLower, resolveUpper, "release-7", "rebase")
}

func TestAStackBaseNameWithUnusualCharactersIsNotTyped(t *testing.T) {
	for name, base := range map[string]string{"bidi override": "main\u202etxt", "zero width space": "ma\u200bin"} {
		t.Run(name, func(t *testing.T) {
			got := ResolvePrompt([]string{resolveLower}, []PRProblems{{PR: resolveLower, ConflictsWithBase: base}})

			wantResolvePrompt(t, got, resolveLower, "its base branch")
			if strings.Contains(got, base) {
				t.Errorf("prompt holds the base name: %q", got)
			}
		})
	}
}

func TestTheMooredPromptForAStackThatConflictsWithItsBaseRebasesFromTheBottom(t *testing.T) {
	got := MooredResolvePrompt([]string{resolveLower, resolveUpper},
		[]PRProblems{{PR: resolveUpper, ConflictsWithBase: "release-7"}}, 1)

	wantResolvePrompt(t, got, "bottom layer", "`origin/release-7`", "--force-with-lease", "every layer")
	if strings.Contains(got, "origin/<baseRefName>") {
		t.Errorf("prompt rebases each PR onto its own base, which for the top is the layer below: %q", got)
	}
}

func TestTheMooredPromptForAStackWithAnUntypableBaseUsesTheBottomPRsBase(t *testing.T) {
	got := MooredResolvePrompt([]string{resolveLower, resolveUpper},
		[]PRProblems{{PR: resolveUpper, ConflictsWithBase: "ma\u200bin"}}, 1)

	wantResolvePrompt(t, got, "bottom layer", "`origin/<its baseRefName>`")
	if strings.Contains(got, "ma\u200bin") {
		t.Errorf("prompt holds the base name: %q", got)
	}
}

func TestTheMooredPromptForAConflictingPRRebasesOntoItsOwnBase(t *testing.T) {
	got := MooredResolvePrompt([]string{resolveLower}, []PRProblems{{PR: resolveLower, Conflicts: true}}, 1)

	wantResolvePrompt(t, got, "`origin/<baseRefName>`")
	if strings.Contains(got, "bottom layer") {
		t.Errorf("prompt tells a single PR to rebase a stack: %q", got)
	}
}

func TestTheResolvePromptsListOnlyPlainPRURLs(t *testing.T) {
	ghes := "https://github.example.com/acme_co/widgets/pull/3"
	prs := []string{
		resolveLower, ghes,
		"https://github.com/acme\u00a0now/widgets/pull/4",
		"https://github.com/acme\u2028now/widgets/pull/5",
		"https://github.com/acme/widgets;now/pull/6",
	}
	for name, got := range map[string]string{
		"live ship":   ResolvePrompt(prs, nil),
		"moored ship": MooredResolvePrompt(prs, nil, 1),
		"checks":      ChecksPrompt(prs, nil),
	} {
		t.Run(name, func(t *testing.T) {
			if !strings.Contains(got, resolveLower) || !strings.Contains(got, ghes) {
				t.Errorf("prompt lacks a plain URL: %q", got)
			}
			if strings.Contains(got, "now") {
				t.Errorf("prompt holds a URL that is not plain: %q", got)
			}
		})
	}
}

func TestAShipIsPromptedTwiceThenMoored(t *testing.T) {
	for _, c := range []struct {
		prompted, holds int
		want            bool
	}{{0, 1, true}, {1, 1, true}, {2, 1, false}, {3, 1, false}, {0, 0, false}} {
		if got := PromptFirst(c.prompted, c.holds); got != c.want {
			t.Errorf("PromptFirst(%d, %d) = %v, want %v", c.prompted, c.holds, got, c.want)
		}
	}
}

func TestOwnChecksThatFailOrStillRunHoldAShipBackFromMooring(t *testing.T) {
	ci := func(state string) CheckContext {
		return CheckContext{Kind: "CheckRun", Name: "unit", State: state, AppSlug: "github-actions", HasWorkflowRun: true}
	}
	outside := CheckContext{Kind: "CheckRun", Name: "lint-bot", AppSlug: "some-app"}
	required := func(state string) CheckContext {
		return CheckContext{Kind: "StatusContext", Name: "ci/build", State: state, Required: true}
	}
	for name, c := range map[string]struct {
		st   Status
		want []ChecksHold
	}{
		"an own check still running":       {Status{State: "OPEN", Contexts: []CheckContext{ci("SUCCESS"), ci("")}}, []ChecksHold{{PR: resolveLower, Running: true}}},
		"an own check failing":             {Status{State: "OPEN", Contexts: []CheckContext{ci("FAILURE")}}, []ChecksHold{{PR: resolveLower, Failing: true}}},
		"one failing and one running":      {Status{State: "OPEN", Contexts: []CheckContext{ci("FAILURE"), ci("")}}, []ChecksHold{{PR: resolveLower, Failing: true, Running: true}}},
		"a required status still pending":  {Status{State: "OPEN", Contexts: []CheckContext{required("PENDING")}}, []ChecksHold{{PR: resolveLower, Running: true}}},
		"a required status failing":        {Status{State: "OPEN", Contexts: []CheckContext{required("ERROR")}}, []ChecksHold{{PR: resolveLower, Failing: true}}},
		"every own check passed":           {Status{State: "OPEN", Contexts: []CheckContext{ci("SUCCESS"), ci("SKIPPED")}}, nil},
		"only another app's check running": {Status{State: "OPEN", Contexts: []CheckContext{outside}}, nil},
		"no checks":                        {Status{State: "OPEN"}, nil},
		"merged while one still runs":      {Status{State: "MERGED", Contexts: []CheckContext{ci("")}}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			if got := HeldByChecks([]string{resolveLower}, map[string]Status{resolveLower: c.st}); !reflect.DeepEqual(got, c.want) {
				t.Errorf("held = %+v, want %+v", got, c.want)
			}
		})
	}
}

func TestTheChecksPromptMarksEachHeldPRSaysToWaitInTheForegroundAndHoldsNoCheckName(t *testing.T) {
	got := ChecksPrompt([]string{resolveLower, resolveUpper}, []ChecksHold{{PR: resolveUpper, Failing: true, Running: true}})

	low := strings.ToLower(got)
	for _, w := range []string{"gh pr checks <url> --watch", "foreground", "background", "fix the cause", "push", "done report", "end your turn"} {
		if !strings.Contains(low, w) {
			t.Errorf("prompt lacks %q: %q", w, got)
		}
	}
	if l := linesNaming(got, resolveUpper); len(l) != 1 || !strings.Contains(l[0], "failing") || !strings.Contains(l[0], "running") {
		t.Errorf("%s's line = %q, want it to say its checks are failing and running", resolveUpper, l)
	}
	if l := linesNaming(got, resolveLower); len(l) != 1 || strings.Contains(l[0], "check") {
		t.Errorf("%s's line = %q, want it listed with no check problem", resolveLower, l)
	}
	if strings.Contains(got, "unit") {
		t.Errorf("prompt holds a check name: %q", got)
	}
}

func TestTheMooredPromptForAFailingCheckSaysToReadItsLogAndWaitForTheChecks(t *testing.T) {
	got := MooredResolvePrompt([]string{resolveLower}, []PRProblems{{PR: resolveLower, FailingChecks: []string{"sentinel-check-name"}}}, 2)

	low := strings.ToLower(got)
	for _, w := range []string{"failing checks", "--log-failed", "fix the cause", "feedback-2.md", "gh pr checks <url> --watch", "done report"} {
		if !strings.Contains(low, w) {
			t.Errorf("prompt lacks %q: %q", w, got)
		}
	}
	for _, w := range []string{"sentinel-check-name", "rebase that branch"} {
		if strings.Contains(low, w) {
			t.Errorf("prompt holds %q with no conflict: %q", w, got)
		}
	}
}
