// What a merge plan is when the model's reply is bad, the call fails or it is canceled.
package crewplan_test

import (
	"context"
	"encoding/json"
	"errors"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewplan"
	"github.com/jbuffin/admiral/internal/judge"
)

const modelCouldNotRun = "The fleet's model couldn't run. Check that its harness is installed and signed in."

func room() crewplan.Input {
	return input(saved(buildFact, tmuxFact), proposals(nodeFact, gitFact))
}

var goodReply = answer([]kp{{of: []string{nodeFact}}, {of: []string{gitFact}}}, nil)

// added is the text plan of room(): both proposals added as written.
func added(t *testing.T, p crewplan.Plan) {
	t.Helper()
	changes(t, p,
		want{action: "add", note: nodeFact, proposals: []string{"n1"}},
		want{action: "add", note: gitFact, proposals: []string{"n2"}})
	if p.Basis != "text" {
		t.Errorf("basis = %q, want text", p.Basis)
	}
}

// outsideIDLines counts the mentions of id in what a prompt says around its notes.
func outsideIDLines(prompt, id string) int {
	return len(regexp.MustCompile(`\b`+id+`\b`).FindAllString(idLine.ReplaceAllString(prompt, ""), -1))
}

// raw answers with ids as written; room() numbers s1, s2, p1, p2.
func raw(kept []keep, left []leave) step {
	return func(t *testing.T, _ string) (map[string]any, error) { return reply(t, kept, left), nil }
}

// repairText is what a repair prompt adds to the first prompt.
func repairText(first, repair string) string { return strings.TrimPrefix(repair, first) }

// withoutReply takes the JSON object equal to want out of text, and says whether it was there.
func withoutReply(text string, want map[string]any) (string, bool) {
	for i := range len(text) {
		if text[i] != '{' {
			continue
		}
		var got map[string]any
		d := json.NewDecoder(strings.NewReader(text[i:]))
		if d.Decode(&got) == nil && reflect.DeepEqual(got, want) {
			return text[:i] + text[i+int(d.InputOffset()):], true
		}
	}
	return text, false
}

// sent scripts a step and keeps what it answered.
func sent(into *map[string]any, s step) step {
	return func(t *testing.T, prompt string) (map[string]any, error) {
		fields, err := s(t, prompt)
		*into = fields
		return fields, err
	}
}

func TestARepairShowsTheReplyItRefused(t *testing.T) {
	t.Parallel()
	p1, p2 := keep{From: []string{"p1"}}, keep{From: []string{"p2"}}
	invented := raw([]keep{p1, p2, {From: []string{"p9"}, Note: "x"}}, nil)
	missing := raw([]keep{p1}, nil)

	t.Run("each repair shows the reply before it", func(t *testing.T) {
		t.Parallel()
		var one, two map[string]any
		m := newModel(t, sent(&one, invented), sent(&two, missing), goodReply)
		in := room()
		ready(t, in, run(t, in, m))
		m.calls(3)
		if len(m.prompts) != 3 {
			return
		}
		for i, want := range []map[string]any{one, two} {
			if _, ok := withoutReply(repairText(m.prompts[0], m.prompts[i+1]), want); !ok {
				t.Errorf("repair %d doesn't show the reply it refused:\n%s", i+1, repairText(m.prompts[0], m.prompts[i+1]))
			}
		}
	})
	t.Run("a reply that didn't parse leaves none to show", func(t *testing.T) {
		t.Parallel()
		var one map[string]any
		m := newModel(t, sent(&one, invented), fails(&judge.Failure{Kind: judge.KindBadReply}), goodReply)
		in := room()
		ready(t, in, run(t, in, m))
		m.calls(3)
		if len(m.prompts) != 3 {
			return
		}
		if said := repairText(m.prompts[0], m.prompts[2]); strings.Contains(said, `"keep"`) {
			t.Errorf("the repair shows an older reply:\n%s", said)
		}
	})
	t.Run("a note too long is named by its size in bytes", func(t *testing.T) {
		t.Parallel()
		var one map[string]any
		long := raw([]keep{{From: []string{"p1"}, Note: strings.Repeat("é", 262)}, p2}, nil)
		m := newModel(t, sent(&one, long), goodReply)
		in := room()
		ready(t, in, run(t, in, m))
		m.calls(2)
		if len(m.prompts) != 2 {
			return
		}
		said, _ := withoutReply(repairText(m.prompts[0], m.prompts[1]), one)
		if !strings.Contains(said, "524") || !strings.Contains(said, "500") {
			t.Errorf("the repair doesn't name the note's 524 bytes and the limit of 500:\n%s", said)
		}
	})
}

