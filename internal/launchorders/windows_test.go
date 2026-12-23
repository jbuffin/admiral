// What the launch dialog is told on a Windows station about Commodore, and that Install and Update still run.
package launchorders_test

import (
	"net/http"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/computer"
)

func TestAWindowsStationUpdatesACommodoreWhoseVersionItCantRead(t *testing.T) {
	r := newCmdRig(t, nil, nil)
	r.installPlugin("claude", "latest")
	inst := r.installerWriting("3.10.0")
	r = newCmdRigWith(t, r, inst)
	t.Cleanup(computer.SetGOOS("windows"))

	if c := r.commodoreField("work", "claude"); c["state"] != "unknown-version" {
		t.Errorf("commodore = %v, want unknown-version", c)
	}
	code, got := r.post(map[string]string{"fleet": "work", "harness": "claude", "action": "update"})
	if code != http.StatusOK || got["state"] != "ok" {
		t.Errorf("update = %d %v, want 200 and state ok", code, got)
	}
	if calls := inst.called(); !reflect.DeepEqual(calls, []string{"claude update"}) {
		t.Errorf("installer calls = %q", calls)
	}
}

func TestAWindowsStationInstallsAndUpdatesACommodoreItCantRunYet(t *testing.T) {
	const reason = "This Commodore doesn't run on Windows yet"
	r := newCmdRig(t, nil, nil)
	inst := r.installerWriting("3.9.9")
	r = newCmdRigWith(t, r, inst)
	body := map[string]string{"fleet": "work", "harness": "claude", "action": "install"}
	t.Cleanup(computer.SetGOOS("windows"))

	code, got := r.post(body)
	if code != http.StatusOK || got["state"] != "outdated" {
		t.Errorf("install of 3.9.9 = %d %v, want 200 and state outdated", code, got)
	}
	c := r.commodoreField("work", "claude")
	if c["state"] != "outdated" || c["minimum"] != "3.10.0" || c["reason"] != reason {
		t.Errorf("commodore on Windows = %v, want outdated, minimum 3.10.0 and reason %q", c, reason)
	}
	restore := computer.SetGOOS("darwin")
	if c := r.commodoreField("work", "claude"); c["state"] != "ok" || c["reason"] != nil {
		t.Errorf("commodore on a Mac = %v, want ok with no reason", c)
	}
	restore()

	inst.writes = r.installerWriting("3.10.0").writes
	body["action"] = "update"
	if code, got := r.post(body); code != http.StatusOK || got["state"] != "ok" {
		t.Errorf("update = %d %v, want 200 and state ok", code, got)
	}
	if c := r.commodoreField("work", "claude"); c["state"] != "ok" || c["reason"] != nil {
		t.Errorf("commodore after the update = %v, want ok with no reason", c)
	}
	if calls := inst.called(); !reflect.DeepEqual(calls, []string{"claude install", "claude update"}) {
		t.Errorf("installer calls = %q", calls)
	}
}
