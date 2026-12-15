package inbox_test

// The launches an unattended refusal keeps for the Accept that replays them, and the risk item that names them.

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

var heldAt = time.Date(2026, 12, 15, 2, 0, 0, 0, time.UTC)

func holdIt(t *testing.T, home, key, what string, at time.Time, request string) {
	t.Helper()
	h := inbox.HeldLaunch{Key: key, What: what, At: at, Request: json.RawMessage(request)}
	if err := inbox.HoldLaunch(home, held(what), h, heldMsg); err != nil {
		t.Fatalf("HoldLaunch(%s): %v", key, err)
	}
}

func heldOf(t *testing.T, home string) []inbox.HeldLaunch {
	t.Helper()
	got, err := inbox.HeldLaunches(home, "work", "copilot", "darwin")
	if err != nil {
		t.Fatalf("HeldLaunches: %v", err)
	}
	return got
}

func keysOf(hs []inbox.HeldLaunch) []string {
	out := []string{}
	for _, h := range hs {
		out = append(out, h.Key)
	}
	return out
}

func riskObject(t *testing.T, s *inbox.Service) inbox.RiskUnaccepted {
	t.Helper()
	items := riskItems(t, s)
	if len(items) != 1 {
		t.Fatalf("risk items = %v, want exactly one", items)
	}
	raw, _ := json.Marshal(items[0]["risk_unaccepted"])
	var got inbox.RiskUnaccepted
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatalf("risk_unaccepted %s: %v", raw, err)
	}
	return got
}

func TestTwoDifferentHeldLaunchesForOneKeyAreBothKeptOldestFirstAndTheItemNamesBoth(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t2", "Weekly digest", heldAt.Add(time.Minute), `{"fleet":"work","title":"b"}`)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{"fleet":"work","title":"a"}`)
	got := heldOf(t, home)
	if !slices.Equal(keysOf(got), []string{"trigger:t1", "trigger:t2"}) || got[0].What != "Nightly sweep" || string(got[0].Request) != `{"fleet":"work","title":"a"}` {
		t.Errorf("held = %+v, want both, oldest first, each with its request", got)
	}
	if r := riskObject(t, s); !slices.Equal(r.Held, []string{"Nightly sweep", "Weekly digest"}) || r.HeldMore != 0 {
		t.Errorf("item names held %v and %d more, want both launches named", r.Held, r.HeldMore)
	}
}

func TestTheSameWorkHeldAgainReplacesItsEntryAndTheItemNamesItOnce(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{"v":1}`)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt.Add(time.Hour), `{"v":2}`)
	got := heldOf(t, home)
	if len(got) != 1 || string(got[0].Request) != `{"v":2}` || !got[0].At.Equal(heldAt.Add(time.Hour)) {
		t.Errorf("held = %+v, want one entry with the newer request and time", got)
	}
	if r := riskObject(t, s); !slices.Equal(r.Held, []string{"Nightly sweep"}) {
		t.Errorf("item names %v, want the one launch once", r.Held)
	}
}

func TestTheItemNamesAFewLaunchesAndCountsTheRest(t *testing.T) {
	s, home, _ := newInbox(t)
	for i, what := range []string{"One", "Two", "Three", "Four", "Five"} {
		holdIt(t, home, "trigger:"+strings.ToLower(what), what, heldAt.Add(time.Duration(i)*time.Minute), `{}`)
	}
	r := riskObject(t, s)
	if !slices.Equal(r.Held, []string{"One", "Two", "Three"}) || r.HeldMore != 2 {
		t.Errorf("item names %v and %d more, want the first three and 2 more", r.Held, r.HeldMore)
	}
}

func TestAHeldWakeIsNamedAsWaitingAndIsNeverReplayable(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	wake := inbox.HeldLaunch{Key: "wake:saltpaw", What: "Saltpaw", At: heldAt, Wake: true}
	if err := inbox.HoldLaunch(home, held("Saltpaw"), wake, heldMsg); err != nil {
		t.Fatal(err)
	}
	r := riskObject(t, s)
	if !slices.Equal(r.Held, []string{"Nightly sweep"}) || !slices.Equal(r.Waiting, []string{"Saltpaw"}) {
		t.Errorf("item held %v, waiting %v, want the launch held and the wake waiting", r.Held, r.Waiting)
	}
	for _, h := range heldOf(t, home) {
		if h.Wake && len(h.Request) != 0 {
			t.Errorf("wake entry %+v carries a request, want none", h)
		}
	}
}

func TestTheItemNeverCarriesAHeldRequest(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{"text":"decoy-secret-prompt-0001"}`)
	if len(riskItems(t, s)) != 1 {
		t.Fatal("no risk item opened for the held launch")
	}
	b, _ := json.Marshal(listed(t, s))
	if strings.Contains(string(b), "decoy-secret-prompt-0001") {
		t.Errorf("the Inbox list %s carries the held request, want it kept server-side only", b)
	}
}