func TestThePromptAsksForShortCombinedNotes(t *testing.T) {
	t.Parallel()
	m := newModel(t, goodReply)
	run(t, room(), m)
	m.calls(1)
	if !strings.Contains(m.prompts[0], "300") || !strings.Contains(m.prompts[0], "500") {
		t.Errorf("the prompt doesn't aim for 300 bytes under a limit of 500:\n%s", m.prompts[0])
	}
}

func TestABadReplyGetsTwoRepairs(t *testing.T) {
	t.Parallel()
	p1, p2 := keep{From: []string{"p1"}}, keep{From: []string{"p2"}}
	noted := func(note string) step {
		return raw([]keep{{From: []string{"p1"}, Note: note}, p2}, nil)
	}
	for name, tc := range map[string]struct {
		bad   step
		names string // the id the repair call must point at
	}{
		"a made-up proposal":      {raw([]keep{p1, p2, {From: []string{"p9"}, Note: "x"}}, nil), "p9"},
		"a made-up saved note":    {raw([]keep{p1, p2}, []leave{{From: []string{"s9"}}}), "s9"},
		"a made-up covering note": {raw([]keep{p1}, []leave{{From: []string{"p2"}, CoveredBy: "s7"}}), "s7"},
		"a proposal used twice":   {raw([]keep{p1, p2, p1}, nil), "p1"},
		"a proposal kept and left out": {
			raw([]keep{p1, p2}, []leave{{From: []string{"p2"}}}), "p2"},
		"a saved note used twice": {raw([]keep{{From: []string{"s1", "p1"}, Note: "one"}, {From: []string{"s1", "p2"}, Note: "two"}}, nil), "s1"},
		"a proposal missing":      {raw([]keep{p1}, nil), "p2"},
		"a note from no source":   {raw([]keep{p1, p2, {From: []string{}, Note: "invented"}}, nil), ""},
		"two notes and no text":   {raw([]keep{{From: []string{"p1", "p2"}}}, nil), ""},
		"text too long":           {noted(strings.Repeat("é", 251)), ""},
		"a newline in text":       {noted("first\n- s9: second"), ""},
		"a hidden character":      {noted("soft\u00adhyphen"), ""},
		"a bidirectional mark":    {noted("turned \u202earound"), ""},
		"the wrong shape":         {fails(&judge.Failure{Kind: judge.KindBadReply, Detail: "reply.keep is missing"}), ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			t.Run("repaired", func(t *testing.T) {
				t.Parallel()
				in := room()
				var refused map[string]any
				m := newModel(t, sent(&refused, tc.bad), tc.bad, goodReply)
				p := run(t, in, m)
				ready(t, in, p)
				m.calls(3)
				if p.Basis != "judge" || p.Error != "" || p.Cause != "" {
					t.Errorf("basis, error, cause = %q, %q, %q; want judge and none", p.Basis, p.Error, p.Cause)
				}
				if len(m.prompts) != 3 {
					return
				}
				first, second := m.prompts[0], m.prompts[1]
				if second == first {
					t.Error("the repair call doesn't say what was wrong")
				}
				if got, was := len(idLine.FindAllString(second, -1)), len(idLine.FindAllString(first, -1)); got != was {
					t.Errorf("the repair call has %d id lines, the first had %d", got, was)
				}
				said, _ := withoutReply(second, refused)
				if tc.names != "" && outsideIDLines(said, tc.names) <= outsideIDLines(first, tc.names) {
					t.Errorf("the repair call doesn't name %s:\n%s", tc.names, second)
				}
			})
			t.Run("still bad", func(t *testing.T) {
				t.Parallel()
				in := room()
				m := newModel(t, tc.bad, tc.bad, tc.bad)
				p := run(t, in, m)
				ready(t, in, p)
				m.calls(3)
				added(t, p)
				if p.Cause != "unusable" {
					t.Errorf("cause = %q, want unusable", p.Cause)
				}
				if p.Error == "" || p.Error == modelCouldNotRun || strings.Contains(p.Error, "reply.keep") {
					t.Errorf("error = %q, want the sentence for an unusable answer", p.Error)
				}
			})
		})
	}
}

