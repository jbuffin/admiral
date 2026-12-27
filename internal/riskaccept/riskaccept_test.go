// The risk lists and the acceptance record (ADR 0074).
package riskaccept_test

import (
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/riskaccept"
)

const (
	guard   = "guard-unchecked"
	writer  = "writer-no-sandbox"
	gitOut  = "readonly-git-output"
	codexRu = "readonly-codex-rules"
	advisor = "advisor-not-consulted"
	role    = "role-is-label"
	reads   = "codex-reads-home"
)

var lists = []struct {
	harness, platform string
	ids               []string
}{
	{"copilot", "darwin", []string{guard, writer, gitOut, advisor, role}},
	{"copilot", "windows", []string{guard, writer, advisor, role}},
	{"codex", "darwin", []string{guard, codexRu, advisor, role}},
	{"codex", "windows", []string{guard, writer, reads, codexRu, advisor, role}},
	// Linux adds the three risks whose cause does not depend on the OS, until a probe on Linux proves otherwise.
	{"copilot", "linux", []string{guard, writer, gitOut, advisor, role}},
	{"codex", "linux", []string{guard, codexRu, advisor, role}},
}

var accepted = time.Date(2026, 12, 1, 9, 30, 0, 0, time.UTC)

// probe stands for the guard probe: a harness in it has passed for that fleet.
type probe map[string]bool

func store(home string, p probe) *riskaccept.Store {
	return &riskaccept.Store{Home: home, Now: func() time.Time { return accepted },
		Proven: func(fleet, harness string) bool { return p[fleet+"/"+harness] }}
}

func state(t *testing.T, s *riskaccept.Store, fleet, harness, platform string) riskaccept.State {
	t.Helper()
	got, err := s.State(fleet, harness, platform)
	if err != nil {
		t.Fatalf("State(%s, %s, %s): %v", fleet, harness, platform, err)
	}
	return got
}

func accept(t *testing.T, s *riskaccept.Store, fleet, harness, platform string, ids ...string) {
	t.Helper()
	if _, err := s.Accept(fleet, harness, platform, ids, "1.0.126"); err != nil {
		t.Fatalf("Accept(%s, %s, %s, %v): %v", fleet, harness, platform, ids, err)
	}
}

func ids(risks []riskaccept.Risk) []string {
	var out []string
	for _, r := range risks {
		out = append(out, r.ID)
	}
	return out
}

func want(t *testing.T, got riskaccept.State, counts bool, newIDs ...string) {
	t.Helper()
	if got.Counts != counts || strings.Join(got.New, " ") != strings.Join(newIDs, " ") {
		t.Errorf("counts %v, new %v; want counts %v, new %v", got.Counts, got.New, counts, newIDs)
	}
}

func TestEachHarnessAndPlatformListsItsRisks(t *testing.T) {
	for _, c := range lists {
		if got := ids(riskaccept.Risks(c.harness, c.platform)); !reflect.DeepEqual(got, c.ids) {
			t.Errorf("Risks(%s, %s) = %v, want %v", c.harness, c.platform, got, c.ids)
		}
	}
}

func TestEachRiskIsWordedForItsHarness(t *testing.T) {
	words := map[string][2]string{
		guard: {"Admiral's guard doesn't check its calls",
			"On Claude a hook checks every command before it runs and stops the dangerous ones: force pushes, deletes outside the checkout, reading secrets. {H} runs its commands without that check, attended or on autopilot."},
		writer: {"Writers run without an OS sandbox",
			"A ship or crew boat that writes can change any file your user account can, not only its checkout. On Claude and on Codex on the Mac, the OS keeps it to the checkout."},
		gitOut: {"A read-only teammate can still write a file",
			"Reviewers and scouts are read-only because of the tools they're given, not a sandbox. `git log --output=<file>` gets through that list and writes the file."},
		codexRu: {"Your Codex allow rules run outside a read-only boat",
			"Read-only crew boats run without `--ignore-rules`, so a command an allow rule in ~/.codex/rules covers runs outside the read-only sandbox, with your permissions."},
		advisor: {"The advisor isn't consulted",
			"Under autopilot, a Claude ship asks the advisor before it takes the default on a low-stakes call. A {H} ship takes the default on its own. High-stakes calls still come to your Inbox."},
		role: {"A crew member's role is only a label",
			"Launching a boat as a reviewer doesn't make it read-only. Read-only comes only from the flags its launcher passes."},
		reads: {"Codex's sandbox can read Admiral's home",
			"Codex's Windows sandbox can read Admiral's home, including saved credentials, tokens, chats and logs. Command output reaches the model. Admiral refuses sandboxed callers to its local API. Commands you approve outside the sandbox run with your permissions."},
	}
	codexWindowsWriter := [2]string{"Admiral doesn't make sure writers are sandboxed",
		"Admiral doesn't enable or verify Codex's Windows sandbox. Even with it on, commands in its `unelevated` mode can delete files outside the checkout. Starting Codex in your profile folder can leave lasting write access to AppData. Outside the sandbox, commands have your permissions."}
	names := map[string]string{"copilot": "Copilot", "codex": "Codex"}
	for _, c := range lists {
		risks := riskaccept.Risks(c.harness, c.platform)
		if len(risks) != len(c.ids) {
			t.Errorf("Risks(%s, %s) has %d risks, want %d", c.harness, c.platform, len(risks), len(c.ids))
		}
		for _, r := range risks {
			say := words[r.ID]
			if r.ID == writer && c.harness == "codex" && c.platform == "windows" {
				say = codexWindowsWriter
			}
			title, wording := say[0], strings.ReplaceAll(say[1], "{H}", names[c.harness])
			if r.Title != title || r.Wording != wording {
				t.Errorf("%s/%s %s = %q, %q; want %q, %q", c.harness, c.platform, r.ID, r.Title, r.Wording, title, wording)
			}
		}
	}
}

