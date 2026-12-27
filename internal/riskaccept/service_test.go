// The risk acceptance API, its guard and the harness version it records.
package riskaccept_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/actor"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/riskaccept"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/sessionhost"
	"github.com/jbuffin/admiral/internal/sessionhost/fakehost"
	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	token     = "fake-merge-token"
	codexPath = "/api/fleets/work/risk-acceptance/codex/darwin"
	coPath    = "/api/fleets/work/risk-acceptance/copilot/darwin"
	codexBody = `{"ids":["guard-unchecked","readonly-codex-rules","advisor-not-consulted","role-is-label"]}`
	coBody    = `{"ids":["guard-unchecked","writer-no-sandbox","readonly-git-output","advisor-not-consulted","role-is-label"]}`
)

type entry struct {
	Fleet, Harness, Platform string
	Risks                    []struct{ ID, Title, Wording string }
	Record                   *struct {
		IDs     []string
		Version string
		Date    time.Time
	}
	Counts  bool
	New     []string
	Version string
}

type listing struct {
	Platform string
	Entries  []entry
}

// onlyToken stands for server.MergeGuard with a token the test knows.
func onlyToken(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get(server.MergeTokenHeader) != token {
			w.WriteHeader(http.StatusForbidden)
			_, _ = w.Write([]byte(`{"error":"merge token required"}`))
			return
		}
		next.ServeHTTP(w, r)
	})
}

func service(home, platform string, fleets ...config.Fleet) *riskaccept.Service {
	if len(fleets) == 0 {
		fleets = []config.Fleet{{Key: "work"}, {Key: "home"}}
	}
	return &riskaccept.Service{Store: store(home, nil), Platform: platform, MergeGuard: onlyToken,
		Config: func() *config.Config { return &config.Config{Fleets: fleets} }}
}

func send(s *riskaccept.Service, method, path, body string, header ...string) *httptest.ResponseRecorder {
	mux := http.NewServeMux()
	s.Routes(mux)
	req := httptest.NewRequest(method, path, strings.NewReader(body))
	for i := 0; i+1 < len(header); i += 2 {
		req.Header.Set(header[i], header[i+1])
	}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	return rec
}

func write(s *riskaccept.Service, method, path, body string) *httptest.ResponseRecorder {
	return send(s, method, path, body, server.MergeTokenHeader, token)
}

func decode[T any](t *testing.T, rec *httptest.ResponseRecorder) T {
	t.Helper()
	var out T
	if rec.Code != http.StatusOK {
		t.Fatalf("status %d, want 200: %s", rec.Code, rec.Body)
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("body %q: %v", rec.Body, err)
	}
	return out
}

func find(t *testing.T, s *riskaccept.Service, fleet, harness, platform string) entry {
	t.Helper()
	for _, e := range decode[listing](t, send(s, "GET", "/api/risk-acceptance", "")).Entries {
		if e.Fleet == fleet && e.Harness == harness && e.Platform == platform {
			return e
		}
	}
	t.Fatalf("no entry for %s/%s/%s", fleet, harness, platform)
	return entry{}
}

func TestGetListsEveryFleetHarnessAndPlatformAndThisStationsPlatform(t *testing.T) {
	got := decode[listing](t, send(service(t.TempDir(), "windows"), "GET", "/api/risk-acceptance", ""))
	if got.Platform != "windows" {
		t.Errorf("platform = %q, want windows", got.Platform)
	}
	var have []string
	for _, e := range got.Entries {
		have = append(have, e.Fleet+"/"+e.Harness+"/"+e.Platform)
		if e.Record != nil || e.Counts || len(e.New) != len(e.Risks) || len(e.Risks) == 0 {
			t.Errorf("%s with no record = %+v; want no record, not counting, every risk new", have[len(have)-1], e)
		}
	}
	all := []string{
		"home/codex/darwin", "home/codex/linux", "home/codex/windows", "home/copilot/darwin", "home/copilot/linux", "home/copilot/windows",
		"work/codex/darwin", "work/codex/linux", "work/codex/windows", "work/copilot/darwin", "work/copilot/linux", "work/copilot/windows",
	}
	if !reflect.DeepEqual(sorted(have), all) {
		t.Errorf("entries = %v, want %v", have, all)
	}
	e := find(t, service(t.TempDir(), "darwin"), "work", "copilot", "darwin")
	if len(e.Risks) != 5 || e.Risks[3].ID != advisor || e.Risks[3].Title != "The advisor isn't consulted" || !strings.Contains(e.Risks[3].Wording, "A Copilot ship") {
		t.Errorf("copilot/darwin risks = %+v", e.Risks)
	}
}

