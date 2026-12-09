package launchorders_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

type statusDock struct {
	Fleet     string `json:"fleet"`
	FleetName string `json:"fleet_name"`
	Harness   string `json:"harness"`
	Found     bool   `json:"executable_found"`
	State     string `json:"state"`
	Installed string `json:"installed"`
	Minimum   string `json:"minimum"`
}

// status reads GET /api/commodore/status, keyed by "fleet/harness".
func (r *cmdrig) status() map[string]statusDock {
	r.t.Helper()
	resp, err := http.Get(r.srv.URL + "/api/commodore/status")
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Docks []statusDock `json:"docks"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil {
		r.t.Fatalf("GET /api/commodore/status = %d, want 200 and JSON", resp.StatusCode)
	}
	out := map[string]statusDock{}
	for _, d := range body.Docks {
		out[d.Fleet+"/"+d.Harness] = d
	}
	if len(out) != len(body.Docks) {
		r.t.Fatalf("docks = %v, want each fleet and harness once", body.Docks)
	}
	return out
}

func TestStatusListsEveryDockOfEveryFleetWithItsState(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	got := r.status()
	for _, key := range []string{"work/claude", "work/copilot", "work/codex", "nobin/claude", "twin/claude"} {
		d, ok := got[key]
		if !ok {
			t.Errorf("status lacks %s: %v", key, got)
			continue
		}
		if d.State != "missing" {
			t.Errorf("%s state = %q, want missing", key, d.State)
		}
	}
	if len(got) != 5 {
		t.Errorf("status has %d docks, want 5", len(got))
	}
	if d := got["work/claude"]; d.FleetName != "Work" {
		t.Errorf("work/claude fleet_name = %q, want Work", d.FleetName)
	}
	if d := got["nobin/claude"]; d.FleetName != "No binary" {
		t.Errorf("nobin/claude fleet_name = %q, want No binary", d.FleetName)
	}
	for key, d := range got {
		if want := key != "nobin/claude"; d.Found != want {
			t.Errorf("%s executable_found = %v, want %v", key, d.Found, want)
		}
	}
}

func TestStatusReportsOutdatedWithInstalledAndMinimumAndOkAndUnknownVersion(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	r.installPlugin("claude", "3.1.0")
	r.installPlugin("codex", "3.5.0")
	writeFile(t, filepath.Join(r.identity("work", "copilot"), "skills", "commodore", "SKILL.md"), "---\nname: commodore\ndescription: x\n---\n")
	got := r.status()
	if d := got["work/claude"]; d.State != "outdated" || d.Installed != "3.1.0" || d.Minimum != "3.5.0" {
		t.Errorf("work/claude = %+v, want outdated, installed 3.1.0, minimum 3.5.0", d)
	}
	if d := got["twin/claude"]; d.State != "outdated" {
		t.Errorf("twin/claude = %+v, want outdated: it shares work's identity", d)
	}
	if d := got["work/codex"]; d.State != "ok" {
		t.Errorf("work/codex = %+v, want ok", d)
	}
	if d := got["work/copilot"]; d.State != "unknown-version" {
		t.Errorf("work/copilot = %+v, want unknown-version", d)
	}
	if d := got["nobin/claude"]; d.State != "missing" || d.Installed != "" {
		t.Errorf("nobin/claude = %+v, want missing with no installed version", d)
	}
}

func TestStatusIsAReadThatInstallsNothing(t *testing.T) {
	inst := &fakeInstaller{}
	r := newCmdRig(t, inst, nil)
	r.status()
	r.status()
	if got := inst.called(); len(got) != 0 {
		t.Errorf("installer calls = %q, want none from a status read", got)
	}
	if got := r.status()["work/claude"].State; got != "missing" {
		t.Errorf("work/claude after reading = %q, want still missing", got)
	}
}
