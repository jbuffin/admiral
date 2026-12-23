//go:build windows

package childproc

import (
	"os"
	"os/exec"
	"testing"

	"golang.org/x/sys/windows"
)

const efenceVar = "CHILDPROC_TEST_EFENCE"

// Some depth grows the stack inside the call; efence makes the old stack unreadable, so a stale address fails.
func TestLimitJobWhileTheStackGrows(t *testing.T) {
	if os.Getenv(efenceVar) == "" {
		t.Parallel()
		cmd := exec.CommandContext(t.Context(), os.Args[0], "-test.run=^TestLimitJobWhileTheStackGrows$")
		cmd.Env = append(os.Environ(), efenceVar+"=1", "GODEBUG=efence=1")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v\n%s", err, out)
		}
		return
	}
	job, err := windows.CreateJobObject(nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer windows.CloseHandle(job)
	for depth := range 2000 {
		done := make(chan error)
		go func() { done <- limitJobAt(job, depth) }()
		if err := <-done; err != nil {
			t.Fatalf("depth %d: %v", depth, err)
		}
	}
}

// Its frame is smaller than the call's, so the depths don't step over the point of growth.
//
//go:noinline
func limitJobAt(job windows.Handle, depth int) error {
	if depth == 0 {
		return limitJob(job)
	}
	return limitJobAt(job, depth-1)
}