func TestGetFiltersByFleet(t *testing.T) {
	got := decode[listing](t, send(service(t.TempDir(), "darwin"), "GET", "/api/risk-acceptance?fleet=home", ""))
	if len(got.Entries) != 6 {
		t.Fatalf("entries = %+v, want home's six", got.Entries)
	}
	for _, e := range got.Entries {
		if e.Fleet != "home" {
			t.Errorf("entry of fleet %q under ?fleet=home", e.Fleet)
		}
	}
}

func TestPostRecordsAndAnswersTheEntryAndDeleteWithdrawsIt(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	posted := decode[entry](t, write(s, "POST", codexPath, codexBody))
	for name, e := range map[string]entry{"POST": posted, "GET": find(t, s, "work", "codex", "darwin")} {
		if e.Fleet != "work" || e.Harness != "codex" || e.Platform != "darwin" || !e.Counts || len(e.New) != 0 ||
			e.Record == nil || len(e.Record.IDs) != 4 || !e.Record.Date.Equal(accepted) {
			t.Errorf("%s entry after accepting = %+v", name, e)
		}
	}
	gone := decode[entry](t, write(s, "DELETE", codexPath, ""))
	if gone.Record != nil || gone.Counts || len(gone.New) != 4 {
		t.Errorf("DELETE entry = %+v", gone)
	}
	if e := find(t, s, "work", "codex", "darwin"); e.Record != nil || e.Counts {
		t.Errorf("GET after DELETE = %+v", e)
	}
}

func TestAnAcceptanceIsToldToTheListenerOnlyOnceItIsWritten(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	var told []string
	s.Accepted = func(fleet, harness, platform string) { told = append(told, fleet+"/"+harness+"/"+platform) }
	write(s, "POST", codexPath, `{"ids":["guard-unchecked"]}`)
	write(s, "DELETE", codexPath, "")
	if len(told) != 0 {
		t.Fatalf("told %v after a refused accept and a withdraw, want nothing", told)
	}
	write(s, "POST", codexPath, codexBody)
	if want := []string{"work/codex/darwin"}; !reflect.DeepEqual(told, want) {
		t.Errorf("told %v after accepting, want %v", told, want)
	}
}

func TestAnAcceptanceMadeOnOnePlatformDoesNotCoverAStationOnAnother(t *testing.T) {
	home := t.TempDir()
	decode[entry](t, write(service(home, "darwin"), "POST", codexPath, codexBody))
	got, err := service(home, "windows").State("work", "codex")
	if err != nil {
		t.Fatal(err)
	}
	if got.Counts || len(got.New) != 6 {
		t.Errorf("windows station state = %+v, want all six new", got)
	}
	if mac, err := service(home, "darwin").State("work", "codex"); err != nil || !mac.Counts {
		t.Errorf("darwin station state = %+v, %v", mac, err)
	}
}

func refused(t *testing.T, rec *httptest.ResponseRecorder, status int) string {
	t.Helper()
	var body struct{ Error string }
	if rec.Code != status {
		t.Errorf("status %d, want %d: %s", rec.Code, status, rec.Body)
	} else if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil || body.Error == "" {
		t.Errorf("body %q, want an error message", rec.Body)
	}
	return body.Error
}

func TestPostRefusesABadSetAndRecordsNothing(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	for name, body := range map[string]string{
		"an unknown id": `{"ids":["guard-unchecked","readonly-codex-rules","advisor-not-consulted","role-is-label","made-up"]}`,
		"a partial set": `{"ids":["guard-unchecked"]}`,
		"no ids":        `{}`,
		"not JSON":      `nope`,
	} {
		t.Run(name, func(t *testing.T) {
			refused(t, write(s, "POST", codexPath, body), http.StatusBadRequest)
			if e := find(t, s, "work", "codex", "darwin"); e.Record != nil {
				t.Errorf("recorded after the refusal: %+v", e.Record)
			}
		})
	}
}

func TestWritesForAnUnknownFleetHarnessOrPlatformAre404(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	for _, path := range []string{
		"/api/fleets/nobody/risk-acceptance/codex/darwin",
		"/api/fleets/work/risk-acceptance/claude/darwin",
		"/api/fleets/work/risk-acceptance/codex/freebsd",
	} {
		for _, method := range []string{"POST", "DELETE"} {
			t.Run(method+" "+path, func(t *testing.T) { refused(t, write(s, method, path, codexBody), http.StatusNotFound) })
		}
	}
}

