// What a station's platform lets its fleets do, as the capability list tells a client; the platform is injected.
package harnesscaps_test

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/computer"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestOnlyAWindowsStationSaysItsPlatformCannotRunRestrictedShips(t *testing.T) {
	for _, c := range []struct {
		goos   string
		proven bool // what the proven fleet's restricted value should be
	}{{"windows", false}, {"darwin", true}} {
		t.Run(c.goos, func(t *testing.T) {
			t.Cleanup(autopilotgate.SetPlatform(c.goos))
			t.Cleanup(computer.SetGOOS(c.goos))
			home := t.TempDir()
			prove(t, capabilities.Open(home), "capable", "claude", "2.1.300", capabilities.JudgeNoTools, capabilities.JudgeNoNetwork,
				capabilities.AutopilotGuard, capabilities.RestrictedSandbox, capabilities.RestrictedAllow)
			s := service(t, home,
				fleet("capable", "Capable", dock("claude", testexe.Program())),
				fleet("unproven", "Unproven", dock("claude", testexe.Program())))

			rec := do(t, s, "GET", "/api/harness-capabilities", "")
			var got struct {
				Fleets []map[string]any `json:"fleets"`
			}
			if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || len(got.Fleets) != 2 {
				t.Fatalf("GET = %d %s (%v), want two fleets", rec.Code, rec.Body, err)
			}
			for i, want := range []bool{c.proven, false} {
				f := got.Fleets[i]
				if f["restricted"] != want {
					t.Errorf("fleet %v restricted = %v, want %v", f["key"], f["restricted"], want)
				}
				reason, said := f["restricted_reason"].(string)
				if c.goos == "windows" && !strings.Contains(reason, "Windows") {
					t.Errorf("fleet %v restricted_reason = %q, want why a Windows station has no restricted ships, proven or not", f["key"], reason)
				}
				if c.goos != "windows" && said {
					t.Errorf("fleet %v restricted_reason = %q, want the field absent: the platform limits nothing here", f["key"], reason)
				}
			}
		})
	}
}
