package config

import (
	"fmt"
	"math"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/pathid"
)

// The default fleet colors, in order: designs/tokens.json fleet.sequence.
var palette = []struct{ color, ink string }{
	{"#3366E0", "#FFFFFF"}, // blue
	{"#F28C28", "#14304A"}, // orange
	{"#7A5AF0", "#FFFFFF"}, // violet
	{"#1F9E8C", "#FFFFFF"}, // teal
	{"#E2447A", "#FFFFFF"}, // rose
}

const (
	inkLight = "#FFFFFF"
	inkDark  = "#14304A"
)

// assignColors counts only fleets without a color. ColorIndex is the unwrapped
// counter for a derived color, the palette position for a stored one, nil for custom.
func assignColors(fleets []Fleet) {
	next := 0
	for i := range fleets {
		f := &fleets[i]
		if f.Color == "" {
			p := palette[next%len(palette)]
			next++
			f.Color, f.Ink = p.color, p.ink
			idx := next - 1
			f.ColorIndex = &idx
			continue
		}
		f.Ink = inkFor(f.Color)
		f.ColorIndex = paletteIndex(f.Color)
	}
}

func paletteIndex(color string) *int {
	for i, p := range palette {
		if strings.EqualFold(p.color, color) {
			return &i
		}
	}
	return nil
}

func inkFor(color string) string {
	for _, p := range palette {
		if strings.EqualFold(p.color, color) {
			return p.ink
		}
	}
	l := luminance(color)
	if contrast(l, luminance(inkLight)) >= contrast(l, luminance(inkDark)) {
		return inkLight
	}
	return inkDark
}

// luminance is WCAG relative luminance.
func luminance(hex string) float64 {
	v, _ := strconv.ParseUint(strings.TrimPrefix(hex, "#"), 16, 32)
	lin := func(c uint64) float64 {
		s := float64(c) / 255
		if s <= 0.03928 {
			return s / 12.92
		}
		return math.Pow((s+0.055)/1.055, 2.4)
	}
	return 0.2126*lin(v>>16&0xff) + 0.7152*lin(v>>8&0xff) + 0.0722*lin(v&0xff)
}

func contrast(a, b float64) float64 {
	if a < b {
		a, b = b, a
	}
	return (a + 0.05) / (b + 0.05)
}

func expandHome(p string) string {
	if p != "~" && !strings.HasPrefix(p, "~/") {
		return p
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return p
	}
	return filepath.Join(home, p[1:])
}

// expandEnvValue expands ~ in an env value; PATH is a list, so each entry.
func expandEnvValue(key, v string) string {
	if key != "PATH" {
		return expandHome(v)
	}
	parts := strings.Split(v, string(os.PathListSeparator))
	for i, p := range parts {
		parts[i] = expandHome(p)
	}
	return strings.Join(parts, string(os.PathListSeparator))
}

// findExecutable looks a bare name up on the fleet's PATH if it sets one, else on the base environment's.
func findExecutable(exe string, env map[string]string) (string, error) {
	own := func(name string) string {
		if v, ok := childenv.Get(env, name); ok {
			return v
		}
		v, _ := childenv.Lookup(childenv.Base(), name)
		return v
	}
	return lookHarness(runtime.GOOS, exe, own("PATH"), own("PATHEXT"), nil)
}

// resolveExecutable gives back exe as configured when nothing usable is found, so a later install is.
func resolveExecutable(exe string, env map[string]string) (string, bool) {
	p, err := findExecutable(exe, env)
	if err != nil {
		return exe, false
	}
	return p, true
}

var identityVars = map[string]struct{ env, dir string }{
	"claude":  {"CLAUDE_CONFIG_DIR", "~/.claude"},
	"codex":   {"CODEX_HOME", "~/.codex"},
	"copilot": {"COPILOT_HOME", "~/.copilot"},
}

// IdentityDir takes the harness's variable from env, else from what a child would
// start with, else the default; ~ expands from env's HOME when it has one.
func IdentityDir(harness string, env map[string]string) string {
	v := identityVars[harness]
	dir, ok := childenv.Get(env, v.env)
	if !ok || dir == "" {
		dir, _ = childenv.Lookup(childenv.Base(), v.env)
	}
	if dir == "" {
		dir = v.dir
	}
	return identityPath(dir, env)
}

// IdentityDirs are every folder a dock may run on: one naming no Claude folder gets the inherited one
// from a process that holds it and the plain default from one that doesn't.
func IdentityDirs(harness string, env map[string]string) []string {
	dirs := []string{IdentityDir(harness, env)}
	v := identityVars[harness]
	if own, _ := childenv.Get(env, v.env); harness == "claude" && own == "" {
		if def := identityPath(v.dir, env); def != dirs[0] {
			dirs = append(dirs, def)
		}
	}
	return dirs
}

func identityPath(dir string, env map[string]string) string {
	if h, _ := childenv.Get(env, "HOME"); h != "" && (dir == "~" || strings.HasPrefix(dir, "~/")) {
		// A fleet that sets HOME keeps its default directories there.
		return filepath.Clean(filepath.Join(h, dir[1:]))
	}
	return filepath.Clean(expandHome(dir))
}

// SameIdentityDir reports whether two identity directories are one folder; one that can't be resolved
// matches only its own spelling, so a broken link never claims every other fleet's folder.
func SameIdentityDir(a, b string) bool {
	if a == b {
		return true
	}
	same, err := pathid.Same(a, b)
	return err == nil && same
}

// markSharedIdentities only warns: the config loads anyway.
func markSharedIdentities(fleets []Fleet) {
	for i := range fleets {
		for j := range fleets {
			if i == j {
				continue
			}
			for a := range fleets[i].Harnesses {
				ha := &fleets[i].Harnesses[a]
				for _, hb := range fleets[j].Harnesses {
					if ha.Name != hb.Name {
						continue
					}
					if SameIdentityDir(IdentityDir(ha.Name, ha.Env), IdentityDir(hb.Name, hb.Env)) {
						ha.Warnings = append(ha.Warnings,
							fmt.Sprintf("Shares its configuration directory with fleet %s (%s)", fleets[j].Name, fleets[j].Key))
					}
				}
			}
		}
	}
}

// Resolve looks the harness's executable up again. Found is computed when the
// config loads, and the file can vanish after that.
func (h Harness) Resolve() (string, bool) {
	return resolveExecutable(h.Executable, h.Env)
}

// DefaultFleet is the fleet default_fleet names, else the first; fellBack says it was the else.
func (c *Config) DefaultFleet() (key string, fellBack bool) {
	if len(c.Fleets) == 0 {
		return "", true
	}
	if _, ok := c.Fleet(c.DefaultFleetKey); ok {
		return c.DefaultFleetKey, false
	}
	return c.Fleets[0].Key, true
}

func (c *Config) Fleet(key string) (Fleet, bool) {
	for _, f := range c.Fleets {
		if f.Key == key {
			return f, true
		}
	}
	return Fleet{}, false
}

func (f Fleet) Harness(name string) (Harness, bool) {
	for _, h := range f.Harnesses {
		if h.Name == name {
			return h, true
		}
	}
	return Harness{}, false
}

func IdentityVar(harness string) (variable, defaultDir string, ok bool) {
	v, ok := identityVars[harness]
	return v.env, v.dir, ok
}

func PaletteColor(n int) string { return palette[n%len(palette)].color }

// Harnesses is in dock order.
func Harnesses() []string { return append([]string(nil), dockOrder...) }