func TestWritesForAnotherPlatformAre409AndSayWhereToAccept(t *testing.T) {
	home := t.TempDir()
	decode[entry](t, write(service(home, "windows"), "POST", "/api/fleets/work/risk-acceptance/codex/windows",
		`{"ids":["guard-unchecked","writer-no-sandbox","codex-reads-home","readonly-codex-rules","advisor-not-consulted","role-is-label"]}`))
	s := service(home, "darwin")
	for _, method := range []string{"POST", "DELETE"} {
		msg := refused(t, write(s, method, "/api/fleets/work/risk-acceptance/codex/windows", codexBody), http.StatusConflict)
		if !strings.Contains(msg, "Windows") || !strings.Contains(msg, "station") {
			t.Errorf("%s message = %q, want it to say it's done on a Windows station", method, msg)
		}
	}
	if e := find(t, service(home, "windows"), "work", "codex", "windows"); !e.Counts {
		t.Errorf("the windows record changed from a darwin station: %+v", e)
	}
}

func TestOnlyThisPagesMergeTokenOrAPairedStationMayWrite(t *testing.T) {
	home := t.TempDir()
	decode[entry](t, write(service(home, "darwin"), "POST", codexPath, codexBody))
	guarded := service(home, "darwin")
	guarded.MergeGuard = onlyToken
	guarded.StationOf = stationOf
	unwired := service(home, "darwin")
	unwired.MergeGuard = nil
	unwired.StationOf = stationOf
	for name, c := range map[string]struct {
		s      *riskaccept.Service
		header []string
	}{
		"no token":                     {guarded, nil},
		"a wrong token":                {guarded, []string{server.MergeTokenHeader, "fake-token-1"}},
		"AdmiralBot's actor token":     {guarded, []string{actor.Header, "fake-actor-token"}},
		"no guard wired, even a token": {unwired, []string{server.MergeTokenHeader, token}},
		"no guard wired, a station":    {unwired, []string{stationHeader, "station-a"}},
	} {
		for method, path := range map[string]string{"POST": coPath, "DELETE": codexPath} {
			t.Run(name+" "+method, func(t *testing.T) {
				refused(t, send(c.s, method, path, coBody, c.header...), http.StatusForbidden)
			})
		}
	}
	s := service(home, "darwin")
	if e := find(t, s, "work", "copilot", "darwin"); e.Record != nil {
		t.Errorf("a refused POST recorded %+v", e.Record)
	}
	if e := find(t, s, "work", "codex", "darwin"); !e.Counts {
		t.Errorf("a refused DELETE withdrew: %+v", e)
	}
}

const stationHeader = "X-Test-Station"

func stationOf(r *http.Request) string { return r.Header.Get(stationHeader) }

// stationWrite is a write as the relay forwards it: from a paired station, with no merge token.
func stationWrite(s *riskaccept.Service, method, path, body string) *httptest.ResponseRecorder {
	return send(s, method, path, body, stationHeader, "station-a")
}

func TestAPairedStationAcceptsAndWithdrawsWithoutAMergeToken(t *testing.T) {
	home := t.TempDir()
	decode[entry](t, write(service(home, "darwin"), "POST", codexPath, codexBody))
	s := service(home, "darwin")
	s.StationOf = stationOf

	if e := decode[entry](t, stationWrite(s, "POST", coPath, coBody)); !e.Counts {
		t.Errorf("accepted entry = %+v", e)
	}
	decode[entry](t, stationWrite(s, "DELETE", codexPath, ""))

	after := service(home, "darwin")
	if e := find(t, after, "work", "copilot", "darwin"); e.Record == nil || !e.Counts {
		t.Errorf("copilot after the station accepted = %+v", e)
	}
	if e := find(t, after, "work", "codex", "darwin"); e.Record != nil {
		t.Errorf("codex after the station withdrew = %+v", e.Record)
	}
}

func TestAPairedStationGetsTheSameTargetRefusalsAsThisPage(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	s.StationOf = stationOf
	for path, status := range map[string]int{
		"/api/fleets/nobody/risk-acceptance/copilot/darwin": http.StatusNotFound,
		"/api/fleets/work/risk-acceptance/claude/darwin":    http.StatusNotFound,
		"/api/fleets/work/risk-acceptance/copilot/windows":  http.StatusConflict,
	} {
		for _, method := range []string{"POST", "DELETE"} {
			t.Run(method+" "+path, func(t *testing.T) { refused(t, stationWrite(s, method, path, coBody), status) })
		}
	}
}

