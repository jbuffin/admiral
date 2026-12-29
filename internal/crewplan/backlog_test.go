// A backlog too large for one model call.
package crewplan_test

import (
	"fmt"
	"regexp"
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
	m := newModel(t, steps(f.step, 4)...)
	p := run(t, in, m)
	ready(t, in, p)
	m.calls(4)
	total := 0
	for i, n := range f.fresh {
		total += n
		if n > 60 {
			t.Errorf("call %d carries %d new proposals, want at most 60", i+1, n)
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
		want{action: "combine", note: "summary 4", proposals: rest, saved: []string{in.Saved[0].Line}},
		want{action: "skip", proposals: []string{"n1"}})
	if p.Basis != "judge" || p.After != 5 {
		t.Errorf("basis, after = %q, %d; want judge and 5", p.Basis, p.After)
	}
}

func TestABacklogWhoseLaterBatchFailsHasNoHalfPlan(t *testing.T) {
	t.Parallel()
	in := input(saved(numbered("saved fact", 5)...), proposals(numbered("backlog fact", 200)...))
	f := &folder{seen: map[string]bool{}}
	m := newModel(t, f.step, fails(&judge.Failure{Kind: judge.KindTimeout}))
	failed(t, run(t, in, m))
	m.calls(2)
}
