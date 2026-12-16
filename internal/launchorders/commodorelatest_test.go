// What the routes say about Commodore once the latest version is known.
package launchorders_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
)

// Rows stay raw maps so that an absent field is told from an empty one.
func (r *cmdrig) rows(path string) map[string]map[string]any {
	r.t.Helper()
	resp, err := http.Get(r.srv.URL + path)
	if err != nil {
		r.t.Fatal(err)
	}
	defer resp.Body.Close()
	var body struct {
		Docks []map[string]any `json:"docks"`
	}
	if resp.StatusCode != http.StatusOK || json.NewDecoder(resp.Body).Decode(&body) != nil {
		r.t.Fatalf("GET %s = %d, want 200 and JSON", path, resp.StatusCode)
	}
	out := map[string]map[string]any{}
	for _, d := range body.Docks {
		out[d["fleet"].(string)+"/"+d["harness"].(string)] = d
	}
	return out
}

func (r *cmdrig) knows(latest string) { r.latest.Store(&latest) }

func TestStatusReportsAPluginBehindTheLatestOnEveryHarness(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	for _, h := range []string{"claude", "codex", "copilot"} {
		r.installPlugin(h, "3.8.0")
	}
	r.knows("3.8.1")
	for _, path := range []string{"/api/commodore/status", "/api/fleets/work/commodore"} {
		got := r.rows(path)
		for _, h := range []string{"claude", "codex", "copilot"} {
			d := got["work/"+h]
			if d["state"] != "update-available" || d["installed"] != "3.8.0" || d["latest"] != "3.8.1" {
				t.Errorf("%s work/%s = %v, want update-available, installed 3.8.0, latest 3.8.1", path, h, d)
			}
		}
	}
}

func TestStatusCarriesTheLatestOnEveryRowWhateverTheState(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	r.installPlugin("claude", "3.4.0")
	r.installPlugin("codex", "3.8.1")
	writeFile(t, filepath.Join(r.identity("work", "copilot"), "skills", "commodore", "SKILL.md"), "---\nname: commodore\ndescription: x\n---\n")
	r.knows("3.8.1")
	got := r.rows("/api/commodore/status")
	for key, state := range map[string]string{"work/claude": "outdated", "work/codex": "ok", "work/copilot": "unknown-version", "nobin/claude": "missing"} {
		if d := got[key]; d["state"] != state || d["latest"] != "3.8.1" {
			t.Errorf("%s = %v, want %s with latest 3.8.1", key, d, state)
		}
	}
	if got["work/copilot"]["loose"] != true {
		t.Errorf("work/copilot = %v, want loose", got["work/copilot"])
	}
}

func TestStatusNamesNoLatestUntilOneIsKnown(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")
	if d := r.rows("/api/commodore/status")["work/claude"]; d["state"] != "update-available" {
		t.Fatalf("with a latest known work/claude = %v, want update-available", d)
	}
	r.knows("")
	got := r.rows("/api/commodore/status")
	if d := got["work/claude"]; d["state"] != "ok" {
		t.Errorf("work/claude = %v, want ok once the latest is forgotten", d)
	}
	for key, d := range got {
		if _, ok := d["latest"]; ok {
			t.Errorf("%s = %v, want no latest", key, d)
		}
	}
}

