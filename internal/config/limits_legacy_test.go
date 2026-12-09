package config_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/standing"
)

// Old fleet files keep loading; the three retired Limits are read and dropped.

const retiredLimits = `"spend":{"lookout_call_usd":0.5,"daily_worker_usd":12.25,"reviewer_call_usd":0.15},` +
	`"write_deny":[".github/workflows/**"],` +
	`"ceilings":{"t1":{"level":"A4"},"t4":{"level":"A3","restricted":"investigate","threshold":{"events":8,"days":7,"level":"A4"}}}`

func assertNoRetiredKeys(t *testing.T, file []byte) {
	t.Helper()
	for _, k := range []string{"spend", "write_deny", `"t4"`, "threshold", "lookout_call_usd", "daily_worker_usd"} {
		if strings.Contains(string(file), k) {
			t.Errorf("config.json still holds %s:\n%s", k, file)
		}
	}
}

func TestAFleetFileHoldingRetiredLimitsLoadsAsIfTheyWereAbsent(t *testing.T) {
	with, err := config.Parse([]byte(limitsFleet("home", `{`+retiredLimits+`,"wall_clock_minutes":45}`)))
	if err != nil {
		t.Fatalf("Parse with the retired keys: %v", err)
	}
	without, err := config.Parse([]byte(limitsFleet("home", `{"ceilings":{"t1":{"level":"A4"}},"wall_clock_minutes":45}`)))
	if err != nil {
		t.Fatalf("Parse without them: %v", err)
	}
	if !reflect.DeepEqual(with.Fleets[0].Limits, without.Fleets[0].Limits) {
		t.Errorf("Limits with the retired keys =\n%+v\nwant what the file reads as without them:\n%+v", with.Fleets[0].Limits, without.Fleets[0].Limits)
	}
}

func TestRetiredLimitsNeverShowAsOverridden(t *testing.T) {
	m, _ := openView(t, limitsFleet("", `{`+retiredLimits+`,"wall_clock_minutes":45}`))
	want := []string{"ceilings.t1", "wall_clock_minutes"}
	if got := fleetOf(m.View(), "work").Overridden; !reflect.DeepEqual(got, want) {
		t.Errorf("overridden = %v, want %v", got, want)
	}
}

func TestOtherUnknownLimitsKeysAreStillRefusedBesideRetiredOnes(t *testing.T) {
	_, err := config.Parse([]byte(limitsFleet("", `{`+retiredLimits+`,"bogus":1}`)))
	if err == nil || !strings.Contains(err.Error(), "fleets.work.limits.bogus") {
		t.Errorf("Parse error = %v, want one naming fleets.work.limits.bogus", err)
	}
	_, err = config.Parse([]byte(limitsFleet("", `{"ceilings":{"t5":{"level":"A1"}}}`)))
	if err == nil || !strings.Contains(err.Error(), "fleets.work.limits.ceilings.t5") {
		t.Errorf("Parse error = %v, want one naming fleets.work.limits.ceilings.t5", err)
	}
}

func TestSavingOneLimitWritesNoRetiredKeyBack(t *testing.T) {
	for _, c := range []struct{ name, key, value string }{
		{"a plain Limit through mergeLimits", "wall_clock_minutes", `30`},
		{"one ceiling through mergeCeilings", "ceilings", `{"t2":{"level":"A3","restricted":"investigate"}}`},
	} {
		t.Run(c.name, func(t *testing.T) {
			m, dir := openView(t, limitsFleet("", `{`+retiredLimits+`}`))
			if err := sendLimits(t, m, "work", map[string]string{c.key: c.value}); err != nil {
				t.Fatalf("save: %v", err)
			}
			assertNoRetiredKeys(t, mustRead(t, dir+"/config.json"))
			if got := fleetOf(m.View(), "work").Limits.Ceilings.T1.Level; got != standing.A4 {
				t.Errorf("the stored T1 ceiling = %v after the save, want A4 kept", got)
			}
		})
	}
}

func TestASaveOrPreviewHoldingRetiredLimitsIsAcceptedAndDropsThem(t *testing.T) {
	body := map[string]string{
		"spend":      `{"lookout_call_usd":0.5,"daily_worker_usd":12.25,"reviewer_call_usd":0.15}`,
		"write_deny": `[".github/workflows/**"]`,
		"ceilings":   `{"t4":{"level":"A3","restricted":"investigate","threshold":{"events":8,"days":7,"level":"A4"}}}`,
	}
	m, dir := openView(t, limitsFleet("", `{"wall_clock_minutes":30}`))
	fields := map[string]json.RawMessage{}
	for k, v := range body {
		fields[k] = json.RawMessage(v)
	}
	p, err := config.PreviewLimits(dir, "work", config.FleetFields{Limits: fields})
	if err != nil {
		t.Fatalf("PreviewLimits with the retired keys: %v", err)
	}
	same, err := config.PreviewLimits(dir, "work", config.FleetFields{})
	if err != nil {
		t.Fatalf("PreviewLimits with nothing: %v", err)
	}
	if !reflect.DeepEqual(p.Limits, same.Limits) || !reflect.DeepEqual(p.Sentences, same.Sentences) {
		t.Errorf("a preview holding the retired keys differs from one without them:\n%+v\n%+v", p.Limits, same.Limits)
	}
	if err := sendLimits(t, m, "work", body); err != nil {
		t.Fatalf("save with the retired keys: %v", err)
	}
	assertNoRetiredKeys(t, mustRead(t, dir+"/config.json"))
	if got := fleetOf(m.View(), "work").Limits.WallClockMinutes; got != 30 {
		t.Errorf("wall clock = %d after the save, want 30 kept", got)
	}
}

func TestACopyCarriesNoRetiredLimit(t *testing.T) {
	m, dir := openView(t, withFleets(
		`"a":{"name":"A","claude":{},"limits":{`+retiredLimits+`,"wall_clock_minutes":45}},`+
			`"b":{"name":"B","claude":{}}`))
	if _, after, err := m.PreviewCopyLimits("a", "b"); err != nil || after.WallClockMinutes != 45 {
		t.Fatalf("PreviewCopyLimits: wall clock %d, %v; want 45 and no error", after.WallClockMinutes, err)
	}
	if _, _, err := m.CopyLimits("a", "b"); err != nil {
		t.Fatalf("CopyLimits: %v", err)
	}
	var file struct {
		Fleets map[string]json.RawMessage `json:"fleets"`
	}
	if err := json.Unmarshal(mustRead(t, dir+"/config.json"), &file); err != nil {
		t.Fatal(err)
	}
	assertNoRetiredKeys(t, file.Fleets["b"])
	if !strings.Contains(string(file.Fleets["b"]), "wall_clock_minutes") {
		t.Errorf("the copy lost the source's wall clock:\n%s", file.Fleets["b"])
	}
}
