// A backlog too large for one model call.
package crewplan_test

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/judge"
)

var backlogFact = regexp.MustCompile(`backlog fact \d{3}`)

// folder folds every batch into one running summary note, and leaves out in the second batch the note the first one added.
type folder struct {
	seen  map[string]bool
	calls int
	fresh []int // proposals first seen in each call
}

func (f *folder) step(t *testing.T, prompt string) (map[string]any, error) {
	f.calls++
	var from, out []string
	count := 0
	for _, l := range idLine.FindAllStringSubmatch(prompt, -1) {
		id, text := l[1], l[2]
		found := backlogFact.FindString(text)
		switch {
		case found != "" && !f.seen[found]:
			f.seen[found] = true
			count++
			if found != "backlog fact 000" {
				from = append(from, id)
			}
		case found == "backlog fact 000" && f.calls == 2:
			out = append(out, id)
		case regexp.MustCompile(`summary \d+`).MatchString(text):
			from = append(from, id)
		}
	}
	f.fresh = append(f.fresh, count)
	var kept []keep
	if f.calls == 1 {
		from = append(from, idOf(t, prompt, "saved fact 000"))
		kept = append(kept, keep{From: []string{idOf(t, prompt, "backlog fact 000")}})
	}
	kept = append(kept, keep{From: from, Note: fmt.Sprintf("summary %d", f.calls)})
	var left []leave
	if len(out) > 0 {
		left = []leave{{From: out}}
	}
	return reply(t, kept, left), nil
}

func steps(s step, n int) []step {
	out := make([]step, n)
	for i := range out {
		out[i] = s
	}
	return out
}

func TestABacklogIsPlannedInBatches(t *testing.T) {
	t.Parallel()
	in := input(saved(numbered("saved fact", 5)...), proposals(numbered("backlog fact", 200)...))
	f := &folder{seen: map[string]bool{}}
	m := newModel(t, steps(f.step, 10)...)
	p := run(t, in, m)
	ready(t, in, p)
	m.calls(10)
	total := 0
	for i, n := range f.fresh {
		total += n
		if n > 20 {
			t.Errorf("call %d carries %d new proposals, want at most 20", i+1, n)
		}
	}
	if total != 200 {
		t.Errorf("the calls carried %d proposals, want 200", total)
	}
	rest := []string{}
	for _, n := range in.Proposals[1:] {
		rest = append(rest, n.ID)
	}
	changes(t, p,
		want{action: "combine", note: "summary 10", proposals: rest, saved: []string{in.Saved[0].Line}},
		want{action: "skip", proposals: []string{"n1"}})
	if p.Basis != "judge" || p.After != 5 {
		t.Errorf("basis, after = %q, %d; want judge and 5", p.Basis, p.After)
	}
}

func TestABacklogWhoseLaterBatchFailsHasNoHalfPlan(t *testing.T) {
	t.Parallel()
	in := input(saved(numbered("saved fact", 5)...), proposals(numbered("backlog fact", 200)...))
	f := &folder{seen: map[string]bool{}}
	timeout := fails(&judge.Failure{Kind: judge.KindTimeout})
	m := newModel(t, f.step, timeout, timeout, timeout)
	p := run(t, in, m)
	failed(t, p)
	if got, want := carried(m), []int{20, 20, 10, 5}; !slices.Equal(got, want) {
		t.Errorf("proposals in each call = %v, want %v", got, want)
	}
	if p.Cause != "timeout" {
		t.Errorf("cause = %q, want timeout", p.Cause)
	}
}

// carried is how many proposals each call showed the model.
func carried(m *model) []int {
	out := []int{}
	for _, prompt := range m.prompts {
		n := 0
		for _, l := range idLine.FindAllStringSubmatch(prompt, -1) {
			if strings.HasPrefix(l[1], "p") {
				n++
			}
		}
		out = append(out, n)
	}
	return out
}

func TestABatchThatFailsIsSplitUntilItIsSmallOrTheAsksRunOut(t *testing.T) {
	t.Parallel()
	timeout := fails(&judge.Failure{Kind: judge.KindTimeout})
	budget := fails(&judge.Failure{Kind: judge.KindBudgetSpent})
	bad := fails(&judge.Failure{Kind: judge.KindBadReply})
	for name, tc := range map[string]struct {
		proposals int
		steps     []step
		want      []int
		cause     string
	}{
		"after a timeout":            {20, steps(timeout, 3), []int{20, 10, 5}, "timeout"},
		"after a spent budget":       {20, steps(budget, 3), []int{20, 10, 5}, "budget"},
		"after an unusable answer":   {20, steps(bad, 6), []int{20, 20, 20, 10, 10, 10}, "unusable"},
		"more batches, more asks":    {40, steps(bad, 9), []int{20, 20, 20, 10, 10, 10, 5, 5, 5}, "unusable"},
		"the last failure is named":  {20, append(steps(bad, 5), timeout), []int{20, 20, 20, 10, 10, 10}, "timeout"},
		"six still split":            {6, steps(timeout, 2), []int{6, 3}, "timeout"},
		"five don't":                 {5, steps(timeout, 1), []int{5}, "timeout"},
		"never when it couldn't run": {20, steps(fails(errors.New("no harness")), 1), []int{20}, "not_run"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			m := newModel(t, tc.steps...)
			p := run(t, input(nil, proposals(numbered("backlog fact", tc.proposals)...)), m)
			if got := carried(m); !slices.Equal(got, tc.want) {
				t.Errorf("proposals in each call = %v, want %v", got, tc.want)
			}
			if p.Cause != tc.cause {
				t.Errorf("state %q cause %q, want cause %q", p.State, p.Cause, tc.cause)
			}
		})
	}
}

func TestASplitBatchStillMakesTheModelsPlan(t *testing.T) {
	t.Parallel()
	timeout := fails(&judge.Failure{Kind: judge.KindTimeout})
	for name, tc := range map[string]struct {
		proposals int
		steps     []step
		want      []int
		placed    int // notes already placed that the last call shows
	}{
		"each half is asked in turn":        {20, []step{timeout, keepEach, keepEach}, []int{20, 10, 10}, 10},
		"batches placed before it are kept": {30, []step{keepEach, timeout, keepEach, keepEach}, []int{20, 10, 5, 5}, 25},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := input(nil, proposals(numbered("backlog fact", tc.proposals)...))
			m := newModel(t, tc.steps...)
			p := run(t, in, m)
			ready(t, in, p)
			if got := carried(m); !slices.Equal(got, tc.want) {
				t.Fatalf("proposals in each call = %v, want %v", got, tc.want)
			}
			last := m.prompts[len(m.prompts)-1]
			if got := len(idLine.FindAllString(last, -1)) - tc.want[len(tc.want)-1]; got != tc.placed {
				t.Errorf("the last call shows %d placed notes, want %d", got, tc.placed)
			}
			if p.Basis != "judge" || p.Error != "" || p.Cause != "" || p.After != tc.proposals {
				t.Errorf("basis, error, cause, after = %q, %q, %q, %d; want judge, none and %d", p.Basis, p.Error, p.Cause, p.After, tc.proposals)
			}
		})
	}
}
