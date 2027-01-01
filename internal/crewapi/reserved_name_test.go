package crewapi_test

import (
	"errors"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/testexe"
)

func TestCreateOfAWindowsDeviceNameIsRefusedOnTheNameFieldAndWritesNothing(t *testing.T) {
	commodoreAt(t)
	f := newFixture(t)
	status, out := f.create(newMember("nul"))
	if (status != 400 && status != 409) || fieldOf(out) != "name" {
		t.Errorf("%d %s, want 400 or 409 on field name", status, out)
	}
	if exists(filepath.Join(f.crewDir(), "nul.md")) {
		t.Error("nul.md was written")
	}
}

func TestDraftOfAWindowsDeviceNameReportsANameProblem(t *testing.T) {
	commodoreAt(t)
	r := newJudgeRig(t, true, "")
	r.answers(with(validDraft(), draftFields{"name": "nul"}))
	status, got := r.draft("Anything.")
	var onName bool
	for _, p := range got.Problems {
		onName = onName || (p.Field == "name" && p.Message != "")
	}
	if status != 200 || !onName {
		t.Errorf("%d problems = %v, want 200 with a name problem", status, got.Problems)
	}
}

func TestRenameToAWindowsDeviceNameIsRefusedAndKeepsTheMember(t *testing.T) {
	commodoreAt(t)
	f := newFixture(t)
	f.fleetMember("bosun", "triager", "Fleet bosun.", "")
	status, out := rename(f, "bosun", map[string]any{"to": "nul", "carry_notes": false})
	if status != 400 && status != 409 {
		t.Errorf("%d %s, want 400 or 409", status, out)
	}
	if !exists(filepath.Join(f.crewDir(), "bosun.md")) || exists(filepath.Join(f.crewDir(), "nul.md")) {
		t.Error("the rename moved the member")
	}
}

var nulUpstream = upstream{owner: "hubot", repo: "crew", name: "nul", text: memberFile("nul", "")}

func TestImportPreviewOfAWindowsDeviceNameIsRefused(t *testing.T) {
	p := newImp(t, impOpts{})
	p.gh.seed(nulUpstream)
	status, out := p.importPreview("hubot/crew/nul")
	if status != 400 && status != 422 {
		t.Errorf("preview: %d %v, want 400 or 422", status, out)
	}
}

func TestImportOfAWindowsDeviceNameIsRefusedAndWritesNothing(t *testing.T) {
	p := newImp(t, impOpts{})
	p.gh.seed(nulUpstream)
	status, out := p.post("/imports", map[string]any{"repo": "hubot/crew", "path": "crew/nul.md", "commit": commitSHA, "sha256": hexSum(nulUpstream.text)})
	if status != 400 && status != 422 {
		t.Errorf("import: %d %v, want 400 or 422", status, out)
	}
	p.wantNothingImported("import of nul")
}

func TestImportUnderAWindowsDeviceNameIsRefusedAndWritesNothing(t *testing.T) {
	p := newImp(t, impOpts{})
	p.gh.seed(scout)
	status, pv := p.importPreview("hubot/crew/scout")
	if status != 200 {
		t.Fatalf("preview: %d %v", status, pv)
	}
	status, out := p.importFrom(pv, map[string]any{"name": "nul"})
	if status != 400 && status != 422 {
		t.Errorf("import as nul: %d %v, want 400 or 422", status, out)
	}
	p.wantNothingImported("import as nul")
}

func TestImportRefusalNamesTheDeviceNameAndNotTheNewName(t *testing.T) {
	p := newImp(t, impOpts{})
	p.gh.seed(nulUpstream)
	status, out := p.post("/imports", map[string]any{"repo": "hubot/crew", "path": "crew/nul.md", "name": "helper", "commit": commitSHA, "sha256": hexSum(nulUpstream.text)})
	if msg, _ := out["error"].(string); status != 422 || !strings.HasPrefix(msg, "nul ") {
		t.Errorf("import: %d %v, want 422 naming nul", status, out)
	}
}

