package launcher

import (
	"fmt"
	"slices"
	"strings"
)

type arity int

const (
	arityOne  arity = iota // exactly one, even if it starts with "-" (the harness does the same)
	arityMany              // one or more: the following args up to the next that starts with "-"
	arityNone              // a switch
)

// A single-dash name also takes its value joined (-cKEY=V, -c=KEY=V), a double-dash one after
// "=". dockUnset is for a flag whose repeat may replace the dock's value.
type flagRule struct {
	names     []string
	arity     arity
	valueFits func(value string, dock []string) bool
	dockUnset bool
	// A directory the harness may then write, held to ArgsContext.mayAdd.
	addsDir bool
}

var autopilotRules = map[string][]flagRule{
	"claude": {
		{names: []string{"--model"}, arity: arityOne, valueFits: notDashLed},
		{names: []string{"--advisor"}, arity: arityOne, valueFits: notDashLed},
		{names: []string{"--effort"}, arity: arityOne, valueFits: notDashLed},
		// Whether a repeat adds to the dock's list or replaces it is unverified.
		{names: []string{"--disallowedTools", "--disallowed-tools"}, arity: arityMany, dockUnset: true},
		{names: []string{"--permission-mode"}, arity: arityOne, valueFits: noLooserMode},
	},
	// Codex refuses a repeated -m, -s or -a.
	"codex": {
		{names: []string{"-m", "--model"}, arity: arityOne, valueFits: notDashLed, dockUnset: true},
		{names: []string{"-s", "--sandbox"}, arity: arityOne, valueFits: codexSandbox, dockUnset: true},
		{names: []string{"-a", "--ask-for-approval"}, arity: arityOne, valueFits: codexApproval, dockUnset: true},
		{names: []string{"-c", "--config"}, arity: arityOne, valueFits: codexSetting},
		{names: []string{"--add-dir"}, arity: arityOne, valueFits: notDashLed, addsDir: true},
	},
	"copilot": {
		{names: []string{"--model"}, arity: arityOne, valueFits: notDashLed},
		{names: []string{"--reasoning-effort"}, arity: arityOne, valueFits: notDashLed},
		{names: []string{"--no-ask-user"}, arity: arityNone},
		{names: []string{"--allow-all-tools"}, arity: arityNone},
		{names: []string{"--add-dir"}, arity: arityOne, valueFits: notDashLed, addsDir: true},
		{names: []string{"--available-tools"}, arity: arityMany, valueFits: copilotTool},
		{names: []string{"--deny-tool"}, arity: arityMany, valueFits: notDashLed},
	},
}

// codexDock is what codex args say about what they loosen.
type codexDock struct {
	// A profile layers a config file this can't read.
	profile bool
	config  map[string]string
	// sandbox is the last -s, which codex puts above sandbox_mode.
	sandbox string
	// writes is a flag that lifts the sandbox whatever else is set.
	writes bool
}

func readCodexDock(args []string) codexDock {
	d := codexDock{config: map[string]string{}}
	for i := 0; i < len(args); i++ {
		a := args[i]
		var kv string
		switch {
		case a == "--":
			return d
		case a == "--dangerously-bypass-approvals-and-sandbox", a == "--yolo", a == "--approve-for-me":
			d.writes = true
			continue
		case (a == "-s" || a == "--sandbox") && i+1 < len(args):
			i++
			d.sandbox = args[i]
			continue
		case strings.HasPrefix(a, "--sandbox="):
			d.sandbox = strings.TrimPrefix(a, "--sandbox=")
			continue
		case strings.HasPrefix(a, "-s"):
			d.sandbox = strings.TrimPrefix(strings.TrimPrefix(a, "-s"), "=")
			continue
		case strings.HasPrefix(a, "-p"), a == "--profile", strings.HasPrefix(a, "--profile="):
			d.profile = true
			continue
		case (a == "-c" || a == "--config") && i+1 < len(args):
			i++
			kv = args[i]
		case strings.HasPrefix(a, "--config="):
			kv = strings.TrimPrefix(a, "--config=")
		case strings.HasPrefix(a, "-c"):
			kv = strings.TrimPrefix(strings.TrimPrefix(a, "-c"), "=")
		default:
			continue
		}
		key, value, _ := strings.Cut(kv, "=")
		key = configKey(key)
		if key == "profile" {
			d.profile = true
		}
		d.config[key] = strings.Trim(strings.TrimSpace(value), `"'`)
		if key == "sandbox_workspace_write" {
			if v, set := inlineNetwork(value); set {
				d.config[codexNetworkKey] = v
			}
		}
	}
	return d
}

// allows says whether the dock leaves key unset or sets it to one of values.
func (d codexDock) allows(key string, values ...string) bool {
	v, set := d.config[key]
	return !set || slices.Contains(values, v)
}

func codexSandbox(v string, dock []string) bool {
	d := readCodexDock(dock)
	return v == "read-only" || v == "workspace-write" && !d.profile && d.allows("sandbox_mode", "workspace-write", "danger-full-access")
}

func codexApproval(v string, dock []string) bool {
	d := readCodexDock(dock)
	switch v {
	case "never":
		return !d.profile && d.allows("approval_policy")
	case "on-request":
		return !d.profile && d.allows("approval_policy", "on-request", "never")
	}
	return false
}

const codexNetworkKey = "sandbox_workspace_write.network_access"

