// The MCP fence probe's settings are a file of their own, which takes the Windows pin too.
package probes

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

func TestTheWindowsFenceProbeTurnsOffThePowerShellTool(t *testing.T) {
	defer SetHostGOOS("windows")()
	dir := t.TempDir()
	settings := filepath.Join(dir, "settings.json")
	if err := writeFenceFiles(dir, settings, "admiral", "nonce", dir); err != nil {
		t.Fatal(err)
	}
	raw, err := os.ReadFile(settings)
	if err != nil {
		t.Fatal(err)
	}
	var got struct{ Env map[string]string }
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if got.Env["CLAUDE_CODE_USE_POWERSHELL_TOOL"] != "0" {
		t.Errorf("fence probe settings = %s, want the PowerShell tool off", raw)
	}
}
