package cli

import "testing"

func TestWindowsWrapperMatchesWithoutItsExtensionOrCase(t *testing.T) {
	for _, path := range []string{"C:/bin/claude-work.exe", "C:/bin/claude-work.cmd", "C:/bin/Claude-Work.CMD"} {
		d := Detection{goos: "windows", Wrappers: []string{path}}
		if got, ok := d.WrapperFor("claude", "work"); !ok || got != path {
			t.Errorf("WrapperFor = %q, %v; want %s", got, ok, path)
		}
	}
}
