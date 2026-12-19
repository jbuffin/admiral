package cli

import (
	"bytes"
	"os/exec"
	"strings"
	"testing"
)

func TestDoctorWarnsWithoutBwrapOnLinuxAndStillSucceeds(t *testing.T) {
	for _, c := range []struct {
		name, goos string
		onPath     bool
		want       string
	}{
		{"linux without bwrap", "linux", false, "warning: bwrap"},
		{"linux with bwrap", "linux", true, "no problems found"},
		{"a Mac", "darwin", false, "no problems found"},
	} {
		pg, pl := doctorGOOS, doctorLookPath
		doctorGOOS = c.goos
		doctorLookPath = func(string) (string, error) {
			if c.onPath {
				return "/usr/bin/bwrap", nil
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
