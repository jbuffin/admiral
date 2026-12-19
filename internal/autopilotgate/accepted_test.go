// The autopilot and scout gates pass Codex and Copilot on the fleet's accepted risks.
package autopilotgate_test

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/autopilotgate"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/riskaccept"
)

// TestMain pins the platform, so a test reads the same lists on every runner.
func TestMain(m *testing.M) {
	autopilotgate.SetPlatform("darwin")
	os.Exit(m.Run())
}

// judgedFleet has codex and copilot docks and a claude dock proven for judge calls, but no proven guard.
func judgedFleet(t *testing.T, home, key string) config.Fleet {
	t.Helper()
	f := claudeFleet(t, key, "Harbor")
	f.Harnesses = append(f.Harnesses, config.Harness{Name: "codex"}, config.Harness{Name: "copilot"})
	proveJudge(t, home, key)
	return f
}

func riskIDs(harness, platform string) []string {
	var out []string
	for _, r := range riskaccept.Risks(harness, platform) {
		out = append(out, r.ID)
	}
	return out
}

func accept(t *testing.T, home, fleet, harness, platform string) {
	t.Helper()
	s := &riskaccept.Store{Home: home}
	if _, err := s.Accept(fleet, harness, platform, riskIDs(harness, platform), "1.0.0"); err != nil {
		t.Fatal(err)
	}
}

// acceptOlderList writes a record made before the newest risk joined the list.
func acceptOlderList(t *testing.T, home, fleet, harness, platform string) {
	t.Helper()
	ids := riskIDs(harness, platform)
	raw, err := json.Marshal(map[string]any{"records": []map[string]any{{
		"fleet": fleet, "harness": harness, "platform": platform,
		"ids": ids[:len(ids)-1], "version": "1.0.0", "date": time.Now().UTC(),
	}}})
	if err != nil {
		t.Fatal(err)
	}
	writeRecord(t, home, raw)
}

func writeRecord(t *testing.T, home string, raw []byte) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(home, riskaccept.FileName), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func namesPlatform(msg, platform string) bool {
	msg = strings.ToLower(msg)
	if platform == "windows" {
		return strings.Contains(msg, "windows")
	}
	return strings.Contains(msg, "mac") || strings.Contains(msg, "darwin")
}

func wantNamed(t *testing.T, err error, fleet, harness, platform string) {
	t.Helper()
	if err == nil {
		t.Fatalf("%s in fleet %s passed with no acceptance that counts, want a refusal", harness, fleet)
	}
	msg := strings.ToLower(err.Error())
	if !strings.Contains(msg, fleet) || !strings.Contains(msg, harness) || !namesPlatform(msg, platform) {
		t.Errorf("refusal %q must name the missing acceptance: fleet %s, harness %s, platform %s", err, fleet, harness, platform)
	}
}

func wantMissingAcceptance(t *testing.T, err error, fleet, harness, platform string) {
	t.Helper()
	var ref *autopilotgate.AcceptanceRefusal
	if !errors.As(err, &ref) {
		t.Fatalf("%s in fleet %s = %v, want an *AcceptanceRefusal", harness, fleet, err)
	}
	if ref.Fleet != fleet || ref.Harness != harness || ref.Platform != platform {
		t.Errorf("refusal = %+v, want fleet %s, harness %s, platform %s", ref, fleet, harness, platform)
	}
	wantNamed(t, err, fleet, harness, platform)
}

var doesNotCount = []struct {
	name string
	set  func(t *testing.T, home, fleet, harness string)
}{
	{"never given", func(*testing.T, string, string, string) {}},
	{"withdrawn", func(t *testing.T, home, fleet, harness string) {
		accept(t, home, fleet, harness, "darwin")
		if err := (&riskaccept.Store{Home: home}).Withdraw(fleet, harness, "darwin"); err != nil {
			t.Fatal(err)
		}
	}},
	{"risk list grew", func(t *testing.T, home, fleet, harness string) {
		acceptOlderList(t, home, fleet, harness, "darwin")
	}},
	{"record corrupt", func(t *testing.T, home, fleet, harness string) {
		accept(t, home, fleet, harness, "darwin")
		writeRecord(t, home, []byte("{not json"))
	}},
	{"given to another fleet", func(t *testing.T, home, _, harness string) {
		accept(t, home, "elsewhere", harness, "darwin")
	}},
}

