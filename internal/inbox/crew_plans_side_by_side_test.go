package inbox_test

import (
	"context"
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/judge"
)

// heldPlans is four members' due scopes and a model that holds each call until its gate opens.
type heldPlans struct {
	*planRig
	started       chan string
	gates         map[string]chan struct{}
	mu            sync.Mutex
	running, most int
}

var heldMembers = []string{"bosun", "cooper", "gunner", "purser"}

func newHeldPlans(t *testing.T) *heldPlans {
	t.Helper()
	h := &heldPlans{planRig: newPlanRig(t), started: make(chan string, 8), gates: map[string]chan struct{}{}}
	var notes []any
	for _, m := range heldMembers {
		h.fillScope(m, "", []string{savedFact})
		h.gates[m] = make(chan struct{})
		notes = append(notes, proposed(m, "", "tests need tmux"))
	}
	h.propose(notes...)
	h.hold()
	h.clock.advance(61 * time.Second)
	return h
}

// hold makes each model call wait for its member's gate.
func (h *heldPlans) hold() {
	h.s.Judge = func(ctx context.Context, _ judge.Choice, c judge.Call) (judge.Reply, error) {
		member := planHeader.FindStringSubmatch(c.Prompt)[1]
		h.count(1)
		defer h.count(-1)
		h.started <- member
		select {
		case <-h.gates[member]:
			return addAll(planCall{call: c, prompt: c.Prompt})
		case <-ctx.Done():
			return judge.Reply{}, ctx.Err()
		}
	}
}

func (h *heldPlans) count(by int) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.running += by
	h.most = max(h.most, h.running)
}

func (h *heldPlans) pass(ctx context.Context) <-chan struct{} {
	ctx, stop := context.WithCancel(ctx)
	done := make(chan struct{})
	h.t.Cleanup(func() {
		stop()
		<-done
	})
	go func() {
		defer close(done)
		h.s.CheckCrewQueue(ctx)
	}()
	return done
}

func TestMembersArePlannedSideBySideThreeAtATimeAndEachPlanShowsAtOnce(t *testing.T) {
	h := newHeldPlans(t)
	var shown atomic.Int32
	h.s.OnChange = func() { shown.Add(1) }
	done := h.pass(context.Background())

	members := []string{<-h.started, <-h.started, <-h.started}
	before := shown.Load()
	close(h.gates[members[1]])
	members = append(members, <-h.started) // a slot is free only once the finished plan is in

	if shown.Load() == before {
		t.Error("the finished plan was not shown while the others ran")
	}
	it := h.reread()
	for i, m := range members {
		want := "working"
		if i == 1 {
			want = "ready"
		}
		if got := scopeOf(t, it, m, "").State; got != want {
			t.Errorf("%s is %q, want %q", m, got, want)
		}
	}
	for i, m := range members {
		if i != 1 {
			close(h.gates[m])
		}
	}
	<-done

	slices.Sort(members)
	if !slices.Equal(members, heldMembers) || len(h.started) != 0 {
		t.Errorf("planned %v and %d more, want each member once", members, len(h.started))
	}
	if h.most != 3 {
		t.Errorf("most calls at once = %d, want 3", h.most)
	}
	for _, m := range heldMembers {
		h.wantState(m, "", "ready")
	}
}

func TestAStopEndsEveryPlanCallAndStartsNoMore(t *testing.T) {
	h := newHeldPlans(t)
	ctx, stop := context.WithCancel(context.Background())
	defer stop()
	done := h.pass(ctx)
	for range 3 {
		<-h.started
	}

	stop()
	<-done

	if h.running != 0 || len(h.started) != 0 {
		t.Errorf("%d calls still running and %d more started", h.running, len(h.started))
	}
	for _, m := range heldMembers {
		h.wantState(m, "", "working")
	}
}
