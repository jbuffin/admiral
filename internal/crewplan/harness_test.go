// The fake model, reply builders and the invariants every ready plan goes through.
package crewplan_test

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/crewplan"
)

var (
	idLine   = regexp.MustCompile(`(?m)^- ([sp]\d+): (.*)$`)
	lineShip = regexp.MustCompile(`^- \d{4}-\d{2}-\d{2} \(([^)]+)\): (.*)$`)
)

// step answers one model call from its prompt.
type step func(t *testing.T, prompt string) (map[string]any, error)

type model struct {
	t       *testing.T
	steps   []step
	prompts []string
	schemas [][]byte
}

// newModel answers call n with steps[n]; a call past the last step fails the test.
func newModel(t *testing.T, steps ...step) *model { return &model{t: t, steps: steps} }

func (m *model) ask(_ context.Context, prompt string, schema []byte) (map[string]any, error) {
	n := len(m.prompts)
	m.prompts = append(m.prompts, prompt)
	m.schemas = append(m.schemas, schema)
	if n >= len(m.steps) {
		m.t.Errorf("unexpected model call %d:\n%s", n+1, prompt)
		return nil, fmt.Errorf("no reply scripted")
	}
	return m.steps[n](m.t, prompt)
}

func (m *model) calls(want int) {
	m.t.Helper()
	if len(m.prompts) != want {
		m.t.Errorf("model calls = %d, want %d", len(m.prompts), want)
	}
}

func fails(err error) step {
	return func(*testing.T, string) (map[string]any, error) { return nil, err }
}

// keepEach keeps every proposal the prompt shows, in its own words.
func keepEach(t *testing.T, prompt string) (map[string]any, error) {
	var kept []keep
	for _, l := range idLine.FindAllStringSubmatch(prompt, -1) {
		if strings.HasPrefix(l[1], "p") {
			kept = append(kept, keep{From: []string{l[1]}})
		}
	}
	return reply(t, kept, nil), nil
}

// idOf is the id of the one prompt line that carries fact.
func idOf(t *testing.T, prompt, fact string) string {
	t.Helper()
	lines := idLine.FindAllStringSubmatch(prompt, -1)
	for _, matches := range []func(string) bool{
		func(s string) bool { return s == fact || strings.HasSuffix(s, ": "+fact) },
		func(s string) bool { return strings.Contains(s, fact) },
	} {
		var ids []string
		for _, l := range lines {
			if matches(l[2]) {
				ids = append(ids, l[1])
			}
		}
		if len(ids) == 1 {
			return ids[0]
		}
	}
	t.Errorf("the prompt has no single id line for %q:\n%s", fact, prompt)
	return "missing"
}

type keep struct {
	From     []string `json:"from"`
	Note     string   `json:"note"`
	Replaces bool     `json:"replaces"`
	Reason   string   `json:"reason"`
}

type leave struct {
	From      []string `json:"from"`
	CoveredBy string   `json:"covered_by"`
	Reason    string   `json:"reason"`
}

