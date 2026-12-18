package sources

import (
	"net/http"
	"testing"
)

const defaultTabConfig = `{"version":1,"fleets":{"work":{"name":"Work","claude":{}},"home":{"name":"Home","claude":{}}},
  "sources":{"lin":{"plugin":"notinstalled","fleet":"work"},"jira":{"plugin":"notinstalled","fleet":"work"},
    "other":{"plugin":"notinstalled","fleet":"home","default_tab":"inbox"}}}`

func defaultTabs(f *serviceFixture) map[string]string {
	f.t.Helper()
	out := map[string]string{}
	for _, s := range f.Svc.View() {
		out[s.Key] = s.DefaultTab
	}
	return out
}

func TestADefaultTabIsTheFleetsOneAndSurvivesARestart(t *testing.T) {
	f := newServiceFixture(t, defaultTabConfig)
	f.startSources()
	if code, b := f.do(http.MethodPut, "/lin/default-tab", map[string]any{"tab": "triage"}); code != http.StatusOK {
		t.Fatalf("PUT default-tab = %d %s", code, b)
	}
	if code, b := f.do(http.MethodPut, "/jira/default-tab", map[string]any{"tab": "mine"}); code != http.StatusOK {
		t.Fatalf("PUT default-tab = %d %s", code, b)
	}
	want := map[string]string{"lin": "", "jira": "mine", "other": "inbox"}
	if got := defaultTabs(f); got["lin"] != want["lin"] || got["jira"] != want["jira"] || got["other"] != want["other"] {
		t.Errorf("default tabs = %v, want %v: setting one clears the fleet's other sources only", got, want)
	}
	// Reopening from the saved file is what a restart does.
	again := newServiceFixture(t, f.file())
	again.startSources()
	if got := again.listed("jira")["default_tab"]; got != "mine" {
		t.Errorf("after a restart jira's default_tab = %v, want mine", got)
	}
}

func TestAnEmptyDefaultTabClearsIt(t *testing.T) {
	f := newServiceFixture(t, defaultTabConfig)
	if code, b := f.do(http.MethodPut, "/other/default-tab", map[string]any{"tab": ""}); code != http.StatusOK {
		t.Fatalf("PUT default-tab = %d %s", code, b)
	}
	f.startSources()
	if _, has := f.listed("other")["default_tab"]; has {
		t.Errorf("a cleared default_tab is still listed")
	}
}

func TestADefaultTabMustBeAViewID(t *testing.T) {
	f := newServiceFixture(t, defaultTabConfig)
	if code, _ := f.do(http.MethodPut, "/lin/default-tab", map[string]any{"tab": "a\nb"}); code != http.StatusBadRequest {
		t.Errorf("a tab with a line break = %d, want 400", code)
	}
	if code, _ := f.do(http.MethodPut, "/nope/default-tab", map[string]any{"tab": "x"}); code != http.StatusNotFound {
		t.Errorf("an unknown source = %d, want 404", code)
	}
}