func TestTheReplayOfHeldLaunchesOutlivesTheRequestThatAskedForIt(t *testing.T) {
	s := service(t.TempDir(), "darwin")
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	replayed := false
	s.LaunchHeld = func(replay context.Context, _, _, _ string) []riskaccept.HeldResult {
		replayed = true
		cancel()
		if err := replay.Err(); err != nil {
			t.Errorf("the replay was cut off with the request: %v", err)
		}
		return nil
	}
	mux := http.NewServeMux()
	s.Routes(mux)
	body := strings.TrimSuffix(coBody, "}") + `,"launch_held":true}`
	req := httptest.NewRequestWithContext(ctx, "POST", coPath, strings.NewReader(body))
	req.Header.Set(server.MergeTokenHeader, token)
	mux.ServeHTTP(httptest.NewRecorder(), req)
	if !replayed {
		t.Fatal("the held launches were not replayed")
	}
}

func versionFleet(harness, exe string) config.Fleet {
	return config.Fleet{Key: "work", Harnesses: []config.Harness{{Name: harness, Executable: exe, Found: true}}}
}

func detected(t *testing.T, home, fleet, harness, line string) {
	t.Helper()
	if err := capabilities.Open(home).RecordVersion(fleet, harness, line, accepted); err != nil {
		t.Fatal(err)
	}
}

func recordedVersion(t *testing.T, s *riskaccept.Service, path, body string) string {
	t.Helper()
	e := decode[entry](t, write(s, "POST", path, body))
	if e.Record == nil {
		t.Fatalf("no record in %+v", e)
	}
	return e.Record.Version
}

func TestTheRecordedVersionIsTheBareVersionAdmiralDetected(t *testing.T) {
	for _, c := range []struct{ harness, line, path, body, want string }{
		{"codex", "codex-cli 0.175.0", codexPath, codexBody, "0.175.0"},
		{"copilot", "GitHub Copilot CLI 1.0.126.", coPath, coBody, "1.0.126"},
	} {
		t.Run(c.harness, func(t *testing.T) {
			home := t.TempDir()
			detected(t, home, "work", c.harness, c.line)
			if got := recordedVersion(t, service(home, "darwin"), c.path, c.body); got != c.want {
				t.Errorf("version = %q, want %q", got, c.want)
			}
		})
	}
}

func TestAVersionNeverDetectedIsAskedOfTheHarness(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "codex")
	testexe.Write(t, exe, "#!/bin/sh\necho 'codex-cli 0.176.0'\n")
	s := service(t.TempDir(), "darwin", versionFleet("codex", exe))
	if got := recordedVersion(t, s, codexPath, codexBody); got != "0.176.0" {
		t.Errorf("version = %q, want 0.176.0", got)
	}
}

func TestAVersionChangeAloneNeverAsks(t *testing.T) {
	home := t.TempDir()
	detected(t, home, "work", "codex", "codex-cli 0.175.0")
	s := service(home, "darwin")
	decode[entry](t, write(s, "POST", codexPath, codexBody))
	detected(t, home, "work", "codex", "codex-cli 0.190.0")
	e := find(t, s, "work", "codex", "darwin")
	if !e.Counts || e.Record == nil || e.Record.Version != "0.175.0" {
		t.Errorf("entry after an upgrade = %+v", e)
	}
}

// ships is a session host holding one ship per name, whose pane options a hook then writes.
func ships(t *testing.T, fleet, harness, copilotVersion string) []sessionhost.Session {
	t.Helper()
	return shipLaunched(t, fleet, harness, copilotVersion, "")
}

