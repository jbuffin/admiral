package ships

// A ship launched for another station's order takes the order a paired station sends, and holds nothing of this station's own.

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/launcher"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

const orderIssue = "https://github.com/acme/widgets/issues/7"

// localOrders is this station's own source of the same key; a launch for another station must not ask it.
type localOrders struct{ asked *[]string }

func (o localOrders) Order(source, id string) (text, title, repo, url, panel string, err *launcher.Error) {
	*o.asked = append(*o.asked, "order "+id)
	return "local text", "local title", "https://github.com/acme/local", "", "local view", nil
}

func (o localOrders) Stack(source, id string) (int, string, bool) {
	*o.asked = append(*o.asked, "stack "+id)
	return 0, "", false
}
func (localOrders) StackPRs(source, id string) []string { return nil }

func (o localOrders) Launched(source, id string) { *o.asked = append(*o.asked, "launched "+id) }

func stationPost(s *Service, station, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest("POST", "/api/v1/ships", strings.NewReader(body))
	req.Header.Set("X-Test-Station", station)
	rec := httptest.NewRecorder()
	s.serveLaunch(rec, req)
	return rec
}

func testStationOf(r *http.Request) string { return r.Header.Get("X-Test-Station") }

func orderLaunch(checkout, id string) string {
	return `{"fleet":"work","harness":"claude","model":"opus","skill":{"kind":"none"},"dir":"` + checkout + `","source":"gh","order_id":"` + id + `",` +
		`"order_station":"forged-station","order":{"text":"Mend the mainsail","title":"Torn sail","url":"` + orderIssue + `",` +
		`"repo":"https://github.com/acme/widgets","view":"Rigging"}}`
}

func relayedRig(t *testing.T) (*wakeRig, *[]string) {
	t.Helper()
	r, asked := newWakeRig(t, 0), &[]string{}
	r.s.Orders, r.s.StationOf = localOrders{asked}, testStationOf
	return r, asked
}

func shipOf(t *testing.T, s *Service, orderID string) Ship {
	t.Helper()
	for _, sh := range append(s.List(), s.Pending()...) {
		if sh.OrderID == orderID {
			return sh
		}
	}
	t.Fatalf("no ship of order %s", orderID)
	return Ship{}
}

func TestOnlyAPairedStationsOrderIsTrustedAndItIsRecordedAsTheCallers(t *testing.T) {
	t.Parallel()
	r, asked := relayedRig(t)
	if rec := stationPost(r.s, "", orderLaunch(r.checkout, "mine")); rec.Code != http.StatusCreated {
		t.Fatalf("a browser's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	r.started(t, 1)
	mine := shipOf(t, r.s, "mine")
	if mine.Title != "local title" || mine.Panel != "local view" || mine.OrderStation != "" {
		t.Errorf("a browser's launch = title %q, view %q, order_station %q, want this station's own order and no order_station",
			mine.Title, mine.Panel, mine.OrderStation)
	}
	*asked = nil
	// The issue claim the first ship holds is on its own order, which has no URL.
	if rec := stationPost(r.s, thereID, orderLaunch(r.checkout, "theirs")); rec.Code != http.StatusCreated {
		t.Fatalf("a station's launch = %d %s, want 201", rec.Code, rec.Body)
	}
	got := shipOf(t, r.s, "theirs")
	wire := shipJSON(t, got)
	for field, want := range map[string]string{"source": "gh", "order_id": "theirs", "title": "Torn sail", "url": orderIssue,
		"panel": "Rigging", "order_station": thereID} {
		if wire[field] != want {
			t.Errorf("the ship's %s = %v, want %q", field, wire[field], want)
		}
	}
	if len(*asked) != 0 {
		t.Errorf("this station's sources were asked %q, want nothing", *asked)
	}
	options := r.options(t, got.Session)
	if options["order_station"] != thereID {
		t.Errorf("the session's order_station = %q, want %q", options["order_station"], thereID)
	}
	argv, _ := r.started(t, 2)
	if p := prompt(argv); !strings.Contains(p, "Mend the mainsail") {
		t.Errorf("the ship's prompt = %q, want the sent text", p)
	}
	var lines []map[string]any
	waitUntil(t, "the launched record", func() bool {
		lines = outcomeLines(t, r.home, got.Session, "launched")
		return len(lines) == 1
	})
	for field, want := range map[string]string{"order_station": thereID, "source": "gh", "order_id": "theirs", "title": "Torn sail",
		"order_url": orderIssue, "panel": "Rigging"} {
		if lines[0][field] != want {
			t.Errorf("the launched line's %s = %v, want %q", field, lines[0][field], want)
		}
	}
}

func TestAStationRelayingALaunchInThisStationsFleetLaunchesThisStationsOrder(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	req := httptest.NewRequest("POST", "/api/v1/ships?fleet_launch=1", strings.NewReader(orderLaunch(r.checkout, "mine")))
	req.Header.Set("X-Test-Station", thereID)
	rec := httptest.NewRecorder()
	r.s.serveLaunch(rec, req)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a relayed fleet launch of this station's order = %d %s, want 201", rec.Code, rec.Body)
	}
	got := shipOf(t, r.s, "mine")
	if got.Title != "local title" || got.Panel != "local view" || got.OrderStation != "" {
		t.Errorf("title %q, view %q, order_station %q, want this station's own order and no order_station", got.Title, got.Panel, got.OrderStation)
	}
}

func TestARelayedStackLaunchAsksThisStationsSourcesNothing(t *testing.T) {
	t.Parallel()
	r, asked := relayedRig(t)
	body := strings.Replace(orderLaunch(r.checkout, "https://github.com/acme/widgets/stacks/3"), `{`, `{"stack":true,`, 1)
	if rec := stationPost(r.s, thereID, body); rec.Code != http.StatusCreated || len(*asked) != 0 {
		t.Errorf("a relayed stack launch = %d %s, sources asked %q, want 201 and nothing asked", rec.Code, rec.Body, *asked)
	}
}

func TestAnotherStationsOrderHoldsNoOrderHereButItsIssue(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	key := OrderKey{"gh", "o7"}
	if !r.s.lockOrder(key) {
		t.Fatal("the order was already locked")
	}
	rec := stationPost(r.s, thereID, orderLaunch(r.checkout, "o7"))
	r.s.unlockOrder(key)
	if rec.Code != http.StatusCreated {
		t.Fatalf("a launch while this station's own order of that key is in flight = %d %s, want 201", rec.Code, rec.Body)
	}
	if HiddenOrders(r.s.List())[key] {
		t.Error("this station's own gh/o7 is held by another station's order")
	}
	if rec := stationPost(r.s, thereID, orderLaunch(r.checkout, "o8")); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "this issue already has a ship") {
		t.Errorf("a second order on the same issue = %d %s, want the issue's 409", rec.Code, rec.Body)
	}
}