func TestCheckAndCheckQuietPassCodexAndCopilotWhereTheAcceptanceCounts(t *testing.T) {
	for _, h := range []string{"codex", "copilot"} {
		t.Run(h, func(t *testing.T) {
			home := t.TempDir()
			fleet := judgedFleet(t, home, "harbor-7")
			accept(t, home, "harbor-7", h, "darwin")
			if err := autopilotgate.CheckQuiet(home, fleet, h); err != nil {
				t.Errorf("CheckQuiet on accepted %s = %v, want nil", h, err)
			}
			if err := autopilotgate.Check(home, fleet, h); err != nil {
				t.Errorf("Check on accepted %s = %v, want nil", h, err)
			}
			if n := notices(t, home); len(n) != 0 {
				t.Errorf("an accepted harness posted notices: %+v", n)
			}
		})
	}
}

func TestCheckRefusesAnAcceptanceThatDoesNotCountAndPostsNoNotice(t *testing.T) {
	for _, h := range []string{"codex", "copilot"} {
		for _, c := range doesNotCount {
			t.Run(h+" "+c.name, func(t *testing.T) {
				home := t.TempDir()
				fleet := judgedFleet(t, home, "harbor-7")
				c.set(t, home, "harbor-7", h)
				wantMissingAcceptance(t, autopilotgate.CheckQuiet(home, fleet, h), "harbor-7", h, "darwin")
				wantMissingAcceptance(t, autopilotgate.Check(home, fleet, h), "harbor-7", h, "darwin")
				if n := notices(t, home); len(n) != 0 {
					t.Errorf("a missing acceptance posted a guard notice: %+v", n)
				}
			})
		}
	}
}

func TestCheckScoutFollowsTheFleetsAcceptanceOnCodexAndCopilot(t *testing.T) {
	for _, h := range []string{"codex", "copilot"} {
		t.Run(h+" accepted", func(t *testing.T) {
			home := t.TempDir()
			fleet := judgedFleet(t, home, "harbor-7")
			accept(t, home, "harbor-7", h, "darwin")
			if err := autopilotgate.CheckScout(home, fleet, h); err != nil {
				t.Errorf("CheckScout on accepted %s = %v, want nil", h, err)
			}
		})
		for _, c := range doesNotCount {
			t.Run(h+" "+c.name, func(t *testing.T) {
				home := t.TempDir()
				fleet := judgedFleet(t, home, "harbor-7")
				// Stored probe passes prove nothing for a harness with no guard probe in code.
				seed(t, home, "harbor-7", h, "1.0.0", yes())
				seedScout(t, home, "harbor-7", h, "1.0.0", true)
				c.set(t, home, "harbor-7", h)
				err := autopilotgate.CheckScout(home, fleet, h)
				wantNamed(t, err, "harbor-7", h, "darwin")
				if !strings.Contains(err.Error(), "scout") {
					t.Errorf("refusal %q must say it is a scout that cannot run", err)
				}
				if n := notices(t, home); len(n) != 0 {
					t.Errorf("a scout refusal posted notices: %+v", n)
				}
			})
		}
	}
}

// A harness with no risk list has nothing to accept, so acceptance never stands in for its guards.
func TestCheckScoutRefusesAHarnessWithNeitherAScoutGuardNorRisksToAccept(t *testing.T) {
	home := t.TempDir()
	fleet := judgedFleet(t, home, "harbor-7")
	fleet.Harnesses = append(fleet.Harnesses, config.Harness{Name: "gemini"})
	seed(t, home, "harbor-7", "gemini", "1.0.0", yes())
	seedScout(t, home, "harbor-7", "gemini", "1.0.0", true)
	if err := autopilotgate.CheckScout(home, fleet, "gemini"); err == nil {
		t.Error("CheckScout passed gemini")
	}
}

