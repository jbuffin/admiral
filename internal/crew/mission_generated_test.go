package crew

import (
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
)

// missionText is a mission file that breaks no rule.
func missionText(name string) string {
	return "---\nname: " + name + "\npick-me-when: Pick " + name + ".\nsource-of-truth: The issue.\n" +
		"task-force: [implementer, reviewer]\nbuilder: implementer\nchecker: reviewer\n" +
		"stop-rule: CI is green.\ndelivery: A pull request.\n---\n\nRead the task.\n\nDo it.\n"
}

func listFleet(dir string) MissionResult {
	return ListMissions(MissionInput{Admiral: true, Layers: map[string]string{LayerFleet: dir}})
}

func wantMissions(t *testing.T, res MissionResult, want ...string) {
	t.Helper()
	got := []string{}
	for _, m := range res.Missions {
		got = append(got, m.Name)
	}
	if !slices.Equal(got, want) {
		t.Errorf("missions = %v, want %v", got, want)
	}
}

func wantProblems(t *testing.T, res MissionResult, want ...diag) {
	t.Helper()
	got := normalize(t, map[string]any{"errors": orEmpty(res.Errors)}).(map[string]any)
	stripMessages(got)
	wantDiags(t, got, "errors", orEmpty(want))
}

func TestCheckMissionReadsEveryFieldAndWarnsOfAnUnknownOne(t *testing.T) {
	text := strings.Replace(missionText("sweep"), "builder:", "color: blue\nbuilder:", 1)
	m, warnings, problem := CheckMission([]byte(text), "sweep")
	if problem != nil {
		t.Fatalf("problem = %+v, want none", *problem)
	}
	want := Mission{Name: "sweep", PickMeWhen: "Pick sweep.", SourceOfTruth: "The issue.",
		TaskForce: []string{"implementer", "reviewer"}, Builder: "implementer", Checker: "reviewer",
		StopRule: "CI is green.", Delivery: "A pull request.", Procedure: "Read the task.\n\nDo it."}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("mission = %+v, want %+v with no layer or file", m, want)
	}
	if len(warnings) != 1 || warnings[0].Code != "unknown-field" || derefString(warnings[0].Field) != "color" {
		t.Errorf("warnings = %s, want one unknown-field for color", pretty(warnings))
	}
}

func TestCheckMissionNamesTheRuleAndFieldATextBreaks(t *testing.T) {
	text := strings.Replace(missionText("sweep"), "checker: reviewer", "checker: implementer", 1)
	_, _, problem := CheckMission([]byte(text), "sweep")
	if problem == nil || problem.Code != "checker-is-builder" || derefString(problem.Field) != "checker" || problem.Message == "" {
		t.Errorf("problem = %s, want checker-is-builder on checker with a message", pretty(problem))
	}
}

func TestCheckMissionAllows65536BytesAndNoMore(t *testing.T) {
	text := missionText("sweep")
	atLimit := text + strings.Repeat("x", 65536-len(text))
	if m, _, problem := CheckMission([]byte(atLimit), "sweep"); problem != nil || m.Name != "sweep" {
		t.Errorf("65536 bytes: mission %q, problem %s, want a valid mission", m.Name, pretty(problem))
	}
	if _, _, problem := CheckMission([]byte(atLimit+"x"), "sweep"); problem == nil || problem.Code != "too-large" {
		t.Errorf("65537 bytes: problem = %s, want too-large", pretty(problem))
	}
}

func TestCheckMissionRefusesBytesThatAreNotUTF8OrStartWithAByteOrderMark(t *testing.T) {
	for name, raw := range map[string]string{
		"not UTF-8": missionText("sweep") + "caf\xe9\n",
		"BOM":       "\xef\xbb\xbf" + missionText("sweep"),
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, problem := CheckMission([]byte(raw), "sweep"); problem == nil || problem.Code != "bad-frontmatter" {
				t.Errorf("problem = %s, want bad-frontmatter", pretty(problem))
			}
		})
	}
}

func TestCheckMissionReadsCRLFAsLF(t *testing.T) {
	m, _, problem := CheckMission([]byte(strings.ReplaceAll(missionText("sweep"), "\n", "\r\n")), "sweep")
	if problem != nil || m.Delivery != "A pull request." || m.Procedure != "Read the task.\n\nDo it." {
		t.Errorf("mission = %+v, problem %s, want a valid mission without carriage returns", m, pretty(problem))
	}
}

func TestAnUnreadableMissionFileIsAnErrorBesideTheValidOnes(t *testing.T) {
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good"), "shut.md": missionText("shut")})
	lock(t, filepath.Join(dir, "shut.md"))
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res, d("fleet", "shut.md", "unreadable", nil))
}

func TestAnUnlistableMissionLayerIsOneErrorWithNoFileAndTheOtherLayersStillList(t *testing.T) {
	fleet := layerDir(t, "fleet", map[string]any{"hidden.md": missionText("hidden")})
	lock(t, fleet)
	repo := layerDir(t, "repo", map[string]any{"good.md": missionText("good")})
	res := ListMissions(MissionInput{Admiral: true, Layers: map[string]string{LayerFleet: fleet, LayerRepo: repo}})
	wantMissions(t, res, "good")
	wantProblems(t, res, d("fleet", nil, "unreadable", nil))
}

