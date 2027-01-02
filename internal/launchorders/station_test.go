package launchorders_test

// GET /api/launch-orders/station is this station's own launch view, which another station reads.

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/launchorders"
	"github.com/jbuffin/admiral/internal/resources"
	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/state"
	"github.com/jbuffin/admiral/internal/testexe"
)

type stationFixture struct {
	*fixture
	exe string // the one executable that exists
	set *resources.Set
}

// newStationFixture has "work" (a found claude dock and a missing codex one), "adrift" (no dock found) and "nosearch".
func newStationFixture(t *testing.T) *stationFixture {
	t.Helper()
	root, _ := filepath.EvalSymlinks(t.TempDir())
	f := &stationFixture{fixture: &fixture{t: t, home: filepath.Join(root, "home"), work: filepath.Join(root, "work")},
		exe: testexe.Program()}
	for _, d := range []string{f.home, f.work} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	found, gone := quote(f.exe), quote(filepath.Join(root, "bin", "gone"))
	cfg := `{"version":1,"resources":{"simulator":{"capacity":2}},"fleets":{
	  "work":{"name":"Work","color":"#123456","owners":["acme"],"search_roots":[` + quote(f.work) + `],
	    "env":{"FLEET_SECRET":"fake-token-env-1"},
	    "claude":{"executable":` + found + `,"args":["--fake-flag-1"],"env":{"DOCK_SECRET":"fake-token-env-2"}},
	    "codex":{"executable":` + gone + `}},
	  "adrift":{"name":"Adrift","search_roots":[` + quote(f.work) + `],"claude":{"executable":` + gone + `}},
	  "nosearch":{"name":"No Search","claude":{"executable":` + found + `}}}}`
	if err := os.WriteFile(filepath.Join(f.home, config.FileName), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var err error
	if f.cfg, err = config.Open(f.home); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(f.cfg.Close)
	if f.state, err = state.Open(f.home); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = f.state.Close() })
	noShips := func() []ships.Ship { return nil }
	f.set = resources.New(resources.Options{Config: f.cfg.Current, Ships: noShips, OnChange: func() {}})
	mux := http.NewServeMux()
	(&launchorders.Service{Home: f.home, Config: f.cfg, State: f.state, Ships: noShips, Resources: f.set.State}).Routes(mux)
	(&resources.Service{Set: f.set}).Routes(mux)
	f.srv = httptest.NewServer(mux)
	t.Cleanup(f.srv.Close)
	return f
}

type stationDock struct {
	Harness         string   `json:"harness"`
	ExecutableFound bool     `json:"executable_found"`
	Models          []string `json:"models"`
	ModelsSource    string   `json:"models_source"`
	AutopilotReady  *bool    `json:"autopilot_ready"`
	AutopilotReason string   `json:"autopilot_reason"`
	NeedsAcceptance *bool    `json:"autopilot_needs_acceptance"`
}

type stationFleet struct {
	Key       string        `json:"key"`
	Name      string        `json:"name"`
	Color     string        `json:"color"`
	Ink       string        `json:"ink"`
	Owners    []string      `json:"owners"`
	CanLaunch bool          `json:"can_launch"`
	Reason    string        `json:"reason"`
	Docks     []stationDock `json:"docks"`
}

type stationView struct {
	Fleets    []stationFleet  `json:"fleets"`
	Resources json.RawMessage `json:"resources"`
}

func (f *stationFixture) station() (stationView, string) {
	f.t.Helper()
	code, body := f.do(http.MethodGet, "/api/launch-orders/station", nil)
	if code != http.StatusOK {
		f.t.Fatalf("station = %d: %s", code, body)
	}
	var v stationView
	if err := json.Unmarshal([]byte(body), &v); err != nil {
		f.t.Fatal(err)
	}
	return v, body
}

func (v stationView) fleet(t *testing.T, key string) stationFleet {
	t.Helper()
	i := slices.IndexFunc(v.Fleets, func(f stationFleet) bool { return f.Key == key })
	if i < 0 {
		t.Fatalf("no fleet %s in %+v", key, v.Fleets)
	}
	return v.Fleets[i]
}