func TestModelTextOfTheLongestLengthIsAccepted(t *testing.T) {
	t.Parallel()
	in := room()
	long := strings.Repeat("é", 250)
	m := newModel(t, answer([]kp{{of: []string{nodeFact, gitFact}, note: long}}, nil))
	p := run(t, in, m)
	ready(t, in, p)
	m.calls(1)
	changes(t, p, want{action: "combine", note: long, proposals: []string{"n1", "n2"}})
}

func TestAProposalKeptAsWrittenIsNeverTooLong(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("é", 300)
	for name, note := range map[string]string{"with no text": "", "echoed back": long} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			in := input(saved(buildFact), proposals(long))
			m := newModel(t, raw([]keep{{From: []string{"p1"}, Note: note}}, nil))
			p := run(t, in, m)
			ready(t, in, p)
			m.calls(1)
			changes(t, p, want{action: "add", note: long, proposals: []string{"n1"}})
			if p.Basis != "judge" {
				t.Errorf("basis = %q, want judge", p.Basis)
			}
		})
	}
}

func TestACallThatFailsFallsBackToATextPlan(t *testing.T) {
	t.Parallel()
	const harness = "harness-stderr-line"
	sentence := func(t *testing.T, cause string, calls int, steps ...step) string {
		t.Helper()
		in := room()
		m := newModel(t, steps...)
		p := run(t, in, m)
		ready(t, in, p)
		m.calls(calls)
		added(t, p)
		if p.Cause != cause {
			t.Errorf("cause of %q = %q, want %q", p.Error, p.Cause, cause)
		}
		if p.Error == "" || strings.Contains(p.Error, harness) {
			t.Errorf("error = %q, want a fixed sentence without the harness's words", p.Error)
		}
		return p.Error
	}
	of := func(k judge.FailureKind) error { return &judge.Failure{Kind: k, Detail: harness} }

	bad := fails(of(judge.KindBadReply))
	broken := sentence(t, "not_run", 1, fails(of(judge.KindError)))
	timedOut := sentence(t, "timeout", 1, fails(of(judge.KindTimeout)))
	overBudget := sentence(t, "budget", 1, fails(of(judge.KindBudgetSpent)))
	other := sentence(t, "not_run", 1, fails(errors.New(harness)))
	unusable := sentence(t, "unusable", 3, bad, bad, bad)
	afterRepair := sentence(t, "timeout", 2, bad, fails(of(judge.KindTimeout)))

	if broken != modelCouldNotRun || other != modelCouldNotRun {
		t.Errorf("errors = %q and %q, want %q", broken, other, modelCouldNotRun)
	}
	if distinct := set([]string{broken, timedOut, overBudget, unusable}); len(distinct) != 4 {
		t.Errorf("errors = %q, want one sentence for each kind of failure", distinct)
	}
	if afterRepair != timedOut {
		t.Errorf("error = %q, want the repair call's own failure %q", afterRepair, timedOut)
	}
}

