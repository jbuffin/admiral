package cli

import (
	"bytes"
	"encoding/json"
	"github.com/jbuffin/admiral/internal/computer"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/home"
)

// `admiral stations` against a stand-in for this Mac's server.

const (
	studioID  = "11111111111111111111111111111111"
	twinOneID = "22222222222222222222222222222222"
	twinTwoID = "33333333333333333333333333333333"
	selfID    = "44444444444444444444444444444444"
)

type fakeStations struct {
	port      string
	addStatus int
	addBody   string
	links     []any
	// What GET /api/config and PUT /api/home-station answer with.
	home         string
	configStatus int
	homeStatus   int
	homeBody     string
	// What GET /api/stations/{id}/removal answers with.
	removal string

	mu   sync.Mutex
	sent []seen
}

func startStationsFake(t *testing.T) *fakeStations {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	f := &fakeStations{configStatus: http.StatusOK, homeStatus: http.StatusOK, homeBody: `{"type":"config"}`, addStatus: http.StatusOK, addBody: `{"station":{"id":"` + studioID + `","name":"Mac Studio"}}`,
		removal: `{"name":"Mac Studio","ships":12,"moored":3,"keeps_running_on":"MacBook Pro","known":"live"}`}
	row := func(id, name, node string) map[string]string {
		return map[string]string{"id": id, "name": name, "login": "alice@example.com", "node": node, "pairedAt": "2026-03-04T12:06:07Z", "lastSeen": "2026-03-04T12:36:07Z"}
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		path := strings.Replace(r.URL.Path, "/api/v1/", "/api/", 1)
		if path == "/api/ships" {
			_ = json.NewEncoder(w).Encode(map[string]any{"ships": []any{}, "home": home.ID(dir)})
			return
		}
		f.mu.Lock()
		f.sent = append(f.sent, seen{Method: r.Method, Path: path, Auth: r.Header.Get("Authorization"), Body: string(b)})
		f.mu.Unlock()
		switch {
		case path == "/api/stations" && r.Method == http.MethodGet:
			_ = json.NewEncoder(w).Encode(map[string]any{
				"self": map[string]string{"id": selfID, "name": "Laptop"},
				"stations": []any{row(studioID, "Mac Studio", "studio.tailnet.ts.net"),
					row(twinOneID, "Mini", "mini-1.tailnet.ts.net"), row(twinTwoID, "Mini", "mini-2.tailnet.ts.net")},
				"links": f.links,
			})
		case path == "/api/stations" && r.Method == http.MethodPost:
			w.WriteHeader(f.addStatus)
			_, _ = w.Write([]byte(f.addBody))
		case strings.HasSuffix(path, "/removal") && r.Method == http.MethodGet:
			_, _ = w.Write([]byte(f.removal))
		case path == "/api/config" && r.Method == http.MethodGet:
			w.WriteHeader(f.configStatus)
			if f.configStatus != http.StatusOK {
				_, _ = w.Write([]byte(`{"error":"config unreadable"}`))
				return
			}
			_ = json.NewEncoder(w).Encode(map[string]any{"type": "config", "home_station": f.home})
		case path == "/api/home-station" && r.Method == http.MethodPut:
			w.WriteHeader(f.homeStatus)
			_, _ = w.Write([]byte(f.homeBody))
		case strings.HasPrefix(path, "/api/stations/") && r.Method == http.MethodDelete:
			w.WriteHeader(http.StatusNoContent)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	u, _ := url.Parse(srv.URL)
	f.port = u.Port()
	return f
}

func (f *fakeStations) changes() []seen {
	f.mu.Lock()
	defer f.mu.Unlock()
	var out []seen
	for _, s := range f.sent {
		if s.Method != http.MethodGet {
			out = append(out, s)
		}
	}
	return out
}

func runStations(stdin string, args ...string) (stdout string, err error) {
	stdout, _, err = runStationsBoth(stdin, args...)
	return stdout, err
}

func runStationsBoth(stdin string, args ...string) (stdout, stderr string, err error) {
	var out, errOut bytes.Buffer
	err = Stations(args, IO{In: strings.NewReader(stdin), Out: &out, Err: &errOut})
	return out.String(), errOut.String(), err
}

func lineWith(out, s string) string {
	for _, l := range strings.Split(out, "\n") {
		if strings.Contains(l, s) {
			return l
		}
	}
	return ""
}

func TestStationsListsThisMacAndThePairedOnes(t *testing.T) {
	f := startStationsFake(t)
	out, err := runStations("", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	if l := lineWith(out, "Laptop"); !strings.Contains(strings.ToLower(l), "this mac") {
		t.Errorf("this station's line %q is not marked as this Mac:\n%s", l, out)
	}
	studio := lineWith(out, "Mac Studio")
	for _, want := range []string{"alice@example.com", "studio.tailnet.ts.net"} {
		if !strings.Contains(studio, want) {
			t.Errorf("line %q lacks %q:\n%s", studio, want, out)
		}
	}
	if strings.Contains(strings.ToLower(studio), "this mac") {
		t.Errorf("a paired station is marked as this Mac: %q", studio)
	}
	// Times print in local time, so the date depends on the zone the test runs in.
	day := time.Date(2026, 3, 4, 12, 6, 7, 0, time.UTC).Local().Format("2006-01-02")
	if strings.Contains(out, "06:07Z") || strings.Count(studio, day) != 2 {
		t.Errorf("line %q must show readable paired and last-seen times", studio)
	}
}

func TestStationsJSONPrintsTheServersBody(t *testing.T) {
	f := startStationsFake(t)
	out, err := runStations("", "--json", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Self     struct{ ID string }
		Stations []struct{ ID, Node string }
	}
	if err := json.Unmarshal([]byte(out), &got); err != nil || got.Self.ID != selfID || len(got.Stations) != 3 || got.Stations[0].ID != studioID {
		t.Errorf("--json output = %q (err %v)", out, err)
	}
}

func TestStationsListsTheLinksAfterTheStations(t *testing.T) {
	f := startStationsFake(t)
	link := func(id string, refs ...string) map[string]any {
		var fleets []any
		for i := 0; i < len(refs); i += 2 {
			fleets = append(fleets, map[string]string{"station": refs[i], "fleet": refs[i+1]})
		}
		return map[string]any{"id": id, "fleets": fleets}
	}
	f.links = []any{link("l1", selfID, "home", studioID, "work"), link("l2", twinOneID, "notes", twinTwoID, "games")}
	out, err := runStations("", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	named := lineWith(out, "Laptop/home")
	if !strings.Contains(named, "Mac Studio/work") {
		t.Errorf("no line names the link of Laptop/home and Mac Studio/work:\n%s", out)
	}
	// Two stations are named Mini, so a name would not say which.
	twins := lineWith(out, twinOneID+"/notes")
	if !strings.Contains(twins, twinTwoID+"/games") || strings.Contains(out, "Mini/") {
		t.Errorf("the link between the two Minis must name them by id:\n%s", out)
	}
	if strings.Index(out, "Laptop/home") < strings.Index(out, "mini-2.tailnet.ts.net") {
		t.Errorf("links must come after the stations table:\n%s", out)
	}
}

func TestStationsAddSendsTheNameAndTheCodeFromStdin(t *testing.T) {
	f := startStationsFake(t)
	out, err := runStations("ABCD-EFGH\nsecond line\n", "add", "studio", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	m := f.changes()
	var body struct{ Name, Code string }
	if len(m) != 1 || m[0].Method != http.MethodPost || m[0].Path != "/api/stations" || json.Unmarshal([]byte(m[0].Body), &body) != nil {
		t.Fatalf("sent %+v, want one POST /api/stations", m)
	}
	if body.Name != "studio" || body.Code != "ABCD-EFGH" || m[0].Auth != "" {
		t.Errorf("sent %+v with Authorization %q, want studio and the first stdin line, no token", body, m[0].Auth)
	}
	if !strings.Contains(out, "Mac Studio") {
		t.Errorf("output %q does not name the paired station", out)
	}
}

func TestStationsAddPrintsTheWarningsAfterWhatItPaired(t *testing.T) {
	const theirs = "The Tailscale key of studio.tailnet.ts.net expires on March 3, 2027."
	const own = "The Tailscale key of this Mac expires on April 4, 2027."
	cases := []struct {
		name     string
		warnings []string
		want     string
	}{
		{"none", []string{}, "Paired with Mac Studio.\n"},
		{"one a computer", []string{theirs, own}, "Paired with Mac Studio.\n" + theirs + "\n" + own + "\n"},
		{"holding escapes", []string{"x\x1b[2J\u009by"}, "Paired with Mac Studio.\nx [2J y\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			f := startStationsFake(t)
			body, err := json.Marshal(map[string]any{"station": map[string]string{"id": studioID, "name": "Mac Studio"}, "warnings": c.warnings})
			if err != nil {
				t.Fatal(err)
			}
			f.addBody = string(body)
			out, err := runStations("ABCD-EFGH\n", "add", "studio", "--port", f.port)
			if err != nil || out != c.want {
				t.Errorf("output %q (err %v), want %q and success", out, err, c.want)
			}
		})
	}
}

func TestStationsAddReadsACodeWithNoNewline(t *testing.T) {
	f := startStationsFake(t)
	if _, err := runStations("ABCD-EFGH", "add", "--port", f.port, "studio"); err != nil {
		t.Fatal(err)
	}
	if m := f.changes(); len(m) != 1 || !strings.Contains(m[0].Body, `"ABCD-EFGH"`) {
		t.Errorf("sent %+v", m)
	}
}

func TestStationsAddPrintsTheServersReason(t *testing.T) {
	f := startStationsFake(t)
	f.addStatus, f.addBody = http.StatusBadRequest, `{"error":"no Mac named studio on your tailnet"}`
	_, err := runStations("ABCD-EFGH\n", "add", "studio", "--port", f.port)
	if err == nil || isUsage(err) || !strings.Contains(err.Error(), "no Mac named studio on your tailnet") {
		t.Errorf("err = %v, want a plain error with the server's reason", err)
	}
}

// The reason can hold text the other station chose.
func TestStationsAddKeepsEscapesOutOfTheReason(t *testing.T) {
	f := startStationsFake(t)
	f.addStatus, f.addBody = http.StatusBadRequest, `{"error":"x\u001b]0;owned\u0007\u009b2J wrong code"}`
	_, err := runStations("ABCD-EFGH\n", "add", "studio", "--port", f.port)
	if err == nil || !strings.Contains(err.Error(), "wrong code") || strings.ContainsAny(err.Error(), "\x1b\x07\u009b") {
		t.Errorf("err = %q, want the reason without control characters", err)
	}
}

func TestStationsAddWithNoCodeAsksNothingOfTheServer(t *testing.T) {
	for _, stdin := range []string{"", "\n"} {
		f := startStationsFake(t)
		_, err := runStations(stdin, "add", "studio", "--port", f.port)
		if err == nil || !strings.Contains(strings.ToLower(err.Error()), "code") {
			t.Errorf("stdin %q: err = %v, want one about the missing code", stdin, err)
		}
		if m := f.changes(); len(m) != 0 {
			t.Errorf("stdin %q: sent %+v", stdin, m)
		}
	}
}

func TestStationsRemoveByNameAndById(t *testing.T) {
	for target, id := range map[string]string{"Mac Studio": studioID, studioID: studioID, twinTwoID: twinTwoID} {
		f := startStationsFake(t)
		if _, err := runStations("", "remove", target, "--yes", "--port", f.port); err != nil {
			t.Fatalf("remove %s: %v", target, err)
		}
		if m := f.changes(); len(m) != 1 || m[0].Method != http.MethodDelete || m[0].Path != "/api/stations/"+id {
			t.Errorf("remove %s sent %+v, want one DELETE of %s", target, m, id)
		}
	}
}

func TestStationsRemoveRefusesAnAmbiguousOrUnknownName(t *testing.T) {
	for target, wants := range map[string][]string{"Mini": {twinOneID, twinTwoID}, "Nowhere": {"Nowhere"}} {
		f := startStationsFake(t)
		_, err := runStations("", "remove", target, "--port", f.port)
		if err == nil || isUsage(err) {
			t.Fatalf("remove %s: err = %v, want a plain error (exit 1)", target, err)
		}
		for _, want := range wants {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("remove %s: %q lacks %q", target, err, want)
			}
		}
		// remove only reaches paired stations, so it must not take home's wording.
		if target == "Nowhere" && (!strings.Contains(err.Error(), "no paired station") || strings.Contains(err.Error(), "this Mac")) {
			t.Errorf("remove %s: %q must name only paired stations", target, err)
		}
		if m := f.changes(); len(m) != 0 {
			t.Errorf("remove %s sent %+v", target, m)
		}
	}
}

func TestStationsRejectsWrongArguments(t *testing.T) {
	f := startStationsFake(t)
	for _, args := range [][]string{{"extra"}, {"add"}, {"add", "a", "b"}, {"remove"}, {"remove", "a", "b"}} {
		if _, err := runStations("ABCD-EFGH\n", append(args, "--port", f.port)...); !isUsage(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
	if m := f.changes(); len(m) != 0 {
		t.Errorf("sent %+v", m)
	}
}

func TestStationsUsageListsRemoveAndLeave(t *testing.T) {
	u := Usage("stations")
	for _, want := range []string{"admiral stations add <name>", "admiral stations remove <name", "admiral stations leave", "--yes", "admiral stations home"} {
		if !strings.Contains(u, want) {
			t.Errorf("usage %q lacks %q", u, want)
		}
	}
	if strings.Contains(u, "record on") {
		t.Errorf("usage %q still says remove changes one record", u)
	}
}

func TestStationsUsageNamesTheComputerItIsUsedOn(t *testing.T) {
	t.Cleanup(computer.SetGOOS("linux"))
	u := Usage("stations")
	if !strings.Contains(u, "this computer") || strings.Contains(u, "Mac") {
		t.Errorf("usage on Linux = %q, want it to say this computer and never Mac", u)
	}
}

// sentHome returns the station of the one PUT /api/home-station the command sent.
func sentHome(t *testing.T, f *fakeStations) string {
	t.Helper()
	m := f.changes()
	var body map[string]string
	if len(m) != 1 || m[0].Method != http.MethodPut || m[0].Path != "/api/home-station" || json.Unmarshal([]byte(m[0].Body), &body) != nil {
		t.Fatalf("sent %+v, want one PUT /api/home-station", m)
	}
	station, ok := body["station"]
	if !ok || len(body) != 1 {
		t.Fatalf("body %q, want only a station", m[0].Body)
	}
	return station
}

func TestStationsHomePrintsTheHomeStation(t *testing.T) {
	const unheld = "55555555555555555555555555555555"
	for name, c := range map[string]struct{ home, want string }{
		"a paired station":    {studioID, "Mac Studio\t" + studioID},
		"this Mac":            {selfID, "Laptop\t" + selfID},
		"a shared name":       {twinOneID, twinOneID + "\t" + twinOneID},
		"an id not held here": {unheld, unheld + "\t" + unheld},
	} {
		t.Run(name, func(t *testing.T) {
			f := startStationsFake(t)
			f.home = c.home
			out, err := runStations("", "home", "--port", f.port)
			if err != nil || out != c.want+"\n" {
				t.Errorf("out = %q, err = %v, want the line %q", out, err, c.want)
			}
		})
	}
}

func TestStationsHomeUnsetSaysSoOnStderr(t *testing.T) {
	f := startStationsFake(t)
	out, errOut, err := runStationsBoth("", "home", "--port", f.port)
	if err != nil || out != "" {
		t.Errorf("out = %q, err = %v, want nothing on stdout and exit 0", out, err)
	}
	for _, want := range []string{"no home station", "opened on"} {
		if !strings.Contains(strings.ToLower(errOut), want) {
			t.Errorf("stderr %q lacks %q", errOut, want)
		}
	}
}

func TestStationsHomeSetsByNameOrID(t *testing.T) {
	for name, c := range map[string]struct {
		args     func(port string) []string
		id, said string
	}{
		"by name":                {func(p string) []string { return []string{"Mac Studio", "--port", p} }, studioID, "Mac Studio"},
		"by id":                  {func(p string) []string { return []string{studioID, "--port", p} }, studioID, "Mac Studio"},
		"this Mac by name":       {func(p string) []string { return []string{"Laptop", "--port", p} }, selfID, "Laptop"},
		"an id with shared name": {func(p string) []string { return []string{twinOneID, "--port", p} }, twinOneID, twinOneID},
		"a flag before the key":  {func(p string) []string { return []string{"--port", p, "Mac Studio"} }, studioID, "Mac Studio"},
	} {
		t.Run(name, func(t *testing.T) {
			f := startStationsFake(t)
			out, err := runStations("", append([]string{"home"}, c.args(f.port)...)...)
			if err != nil {
				t.Fatal(err)
			}
			if got := sentHome(t, f); got != c.id {
				t.Errorf("sent station %q, want %q", got, c.id)
			}
			if want := "Home station: " + c.said + ".\n"; out != want {
				t.Errorf("out = %q, want %q", out, want)
			}
		})
	}
}

func TestStationsHomeClear(t *testing.T) {
	f := startStationsFake(t)
	out, err := runStations("", "home", "--clear", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	if got := sentHome(t, f); got != "" {
		t.Errorf("sent station %q, want the empty string", got)
	}
	if strings.Count(out, "\n") != 1 || !strings.Contains(strings.ToLower(out), "cleared") || !strings.Contains(out, "opened on") {
		t.Errorf("out = %q, want one line saying it is cleared and where hand launches run", out)
	}
}

func TestStationsHomeRefusesAnAmbiguousOrUnknownKey(t *testing.T) {
	for key, wants := range map[string][]string{
		"Mini":    {twinOneID, twinTwoID},
		"Nowhere": {"Nowhere", "this Mac or a paired station"},
	} {
		f := startStationsFake(t)
		_, err := runStations("", "home", key, "--port", f.port)
		if err == nil || isUsage(err) {
			t.Fatalf("home %s: err = %v, want a plain error (exit 1)", key, err)
		}
		for _, want := range wants {
			if !strings.Contains(err.Error(), want) {
				t.Errorf("home %s: %q lacks %q", key, err, want)
			}
		}
		if m := f.changes(); len(m) != 0 {
			t.Errorf("home %s sent %+v", key, m)
		}
	}
}

func TestStationsHomeRejectsWrongArguments(t *testing.T) {
	f := startStationsFake(t)
	for _, args := range [][]string{{"home", "Mac Studio", "--clear"}, {"home", "Mac Studio", "Laptop"}} {
		if _, err := runStations("", append(args, "--port", f.port)...); !isUsage(err) {
			t.Errorf("%v: err = %v, want a usage error", args, err)
		}
	}
	if m := f.changes(); len(m) != 0 {
		t.Errorf("sent %+v", m)
	}
}

func TestStationsHomePrintsTheServersRefusal(t *testing.T) {
	f := startStationsFake(t)
	f.homeStatus, f.homeBody = http.StatusUnprocessableEntity, `{"error":"x\u001b]0;owned\u0007\u009b2J not paired here"}`
	out, err := runStations("", "home", "Mac Studio", "--port", f.port)
	if err == nil || isUsage(err) || !strings.Contains(err.Error(), "not paired here") || strings.ContainsAny(err.Error(), "\x1b\x07\u009b") {
		t.Errorf("err = %q, want the server's reason without control characters", err)
	}
	if out != "" {
		t.Errorf("out = %q, want nothing after a refusal", out)
	}
	sentHome(t, f)
}

func TestStationsHomeFailsWhenTheConfigCannotBeRead(t *testing.T) {
	f := startStationsFake(t)
	f.configStatus = http.StatusInternalServerError
	out, err := runStations("", "home", "--port", f.port)
	if err == nil || isUsage(err) || !strings.Contains(err.Error(), "config unreadable") || out != "" {
		t.Errorf("out = %q, err = %v, want a plain error with the server's reason", out, err)
	}
	if m := f.changes(); len(m) != 0 {
		t.Errorf("sent %+v", m)
	}
}

func TestStationsMarksThisStationAsThisComputerOnLinux(t *testing.T) {
	defer computer.SetGOOS("linux")()
	f := startStationsFake(t)
	out, err := runStations("", "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	if l := lineWith(out, "Laptop"); !strings.Contains(strings.ToLower(l), "this computer") || strings.Contains(l, "Mac") {
		t.Errorf("this station's line %q is not marked as this computer:\n%s", l, out)
	}
}