func TestAnAcceptCountsAndKeepsItsIdsVersionAndDate(t *testing.T) {
	home := t.TempDir()
	list := []string{guard, codexRu, advisor, role}
	accept(t, store(home, nil), "work", "codex", "darwin", list...)
	got := state(t, store(home, nil), "work", "codex", "darwin")
	want(t, got, true)
	rec := &riskaccept.Record{IDs: list, Version: "1.0.126", Date: accepted}
	if !reflect.DeepEqual(got.Record, rec) {
		t.Errorf("record = %+v, want %+v", got.Record, rec)
	}
}

func TestAnAcceptCoversOnlyItsFleetHarnessAndPlatform(t *testing.T) {
	s := store(t.TempDir(), nil)
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	want(t, state(t, s, "work", "codex", "darwin"), true)
	want(t, state(t, s, "home", "codex", "darwin"), false, guard, codexRu, advisor, role)
	want(t, state(t, s, "work", "copilot", "darwin"), false, guard, writer, gitOut, advisor, role)
	want(t, state(t, s, "work", "codex", "windows"), false, guard, writer, reads, codexRu, advisor, role)
}

func TestAPassingGuardProbeDropsTheGuardRiskAndALaterFailureAsksAgain(t *testing.T) {
	p := probe{"work/codex": true}
	s := store(t.TempDir(), p)
	if got := ids(state(t, s, "work", "codex", "darwin").Risks); !reflect.DeepEqual(got, []string{codexRu, advisor, role}) {
		t.Errorf("current list with the probe passing = %v", got)
	}
	accept(t, s, "work", "codex", "darwin", codexRu, advisor, role)
	want(t, state(t, s, "work", "codex", "darwin"), true)

	p["work/codex"] = false
	got := state(t, s, "work", "codex", "darwin")
	want(t, got, false, guard)
	if got.Record == nil {
		t.Error("the record was dropped; it stays, and only the new id asks")
	}
}

func TestTheGuardRiskAcceptedWhileTheProbePassesStillCountsWhenItFails(t *testing.T) {
	p := probe{"work/codex": true}
	s := store(t.TempDir(), p)
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	want(t, state(t, s, "work", "codex", "darwin"), true)
	p["work/codex"] = false
	want(t, state(t, s, "work", "codex", "darwin"), true)
}

func TestARetiredIdInTheRecordNeverAsks(t *testing.T) {
	home := t.TempDir()
	file := `{"records":[{"fleet":"work","harness":"codex","platform":"darwin",
		"ids":["guard-unchecked","retired-risk","readonly-codex-rules","advisor-not-consulted","role-is-label"],
		"version":"0.175.0","date":"2026-12-01T09:30:00Z"}]}`
	if err := os.WriteFile(filepath.Join(home, "risk-acceptance.json"), []byte(file), 0o600); err != nil {
		t.Fatal(err)
	}
	want(t, state(t, store(home, nil), "work", "codex", "darwin"), true)
}

