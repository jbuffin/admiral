package shipconv

import (
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/ships"
	"github.com/jbuffin/admiral/internal/skillindex"
)

// sandboxWarning is what a ship whose Copilot runs sandboxed carries; none on Linux, where the sandbox is not known to stop the hooks.
func sandboxWarning(goos string, loc where) ships.Sandbox {
	if goos != "darwin" && goos != "windows" {
		return ships.Sandbox{}
	}
	return ships.Sandbox{Platform: goos, Cause: sandboxCause(loc)}
}

// sandboxCause is "" when Admiral cannot tell, so the page gives no advice that might be false.
func sandboxCause(loc where) string {
	if loc.sandboxArg {
		return ""
	}
	data, err := os.ReadFile(filepath.Join(loc.configDir, "settings.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return "policy"
	}
	var settings struct {
		Sandbox struct {
			Enabled bool `json:"enabled"`
		} `json:"sandbox"`
	}
	if err != nil || json.Unmarshal(skillindex.DropLeadingComments(data), &settings) != nil {
		return ""
	}
	if settings.Sandbox.Enabled {
		return "saved"
	}
	return "policy"
}