func (f stationFleet) dock(t *testing.T, harness string) stationDock {
	t.Helper()
	i := slices.IndexFunc(f.Docks, func(d stationDock) bool { return d.Harness == harness })
	if i < 0 {
		t.Fatalf("no %s dock in fleet %s: %+v", harness, f.Key, f.Docks)
	}
	return f.Docks[i]
}

func TestStationViewListsEachFleetAsTheConfigViewHasIt(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	got, _ := f.station()
	want := f.cfg.View().Fleets
	if len(got.Fleets) != len(want) {
		t.Fatalf("got %d fleets, want %d", len(got.Fleets), len(want))
	}
	for _, w := range want {
		g := got.fleet(t, w.Key)
		if g.Name != w.Name || g.Color != w.Color || g.Ink != w.Ink || g.Owners == nil || !reflect.DeepEqual(g.Owners, w.Owners) {
			t.Errorf("fleet %s = %q %q %q owners %#v, want %q %q %q owners %#v", w.Key, g.Name, g.Color, g.Ink, g.Owners, w.Name, w.Color, w.Ink, w.Owners)
		}
		if len(g.Docks) != len(w.Docks) {
			t.Errorf("fleet %s has %d docks, want %d", w.Key, len(g.Docks), len(w.Docks))
			continue
		}
		for _, wd := range w.Docks {
			gd := g.dock(t, wd.Harness)
			if len(gd.Models) == 0 || !reflect.DeepEqual(gd.Models, wd.Models) || gd.ModelsSource != wd.ModelsSource {
				t.Errorf("%s/%s models = %v (%s), want %v (%s)", w.Key, wd.Harness, gd.Models, gd.ModelsSource, wd.Models, wd.ModelsSource)
			}
		}
	}
	if work := got.fleet(t, "work"); work.Color != "#123456" || !slices.Equal(work.Owners, []string{"acme"}) {
		t.Errorf("work = color %q owners %v", work.Color, work.Owners)
	}
}

func TestStationViewSaysWhichDocksHaveTheirExecutable(t *testing.T) {
	t.Parallel()
	v, _ := newStationFixture(t).station()
	work := v.fleet(t, "work")
	if !work.dock(t, "claude").ExecutableFound {
		t.Error("claude's executable exists, but executable_found is false")
	}
	if work.dock(t, "codex").ExecutableFound {
		t.Error("codex's executable is missing, but executable_found is true")
	}
}

func TestStationViewFleetCanLaunchOnlyWithSearchRootsAndAFoundDock(t *testing.T) {
	t.Parallel()
	v, _ := newStationFixture(t).station()
	if work := v.fleet(t, "work"); !work.CanLaunch || work.Reason != "" {
		t.Errorf("work = can_launch %v (%q), want true with no reason: one dock is enough", work.CanLaunch, work.Reason)
	}
	for _, key := range []string{"adrift", "nosearch"} {
		if g := v.fleet(t, key); g.CanLaunch || g.Reason == "" {
			t.Errorf("%s = can_launch %v, reason %q, want false with a reason", key, g.CanLaunch, g.Reason)
		}
	}
}

func TestStationViewCarriesNoSecretsOrPaths(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	_, body := f.station()
	body = strings.ReplaceAll(body, `\\`, "/") // a Windows path is escaped in JSON
	for _, leak := range []string{"fake-token-env-1", "fake-token-env-2", "FLEET_SECRET", "DOCK_SECRET", "--fake-flag-1",
		filepath.ToSlash(filepath.Dir(f.exe)), filepath.ToSlash(f.work), "/bin/gone", `"env"`, `"args"`, `"executable"`, `"search_roots"`, `"clone_root"`} {
		if strings.Contains(body, leak) {
			t.Errorf("the answer carries %q: %s", leak, body)
		}
	}
}

func (f *stationFixture) prove(fleet, harness string, ids ...capabilities.ID) {
	f.t.Helper()
	store := capabilities.Open(f.home)
	now := time.Now()
	if err := store.RecordVersion(fleet, harness, "1.0.0", now); err != nil {
		f.t.Fatal(err)
	}
	for _, id := range ids {
		if err := store.Record(fleet, harness, "1.0.0", id, capabilities.Result{Passed: true, At: now}); err != nil {
			f.t.Fatal(err)
		}
	}
}

