// The Codex chat follows the station's Developer Mode, read on each call; a stub stands in for the Windows setting.
package config_test

import (
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestTheCodexChatWithoutDeveloperModeSaysHowToTurnItOn(t *testing.T) {
	const howTo = "Settings → System → For developers"
	p := probes{}
	p.pass("w", "codex")
	p.pass("w", "copilot")
	p.pass("x", "codex")
	m, _ := openWithProbes(t, joinFleets(chatFleet("w", ""), chatFleet("x", `{"harness":"codex"}`)), p)
	on := false
	var readErr error
	m.SetDeveloperMode(func() (bool, error) { return on, readErr })

	check := func(when string) {
		t.Helper()
		w := chatWireOf(t, m, "w")
		if !slices.Equal(w.Harnesses, []string{"claude", "copilot"}) {
			t.Errorf("%s: harnesses = %v, want claude and copilot, which need no Developer Mode", when, w.Harnesses)
		}
		for _, o := range w.HarnessOptions {
			if o.Harness == "codex" && (o.Offered || !strings.Contains(o.Reason, howTo)) {
				t.Errorf("%s: codex option = %+v, want not offered, saying %q", when, o, howTo)
			}
		}
		if x := chatWireOf(t, m, "x"); x.On || !strings.Contains(x.OffReason, howTo) {
			t.Errorf("%s: a chat set to codex has on=%v reason=%q, want off saying %q", when, x.On, x.OffReason, howTo)
		}
	}
	check("Developer Mode off")

	err := m.SetFleetFields("w", config.FleetFields{Chat: map[string]json.RawMessage{
		"harness": json.RawMessage(`"codex"`), "model": json.RawMessage(`"gpt-6.1-sol"`)}})
	if err == nil || !strings.Contains(err.Error(), howTo) {
		t.Errorf("saving codex with Developer Mode off: err = %v, want a refusal saying %q", err, howTo)
	}

	m.Reload()
	check("after a reload")

	readErr = errors.New("access is denied")
	check("Developer Mode unreadable")
	if x := chatWireOf(t, m, "x"); !strings.Contains(x.OffReason, "couldn't read") {
		t.Errorf("unreadable: reason = %q, want it to say the setting could not be read", x.OffReason)
	}

	on, readErr = true, nil
	if x := chatWireOf(t, m, "x"); !x.On || !slices.Contains(x.Harnesses, "codex") {
		t.Errorf("Developer Mode turned on: on=%v harnesses=%v reason=%q, want the codex chat on without a restart", x.On, x.Harnesses, x.OffReason)
	}
}