// reply has the shapes a decoded judge reply has: []any and map[string]any.
func reply(t *testing.T, kept []keep, left []leave) map[string]any {
	t.Helper()
	raw, err := json.Marshal(map[string]any{
		"keep":      append([]keep{}, kept...),
		"leave_out": append([]leave{}, left...),
	})
	if err != nil {
		t.Fatal(err)
	}
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

// kp keeps one result made from the notes that carry facts.
type kp struct {
	of       []string
	note     string
	replaces bool
}

// lo leaves out the notes that carry facts, covered by the note that carries by.
type lo struct {
	of []string
	by string
}

// answer is a reply written with facts in place of ids.
func answer(kept []kp, left []lo) step {
	return func(t *testing.T, prompt string) (map[string]any, error) {
		t.Helper()
		ids := func(facts []string) []string {
			out := []string{}
			for _, f := range facts {
				out = append(out, idOf(t, prompt, f))
			}
			return out
		}
		var k []keep
		for _, x := range kept {
			k = append(k, keep{From: ids(x.of), Note: x.note, Replaces: x.replaces, Reason: "because"})
		}
		var l []leave
		for _, x := range left {
			by := ""
			if x.by != "" {
				by = idOf(t, prompt, x.by)
			}
			l = append(l, leave{From: ids(x.of), CoveredBy: by, Reason: "because"})
		}
		return reply(t, k, l), nil
	}
}

func line(ship, fact string) string { return "- 2026-12-01 (" + ship + "): " + fact }

func saved(facts ...string) []crewplan.Saved {
	out := make([]crewplan.Saved, len(facts))
	for i, f := range facts {
		out[i] = crewplan.Saved{Line: line(fmt.Sprintf("old-%d", i+1), f)}
	}
	return out
}

func numbered(prefix string, n int) []string {
	out := make([]string, n)
	for i := range out {
		out[i] = fmt.Sprintf("%s %03d", prefix, i)
	}
	return out
}

func proposals(facts ...string) []crewplan.Proposal {
	out := make([]crewplan.Proposal, len(facts))
	for i, f := range facts {
		out[i] = crewplan.Proposal{ID: fmt.Sprintf("n%d", i+1), Note: f, Ships: []string{fmt.Sprintf("new-%d", i+1)}}
	}
	return out
}

func input(s []crewplan.Saved, p []crewplan.Proposal) crewplan.Input {
	return crewplan.Input{Member: "test-writer", Where: "repo admiral", Saved: s, Proposals: p}
}

func run(t *testing.T, in crewplan.Input, m *model) crewplan.Plan {
	t.Helper()
	return crewplan.Make(t.Context(), in, m.ask)
}

func fact(savedLine string) string {
	if m := lineShip.FindStringSubmatch(savedLine); m != nil {
		return m[2]
	}
	return savedLine
}

// ready fails the test unless p is a ready plan that holds every invariant for in.
func ready(t *testing.T, in crewplan.Input, p crewplan.Plan) {
	t.Helper()
	if p.State != "ready" {
		t.Fatalf("state = %q (error %q), want ready", p.State, p.Error)
	}
	if p.Basis != "judge" && p.Basis != "text" {
		t.Errorf("basis = %q", p.Basis)
	}
	if p.Base == "" || p.Base != crewplan.Fingerprint(in) {
		t.Errorf("base = %q, want the input's fingerprint %q", p.Base, crewplan.Fingerprint(in))
	}
	if p.Revision == "" {
		t.Error("revision is empty")
	}
	if p.Limit != crew.NoteCap || p.Before != len(in.Saved) || p.After > p.Limit {
		t.Errorf("before, after, limit = %d, %d, %d; want before %d and after within %d", p.Before, p.After, p.Limit, len(in.Saved), crew.NoteCap)
	}
	savedShips := map[string][]string{}
	for _, s := range in.Saved {
		ships := s.Ships
		if len(ships) == 0 {
			if m := lineShip.FindStringSubmatch(s.Line); m != nil {
				ships = []string{m[1]}
			}
		}
		savedShips[s.Line] = ships
	}
	byID := map[string]crewplan.Proposal{}
	for _, n := range in.Proposals {
		byID[n.ID] = n
	}
	after := len(in.Saved)
	used, usedSaved, changeIDs := map[string]int{}, map[string]int{}, map[string]bool{}
	for _, c := range p.Changes {
		if c.ID == "" || changeIDs[c.ID] {
			t.Errorf("change id %q is empty or repeated", c.ID)
		}
		changeIDs[c.ID] = true
		if strings.TrimSpace(c.Reason) == "" {
			t.Errorf("%s change has no reason", c.Action)
		}
		var ships []string
		var sources []string
		for _, id := range c.Proposals {
			n, ok := byID[id]
			if !ok {
				t.Errorf("%s change names proposal %q, which the input doesn't have", c.Action, id)
			}
			used[id]++
			ships, sources = append(ships, n.Ships...), append(sources, n.Note)
		}
		for _, l := range c.Saved {
			of, ok := savedShips[l]
			if !ok {
				t.Errorf("%s change names saved line %q, which the input doesn't have", c.Action, l)
			}
			usedSaved[l]++
			ships, sources = append(ships, of...), append(sources, fact(l))
		}
		shape := false
		switch c.Action {
		case "add":
			after++
			shape = len(c.Proposals) > 0 && len(c.Saved) == 0
		case "combine":
			after += 1 - len(c.Saved)
			shape = len(sources) > 0
		case "replace":
			after += 1 - len(c.Saved)
			shape = len(c.Proposals) > 0 && len(c.Saved) > 0
		case "drop":
			after -= len(c.Saved)
			shape = len(c.Proposals) == 0 && len(c.Saved) > 0
		case "skip":
			shape = len(c.Proposals) > 0
		}
		if !shape {
			t.Errorf("%q change with proposals %q and saved %q", c.Action, c.Proposals, c.Saved)
		}
		if c.Action == "drop" || c.Action == "skip" {
			if c.Note != "" {
				t.Errorf("%s change has a note %q", c.Action, c.Note)
			}
			continue
		}
		if got, want := set(c.Ships), set(ships); !slices.Equal(got, want) {
			t.Errorf("%s change ships = %q, want %q", c.Action, got, want)
		}
		if c.Note == "" {
			t.Errorf("%s change has no note", c.Action)
		}
		if !slices.Contains(sources, c.Note) && (!crew.ValidNote("- 2026-12-28 (ship): "+c.Note) || len(c.Note) > crewapi.MaxNoteText) {
			t.Errorf("%s change writes a note that can't be saved: %q", c.Action, c.Note)
		}
	}
	for _, n := range in.Proposals {
		if used[n.ID] != 1 {
			t.Errorf("proposal %s is in %d changes, want 1", n.ID, used[n.ID])
		}
	}
	for _, l := range in.Saved {
		usedSaved[l.Line]--
	}
	for l, n := range usedSaved {
		if n > 0 {
			t.Errorf("saved line %q is used %d times more than the file holds it", l, n)
		}
	}
	if p.After != after {
		t.Errorf("after = %d, but the changes leave %d", p.After, after)
	}
}

func failed(t *testing.T, p crewplan.Plan) {
	t.Helper()
	if p.State != "failed" {
		t.Fatalf("state = %q, want failed", p.State)
	}
	if p.Error == "" {
		t.Error("a failed plan has no error")
	}
	if len(p.Changes) != 0 {
		t.Errorf("a failed plan has changes: %+v", p.Changes)
	}
}

func set(s []string) []string {
	out := slices.Clone(s)
	slices.Sort(out)
	return slices.Compact(out)
}

// want is one expected change; ids and lines compare in any order.
type want struct {
	action, note, coveredBy string
	proposals, saved        []string
}

func changes(t *testing.T, p crewplan.Plan, wants ...want) {
	t.Helper()
	if len(p.Changes) != len(wants) {
		t.Errorf("changes = %+v, want %d", p.Changes, len(wants))
	}
	for _, w := range wants {
		i := slices.IndexFunc(p.Changes, func(c crewplan.Change) bool {
			return c.Action == w.action && slices.Equal(set(c.Proposals), set(w.proposals)) &&
				(w.action == "skip" || slices.Equal(set(c.Saved), set(w.saved)))
		})
		if i < 0 {
			t.Errorf("no %s change of proposals %q and saved %q in %+v", w.action, w.proposals, w.saved, p.Changes)
			continue
		}
		c := p.Changes[i]
		if c.Note != w.note {
			t.Errorf("%s note = %q, want %q", w.action, c.Note, w.note)
		}
		if w.coveredBy == "" {
			continue
		}
		if c.CoveredBy != w.coveredBy {
			t.Errorf("%s covered_by = %q, want the text %q", w.action, c.CoveredBy, w.coveredBy)
		}
	}
}