func TestStationViewAutopilotFollowsTheLaunchGate(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		proven []capabilities.ID
		ready  bool
	}{
		"nothing probed":              {nil, false},
		"advisor but no guard probe":  {[]capabilities.ID{capabilities.JudgeNoTools, capabilities.JudgeNoNetwork}, false},
		"guard probe but no advisor":  {[]capabilities.ID{capabilities.AutopilotGuard}, false},
		"guard probe and the advisor": {[]capabilities.ID{capabilities.AutopilotGuard, capabilities.JudgeNoTools, capabilities.JudgeNoNetwork}, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			f := newStationFixture(t)
			if c.proven != nil {
				f.prove("work", "claude", c.proven...)
			}
			v, _ := f.station()
			d := v.fleet(t, "work").dock(t, "claude")
			if d.AutopilotReady == nil || *d.AutopilotReady != c.ready {
				t.Fatalf("autopilot_ready = %v, want %v", d.AutopilotReady, c.ready)
			}
			if (d.AutopilotReason == "") != c.ready {
				t.Errorf("autopilot_reason = %q with autopilot_ready %v", d.AutopilotReason, c.ready)
			}
			// Another fleet's dock on the same harness has proven nothing.
			if o := v.fleet(t, "nosearch").dock(t, "claude"); o.AutopilotReady == nil || *o.AutopilotReady {
				t.Errorf("nosearch autopilot_ready = %v, want false", o.AutopilotReady)
			}
			if n := inbox.OpenNotices(f.home); len(n) != 0 {
				t.Errorf("reading the view posted %d Inbox notices, want none", len(n))
			}
		})
	}
}

func TestStationViewAutopilotIsReadAfreshEachTime(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	ready := func() bool {
		v, _ := f.station()
		r := v.fleet(t, "work").dock(t, "claude").AutopilotReady
		return r != nil && *r
	}
	if ready() {
		t.Fatal("ready before any probe")
	}
	f.prove("work", "claude", capabilities.AutopilotGuard, capabilities.JudgeNoTools, capabilities.JudgeNoNetwork)
	if !ready() {
		t.Error("not ready after the probes passed")
	}
}

func TestStationViewResourcesAreWhatTheResourcesRouteAnswers(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	release, waits := f.set.Reserve([]string{"simulator"})
	if waits != nil {
		t.Fatalf("reserve: %v", waits)
	}
	t.Cleanup(release)
	v, _ := f.station()
	code, body := f.do(http.MethodGet, "/api/resources", nil)
	var want struct {
		Resources []map[string]any `json:"resources"`
	}
	if err := json.Unmarshal([]byte(body), &want); code != http.StatusOK || err != nil || len(want.Resources) != 1 {
		t.Fatalf("resources = %d %s (%v)", code, body, err)
	}
	var got []map[string]any
	if err := json.Unmarshal(v.Resources, &got); err != nil || !reflect.DeepEqual(got, want.Resources) {
		t.Errorf("resources = %s (%v), want %s", v.Resources, err, body)
	}
}

func TestStationViewLooksForEachExecutableAgainOnEveryRead(t *testing.T) {
	t.Parallel()
	f := newStationFixture(t)
	if v, _ := f.station(); v.fleet(t, "work").dock(t, "codex").ExecutableFound || v.fleet(t, "adrift").CanLaunch {
		t.Fatalf("the missing executable reads as there before it is installed: %+v", v.Fleets)
	}
	bin := filepath.Join(filepath.Dir(f.home), "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	testexe.Write(t, filepath.Join(bin, "gone"), "#!/bin/sh\n")
	v, _ := f.station()
	if !v.fleet(t, "work").dock(t, "codex").ExecutableFound {
		t.Error("codex's executable was installed, but executable_found is still false")
	}
	if g := v.fleet(t, "adrift"); !g.CanLaunch || g.Reason != "" {
		t.Errorf("adrift = can_launch %v (%q) once its executable is installed, want true with no reason", g.CanLaunch, g.Reason)
	}
}
