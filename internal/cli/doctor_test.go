package cli

import (
	"bytes"
	"os/exec"
	"slices"
	"strings"
	"testing"
)

func TestDoctorWarnsWithoutBwrapOnLinuxAndStillSucceeds(t *testing.T) {
	for _, c := range []struct {
		name, goos string
		onPath     []string
		want       string
	}{
		{"linux without bwrap", "linux", []string{"socat"}, "warning: bwrap"},
		{"linux without socat", "linux", []string{"bwrap"}, "warning: socat"},
		{"linux with both", "linux", []string{"bwrap", "socat"}, "no problems found"},
		{"a Mac", "darwin", nil, "no problems found"},
	} {
		pg, pl := doctorGOOS, doctorLookPath
		doctorGOOS = c.goos
		doctorLookPath = func(name string) (string, error) {
			if slices.Contains(c.onPath, name) {
				return "/usr/bin/" + name, nil
			}
			return "", exec.ErrNotFound
		}
		var out bytes.Buffer
		err := Doctor(nil, IO{Out: &out, Err: &out})
		doctorGOOS, doctorLookPath = pg, pl
		if err != nil || !strings.Contains(out.String(), c.want) {
			t.Errorf("%s: err %v, output %q, want %q", c.name, err, out.String(), c.want)
		}
	}
}
