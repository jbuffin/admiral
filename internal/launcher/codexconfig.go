package launcher

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/pelletier/go-toml/v2"

	"github.com/jbuffin/admiral/internal/config"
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

// codexMayTrust says whether a ship may be told to trust its worktree wt: never over an entry of the
// engineer's, nor, in a kept worktree, over .codex/ files its base does not have. What it can't tell is a no.
func codexMayTrust(env map[string]string, argv []string, checkout, wt string, kept bool) bool {
	return !codexDistrusts(env, argv, checkout, wt) && (!kept || codexDirUnchanged(wt))
}

// codexDistrusts reads, and never writes, the Codex config the ship will run with.
func codexDistrusts(env map[string]string, argv []string, checkout, wt string) bool {
	home := config.IdentityDir("codex", env)
	if !filepath.IsAbs(home) {
		return true
	}
	var folders []string
	for _, name := range append([]string{""}, codexProfiles(argv)...) {
		file := "config.toml"
		if name != "" {
			file = name + ".config.toml"
		}
		b, err := os.ReadFile(filepath.Join(home, file))
		if errors.Is(err, fs.ErrNotExist) {
			continue
		}
		var parsed struct {
			Projects map[string]struct {
				Level string `toml:"trust_level"`
			} `toml:"projects"`
		}
		if err != nil || toml.Unmarshal(b, &parsed) != nil {
			return true
		}
		for path, entry := range parsed.Projects {
			if entry.Level == "trusted" {
				continue
			}
			if folders == nil {
				// Codex also looks trust up at the main repository root, the parent of the common git dir.
				common, err := BoundedGit(checkout, "rev-parse", "--path-format=absolute", "--git-common-dir")
				if err != nil {
					return true
				}
				folders = []string{wt, filepath.Dir(common)}
			}
			if slices.ContainsFunc(folders, func(f string) bool { return sameFolder(path, f) }) {
				return true
			}
		}
	}
	return false
}

func sameFolder(a, b string) bool {
	if !filepath.IsAbs(a) {
		return false
	}
	ai, aerr := os.Stat(a)
	bi, berr := os.Stat(b)
	if aerr == nil && berr == nil {
		return os.SameFile(ai, bi)
	}
	a, b = filepath.Clean(a), filepath.Clean(b)
	return a == b || runtime.GOOS == "windows" && strings.EqualFold(a, b)
}

// codexProfiles is every profile the args select.
func codexProfiles(argv []string) []string {
	var names []string
	for i, a := range argv {
		switch {
		case (a == "-p" || a == "--profile") && i+1 < len(argv):
			names = append(names, argv[i+1])
		case strings.HasPrefix(a, "--profile="):
			names = append(names, strings.TrimPrefix(a, "--profile="))
		case strings.HasPrefix(a, "-p") && len(a) > 2:
			names = append(names, strings.TrimPrefix(a[2:], "="))
		}
	}
	return names
}

// codexDirUnchanged says whether the worktree's .codex/ holds just what its base does.
func codexDirUnchanged(wt string) bool {
	// A branch's .Codex/ opens as .codex/ where the filesystem ignores case.
	const spec = ":(icase).codex"
	if _, err := BoundedGit(wt, "diff", "--quiet", "--no-ext-diff", "--no-textconv", worktreeBaseRef, "--", spec); err != nil {
		return false
	}
	// No --exclude-standard: an ignored file loads too.
	if others, err := BoundedGit(wt, "ls-files", "--others", "--", spec); err != nil || others != "" {
		return false
	}
	// Git compares a symlink, not what it points at.
	err := filepath.WalkDir(filepath.Join(wt, ".codex"), func(_ string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			err = errors.New("symlink")
		}
		return err
	})
	return err == nil || errors.Is(err, fs.ErrNotExist)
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