func TestClosingTheItemLeavesTheHeldLaunchesForTheReplayThatFollows(t *testing.T) {
	_, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	if err := inbox.CloseRiskUnaccepted(home, "work", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}
	if got := heldOf(t, home); len(got) != 1 {
		t.Errorf("held = %+v after the item closed, want the launch kept", got)
	}
}

func TestHeldLaunchesOfAnotherFleetHarnessOrPlatformAreNotMixedIn(t *testing.T) {
	_, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	if len(heldOf(t, home)) != 1 {
		t.Fatal("the launch was not held for its own key")
	}
	for _, k := range [][3]string{{"home", "copilot", "darwin"}, {"work", "codex", "darwin"}, {"work", "copilot", "windows"}} {
		if got, _ := inbox.HeldLaunches(home, k[0], k[1], k[2]); len(got) != 0 {
			t.Errorf("held for %v = %+v, want none", k, got)
		}
	}
}

func TestReleasingALaunchRemovesOnlyThatOneAndTheItemStopsNamingIt(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	holdIt(t, home, "trigger:t2", "Weekly digest", heldAt.Add(time.Minute), `{}`)
	if err := inbox.ReleaseHeld(home, "work", "copilot", "darwin", "trigger:t1"); err != nil {
		t.Fatal(err)
	}
	if got := heldOf(t, home); !slices.Equal(keysOf(got), []string{"trigger:t2"}) {
		t.Errorf("held = %v, want only trigger:t2", keysOf(got))
	}
	if r := riskObject(t, s); !slices.Equal(r.Held, []string{"Weekly digest"}) {
		t.Errorf("item names %v, want only the one still held", r.Held)
	}
}

func TestDismissingTheItemDropsItsHeldLaunchesAndALaterHeldLaunchOpensTheItemAgain(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	items := riskItems(t, s)
	if len(items) != 1 {
		t.Fatalf("risk items = %v before Dismiss, want the held item", items)
	}
	id := items[0]["id"].(string)
	if _, err := s.RemoveItem(inbox.AdmiralSession, id); err != nil {
		t.Fatalf("RemoveItem: %v", err)
	}
	if got := heldOf(t, home); len(got) != 0 {
		t.Errorf("held = %+v after Dismiss, want none", got)
	}
	if items := riskItems(t, s); len(items) != 0 {
		t.Fatalf("risk items = %v after Dismiss, want none", items)
	}
	holdIt(t, home, "trigger:t2", "Weekly digest", heldAt.Add(time.Hour), `{}`)
	if r := riskObject(t, s); !slices.Equal(r.Held, []string{"Weekly digest"}) {
		t.Errorf("item names %v, want a reopened item naming only the new launch", r.Held)
	}
}

func TestARefusedRetryOfADismissedHeldKeyDoesNotReopenTheItemButANewKeyDoes(t *testing.T) {
	s, home, _ := newInbox(t)
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt, `{}`)
	id := riskItems(t, s)[0]["id"].(string)
	if _, err := s.RemoveItem(inbox.AdmiralSession, id); err != nil {
		t.Fatalf("RemoveItem: %v", err)
	}
	holdIt(t, home, "trigger:t1", "Nightly sweep", heldAt.Add(time.Hour), `{}`)
	if items := riskItems(t, s); len(items) != 0 {
		t.Fatalf("risk items = %v after the dismissed key was refused again, want it to stay dismissed", items)
	}
	holdIt(t, home, "trigger:t2", "Weekly digest", heldAt.Add(2*time.Hour), `{}`)
	if r := riskObject(t, s); !slices.Equal(r.Held, []string{"Weekly digest"}) {
		t.Errorf("item names %v, want it reopened for the new key only", r.Held)
	}
}

func TestAWakeThatNothingRetriesIsNamedAndDoesNotKeepTheItemOpen(t *testing.T) {
	s, home, _ := newInbox(t)
	notice := inbox.HeldLaunch{Key: "wake:cleat", What: "Cleat", At: heldAt, NoRetry: true}
	if err := inbox.HoldLaunch(home, held("Cleat"), notice, heldMsg); err != nil {
		t.Fatal(err)
	}
	if r := riskObject(t, s); !slices.Equal(r.NotRetried, []string{"Cleat"}) {
		t.Errorf("not_retried = %v, want Cleat", r.NotRetried)
	}
	if err := inbox.SettleRiskUnaccepted(home, "work", "copilot", "darwin"); err != nil {
		t.Fatal(err)
	}
	if items := riskItems(t, s); len(items) != 0 {
		t.Errorf("risk items = %v, want the item closed: nothing replayable is held", items)
	}
}