func TestAcceptRefusesAnUnknownIdOrAPartialSetAndRecordsNothing(t *testing.T) {
	for name, set := range map[string][]string{
		"an unknown id":                    {guard, writer, advisor, role, "made-up"},
		"an id from another platform":      {guard, writer, gitOut, advisor, role},
		"a current id left out":            {guard, writer, advisor},
		"the guard risk left out":          {writer, advisor, role},
		"nothing":                          {},
		"a repeated id instead of another": {guard, writer, advisor, advisor},
	} {
		s := store(t.TempDir(), nil)
		if _, err := s.Accept("work", "copilot", "windows", set, "1.0.126"); !errors.Is(err, riskaccept.ErrIDs) {
			t.Errorf("%s: err = %v, want ErrIDs", name, err)
		}
		if got, _ := s.State("work", "copilot", "windows"); got.Record != nil || got.Counts {
			t.Errorf("%s: state after the refusal = %+v", name, got)
		}
	}
}

func TestAcceptingAgainReplacesTheRecord(t *testing.T) {
	p := probe{}
	s := store(t.TempDir(), p)
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	later := accepted.Add(48 * time.Hour)
	s.Now, p["work/codex"] = func() time.Time { return later }, true
	if _, err := s.Accept("work", "codex", "darwin", []string{codexRu, advisor, role}, "0.176.0"); err != nil {
		t.Fatal(err)
	}
	rec := &riskaccept.Record{IDs: []string{codexRu, advisor, role}, Version: "0.176.0", Date: later}
	if got := state(t, s, "work", "codex", "darwin").Record; !reflect.DeepEqual(got, rec) {
		t.Errorf("record = %+v, want %+v", got, rec)
	}
}

func TestWithdrawingAsksForEveryRiskAgain(t *testing.T) {
	s := store(t.TempDir(), nil)
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	accept(t, s, "home", "codex", "darwin", guard, codexRu, advisor, role)
	if err := s.Withdraw("work", "codex", "darwin"); err != nil {
		t.Fatal(err)
	}
	got := state(t, s, "work", "codex", "darwin")
	want(t, got, false, guard, codexRu, advisor, role)
	if got.Record != nil {
		t.Errorf("record after withdraw = %+v", got.Record)
	}
	want(t, state(t, s, "home", "codex", "darwin"), true)
}

func TestAPlatformWithNoListHasNothingToAccept(t *testing.T) {
	got := state(t, store(t.TempDir(), nil), "work", "codex", "freebsd")
	want(t, got, true)
	if len(got.Risks) != 0 {
		t.Errorf("risks on linux = %v", got.Risks)
	}
}

func TestACorruptRecordReadsAsNotAcceptedAndCanBeAcceptedAfresh(t *testing.T) {
	home := t.TempDir()
	s := store(home, nil)
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	if err := os.WriteFile(filepath.Join(home, "risk-acceptance.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	// An error may come with it; what matters is that it never reads as accepted.
	if got, _ := s.State("work", "codex", "darwin"); got.Counts || got.Record != nil {
		t.Errorf("state over a corrupt file = %+v", got)
	}
	accept(t, s, "work", "codex", "darwin", guard, codexRu, advisor, role)
	want(t, state(t, s, "work", "codex", "darwin"), true)
}

func TestSemverIsTheBareVersionInAHarnessLine(t *testing.T) {
	for line, want := range map[string]string{
		"GitHub Copilot CLI 1.0.126.": "1.0.126",
		"codex-cli 0.175.0":           "0.175.0",
		"1.0.0-beta.1":                "1.0.0-beta.1",
		"v1.2":                        "",
		"":                            "",
	} {
		if got := riskaccept.Semver(line); got != want {
			t.Errorf("Semver(%q) = %q, want %q", line, got, want)
		}
	}
}

func TestAFleetThatAcceptedTheEarlierLinuxListIsAskedAgainForTheRisksAddedToIt(t *testing.T) {
	home := t.TempDir()
	earlier := `{"records":[` +
		`{"fleet":"work","harness":"copilot","platform":"linux","ids":["guard-unchecked","advisor-not-consulted","role-is-label"],"version":"","date":"2026-12-18T09:00:00Z"},` +
		`{"fleet":"work","harness":"codex","platform":"linux","ids":["guard-unchecked","advisor-not-consulted","role-is-label"],"version":"","date":"2026-12-18T09:00:00Z"}]}`
	if err := os.WriteFile(filepath.Join(home, riskaccept.FileName), []byte(earlier), 0o600); err != nil {
		t.Fatal(err)
	}
	s := store(home, nil)
	want(t, state(t, s, "work", "copilot", "linux"), false, writer, gitOut)
	want(t, state(t, s, "work", "codex", "linux"), false, codexRu)
}
