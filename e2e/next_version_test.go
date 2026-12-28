//go:build packaging

package e2e

import (
	"path/filepath"
	"runtime"
	"testing"
)

// grep passes when any one line matches, so the whole string has to be refused first.
func TestPackagingNextVersionRefusesASecondLine(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the release scripts need /bin/sh")
	}
	out, errOut, code := run(t, runOpts{dir: repoRoot, env: hermeticEnv(t)}, "/bin/sh",
		filepath.Join(repoRoot, "packaging", "next-version.sh"), "patch", "999.0.0\nteam=fake")
	if code == 0 || out != "" {
		t.Errorf("exit %d, stdout %q, stderr %q: want a failure that prints nothing on stdout", code, out, errOut)
	}
}
