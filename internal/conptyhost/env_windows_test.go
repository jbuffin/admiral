// On Windows a variable's name is one name in any case, in what a host merges and unsets.
package conptyhost

import (
	"maps"
	"slices"
	"strings"
	"testing"
)

// named is the values of the variable, under every spelling of its name.
func named(env map[string]string, name string) []string {
	var out []string
	for _, k := range slices.Sorted(maps.Keys(env)) {
		if strings.EqualFold(k, name) {
			out = append(out, env[k])
		}
	}
	return out
}

func TestAPanesEnvironmentHoldsOneValuePerNameInAnyCase(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	if a := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": map[string]string{"Path": "session-bin", "Kept": "1"}}}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	<-started
	a := w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "b", "command": []string{"x"}, "env": map[string]string{"PATH": "pane-bin", "admiral_pane": "%999"}}})
	if a.Error != nil {
		t.Fatalf("start_pane: %s", a.Error.Message)
	}
	env := (<-started).Env
	if got := named(env, "PATH"); !slices.Equal(got, []string{"pane-bin"}) {
		t.Errorf("the pane's PATH is %q, want only the pane's", got)
	}
	own, _, _ := strings.Cut(a.Pane, "@")
	if got := named(env, "ADMIRAL_PANE"); !slices.Equal(got, []string{own}) {
		t.Errorf("the pane's ADMIRAL_PANE is %q, want only %q", got, own)
	}
}

func TestUnsettingAVariableRemovesEverySpellingOfIt(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	spec := map[string]any{"name": "a", "argv": []string{"x"}, "env": map[string]string{"Secret_Token": "fake-token-1", "SECRET_TOKEN": "fake-token-2", "Kept": "1"}, "unset": []string{"secret_token"}}
	if a := w.sent(1, "start_session", map[string]any{"spec": spec}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	env := (<-started).Env
	if got := named(env, "SECRET_TOKEN"); len(got) != 0 {
		t.Errorf("the unset variable still holds %q", got)
	}
	if got := named(env, "KEPT"); !slices.Equal(got, []string{"1"}) {
		t.Errorf("a variable that was not unset reads %q", got)
	}
}

func TestAPanesUnsetListRemovesEverySpellingOfAName(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	spec := map[string]any{"name": "a", "argv": []string{"x"}, "env": map[string]string{"Secret_Token": "fake-token-1"}}
	if a := w.sent(1, "start_session", map[string]any{"spec": spec}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	<-started
	a := w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "b", "command": []string{"x"},
		"env": map[string]string{"PATH": "bin", "Other_Token": "fake-token-2"}, "unset": []string{"SECRET_TOKEN", "other_token"}}})
	if a.Error != nil {
		t.Fatalf("start_pane: %s", a.Error.Message)
	}
	env := (<-started).Env
	for _, name := range []string{"SECRET_TOKEN", "OTHER_TOKEN"} {
		if got := named(env, name); len(got) != 0 {
			t.Errorf("the unset %s still holds %q", name, got)
		}
	}
}

func TestAPaneMaySpellPathAsWindowsDoes(t *testing.T) {
	h, started := spawns(t)
	w := attach(t, h)
	if a := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}}}); a.Error != nil {
		t.Fatalf("start_session: %s", a.Error.Message)
	}
	<-started
	if a := w.sent(2, "start_pane", map[string]any{"session": "a", "pane_spec": map[string]any{"name": "b", "command": []string{"x"}, "env": map[string]string{"Path": "pane-bin"}}}); a.Error != nil {
		t.Errorf("a pane whose path is spelled Path was refused: %s", a.Error.Message)
	}
}
