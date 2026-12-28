package cli

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

// fleetCheckIn runs fleet check over one fleet whose claude is exe.
func fleetCheckIn(t *testing.T, exe string) (stdout string, err error) {
	t.Helper()
	dir := t.TempDir()
	t.Setenv("ADMIRAL_HOME", dir)
	cfg := fmt.Sprintf(`{"version":1,"fleets":{"work":{"name":"Work","claude":{"executable":%q}}}}`, exe)
	if err := os.WriteFile(filepath.Join(dir, "config.json"), []byte(cfg), 0o600); err != nil {
		t.Fatal(err)
	}
	var out, errb bytes.Buffer
	err = Fleet([]string{"check"}, IO{In: bytes.NewReader(nil), Out: &out, Err: &errb})
	return out.String(), err
}

func TestFleetCheckCallsAFileMacAndLinuxCannotRunMissing(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows has no execute bit; fleetcheck_windows_test.go covers its refusals")
	}
	exe := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(exe, []byte("#!/bin/sh\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	out, err := fleetCheckIn(t, exe)
	if out != "work claude missing "+exe+"\n" || err == nil || err.Error() != "1 executable(s) not found" {
		t.Errorf("stdout %q, err %v", out, err)
	}
}
