// scripts/cancel-superseded-runs.sh against a fake gh.
package checks_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const supersededRuns = `{"workflow_runs":[
{"id":1,"path":".github/workflows/ci.yml","check_suite_id":20,"status":"in_progress","pull_requests":[{"number":7}]},
{"id":2,"path":".github/workflows/ci.yml","check_suite_id":10,"status":"queued","pull_requests":[{"number":7}]},
{"id":3,"path":".github/workflows/linux.yml","check_suite_id":11,"status":"in_progress","pull_requests":[{"number":7}]},
{"id":4,"path":".github/workflows/macos.yml","check_suite_id":12,"status":"in_progress","pull_requests":[{"number":7}]},
{"id":5,"path":".github/workflows/macos.yml","check_suite_id":22,"status":"completed","pull_requests":[{"number":7}]},
{"id":6,"path":".github/workflows/linux.yml","check_suite_id":9,"status":"completed","pull_requests":[{"number":7}]},
{"id":7,"path":".github/workflows/ci.yml","check_suite_id":5,"status":"in_progress","pull_requests":[{"number":8}]},
{"id":8,"path":".github/workflows/supersede.yml","check_suite_id":4,"status":"in_progress","pull_requests":[{"number":7}]}
]}`

func TestSupersededRunsAreCanceledAndTheNewestSuiteIsKept(t *testing.T) {
	for _, tc := range []struct {
		name, statusAfter string
		wantErr           bool
	}{
		{"canceled", "", false},
		{"finished before the cancel", "completed", false},
		{"cancel refused", "in_progress", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "runs.json", supersededRuns)
			testexe.Write(t, filepath.Join(dir, "gh"), `#!/bin/sh
case "$*" in
*/cancel) echo "$*" | sed 's|.*/runs/\([0-9]*\)/cancel|\1|' >>"$FAKE_DIR/canceled"; [ -z "$FAKE_STATUS" ] ;;
*--jq*) echo "$FAKE_STATUS" ;;
*) cat "$FAKE_DIR/runs.json" ;;
esac
`)
			cmd := exec.Command("sh", filepath.Join(repoRoot(t), "scripts/cancel-superseded-runs.sh"), "7", "some/branch")
			cmd.Env = append(env(midday), "PATH="+dir+":"+os.Getenv("PATH"),
				"FAKE_DIR="+dir, "FAKE_STATUS="+tc.statusAfter, "GITHUB_REPOSITORY=o/r")
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.wantErr {
				t.Fatalf("err %v, want an error: %v\n%s", err, tc.wantErr, out)
			}
			got, _ := os.ReadFile(filepath.Join(dir, "canceled"))
			if ids := strings.Join(strings.Fields(string(got)), " "); ids != "2 4" {
				t.Errorf("canceled %q, want the older ci and macos runs, 2 and 4", ids)
			}
		})
	}
}