func codexSetting(kv string, dock []string) bool {
	key, value, _ := strings.Cut(kv, "=")
	switch configKey(key) {
	case "model_reasoning_effort", "shell_environment_policy.set.AGENT_TEAM_SECRET_BACKEND":
		return true
	case codexNetworkKey:
		d := readCodexDock(dock)
		value = strings.TrimSpace(value)
		return value == "false" || value == "true" && !d.profile && d.allows(codexNetworkKey, "true")
	}
	return false
}

var copilotTools = []string{"bash", "view", "edit", "create", "glob", "grep"}

func copilotTool(v string, dock []string) bool {
	listed, set := dockTools(dock)
	return slices.Contains(copilotTools, v) && (!set || slices.Contains(listed, v))
}

// dockTools is the dock's own --available-tools, spaced or joined with commas.
func dockTools(dock []string) (tools []string, set bool) {
	for i := 0; i < len(dock); i++ {
		if v, ok := strings.CutPrefix(dock[i], "--available-tools="); ok {
			tools, set = append(tools, strings.Split(v, ",")...), true
		} else if dock[i] == "--available-tools" {
			set = true
			for i+1 < len(dock) && !strings.HasPrefix(dock[i+1], "-") {
				i++
				tools = append(tools, dock[i])
			}
		}
	}
	return tools, set
}

// A value that starts with "-" would read as a flag if claude's parsing ever changed.
func notDashLed(value string, _ []string) bool {
	return !strings.HasPrefix(value, "-")
}

// manual is default's current spelling.
var modeRank = map[string]int{"plan": 0, "dontAsk": 1, "default": 2, "manual": 2, "acceptEdits": 3, "auto": 4, "bypassPermissions": 5}

// strictestRank is plan's: what a dock with a mode this table doesn't know allows.
const strictestRank = 0

// A dock with no mode runs as default. Claude 2.1.310 doesn't take default as a value, so a
// crew boat can't say it; it is only the baseline.
func noLooserMode(mode string, dock []string) bool {
	rank, known := modeRank[mode]
	if !known || mode == "default" {
		return false
	}
	base := modeRank["default"]
	if m := dockMode(dock); m != "" {
		var known bool
		if base, known = modeRank[m]; !known {
			base = strictestRank
		}
	}
	return rank <= base
}

func dockMode(dock []string) string {
	mode := ""
	for i, a := range dock {
		switch {
		case a == "--permission-mode" && i+1 < len(dock):
			mode = dock[i+1]
		case strings.HasPrefix(a, "--permission-mode="):
			mode = strings.TrimPrefix(a, "--permission-mode=")
		}
	}
	return mode
}

// AutopilotArgs vets `admiral crew launch --arg` for a caller with ADMIRAL_AUTOPILOT=1.
func AutopilotArgs(ctx ArgsContext, harness string, dockArgs, args []string) error {
	rules, ok := autopilotRules[harness]
	if !ok {
		return fmt.Errorf("--arg is refused: there is no autopilot args allowlist for %s", harness)
	}
	// The boat's flags override codex's config.toml, so its settings count as the dock's.
	unread := ""
	if harness == "codex" {
		var fileArgs []string
		fileArgs, unread = ctx.codexFileArgs()
		dockArgs = append(fileArgs, dockArgs...)
	}
	for i := 0; i < len(args); {
		a := args[i]
		if err := refuseSandbox(harness, a); err != nil {
			return err
		}
		rule, value, joined := matchRule(rules, a)
		if rule == nil {
			return refuseArg(a, "it is not on the autopilot args allowlist")
		}
		i++
		var values []string
		if joined {
			if rule.arity == arityNone {
				return refuseArg(a, "it takes no value")
			}
			values = []string{value}
		} else {
			switch rule.arity {
			case arityNone:
			case arityOne:
				if i == len(args) {
					return refuseArg(a, "it has no value")
				}
				values, i = args[i:i+1], i+1
			default:
				start := i
				for i < len(args) && !strings.HasPrefix(args[i], "-") {
					i++
				}
				values = args[start:i]
				if len(values) == 0 {
					return refuseArg(a, "it has no value")
				}
			}
		}
		for _, v := range values {
			named := a + " " + v
			if joined {
				named = a
			}
			if rule.dockUnset && dockSets(dockArgs, rule.names) {
				return refuseArg(named, "the dock already sets it")
			}
			if rule.valueFits != nil && !rule.valueFits(v, dockArgs) {
				why := "that value is not allowed"
				if unread != "" {
					why += " while " + unread + " can't be read"
				}
				return refuseArg(named, why)
			}
			if rule.addsDir && !ctx.mayAdd(harness, v) {
				return refuseArg(named, "a teammate can't be given that directory")
			}
		}
	}
	return nil
}

func matchRule(rules []flagRule, arg string) (r *flagRule, value string, joined bool) {
	for i := range rules {
		for _, n := range rules[i].names {
			switch {
			case arg == n:
				return &rules[i], "", false
			case strings.HasPrefix(n, "--") && strings.HasPrefix(arg, n+"="):
				return &rules[i], strings.TrimPrefix(arg, n+"="), true
			case !strings.HasPrefix(n, "--") && strings.HasPrefix(arg, n):
				return &rules[i], strings.TrimPrefix(strings.TrimPrefix(arg, n), "="), true
			}
		}
	}
	return nil, "", false
}

func refuseArg(arg, why string) error {
	return fmt.Errorf("--arg %s is refused: %s", arg, why)
}

func dockSets(dock, names []string) bool {
	for _, a := range dock {
		for _, n := range names {
			if a == n || strings.HasPrefix(a, n+"=") || !strings.HasPrefix(n, "--") && strings.HasPrefix(a, n) {
				return true
			}
		}
	}
	return false
}
