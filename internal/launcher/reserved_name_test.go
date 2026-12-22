package launcher

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLaunchRefusesAShipNamedAfterAWindowsDevice(t *testing.T) {
	t.Parallel()
	l, work, _ := recordingLauncher(t, "claude")
	_, err := l.Launch(Request{Fleet: "work", Harness: "claude", Dir: work, Skill: Skill{Kind: "none"}, Text: "go", Name: "Nul", Session: "nul"})
	if _, ok := err.(*Error); !ok {
		t.Errorf("launch of a ship named nul = %v, want a refusal", err)
	}
}

func nulMemberLaunch(t *testing.T, goos string) (*Launched, func() []string, error) {
	t.Helper()
	l, work, argv := recordingLauncher(t, "claude")
	l.GOOS = goos
	dir := filepath.Join(l.Home, "fleets", "work", "crew")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(dir, "nul.md"), "---\nname: nul\nrole: triager\npick-me-when: Old nul.\n---\n\nWork as nul.\n")
	got, err := l.Launch(Request{Fleet: "work", Harness: "claude", Dir: work, Skill: Skill{Kind: "none"}, Member: "nul", Text: "go"})
	return got, argv, err
}

func TestLaunchOfAnExistingDeviceNameMemberOnWindowsSaysToRenameIt(t *testing.T) {
	t.Parallel()
	_, _, err := nulMemberLaunch(t, "windows")
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "rename this member") {
		t.Errorf("launch as nul on Windows = %v, want an error saying to rename this member", err)
	}
}

func TestABoatOfAnExistingDeviceNameMemberOnWindowsSaysToRenameIt(t *testing.T) {
	t.Parallel()
	p := newPinRig(t, nil)
	member(t, p.fleet(), "nul", "triager", "", "Work as nul.")
	ship := p.ship(t)
	p.l.GOOS = "windows"

	err := p.l.LaunchCrew(p.boat(ship.Session, "nul", ""))
	if err == nil || !strings.Contains(strings.ToLower(err.Error()), "rename this member") {
		t.Errorf("boat launched as nul on Windows = %v, want an error saying to rename this member", err)
	}
}

func TestLaunchOfAnExistingDeviceNameMemberOnAMacStillWorks(t *testing.T) {
	t.Parallel()
	_, argv, err := nulMemberLaunch(t, "darwin")
	if err != nil {
		t.Fatal(err)
	}
	if a := argv(); !strings.Contains(a[len(a)-1], "Work as nul.") {
		t.Errorf("argv = %q, want the member's instructions in the prompt", a)
	}
}

func TestARelaunchOfAnExistingDeviceNameShipKeepsItsName(t *testing.T) {
	t.Parallel()
	l, _, _ := recordingLauncher(t, "claude")
	name, session, err := l.nameFor(Request{Session: "nul", Name: "Nul", Round: 2}, "")
	if err != nil || name != "Nul" || session != "nul" {
		t.Errorf("nameFor = %q, %q, %v, want the ship's own name", name, session, err)
	}
}
