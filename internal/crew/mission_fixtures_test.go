package crew

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

const missionCasesDir = "testdata/mission-files/cases"

func missionJSON(m Mission) map[string]any {
	return map[string]any{
		"name": m.Name, "pick-me-when": m.PickMeWhen, "source-of-truth": m.SourceOfTruth,
		"task-force": orEmpty(m.TaskForce), "builder": m.Builder, "checker": m.Checker,
		"stop-rule": m.StopRule, "delivery": m.Delivery, "file": m.File, "procedure": m.Procedure, "layer": m.Layer,
	}
}

// listJSON is a result as `mission.py list` prints it: no missions when a case has errors.
func listJSON(t *testing.T, res MissionResult) map[string]any {
	t.Helper()
	obj := map[string]any{"exit": 0, "warnings": orEmpty(res.Warnings)}
	if len(res.Errors) > 0 {
		obj["exit"], obj["errors"] = 1, res.Errors
	} else {
		missions := []any{}
		for _, m := range res.Missions {
			missions = append(missions, missionJSON(m))
		}
		obj["missions"] = missions
	}
	got := normalize(t, obj).(map[string]any)
	stripMessages(got)
	return got
}

func TestMissionFixtureCases(t *testing.T) {
	entries, err := os.ReadDir(missionCasesDir)
	if err != nil {
		t.Fatalf("no mission cases: %v", err)
	}
	ran := 0
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		ran++
		t.Run(e.Name(), func(t *testing.T) {
			dir := filepath.Join(missionCasesDir, e.Name())
			var c struct {
				Admiral bool `json:"admiral"`
			}
			readJSON(t, filepath.Join(dir, "case.json"), &c)
			var want map[string]any
			readJSON(t, filepath.Join(dir, "expected.json"), &want)
			layers := map[string]string{}
			for _, label := range []string{LayerBuiltIn, LayerFleet, LayerUserGlobal, LayerRepo} {
				layers[label] = filepath.Join(dir, "layers", label)
			}
			got := listJSON(t, ListMissions(MissionInput{Admiral: c.Admiral, Layers: layers}))
			if !reflect.DeepEqual(got, normalize(t, want)) {
				t.Errorf("got\n%s\nwant\n%s", pretty(got), pretty(want))
			}
		})
	}
	if ran == 0 {
		t.Fatalf("no cases in %s", missionCasesDir)
	}
}
