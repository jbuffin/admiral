// Which environment names a host starts a program with.
package conptyhost

import (
	"encoding/json"
	"runtime"
	"testing"
)

func TestAnEnvironmentNameThatIsNoNameIsRefused(t *testing.T) {
	windows := runtime.GOOS == "windows"
	for name, c := range map[string]struct {
		key, value string
		refused    bool
	}{
		"empty":                    {key: "", value: "v", refused: true},
		"holding =":                {key: "A=B", value: "v", refused: true},
		"holding NUL":              {key: "A\x00B", value: "v", refused: true},
		"a Windows drive's folder": {key: "", value: `C:=C:\work`, refused: !windows},
		"a Windows drive, by name": {key: "=C:", value: `C:\work`, refused: !windows},
		"cmd's own exit code":      {key: "", value: "ExitCode=00000000", refused: !windows},
	} {
		t.Run(name, func(t *testing.T) {
			h := New("v")
			h.spawn = func(Command) (Process, error) { return newStub(), nil }
			t.Cleanup(h.Close)
			w := attach(t, h)
			env, err := json.Marshal(map[string]string{c.key: c.value, "PATH": "p"})
			if err != nil {
				t.Fatal(err)
			}
			started := w.sent(1, "start_session", map[string]any{"spec": map[string]any{"name": "a", "argv": []string{"x"}, "env": json.RawMessage(env)}})
			if got := started.Error != nil; got != c.refused {
				t.Errorf("start_session: error %+v, want refused %v", started.Error, c.refused)
			}
			w.sent(2, "start_session", map[string]any{"spec": map[string]any{"name": "b", "argv": []string{"x"}}})
			added := w.sent(3, "start_pane", map[string]any{"session": "b", "pane_spec": map[string]any{"command": []string{"x"}, "env": json.RawMessage(env)}})
			if got := added.Error != nil; got != c.refused {
				t.Errorf("start_pane: error %+v, want refused %v", added.Error, c.refused)
			}
		})
	}
}
