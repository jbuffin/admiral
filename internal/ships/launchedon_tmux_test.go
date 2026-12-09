// What a launch, a wake and an order's check write to the server's record of what a ship was pointed at.

package ships

import (
	"context"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/moor"
)

func (r *wakeRig) wantLaunchedOn(t *testing.T, session string, want ...string) {
	t.Helper()
	got := slices.Sorted(slices.Values(r.s.State.LaunchedOn(session)))
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("launched on = %q, want %q", got, want)
	}
}

// onlyFree is the one name a rig's first launch may pick, so a test knows its session beforehand.
const onlyFree = "hawser-hen"

// launchOnOrder is a first launch: it names no session.
func (r *wakeRig) launchOnOrder(t *testing.T, order urlOrder, note, event string) Ship {
	t.Helper()
	r.s.Orders = order
	r.s.Launcher.Kept = func(session string) bool { return session != onlyFree }
	got := r.mustLaunch(t, func(q *launcher.Request) {
		q.Source, q.OrderID, q.Prompt, q.Note, q.EventText = "s", "o1", "", note, event
	})
	if got.Session != onlyFree {
		t.Fatalf("session = %q, want %s", got.Session, onlyFree)
	}
	return got
}

func TestAFirstLaunchRecordsItsURLAndEveryPRItsTextNames(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	var named []string
	for n := 100; n < 125; n++ { // past the cap on the PRs a launch asks GitHub about
		named = append(named, layerURL(n))
	}
	// A reused name inherits nothing.
	if err := r.s.State.AddLaunchedOn(onlyFree, layerURL(90)); err != nil {
		t.Fatal(err)
	}

	r.launchOnOrder(t, urlOrder{url: layerURL(7), text: "review " + strings.Join(named, " ")}, "and "+layerURL(8), "opened "+layerURL(9))

	r.wantLaunchedOn(t, onlyFree, append(named, layerURL(7), layerURL(8), layerURL(9))...)
}

// A poll can add to the record while the launch is still in flight; Before stands where it would.
func TestAFirstLaunchKeepsWhatIsRecordedWhileItIsInFlight(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	// The reused name's old record already holds one of the two, which must not mark it as old.
	if err := r.s.State.AddLaunchedOn(onlyFree, layerURL(90), layerURL(54)); err != nil {
		t.Fatal(err)
	}
	r.s.Orders = urlOrder{url: layerURL(7)}
	r.s.Launcher.Kept = func(session string) bool { return session != onlyFree }

	r.mustLaunch(t, func(q *launcher.Request) {
		q.Source, q.OrderID, q.Prompt = "s", "o1", ""
		q.Before = func(string) error { return r.s.State.AddLaunchedOn(onlyFree, layerURL(54), layerURL(55)) }
	})

	r.wantLaunchedOn(t, onlyFree, layerURL(7), layerURL(54), layerURL(55))
}

func TestALaunchOnAPageUnderAPRRecordsThePR(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)

	r.launchOnOrder(t, urlOrder{url: layerURL(7) + "/files"}, "", "")

	r.wantLaunchedOn(t, onlyFree, layerURL(7)+"/files", layerURL(7))
}

func TestAWakeAddsItsURLToTheRecordAndNothingFromItsPrompt(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	got := r.launchOnOrder(t, urlOrder{url: layerURL(7), text: "review it"}, "", "")
	r.kill(t, onlyFree)
	r.write(t, moor.Record{Name: got.Name, Session: onlyFree, Fleet: "work", Harness: "claude", Model: "opus", Skill: moor.Skill{Kind: "skill", Name: "review"},
		Checkout: r.checkout, Resume: "/commodore resume run-7", MooredAt: time.Now().UTC().Truncate(time.Second)})

	if _, lerr := r.s.LaunchOrder(r.keyReq(func(q *launcher.Request) {
		q.Name, q.Session, q.Round, q.URL = got.Name, onlyFree, 1, layerURL(9)
		q.Note, q.Text = "also "+layerURL(54), "fix the conflicts on "+layerURL(55)
	})); lerr != nil {
		t.Fatalf("LaunchOrder = %v", lerr)
	}

	r.wantLaunchedOn(t, onlyFree, layerURL(7), layerURL(9))
}

func TestAWakeOfAMooredShipKeepsWhatItWasLaunchedOn(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	got := r.launchOnOrder(t, urlOrder{url: layerURL(7), text: "review it"}, "", "")
	r.kill(t, onlyFree)
	r.write(t, moor.Record{Name: got.Name, Session: onlyFree, Fleet: "work", Harness: "claude", Model: "opus", Skill: moor.Skill{Kind: "skill", Name: "review"},
		Checkout: r.checkout, Resume: "/commodore resume run-7", MooredAt: time.Now().UTC().Truncate(time.Second)})

	if _, lerr := r.s.Wake(context.Background(), onlyFree, "fix the conflicts on "+layerURL(55)); lerr != nil {
		t.Fatalf("Wake = %v", lerr)
	}

	r.wantLaunchedOn(t, onlyFree, layerURL(7))
}

func TestALaunchOnAStackRecordsTheStacksURL(t *testing.T) {
	t.Parallel()
	r := newWakeRig(t, 0)
	r.s.Orders = stackOrder{}

	got := r.mustLaunch(t, func(q *launcher.Request) { q.Source, q.OrderID, q.Stack, q.Prompt = "s", livePR7, true, "" })

	r.wantLaunchedOn(t, got.Session, reviewStack)
}

// stackOrder is an order that is one layer of reviewStack.
type stackOrder struct{ urlOrder }

func (stackOrder) Stack(source, id string) (int, string, bool) { return 12, reviewStack, true }
func (stackOrder) StackPRs(source, id string) []string         { return nil }

// A layer stays recorded even if it later leaves the stack.
func TestTheOrdersCheckAddsEveryLayerOfItsStackToTheRecord(t *testing.T) {
	t.Parallel()
	r := newReviewingRig(t, reviewStack)
	r.gh.stacks = map[string][]string{"acme/widgets/12": {livePR7, livePR9}}
	r.others(livePR7)
	r.others(livePR9)

	r.poll()

	r.wantLaunchedOn(t, "saltpaw", reviewStack, livePR7, livePR9)
}
