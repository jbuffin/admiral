// A fleet's merge_methods: the merge method chosen per repository.
package config_test

import (
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/config"
)

func TestMergeMethodsOnAFleetLoad(t *testing.T) {
	cfg, err := config.Parse([]byte(withFleets(`"work":{"name":"Work","merge_methods":{"acme/widgets":"squash","acme/gadgets":"rebase","acme/old":"merge"}}`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	got := cfg.Fleets[0].MergeMethods
	if len(got) != 3 || got["acme/widgets"] != "squash" || got["acme/gadgets"] != "rebase" || got["acme/old"] != "merge" {
		t.Errorf("MergeMethods = %v, want the three repos with their methods", got)
	}
}

func TestAFleetWithoutMergeMethodsHasNone(t *testing.T) {
	cfg, err := config.Parse([]byte(withFleets(`"work":{"name":"Work"}`)))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if got := cfg.Fleets[0].MergeMethods; len(got) != 0 {
		t.Errorf("MergeMethods = %v, want none", got)
	}
}

func TestMergeMethodsWithABadValueAreRefusedNamingTheField(t *testing.T) {
	for field, object := range map[string]string{
		"fleets.work.merge_methods.acme":         `{"acme":"squash"}`,
		"fleets.work.merge_methods.acme/widgets": `{"acme/widgets":"fast-forward"}`,
		"fleets.work.merge_methods.Acme/Widgets": `{"acme/widgets":"squash","Acme/Widgets":"merge"}`,
		"fleets.work.merge_methods":              `["acme/widgets"]`,
	} {
		_, err := config.Parse([]byte(withFleets(`"work":{"name":"Work","merge_methods":` + object + `}`)))
		if err == nil || !strings.Contains(err.Error(), field) {
			t.Errorf("Parse(%s) error = %v, want one naming %s", object, err, field)
		}
	}
}

func TestSetMergeMethodAddsChangesAndRemovesAnEntryAndKeepsTheOtherKeys(t *testing.T) {
	m, dir := openView(t, withFleets(`"work":{"name":"Work","owners":["acme"],"claude":{},"merge_methods":{"acme/gadgets":"rebase"}}`))

	if err := m.SetMergeMethod("work", "acme/widgets", "squash"); err != nil {
		t.Fatalf("SetMergeMethod add: %v", err)
	}
	f, _ := m.Current().Fleet("work")
	if f.MergeMethods["acme/widgets"] != "squash" || f.MergeMethods["acme/gadgets"] != "rebase" {
		t.Errorf("after adding, MergeMethods = %v, want widgets squash and gadgets still rebase", f.MergeMethods)
	}

	if err := m.SetMergeMethod("work", "acme/widgets", "merge"); err != nil {
		t.Fatalf("SetMergeMethod change: %v", err)
	}
	f, _ = m.Current().Fleet("work")
	if f.MergeMethods["acme/widgets"] != "merge" {
		t.Errorf("after changing, MergeMethods = %v, want widgets merge", f.MergeMethods)
	}

	if err := m.SetMergeMethod("work", "acme/widgets", ""); err != nil {
		t.Fatalf("SetMergeMethod remove: %v", err)
	}
	f, _ = m.Current().Fleet("work")
	if _, there := f.MergeMethods["acme/widgets"]; there || f.MergeMethods["acme/gadgets"] != "rebase" {
		t.Errorf("after removing, MergeMethods = %v, want only gadgets rebase", f.MergeMethods)
	}
	if len(f.Owners) != 1 || f.Owners[0] != "acme" {
		t.Errorf("owners after the saves = %v, want [acme]", f.Owners)
	}
	if file := string(mustRead(t, dir+"/config.json")); strings.Contains(file, "acme/widgets") || !strings.Contains(file, "acme/gadgets") {
		t.Errorf("config.json = %s, want gadgets kept and widgets gone", file)
	}
}

func TestSetMergeMethodRefusesABadRepoOrMethodAndAnUnknownFleet(t *testing.T) {
	m, _ := openView(t, withFleets(`"work":{"name":"Work","claude":{}}`))
	for name, c := range map[string][3]string{
		"a bad repo":    {"work", "widgets", "squash"},
		"a bad method":  {"work", "acme/widgets", "fast-forward"},
		"unknown fleet": {"nope", "acme/widgets", "squash"},
	} {
		if err := m.SetMergeMethod(c[0], c[1], c[2]); err == nil {
			t.Errorf("SetMergeMethod(%s) = nil, want an error", name)
		}
	}
	if f, _ := m.Current().Fleet("work"); len(f.MergeMethods) != 0 {
		t.Errorf("MergeMethods = %v after refused saves, want none", f.MergeMethods)
	}
}
