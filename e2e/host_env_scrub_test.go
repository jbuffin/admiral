package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

const scrubProbe = "E2E_SCRUB_PROBE"

// TestMain has already run here, so the host variable must come in through a second copy of the test binary.
func TestNilEnvChildInheritsNoHostAdmiralVars(t *testing.T) {
	t.Parallel()
	if os.Getenv(scrubProbe) != "" {
		out, err := exec.Command("/usr/bin/env").Output()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(out), scrubProbe+"=1\n") {
			t.Fatalf("the child did not inherit this process's environment:\n%s", out)
		}
		for line := range strings.Lines(string(out)) {
			if strings.HasPrefix(line, "ADMIRAL_") {
				t.Errorf("a child with a nil Env inherited %s", line)
			}
		}
		return
	}
	cmd := exec.Command(os.Args[0], "-test.run=^"+t.Name()+"$")
	cmd.Env = append(hermeticEnv(t), scrubProbe+"=1", "ADMIRAL_CREW_DIR=/nowhere")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("probe: %v\n%s", err, out)
	}
}
