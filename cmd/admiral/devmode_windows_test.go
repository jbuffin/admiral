package main

import (
	"os/exec"
	"strings"
	"testing"
)

func TestDeveloperModeReadsTheStoredSetting(t *testing.T) {
	// reg.exe fails when the value was never stored, which reads as off.
	out, err := exec.Command("reg", "query", `HKLM\`+devModeKey, "/v", devModeValue, "/reg:64").Output()
	want := err == nil && strings.HasSuffix(strings.TrimSpace(string(out)), " 0x1")
	got, err := developerModeCheck()()
	if err != nil || got != want {
		t.Errorf("Developer Mode = %v, %v; want %v from %q", got, err, want, out)
	}
}
