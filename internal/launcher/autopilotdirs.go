package launcher

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
)

// ArgsContext is the machine and fleet a boat's --add-dir is checked against.
type ArgsContext struct {
	Home, AdmiralHome string
	// GOOS is the host whose paths a permission rule is read with; empty is this host.
	GOOS string
	// DockEnv is the boat's own dock env.
	DockEnv map[string]string
	// FleetDirs are other harnesses' config directories, from every fleet's docks.
	FleetDirs []string
	// OwnDirs are the boat's own harness's, from every fleet's docks.
	OwnDirs []string
}

var harnessDirs = map[string]struct{ env, dir string }{
	"claude":  {"CLAUDE_CONFIG_DIR", ".claude"},
	"codex":   {"CODEX_HOME", ".codex"},
	"copilot": {"COPILOT_HOME", ".copilot"},
}

// ArgsContextFor is the context of a boat of fleet's dock for harness on this machine; all is every fleet.
func ArgsContextFor(admiralHome string, all []config.Fleet, fleet config.Fleet, harness string) ArgsContext {
	ctx := ArgsContext{}
	// With no fleet list the other fleets' dirs are unknown, so no home: every --add-dir is refused.
	if len(all) > 0 {
		ctx.Home, _ = os.UserHomeDir()
	}
	if admiralHome != "" {
		ctx.AdmiralHome, _ = filepath.Abs(admiralHome)
	}
	for _, f := range all {
		for _, dock := range f.Harnesses {
			if _, known := harnessDirs[dock.Name]; !known {
				continue
			}
			if dir := config.IdentityDir(dock.Name, dock.Env); dock.Name == harness {
				ctx.OwnDirs = append(ctx.OwnDirs, dir)
			} else {
				ctx.FleetDirs = append(ctx.FleetDirs, dir)
			}
		}
	}
	if dock, ok := fleet.Harness(harness); ok {
		if v, known := harnessDirs[harness]; known {
			ctx.DockEnv = maps.Clone(dock.Env)
			if ctx.DockEnv == nil {
				ctx.DockEnv = map[string]string{}
			}
			childenv.Set(ctx.DockEnv, v.env, config.IdentityDir(harness, dock.Env))
		}
	}
	return ctx
}

// RoutineArgs vets a routine's extra args: the same allowlist as a crew boat's.
func RoutineArgs(admiralHome string, all []config.Fleet, fleet config.Fleet, dock config.Harness, args []string) error {
	return AutopilotArgs(ArgsContextFor(admiralHome, all, fleet, dock.Name), dock.Name, dock.Args, args)
}

// closedUnderHome hold keys, or what runs outside a harness's sandbox.
var closedUnderHome = []string{".ssh", "Library", ".config", ".local", "bin"}

// ownDir is the config directory the boat's harness runs with.
func (c ArgsContext) ownDir(harness string) string {
	v := harnessDirs[harness]
	if dir := c.expand(c.DockEnv[v.env]); dir != "" {
		return dir
	}
	return filepath.Join(c.Home, v.dir)
}

// mayAdd says whether a boat of harness may be given dir to write. Anything it can't tell is a no.
func (c ArgsContext) mayAdd(harness, dir string) bool {
	if !plainPath(dir) || !rooted(c.Home) || !rooted(c.AdmiralHome) {
		return false
	}
	others := slices.Clone(c.FleetDirs)
	for _, h := range harnessDirs {
		others = append(others, filepath.Join(c.Home, h.dir))
	}
	// Each path is checked as written and as its symlinks resolve.
	ok := true
	both := func(paths ...string) (out [][]string) {
		for _, p := range paths {
			resolved, err := resolveExisting(p)
			if !rooted(p) || err != nil {
				ok = false
				return nil
			}
			out = append(out, segments(p), segments(resolved))
		}
		return out
	}
	args, homes := both(dir), both(c.Home)
	// Nothing in, at or above these.
	shut := append([]string{c.AdmiralHome, c.ownDir(harness)}, c.OwnDirs...)
	for _, name := range closedUnderHome {
		shut = append(shut, filepath.Join(c.Home, name))
	}
	closed := both(shut...)
	// Not these or above them: the teammate driver's run directory is inside one.
	kept := both(others...)
	if !ok {
		return false
	}
	for _, a := range args {
		if !slices.ContainsFunc(homes, func(h []string) bool { return len(a) > len(h) && within(a, h) }) ||
			slices.ContainsFunc(closed, func(r []string) bool { a, r := anyDrive(a, r); return within(a, r) || within(r, a) }) ||
			slices.ContainsFunc(kept, func(r []string) bool { a, r := anyDrive(a, r); return within(r, a) }) {
			return false
		}
	}
	return true
}

func (c ArgsContext) expand(dir string) string {
	if dir == "~" || strings.HasPrefix(dir, "~/") {
		return filepath.Join(c.Home, dir[1:])
	}
	return dir
}

func rooted(p string) bool { return filepath.IsAbs(p) || strings.HasPrefix(filepath.ToSlash(p), "/") }

// plainPath refuses what another spelling could reach: relative, uncleaned, UNC and device paths,
// and the names Windows rewrites (a trailing dot or space, a stream suffix).
func plainPath(p string) bool {
	s := filepath.ToSlash(p)
	if !rooted(p) || strings.HasPrefix(s, "//") || path.Clean(s) != s {
		return false
	}
	return !slices.ContainsFunc(strings.Split(s, "/")[1:], func(name string) bool {
		return strings.HasSuffix(name, ".") || strings.HasSuffix(name, " ") || strings.Contains(name, ":")
	})
}

// resolveExisting resolves the symlinks of p's longest existing prefix.
func resolveExisting(p string) (string, error) {
	var rest []string
	for cur := filepath.Clean(p); ; {
		resolved, err := filepath.EvalSymlinks(cur)
		if err == nil {
			return filepath.Join(append([]string{resolved}, rest...)...), nil
		}
		// A dangling link is there but resolves nowhere.
		if _, lerr := os.Lstat(cur); !errors.Is(lerr, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(cur)
		if parent == cur {
			return filepath.Clean(p), nil
		}
		rest = append([]string{filepath.Base(cur)}, rest...)
		cur = parent
	}
}

func segments(p string) []string {
	return strings.Split(strings.TrimSuffix(filepath.ToSlash(filepath.Clean(p)), "/"), "/")
}

// anyDrive drops both drives when one path has none: Windows takes such a path on any drive.
func anyDrive(a, b []string) ([]string, []string) {
	if a[0] == "" || b[0] == "" {
		return a[1:], b[1:]
	}
	return a, b
}

// within says whether p is dir or inside it, ignoring case where the filesystem does by default.
func within(p, dir []string) bool {
	if len(p) < len(dir) {
		return false
	}
	folds := runtime.GOOS == "darwin" || runtime.GOOS == "windows"
	return slices.EqualFunc(p[:len(dir)], dir, func(a, b string) bool { return a == b || folds && strings.EqualFold(a, b) })
}