func TestAnAcceptanceCountsOnlyOnThePlatformItWasGivenOn(t *testing.T) {
	for _, c := range []struct{ given, launching string }{{"darwin", "windows"}, {"windows", "darwin"}} {
		for _, h := range []string{"codex", "copilot"} {
			t.Run(h+" given on "+c.given, func(t *testing.T) {
				t.Cleanup(autopilotgate.SetPlatform(c.launching))
				home := t.TempDir()
				fleet := judgedFleet(t, home, "harbor-7")
				accept(t, home, "harbor-7", h, c.given)
				wantMissingAcceptance(t, autopilotgate.CheckQuiet(home, fleet, h), "harbor-7", h, c.launching)
				wantNamed(t, autopilotgate.CheckScout(home, fleet, h), "harbor-7", h, c.launching)

				accept(t, home, "harbor-7", h, c.launching)
				if err := autopilotgate.CheckQuiet(home, fleet, h); err != nil {
					t.Errorf("CheckQuiet once accepted on %s = %v, want nil", c.launching, err)
				}
				if err := autopilotgate.CheckScout(home, fleet, h); err != nil {
					t.Errorf("CheckScout once accepted on %s = %v, want nil", c.launching, err)
				}
			})
		}
	}
}

func TestAnAcceptedHarnessStillNeedsTheFleetsAdvisor(t *testing.T) {
	for _, h := range []string{"codex", "copilot"} {
		t.Run(h, func(t *testing.T) {
			home := t.TempDir()
			fleet := config.Fleet{Key: "harbor-7", Name: "Harbor", Harnesses: []config.Harness{{Name: h}}}
			accept(t, home, "harbor-7", h, "darwin")
			err := autopilotgate.Check(home, fleet, h)
			var ref *autopilotgate.AdvisorRefusal
			if !errors.As(err, &ref) {
				t.Fatalf("Check on accepted %s with no judge harness = %v, want an *AdvisorRefusal", h, err)
			}
		})
	}
}

func TestClaudeStillNeedsItsGuardProbeWhateverTheRecordHolds(t *testing.T) {
	home := t.TempDir()
	fleet := judgedFleet(t, home, "harbor-7")
	writeRecord(t, home, []byte(`{"records":[{"fleet":"harbor-7","harness":"claude","platform":"darwin","ids":[],"version":"2.1.300"}]}`))
	var ref *autopilotgate.Refusal
	if err := autopilotgate.CheckQuiet(home, fleet, "claude"); !errors.As(err, &ref) {
		t.Errorf("CheckQuiet on unproven claude = %v, want the guard's *Refusal", err)
	}
	if err := autopilotgate.CheckScout(home, fleet, "claude"); err == nil {
		t.Error("CheckScout passed an unproven claude")
	}
}

// Acceptance is not a guard proof: it opens no restricted ship, and Proven stays about the probe.
func TestAcceptanceNeitherProvesTheGuardNorMakesAFleetCapableOfRestrictedShips(t *testing.T) {
	home := t.TempDir()
	fleet := judgedFleet(t, home, "harbor-7")
	for _, h := range []string{"codex", "copilot"} {
		accept(t, home, "harbor-7", h, "darwin")
		if autopilotgate.Proven(home, "harbor-7", h) {
			t.Errorf("Proven(%s) = true on acceptance alone", h)
		}
	}
	if autopilotgate.RestrictedCapable(home, fleet) {
		t.Error("RestrictedCapable = true on accepted Codex and Copilot with no restricted-proven Claude")
	}
}

func TestOnLinuxTheRefusalNamesLinuxAndAcceptingItsListLiftsIt(t *testing.T) {
	defer autopilotgate.SetPlatform("linux")()
	for _, h := range []string{"codex", "copilot"} {
		home := t.TempDir()
		fleet := judgedFleet(t, home, "harbor-7")
		err := autopilotgate.CheckQuiet(home, fleet, h)
		if err == nil || !strings.Contains(err.Error(), "nobody has accepted "+h+"'s risks on Linux") {
			t.Errorf("%s on linux with nothing accepted: err = %v, want a refusal naming Linux", h, err)
		}
		accept(t, home, "harbor-7", h, "linux")
		if err := autopilotgate.CheckQuiet(home, fleet, h); err != nil {
			t.Errorf("%s on linux after accepting its list: %v", h, err)
		}
	}
}
