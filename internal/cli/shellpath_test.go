package cli

import "testing"

func TestGitBashPaths(t *testing.T) {
	for in, want := range map[string]string{
		"/c/co/a.go":   "C:/co/a.go",
		"/d":           "D:/",
		"/C/x/../a.go": "C:/x/../a.go",
		`C:\co\a.go`:   `C:\co\a.go`,
		"co/a.go":      "co/a.go",
		"../a.go":      "../a.go",
		"//host/s/a":   "//host/s/a",
	} {
		if got, ok := gitBashPath(in); !ok || got != want {
			t.Errorf("%q = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"/tmp/a.go", "/usr/bin/x", "/", `\co\a.go`, `\c\a.go`, "C:a.go", "C:", "/c/../d/co/a.go", `C:\..\a`} {
		if got, ok := gitBashPath(in); ok {
			t.Errorf("%q was placed at %q, want it unplaceable", in, got)
		}
	}
}
