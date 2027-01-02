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
{"id":1,"path":".github/workflows/ci.yml","check_suite_id":20,"head_sha":"new","status":"in_progress","pull_requests":[{"number":7}]},
{"id":2,"path":".github/workflows/ci.yml","check_suite_id":19,"head_sha":"new","status":"queued","pull_requests":[{"number":7}]},
{"id":3,"path":".github/workflows/ci.yml","check_suite_id":10,"head_sha":"old","status":"queued","pull_requests":[{"number":7}]},
{"id":4,"path":".github/workflows/linux.yml","check_suite_id":11,"head_sha":"new","status":"in_progress","pull_requests":[{"number":7}]},
{"id":5,"path":".github/workflows/linux.yml","check_suite_id":9,"head_sha":"old","status":"completed","pull_requests":[{"number":7}]},
{"id":6,"path":".github/workflows/macos.yml","check_suite_id":12,"head_sha":"new","status":"in_progress","pull_requests":[{"number":7}]},
{"id":7,"path":".github/workflows/macos.yml","check_suite_id":8,"head_sha":"old","status":"in_progress","pull_requests":[{"number":7}]},
{"id":8,"path":".github/workflows/ci.yml","check_suite_id":5,"head_sha":"old","status":"in_progress","pull_requests":[{"number":8}]},
{"id":9,"path":".github/workflows/supersede.yml","check_suite_id":4,"head_sha":"old","status":"in_progress","pull_requests":[{"number":7}]}
]}`

const unfinishedMacOSRunOnly = `{"workflow_runs":[
{"id":7,"path":".github/workflows/macos.yml","check_suite_id":30,"head_sha":"old","status":"in_progress","pull_requests":[{"number":7}]}
]}`

// A new push's runs can appear in the list one at a time.
const newMacOSRunListedFirst = `{"workflow_runs":[
{"id":3,"path":".github/workflows/ci.yml","check_suite_id":10,"head_sha":"old","status":"queued","pull_requests":[{"number":7}]},
{"id":5,"path":".github/workflows/linux.yml","check_suite_id":9,"head_sha":"old","status":"in_progress","pull_requests":[{"number":7}]},
{"id":7,"path":".github/workflows/macos.yml","check_suite_id":8,"head_sha":"old","status":"in_progress","pull_requests":[{"number":7}]},
{"id":6,"path":".github/workflows/macos.yml","check_suite_id":12,"head_sha":"new","status":"queued","pull_requests":[{"number":7}]}
]}`

func TestOnlyRunsOfAnOlderCommitAreCanceled(t *testing.T) {
	for _, tc := range []struct {
		name, runs, statusAfter string
		wantErr                 bool
		want                    string
	}{
		{"canceled", supersededRuns, "", false, "3 7"},
		{"finished before the cancel", supersededRuns, "completed", false, "3 7"},
		{"cancel refused", supersededRuns, "in_progress", true, "3 7"},
		{"no ci or linux run", unfinishedMacOSRunOnly, "", false, ""},
		{"only the new macos run listed", newMacOSRunListedFirst, "", false, "3 5 7"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			write(t, dir, "runs.json", tc.runs)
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
			if ids := strings.Join(strings.Fields(string(got)), " "); ids != tc.want {
				t.Errorf("canceled %q, want %q", ids, tc.want)
			}
		})
	}
}
