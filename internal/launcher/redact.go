package launcher

import (
	"regexp"
	"strings"
)

// shownValues are the flags whose values decide access or the model; true takes several.
var shownValues = map[string]map[string]bool{
	"claude": {
		"--model": false, "--permission-mode": false, "--tools": true,
		"--disallowedTools": true, "--disallowed-tools": true, "--allowedTools": true, "--allowed-tools": true,
	},
	"codex": {
		"-m": false, "--model": false, "-s": false, "--sandbox": false,
		"-a": false, "--ask-for-approval": false, "-p": false, "--profile": false,
	},
	"copilot": {"--model": false, "--available-tools": true, "--deny-tool": true, "--allow-tool": true},
}

var flagName = regexp.MustCompile(`^--?[A-Za-z0-9][A-Za-z0-9_-]*$`)

const masked = "\u2026"

// RedactLaunchArgs keeps every flag name and masks each value shownValues doesn't list, since args may hold secrets.
// It never returns nil.
func RedactLaunchArgs(harness string, args []string) []string {
	out := make([]string, 0, len(args))
	for i := 0; i < len(args); i++ {
		a := args[i]
		if a == "--" {
			out = append(out, a)
			for range args[i+1:] {
				out = append(out, masked)
			}
			break
		}
		// A single-dash flag may hold its value joined, as -cKEY=V.
		short := len(a) > 2 && a[0] == '-' && a[1] != '-'
		name, value, joined := strings.Cut(a, "=")
		if short {
			name, value, joined = a[:2], a[2:], true
		}
		if !flagName.MatchString(name) {
			out = append(out, masked)
			continue
		}
		many, shown := shownValues[harness][name]
		setting := harness == "codex" && (name == "-c" || name == "--config")
		switch {
		case joined && shown:
			out = append(out, a)
		case joined:
			// What stands between the name and the value: "=", or nothing after a short name.
			head := a[:len(a)-len(value)]
			if short && strings.HasPrefix(value, "=") {
				head, value = head+"=", value[1:]
			}
			if setting {
				out = append(out, head+redactSetting(value))
			} else {
				out = append(out, head+masked)
			}
		case setting && i+1 < len(args):
			i++
			out = append(out, a, redactSetting(args[i]))
		default:
			out = append(out, a)
			for shown && i+1 < len(args) && !strings.HasPrefix(args[i+1], "-") {
				i++
				out = append(out, args[i])
				shown = many
			}
		}
	}
	return out
}

// redactSetting keeps a codex setting's key, and its value only where that decides access.
func redactSetting(kv string) string {
	key, _, ok := strings.Cut(kv, "=")
	if !ok {
		return masked
	}
	if k := configKey(key); k == "sandbox_mode" || k == "profile" {
		return kv
	}
	return key + "=" + masked
}