// shipLaunched is a ship stamped with when it launched.
func shipLaunched(t *testing.T, fleet, harness, copilotVersion, launched string) []sessionhost.Session {
	t.Helper()
	h := fakehost.New()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { h.Run(ctx); close(done) }()
	t.Cleanup(func() { cancel(); <-done })
	<-h.Ready()
	pane, err := h.StartSession(ctx, sessionhost.SessionSpec{Name: "vane", Dir: t.TempDir(), Argv: []string{"sh"},
		Options: [][2]string{{"name", "Vane"}, {"fleet", fleet}, {"harness", harness}, {"launched", launched}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := h.SetOptions(ctx, sessionhost.PaneTarget(pane), []sessionhost.Option{{Name: strings.TrimPrefix(sessionhost.CopilotVersionOption, sessionhost.Prefix), Value: copilotVersion}}); err != nil {
		t.Fatal(err)
	}
	got, _ := h.Snapshot()
	return got
}

func TestACopilotShipsOwnVersionIsRecordedOverTheDetectedOne(t *testing.T) {
	home := t.TempDir()
	detected(t, home, "work", "copilot", "GitHub Copilot CLI 1.0.120.")
	detected(t, home, "home", "copilot", "GitHub Copilot CLI 1.0.120.")
	if err := store(home, nil).SeeShips(ships(t, "work", "copilot", "1.0.126")); err != nil {
		t.Fatalf("SeeShips: %v", err)
	}
	// The ship is gone and Admiral restarted: a new store over the same home still has it.
	s := service(home, "darwin")
	if got := recordedVersion(t, s, coPath, coBody); got != "1.0.126" {
		t.Errorf("work's version = %q, want the ship's 1.0.126", got)
	}
	if got := recordedVersion(t, s, "/api/fleets/home/risk-acceptance/copilot/darwin", coBody); got != "1.0.120" {
		t.Errorf("home's version = %q, want the detected 1.0.120", got)
	}
}

func TestAnOlderShipStillRunningNeverReplacesANewerShipsVersion(t *testing.T) {
	home := t.TempDir()
	older := shipLaunched(t, "work", "copilot", "1.0.100", "2026-12-01T09:00:00Z")
	newer := shipLaunched(t, "work", "copilot", "1.0.126", "2026-12-02T09:00:00Z")
	if err := store(home, nil).SeeShips(append(older, newer...)); err != nil {
		t.Fatal(err)
	}
	// The newer ship ends while the older one keeps running.
	if err := store(home, nil).SeeShips(older); err != nil {
		t.Fatal(err)
	}
	if got := recordedVersion(t, service(home, "darwin"), coPath, coBody); got != "1.0.126" {
		t.Errorf("version = %q, want the newer ship's 1.0.126", got)
	}
}

func TestAShipThatIsNotCopilotSaysNothingAboutCopilotsVersion(t *testing.T) {
	home := t.TempDir()
	detected(t, home, "work", "copilot", "GitHub Copilot CLI 1.0.120.")
	if err := store(home, nil).SeeShips(ships(t, "work", "codex", "1.0.126")); err != nil {
		t.Fatalf("SeeShips: %v", err)
	}
	if got := recordedVersion(t, service(home, "darwin"), coPath, coBody); got != "1.0.120" {
		t.Errorf("version = %q, want 1.0.120", got)
	}
}

func sorted(s []string) []string {
	out := append([]string(nil), s...)
	for i := range out {
		for j := i + 1; j < len(out); j++ {
			if out[j] < out[i] {
				out[i], out[j] = out[j], out[i]
			}
		}
	}
	return out
}

func TestTheListCarriesTheVersionEachFleetRunsNow(t *testing.T) {
	home := t.TempDir()
	detected(t, home, "work", "codex", "codex-cli 0.175.0")
	s := service(home, "darwin")
	for _, platform := range []string{"darwin", "windows"} {
		if got := find(t, s, "work", "codex", platform).Version; got != "0.175.0" {
			t.Errorf("work codex %s version = %q, want 0.175.0", platform, got)
		}
	}
	if got := find(t, s, "home", "codex", "darwin").Version; got != "" {
		t.Errorf("a fleet that never ran Codex has version %q, want none", got)
	}
}

func TestTheListAsksAHarnessNeverDetectedForItsVersion(t *testing.T) {
	exe := filepath.Join(t.TempDir(), "codex")
	testexe.Write(t, exe, "#!/bin/sh\necho 'codex-cli 0.176.0'\n")
	s := service(t.TempDir(), "darwin", versionFleet("codex", exe))
	if got := find(t, s, "work", "codex", "darwin").Version; got != "0.176.0" {
		t.Errorf("version = %q, want 0.176.0", got)
	}
}

func TestALinuxStationAcceptsItsOwnListAndAnotherPlatformCannot(t *testing.T) {
	home := t.TempDir()
	body := `{"ids":["guard-unchecked","readonly-codex-rules","advisor-not-consulted","role-is-label"]}`
	if e := find(t, service(home, "linux"), "work", "codex", "linux"); e.Counts || len(e.Risks) != 4 {
		t.Fatalf("a fresh linux entry = %+v, want 4 risks and nothing accepted", e)
	}
	if e := decode[entry](t, write(service(home, "linux"), "POST", "/api/fleets/work/risk-acceptance/codex/linux", body)); !e.Counts {
		t.Errorf("accepting the whole linux list left it unaccepted: %+v", e)
	}
	msg := refused(t, write(service(home, "darwin"), "POST", "/api/fleets/work/risk-acceptance/codex/linux", body), http.StatusConflict)
	if !strings.Contains(msg, "Linux") || !strings.Contains(msg, "station") {
		t.Errorf("message = %q, want it to say it's done on a Linux station", msg)
	}
}