func TestAPendingShipOfAnotherStationsOrderLeavesThisStationsOwnPending(t *testing.T) {
	t.Parallel()
	r, _ := relayedRig(t)
	r.s.Host = otherHost(t, r.s.Launcher.Tmux)
	for _, station := range []string{"", thereID} {
		if rec := stationPost(r.s, station, orderLaunch(r.checkout, "o7")); rec.Code != http.StatusCreated {
			t.Fatalf("a launch from station %q = %d %s, want 201", station, rec.Code, rec.Body)
		}
	}
	got := r.s.Pending()
	if len(got) != 2 {
		t.Fatalf("Pending = %+v, want both ships", got)
	}
	if !HiddenOrders(got)[OrderKey{"gh", "o7"}] {
		t.Error("this station's own pending gh/o7 is no longer held")
	}
}

// otherHost reads an empty tmux server of its own, so a ship the launcher starts stays unlisted.
func otherHost(t *testing.T, tmux string) sessionhost.SessionHost {
	t.Helper()
	dir, err := os.MkdirTemp("", "adm")
	if err != nil {
		t.Fatal(err)
	}
	sock := filepath.Join(dir, "s")
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	h := newTestHost(tmux, sock)
	ctx, stop := context.WithCancel(context.Background())
	t.Cleanup(func() { _ = exec.Command(tmux, "-S", sock, "kill-server").Run() })
	t.Cleanup(stop)
	go h.Run(ctx)
	select {
	case <-h.Ready():
	case <-time.After(10 * time.Second):
		t.Fatal("the host never read the sessions")
	}
	return h
}

func TestARelayedCloneLaunchClonesTheSentRepo(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	checkout := filepath.Join(root, "widget")
	if err := os.MkdirAll(filepath.Join(checkout, ".git"), 0o755); err != nil {
		t.Fatal(err)
	}
	origin := "[remote \"origin\"]\n\turl = https://github.com/acme/widget.git\n"
	if err := os.WriteFile(filepath.Join(checkout, ".git", "config"), []byte(origin), 0o644); err != nil {
		t.Fatal(err)
	}
	s := cloneService(t, root, "https://github.com/acme/local")
	s.StationOf = testStationOf
	body := `{"fleet":"work","harness":"claude","skill":{"kind":"none"},"clone":true,"source":"gh","order_id":"o7",` +
		`"clone_repo":"github.com/acme/widget","order":{"text":"t","title":"T","url":"","repo":"https://github.com/acme/widget","view":"v"}}`
	if rec := stationPost(s, thereID, body); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), checkout) {
		t.Errorf("a relayed clone = %d %s, want the 409 naming the sent repo's checkout %s", rec.Code, rec.Body, checkout)
	}
	stale := strings.Replace(body, `"clone_repo":"github.com/acme/widget"`, `"clone_repo":"github.com/acme/other"`, 1)
	const changed = "the order's repo changed to github.com/acme/widget; reopen the form"
	if rec := stationPost(s, thereID, stale); rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), changed) {
		t.Errorf("a relayed clone of a stale form = %d %s, want a 409 saying %q", rec.Code, rec.Body, changed)
	}
}
