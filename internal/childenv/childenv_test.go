package childenv

import (
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestOnlyAWindowsServersChildrenStartFromAFreshBlock(t *testing.T) {
	process := []string{`ADMIRAL_HOME=C:\admiral`, "ADMIRAL_PORT=4242", "ADMIRAL_SHIP=alpha", "ADMIRAL_AUTOPILOT=1",
		"CLAUDECODE=1", "HTTPS_PROXY=http://proxy.invalid", `Path=C:\old`, "REPEATED=1", "REPEATED=2"}
	block := []string{`PATH=C:\new`, `USERPROFILE=C:\Users\a`, "Admiral_Port=1"}
	for _, c := range []struct {
		name   string
		goos   string
		server bool
		want   []string // compared as a set on Windows, exactly elsewhere
	}{
		{"a Windows server", "windows", true,
			[]string{`ADMIRAL_HOME=C:\admiral`, "ADMIRAL_PORT=4242", `PATH=C:\new`, `USERPROFILE=C:\Users\a`}},
		{"a command on Windows", "windows", false, process},
		{"a Mac server", "darwin", true, process},
		{"a Linux server", "linux", true, process},
	} {
		t.Run(c.name, func(t *testing.T) {
			got := compose(c.goos, c.server, slices.Clone(process), func() ([]string, error) {
				if c.goos != "windows" || !c.server {
					return nil, errors.New("read a fresh block it has no use for")
				}
				return slices.Clone(block), nil
			})
			want := c.want
			if c.goos == "windows" && c.server {
				got, want = foldNames(got), foldNames(want)
			}
			if !slices.Equal(got, want) {
				t.Errorf("got %q\nwant %q", got, want)
			}
		})
	}
}

// Windows matches names in any case, so which spelling reaches the child is free; two of them are not.
func foldNames(env []string) []string {
	out := make([]string, len(env))
	for i, kv := range env {
		name, value, _ := strings.Cut(kv, "=")
		out[i] = strings.ToUpper(name) + "=" + value
	}
	slices.Sort(out)
	return out
}

func TestAdmiralsVariablesAreNotInventedWhenUnset(t *testing.T) {
	got := compose("windows", true, []string{"CLAUDECODE=1"}, func() ([]string, error) { return []string{"A=1"}, nil })
	if want := []string{"A=1"}; !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}

func TestEveryChildReadsTheBlockAgain(t *testing.T) {
	reads := 0
	fresh := func() ([]string, error) { reads++; return []string{"READ=" + strconv.Itoa(reads)}, nil }
	for _, want := range []string{"READ=1", "READ=2"} {
		if got := compose("windows", true, nil, fresh); !slices.Equal(got, []string{want}) {
			t.Errorf("got %q, want %s", got, want)
		}
	}
}
