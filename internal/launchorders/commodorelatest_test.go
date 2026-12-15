// What the routes say about Commodore once the latest version is known.
package launchorders_test

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"testing"
)

// rows reads a status route as sent, keyed by "fleet/harness", so an absent field stays absent.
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

func TestOnlyTheStatusRoutesSayAnUpdateIsAvailable(t *testing.T) {
	r := newCmdRig(t, &fakeInstaller{}, nil)
	r.installPlugin("claude", "3.8.0")
	r.knows("3.8.1")
	if d := r.rows("/api/commodore/status")["work/claude"]; d["state"] != "update-available" {
		t.Fatalf("status work/claude = %v, want update-available", d)
	}
	if c := r.commodoreField("work", "claude"); c["state"] != "ok" || c["latest"] != nil {
		t.Errorf("skills commodore = %v, want ok with no latest", c)
	}
	code, m := r.post(map[string]any{"fleet": "work", "harness": "claude", "action": "update"})
	state, _ := m["state"].(map[string]any)
	if code != http.StatusConflict || m["code"] != "nothing-to-update" || state["state"] != "ok" || state["latest"] != nil {
		t.Errorf("update = %d %v, want 409 nothing-to-update with state ok", code, m)
	}
	code, m = r.post(map[string]any{"fleet": "work", "harness": "claude", "action": "install"})
	if code != http.StatusOK || m["state"] != "ok" || m["latest"] != nil {
		t.Errorf("install = %d %v, want 200 with state ok and no latest", code, m)
	}
}