func TestTheLaunchDialogsSkillsRouteNeverSaysAnUpdateIsAvailable(t *testing.T) {
	r := newCmdRig(t, &fakeInstaller{}, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")
	if d := r.rows("/api/commodore/status")["work/claude"]; d["state"] != "update-available" {
		t.Fatalf("status work/claude = %v, want update-available", d)
	}
	if c := r.commodoreField("work", "claude"); c["state"] != "ok" || c["latest"] != nil {
		t.Errorf("skills commodore = %v, want ok with no latest", c)
	}
}

// behind is a rig whose work claude dock has 3.8.0 with 3.8.1 known to be the latest.
func behind(t *testing.T) *cmdrig {
	t.Helper()
	r := newCmdRig(t, nil, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")
	return r
}

var updateClaude = map[string]any{"fleet": "work", "harness": "claude", "action": "update"}

var claudeUpdate = []string{"claude plugin marketplace update jbuffinskills", "claude plugin update jasonbuffin@jbuffinskills"}

func TestAnInstallAnswersAgainstTheLatest(t *testing.T) {
	install := map[string]any{"fleet": "work", "harness": "claude", "action": "install"}
	for _, c := range []struct {
		landed, state string
		commands      []string
	}{
		{"3.8.1", "ok", nil},
		{"3.8.0", "update-available", []string{"claude plugin marketplace add jbuffin/skills", "claude plugin install jasonbuffin@jbuffinskills"}},
	} {
		r := newCmdRig(t, nil, nil)
		r = newCmdRigWith(t, r, r.installerWriting(c.landed))
		r.knows("3.8.1")
		code, body := r.post(install)
		if code != http.StatusOK || body["state"] != c.state || body["latest"] != "3.8.1" {
			t.Errorf("install landing %s = %d %v, want 200, %s with latest 3.8.1", c.landed, code, body, c.state)
		}
		var want any
		if c.commands != nil {
			want = r.byHand("claude", c.commands...)
		}
		if !reflect.DeepEqual(body["commands"], want) {
			t.Errorf("install landing %s: commands = %v, want %v", c.landed, body["commands"], want)
		}
	}
}

func TestUpdateOnAPluginBehindTheLatestBringsItUpToDate(t *testing.T) {
	r := behind(t)
	inst := r.installerWriting("3.8.1")
	r = newCmdRigWith(t, r, inst)
	r.knows("3.8.1")
	code, body := r.post(updateClaude)
	if code != http.StatusOK || body["state"] != "ok" || body["version"] != "3.8.1" || body["latest"] != "3.8.1" || body["commands"] != nil {
		t.Errorf("update = %d %v, want 200, ok at 3.8.1 and no commands", code, body)
	}
	if got := inst.called(); !slices.Equal(got, []string{"claude update"}) {
		t.Errorf("installer calls = %q, want one update", got)
	}
}

func TestAnUpdateThatLeavesThePluginBehindSaysSoWithTheCommands(t *testing.T) {
	r := behind(t)
	r = newCmdRigWith(t, r, &fakeInstaller{})
	r.knows("3.8.1")
	code, body := r.post(updateClaude)
	if code != http.StatusOK || body["state"] != "update-available" || body["installed"] != "3.8.0" || body["latest"] != "3.8.1" {
		t.Errorf("update = %d %v, want 200, update-available, installed 3.8.0, latest 3.8.1", code, body)
	}
	if !reflect.DeepEqual(body["commands"], r.byHand("claude", claudeUpdate...)) {
		t.Errorf("commands = %v, want the refresh and update commands", body["commands"])
	}
}

func TestAFailedUpdateFromBehindTheLatestKeepsThatState(t *testing.T) {
	r := behind(t)
	r = newCmdRigWith(t, r, &fakeInstaller{output: "nope\n", err: errors.New("exit status 1")})
	r.knows("3.8.1")
	code, body := r.post(updateClaude)
	state, _ := body["state"].(map[string]any)
	if code != http.StatusBadGateway || state["state"] != "update-available" || state["installed"] != "3.8.0" || state["latest"] != "3.8.1" {
		t.Errorf("update = %d %v, want 502 with state update-available", code, body)
	}
	if !reflect.DeepEqual(body["commands"], r.byHand("claude", claudeUpdate...)) {
		t.Errorf("commands = %v, want the refresh and update commands", body["commands"])
	}
}

func TestUpdateAtTheLatestIsRefusedNamingTheLatest(t *testing.T) {
	r := newCmdRig(t, &fakeInstaller{}, nil)
	r.installPlugin("claude", "3.8.1")
	r.knows("3.8.1")
	code, body := r.post(updateClaude)
	state, _ := body["state"].(map[string]any)
	if code != http.StatusConflict || body["code"] != "nothing-to-update" || state["state"] != "ok" || state["latest"] != "3.8.1" {
		t.Errorf("update = %d %v, want 409 nothing-to-update with state ok and latest 3.8.1", code, body)
	}
}

// Each dock updates in its own configuration directory and no other.
func TestUpdatingOneFleetsDockLeavesTheOthersBehind(t *testing.T) {
	r := behind(t)
	r.installPlugin("codex", "3.8.0")
	r = newCmdRigWith(t, r, r.installerWriting("3.8.1"))
	r.knows("3.8.1")
	if code, body := r.post(updateClaude); code != http.StatusOK || body["state"] != "ok" {
		t.Fatalf("update = %d %v, want 200 ok", code, body)
	}
	if d := r.rows("/api/commodore/status")["work/codex"]; d["state"] != "update-available" || d["installed"] != "3.8.0" {
		t.Errorf("work/codex = %v, want it still behind at 3.8.0", d)
	}
}