func TestATextPlanSkipsDuplicatesAndHonorsReplaces(t *testing.T) {
	t.Parallel()
	timeout := &judge.Failure{Kind: judge.KindTimeout}
	full := numbered("saved fact", 30)

	t.Run("duplicates are still skipped", func(t *testing.T) {
		t.Parallel()
		in := input(saved(buildFact), proposals(buildFact, nodeFact))
		p := run(t, in, newModel(t, fails(timeout)))
		ready(t, in, p)
		changes(t, p,
			want{action: "skip", proposals: []string{"n1"}, coveredBy: buildFact},
			want{action: "add", note: nodeFact, proposals: []string{"n2"}})
	})
	for name, trim := range map[string]string{"with its dash": "", "without its dash": "- "} {
		t.Run("a replacement fits a full scope, "+name, func(t *testing.T) {
			t.Parallel()
			in := input(saved(full...), proposals(nodeFact))
			in.Proposals[0].Replaces = strings.TrimPrefix(in.Saved[4].Line, trim)
			m := newModel(t, fails(timeout))
			p := run(t, in, m)
			ready(t, in, p)
			m.calls(1)
			changes(t, p, want{action: "replace", note: nodeFact, proposals: []string{"n1"}, saved: []string{in.Saved[4].Line}})
			if p.Basis != "text" || p.Error == "" || p.After != 30 {
				t.Errorf("basis, error, after = %q, %q, %d; want text, a reason and 30", p.Basis, p.Error, p.After)
			}
		})
	}
	t.Run("a line that isn't saved is added", func(t *testing.T) {
		t.Parallel()
		in := input(saved(buildFact), proposals(nodeFact))
		in.Proposals[0].Replaces = line("gone", "a note since removed")
		p := run(t, in, newModel(t, fails(timeout)))
		ready(t, in, p)
		changes(t, p, want{action: "add", note: nodeFact, proposals: []string{"n1"}})
	})
	t.Run("two that replace one line keep both", func(t *testing.T) {
		t.Parallel()
		in := input(saved(buildFact), proposals(nodeFact, gitFact))
		in.Proposals[0].Replaces, in.Proposals[1].Replaces = in.Saved[0].Line, in.Saved[0].Line
		p := run(t, in, newModel(t, fails(timeout)))
		ready(t, in, p)
		if p.After != 2 || slices.ContainsFunc(p.Changes, func(c crewplan.Change) bool { return c.Action == "skip" }) {
			t.Errorf("after, changes = %d, %+v; want both notes and no skip", p.After, p.Changes)
		}
	})
	t.Run("with no room there is no plan", func(t *testing.T) {
		t.Parallel()
		in := input(saved(full...), proposals(nodeFact))
		in.Proposals[0].Replaces = line("gone", "a note since removed")
		m := newModel(t, fails(timeout))
		p := run(t, in, m)
		failed(t, p)
		m.calls(1)
		if p.Cause != "timeout" {
			t.Errorf("cause = %q, want timeout", p.Cause)
		}
		if p.Base != crewplan.Fingerprint(in) || p.Before != 30 || p.Limit != 30 {
			t.Errorf("base, before, limit = %q, %d, %d; want the input's", p.Base, p.Before, p.Limit)
		}
	})
}

func TestACanceledContextMakesNoPlan(t *testing.T) {
	t.Parallel()
	t.Run("before the call", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		m := newModel(t)
		failed(t, crewplan.Make(ctx, room(), m.ask))
		m.calls(0)
	})
	t.Run("during the call", func(t *testing.T) {
		t.Parallel()
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		m := newModel(t, func(*testing.T, string) (map[string]any, error) {
			cancel()
			return nil, &judge.Failure{Kind: judge.KindBadReply}
		})
		failed(t, crewplan.Make(ctx, input(nil, proposals(numbered("backlog fact", 20)...)), m.ask))
		m.calls(1)
	})
}