func TestWriteImportedRefusesAWindowsDeviceName(t *testing.T) {
	commodoreAt(t)
	f := newFixture(t)
	if err := crewapi.WriteImported(f.home, "work", "nul", memberFile("nul", "")); err == nil {
		t.Error("WriteImported(nul) = nil, want an error")
	}
	if exists(filepath.Join(f.crewDir(), "nul.md")) {
		t.Error("nul.md was written")
	}
}

func TestKeepAdHocRefusesAWindowsDeviceNameAndKeepsTheAdHocFile(t *testing.T) {
	commodoreAt(t)
	f := newFixture(t)
	definition := memberText("nul", "triager", "Ad hoc nul.", "ad-hoc: true\n")
	adHoc := filepath.Join(f.crewDir(), "ad-hoc", "nul.md")
	writeFile(t, adHoc, definition)
	_, err := crewapi.KeepAdHoc(f.home, "work", "nul", definition, nil, nil)
	var refused *crewapi.MemberRefusedError
	if !errors.As(err, &refused) {
		t.Errorf("KeepAdHoc(nul) = %v, want a *MemberRefusedError", err)
	}
	if exists(filepath.Join(f.crewDir(), "nul.md")) || !exists(adHoc) {
		t.Error("the ad hoc file was promoted")
	}
}

func TestKeepMissionRefusesAWindowsDeviceName(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	written, err := crewapi.KeepMission(home, "work", nil, "nul", validMission("nul"))
	wantRefusedNaming(t, written, err, "Windows reserves")
}

func TestKeepMissionAcceptsAnExistingWindowsDeviceNameMissionWithTheSameText(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	writeFile(t, filepath.Join(home, "fleets", "work", "missions", "nul.md"), validMission("nul"))
	written, err := crewapi.KeepMission(home, "work", nil, "nul", validMission("nul"))
	if written || err != nil {
		t.Errorf("KeepMission(nul) = %v, %v, want false, nil", written, err)
	}
}

func TestAnExistingWindowsDeviceNameMemberIsStillListedEditedAndRenamedAway(t *testing.T) {
	commodoreAt(t)
	f := newFixture(t)
	f.fleetMember("nul", "triager", "Old nul.", "")
	if m, ok := f.listed()["nul"]; !ok || m.Layer != "fleet" {
		t.Fatalf("listed = %+v, %v, want the fleet member nul", m, ok)
	}
	if status, out := f.put("nul", memberBody("triager", "Edited nul.")); status != 200 {
		t.Fatalf("edit: %d %s", status, out)
	}
	if got := readFile(t, filepath.Join(f.crewDir(), "nul.md")); !strings.Contains(got, "Edited nul.") {
		t.Errorf("nul.md = %q, want the edit", got)
	}
	if status, out := rename(f, "nul", map[string]any{"to": "lookout", "carry_notes": true}); status != 200 {
		t.Errorf("rename: %d %s", status, out)
	}
}

func TestUpdateOfAnExistingWindowsDeviceNameImportStillApplies(t *testing.T) {
	p := newImp(t, impOpts{})
	p.clockIt(t)
	p.attach(att{name: "nul", tag: "v1"})
	up := upstream{owner: "hubot", repo: "crew", name: "nul", text: memberFile("nul", "model: opus\n"), commit: newSHA}
	p.gh.seed(up)
	p.gh.upstreamListing("hubot/crew", map[string]string{"nul": up.blob()})
	u := &updatable{pubFixture: p, up: up}
	status, out := u.apply("nul", u.previewOK("nul"), nil)
	wantStatus(t, "apply", status, 200, out)
	if got := p.memberBytes("nul"); got != up.text {
		t.Errorf("member = %q, want the upstream bytes", got)
	}
}

func TestKeepMissionRefusesAWindowsDeviceNameItCannotLookUp(t *testing.T) {
	t.Parallel()
	home := t.TempDir()
	dir := filepath.Join(home, "fleets", "work", "missions")
	writeFile(t, filepath.Join(dir, "other.md"), "text")
	if err := testexe.ChmodDir(dir, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = testexe.ChmodDir(dir, 0o700) })
	_, err := crewapi.KeepMission(home, "work", nil, "nul", validMission("nul"))
	var refused *crewapi.MissionRefusedError
	if !errors.As(err, &refused) {
		t.Errorf("KeepMission(nul) = %v, want a *MissionRefusedError", err)
	}
}
