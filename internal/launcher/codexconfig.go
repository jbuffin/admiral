package launcher

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"

	"github.com/pelletier/go-toml/v2"
)

// codexFileArgs says the boat's config.toml as the dock args that would set the same, to go before the dock's
// own. A file that can't be read counts as a profile, and is returned by name.
func (c ArgsContext) codexFileArgs() (args []string, unread string) {
	path := filepath.Join(c.ownDir("codex"), "config.toml")
	hidden := []string{"--profile=unread"}
	// Never a config.toml relative to whatever directory this process is in.
	if !rooted(path) {
		return hidden, path
	}
	b, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, ""
	}
	var file struct {
		Profile        *string `toml:"profile"`
		SandboxMode    *string `toml:"sandbox_mode"`
		ApprovalPolicy *string `toml:"approval_policy"`
		WorkspaceWrite struct {
			NetworkAccess *bool `toml:"network_access"`
		} `toml:"sandbox_workspace_write"`
	}
	if err != nil || toml.Unmarshal(b, &file) != nil {
		return hidden, path
	}
	set := func(key string, v *string) {
		if v != nil {
			args = append(args, "-c", key+"="+*v)
		}
	}
	set("profile", file.Profile)
	set("sandbox_mode", file.SandboxMode)
	set("approval_policy", file.ApprovalPolicy)
	if n := file.WorkspaceWrite.NetworkAccess; n != nil {
		v := strconv.FormatBool(*n)
		set(codexNetworkKey, &v)
	}
	return args, ""
}

// inlineNetwork is the network_access of a whole sandbox_workspace_write table given as one value.
func inlineNetwork(table string) (value string, set bool) {
	var parsed struct {
		V struct {
			NetworkAccess *bool `toml:"network_access"`
		} `toml:"v"`
	}
	if toml.Unmarshal([]byte("v="+table), &parsed) != nil {
		return "unparsed", true
	}
	if n := parsed.V.NetworkAccess; n != nil {
		return strconv.FormatBool(*n), true
	}
	return "", false
}
