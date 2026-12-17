package launcher

import (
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

// CrewAccess is what a boat launched with dock's args and then args may write.
func CrewAccess(ctx ArgsContext, harness string, dock, args []string) string {
	flags := boatFlags(append(slices.Clip(dock), admiralFlags), args)
	switch harness {
	case "claude":
		return claudeAccess(flags)
	case "codex":
		// An unreadable config.toml comes back as a profile.
		file, _ := ctx.codexFileArgs()
		return codexAccess(append(file, flags...))
	case "copilot":
		return copilotAccess(flags)
	}
	return sessionhost.AccessUnknown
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

func claudeAccess(flags []string) string {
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
	for _, v := range valuesOf(flags[last:], names...) {
		// An Edit rule covers every built-in tool that edits files.
		if slices.ContainsFunc(permissionRules(v), func(r string) bool { return r == "Edit" || strings.HasPrefix(r, "Edit(") }) {
			return sessionhost.AccessReadonlyTools
		}
	}
	return sessionhost.AccessWriter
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