func TestABuiltInMissionDirectoryThatIsNotThereIsUnreadableButNoBuiltInLayerIsNot(t *testing.T) {
	fleet := layerDir(t, "fleet", map[string]any{"good.md": missionText("good")})
	res := listFleet(fleet)
	wantMissions(t, res, "good")
	wantProblems(t, res)

	res = ListMissions(MissionInput{Admiral: true, Layers: map[string]string{
		LayerBuiltIn: filepath.Join(t.TempDir(), "gone"), LayerFleet: fleet,
	}})
	wantMissions(t, res, "good")
	wantProblems(t, res, d("built-in", nil, "unreadable", nil))
}

func TestASymlinkedMissionLayerDirectoryIsFollowed(t *testing.T) {
	dir := layerDir(t, "real", map[string]any{"good.md": missionText("good")})
	link := filepath.Join(t.TempDir(), "fleet")
	if err := os.Symlink(dir, link); err != nil {
		t.Fatal(err)
	}
	res := listFleet(link)
	wantMissions(t, res, "good")
	wantProblems(t, res)
}

func TestAFIFOInAMissionLayerIsSkippedWithNoError(t *testing.T) {
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good")})
	if err := mkfifo(filepath.Join(dir, "pipe.md"), 0o600); err != nil {
		t.Skip("no fifo here:", err)
	}
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res)
}

func TestEntriesThatAreNotMissionFilesAreSkippedWithNoError(t *testing.T) {
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good"), "shout.MD": "not a mission"})
	if err := os.Symlink(filepath.Join(dir, "gone"), filepath.Join(dir, "dangling.md")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(t.TempDir(), filepath.Join(dir, "folder.md")); err != nil {
		t.Fatal(err)
	}
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res)
}

func TestAMissionFileWhoseNameIsNotUTF8IsSkippedWithNoError(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows file names are UTF-16, so none is invalid UTF-8")
	}
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good")})
	if err := os.WriteFile(filepath.Join(dir, "caf\xe9.md"), []byte("not a mission"), 0o600); err != nil {
		t.Skipf("the file system refuses a non-UTF-8 name: %v", err)
	}
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res)
}

func TestABrokenMissionLeavesTheValidOnesListed(t *testing.T) {
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good"), "bad.md": "no frontmatter\n"})
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res, d("fleet", "bad.md", "bad-frontmatter", nil))
}

func TestCheckMissionTakesAQuotedTrueAsTheName(t *testing.T) {
	text := strings.Replace(missionText("true"), "name: true", `name: "true"`, 1)
	m, _, problem := CheckMission([]byte(text), "true")
	if problem != nil || m.Name != "true" {
		t.Errorf("mission = %+v, problem %s, want a valid mission", m, pretty(problem))
	}
}

func TestAnOversizedFileOutsideTheMissionLayerIsOutsideLayerNotTooLarge(t *testing.T) {
	away := filepath.Join(t.TempDir(), "away.md")
	put(t, away, missionText("away")+strings.Repeat("x", 65536))
	dir := layerDir(t, "fleet", map[string]any{"good.md": missionText("good")})
	if err := os.Symlink(away, filepath.Join(dir, "away.md")); err != nil {
		t.Fatal(err)
	}
	res := listFleet(dir)
	wantMissions(t, res, "good")
	wantProblems(t, res, d("fleet", "away.md", "outside-layer", nil))
}

func TestARefusedMissionStillHoldsEveryFieldThatCouldBeRead(t *testing.T) {
	text := strings.Replace(missionText("sweep"), "builder: implementer", "builder: [implementer]", 1)
	m, _, problem := CheckMission([]byte(text), "sweep")
	want := Mission{Name: "sweep", PickMeWhen: "Pick sweep.", SourceOfTruth: "The issue.",
		TaskForce: []string{"implementer", "reviewer"}, Checker: "reviewer",
		StopRule: "CI is green.", Delivery: "A pull request.", Procedure: "Read the task.\n\nDo it."}
	if problem == nil || problem.Code != "bad-field" || !reflect.DeepEqual(m, want) {
		t.Errorf("mission = %+v, problem %s, want %+v refused as bad-field", m, pretty(problem), want)
	}
}

func TestAMissionRefusedForAnEmptyProcedureStillHoldsItsFields(t *testing.T) {
	text := strings.Replace(missionText("sweep"), "Read the task.\n\nDo it.", "", 1)
	m, _, problem := CheckMission([]byte(text), "sweep")
	want := Mission{Name: "sweep", PickMeWhen: "Pick sweep.", SourceOfTruth: "The issue.",
		TaskForce: []string{"implementer", "reviewer"}, Builder: "implementer", Checker: "reviewer",
		StopRule: "CI is green.", Delivery: "A pull request."}
	if problem == nil || problem.Code != "missing-field" || !reflect.DeepEqual(m, want) {
		t.Errorf("mission = %+v, problem %s, want %+v refused as missing-field", m, pretty(problem), want)
	}
}

func TestAMissionWhoseFrontmatterCannotBeParsedIsEmpty(t *testing.T) {
	m, _, problem := CheckMission([]byte("---\nname: sweep\nname: sweep\n---\n\nDo it.\n"), "sweep")
	if problem == nil || problem.Code != "bad-frontmatter" || !reflect.DeepEqual(m, Mission{}) {
		t.Errorf("mission = %+v, problem %s, want an empty mission refused as bad-frontmatter", m, pretty(problem))
	}
}

func TestATaskForceRefusalDoesNotEchoTheItem(t *testing.T) {
	text := strings.Replace(missionText("sweep"), "reviewer]", "already answered]", 1)
	_, _, problem := CheckMission([]byte(text), "sweep")
	if problem == nil || strings.Contains(problem.Message, "already answered") {
		t.Errorf("problem = %s, want a refusal that does not repeat the item", pretty(problem))
	}
}
