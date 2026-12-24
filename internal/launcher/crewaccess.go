package launcher

import (
	"cmp"
	"path"
	"runtime"
	"slices"
	"strings"
	"unicode"

	"github.com/jbuffin/admiral/internal/sessionhost"
)

// boatFlags is the dock's args then the caller's, up to a bare "--".
func boatFlags(dock, args []string) []string {
	all := slices.Concat(dock, args)
	if i := slices.Index(all, "--"); i >= 0 {
		all = all[:i]
	}
	return all
}

// admiralFlags stands where Admiral's own flags go on the command line, which ends the dock's last list of values.
const admiralFlags = "--admiral-flags"

// CrewAccess is what a boat working in dir, launched with dock's args and then args, may write.
func CrewAccess(ctx ArgsContext, harness, dir string, dock, args []string) string {
	flags := boatFlags(append(slices.Clip(dock), admiralFlags), args)
	switch harness {
	case "claude":
		return claudeAccess(flags, ctx.claudePath(dir), ctx.claudePath(ctx.claudeHome()))
	case "codex":
		// An unreadable config.toml comes back as a profile.
		file, _ := ctx.codexFileArgs()
		return codexAccess(append(file, flags...))
	case "copilot":
		return copilotAccess(flags)
	}
	return sessionhost.AccessUnknown
}

// claudeHome is the directory Claude Code reads "~" as, in a boat of c.
func (c ArgsContext) claudeHome() string {
	name := "HOME"
	if c.windows() {
		name = "USERPROFILE"
	}
	for k, v := range c.DockEnv {
		if k == name || c.windows() && strings.EqualFold(k, name) {
			return v
		}
	}
	return c.Home
}

func (c ArgsContext) windows() bool { return cmp.Or(c.GOOS, runtime.GOOS) == "windows" }

// claudePath is p as a permission rule spells it, "" when that is unsure: Claude Code reads C:\x as /c/x.
func (c ArgsContext) claudePath(p string) string {
	if !c.windows() {
		return p
	}
	if len(p) < 3 || p[1] != ':' || p[2] != '\\' && p[2] != '/' {
		return ""
	}
	return path.Clean("/" + strings.ToLower(p[:1]) + strings.ReplaceAll(p[2:], `\`, "/"))
}

func codexAccess(flags []string) string {
	d := readCodexDock(flags)
	mode := d.sandbox
	if mode == "" {
		mode = d.config["sandbox_mode"]
	}
	switch {
	case d.writes:
		return sessionhost.AccessWriter
	case d.profile:
		return sessionhost.AccessUnknown
	case mode == "read-only":
		return sessionhost.AccessReadonlySandbox
	}
	return sessionhost.AccessWriter
}

var copilotWriteTools = []string{"write", "edit", "create"}

func copilotAccess(flags []string) string {
	tools, listed := dockTools(flags)
	writes := slices.ContainsFunc(tools, func(v string) bool {
		names := strings.FieldsFunc(v, func(r rune) bool { return r == ',' || unicode.IsSpace(r) })
		return slices.ContainsFunc(names, func(n string) bool { return slices.Contains(copilotWriteTools, n) })
	})
	denied := slices.ContainsFunc(valuesOf(flags, "--deny-tool"), func(v string) bool {
		return slices.Contains(strings.Split(v, ","), "write")
	})
	if listed && !writes && denied {
		return sessionhost.AccessReadonlyTools
	}
	return sessionhost.AccessWriter
}

func claudeAccess(flags []string, dir, home string) string {
	// A settings file can grant or deny anything.
	if slices.ContainsFunc(flags, func(a string) bool { return a == "--settings" || strings.HasPrefix(a, "--settings=") }) {
		return sessionhost.AccessUnknown
	}
	names := []string{"--disallowedTools", "--disallowed-tools"}
	// Whether a repeat adds to the list or replaces it is unverified, so only the last can call a boat read-only.
	last := -1
	for i, a := range flags {
		if name, _, _ := strings.Cut(a, "="); slices.Contains(names, name) {
			last = i
		}
	}
	if last < 0 {
		return sessionhost.AccessWriter
	}
	var rules []string
	for _, v := range valuesOf(flags[last:], names...) {
		rules = append(rules, permissionRules(v)...)
	}
	// A "!" rule carves paths back out of the relative rules before it.
	carved := slices.ContainsFunc(rules, func(r string) bool { return strings.HasPrefix(r, "Edit(!") })
	// An Edit rule covers every built-in tool that edits files.
	if slices.ContainsFunc(rules, func(r string) bool {
		if r == "Edit" {
			return true
		}
		pattern, open := strings.CutPrefix(r, "Edit(")
		pattern, closed := strings.CutSuffix(pattern, ")")
		return open && closed && !carved && patternCovers(pattern, dir, home)
	}) {
		return sessionhost.AccessReadonlyTools
	}
	return sessionhost.AccessWriter
}

// patternCovers is whether a Claude path pattern takes in all of dir. Any form it cannot settle does not.
func patternCovers(pattern, dir, home string) bool {
	root, rest := dir, pattern
	if after, ok := strings.CutPrefix(pattern, "//"); ok {
		root, rest = "/", after
	} else if after, ok := strings.CutPrefix(pattern, "~/"); ok {
		if !path.IsAbs(home) {
			return false
		}
		root, rest = home, after
	} else if after, ok := strings.CutPrefix(pattern, "/"); ok {
		rest = after
	} else if after, ok := strings.CutPrefix(pattern, "./"); ok {
		rest = after
	}
	if rest != "**" {
		var ok bool
		if rest, ok = strings.CutSuffix(rest, "/**"); !ok {
			return false
		}
		for _, s := range strings.Split(rest, "/") {
			if s == "" || s == "." || s == ".." || strings.ContainsAny(s, `*?[\`) {
				return false
			}
		}
		root = path.Join(root, rest)
	}
	if !path.IsAbs(root) || !path.IsAbs(dir) {
		return false
	}
	root, dir = path.Clean(root), path.Clean(dir)
	return root == "/" || dir == root || strings.HasPrefix(dir, root+"/")
}

// valuesOf is every value the flag takes: after "=", or the args up to the next that starts with "-".
func valuesOf(flags []string, names ...string) []string {
	var out []string
	for i := 0; i < len(flags); i++ {
		name, value, joined := strings.Cut(flags[i], "=")
		switch {
		case !slices.Contains(names, name):
		case joined:
			out = append(out, value)
		default:
			for i+1 < len(flags) && !strings.HasPrefix(flags[i+1], "-") {
				i++
				out = append(out, flags[i])
			}
		}
	}
	return out
}

// permissionRules splits one value at the commas and spaces outside a rule's parentheses.
func permissionRules(value string) []string {
	depth := 0
	return strings.FieldsFunc(value, func(r rune) bool {
		switch r {
		case '(':
			depth++
		case ')':
			depth--
		}
		return depth <= 0 && (r == ',' || unicode.IsSpace(r))
	})
}
