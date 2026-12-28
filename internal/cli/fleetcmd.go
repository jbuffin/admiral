package cli

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"
	"text/tabwriter"

	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/pathid"
)

func Fleet(args []string, std IO) error {
	if len(args) == 0 {
		return usagef("usage: admiral fleet list | add <key> | edit <key> | check [<key>] | default [<key>]")
	}
	switch args[0] {
	case "list":
		return fleetList(std)
	case "add":
		return fleetChange(args[1:], std, true)
	case "edit":
		return fleetChange(args[1:], std, false)
	case "check":
		return fleetCheck(args[1:], std)
	case "default":
		return fleetDefault(args[1:], std)
	}
	return usagef("unknown command %q: want list, add, edit, check or default", "fleet "+args[0])
}

func loadConfig() (*config.Config, error) {
	dir, err := admiralHome()
	if err != nil {
		return nil, err
	}
	data, err := config.ReadConfig(dir)
	if err != nil {
		return nil, err
	}
	return config.Parse(data)
}

func fleetList(std IO) error {
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	def, _ := cfg.DefaultFleet()
	tw := tabwriter.NewWriter(std.Out, 0, 4, 2, ' ', 0)
	for _, f := range cfg.Fleets {
		var hs []string
		for _, h := range f.Harnesses {
			hs = append(hs, h.Name)
		}
		row := fmt.Sprintf("%s\t%s\t%s", f.Key, f.Name, strings.Join(hs, ","))
		if f.Key == def {
			row += "\tdefault"
		}
		fmt.Fprintln(tw, row)
	}
	return tw.Flush()
}

func fleetDefault(args []string, std IO) error {
	if len(args) > 1 {
		return usagef("usage: admiral fleet default [<key>]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	if len(args) == 0 {
		key, fellBack := cfg.DefaultFleet()
		if key == "" {
			return errors.New("no fleets: add one with admiral fleet add or admiral setup")
		}
		fmt.Fprintln(std.Out, key)
		if fellBack {
			why := "no default_fleet is set"
			if cfg.DefaultFleetKey != "" {
				why = fmt.Sprintf("default_fleet names %q, which is not a fleet", cfg.DefaultFleetKey)
			}
			fmt.Fprintf(std.Err, "%s, so the first fleet is used\n", why)
		}
		return nil
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	if err := config.SetDefaultFleet(dir, args[0]); err != nil {
		if errors.Is(err, config.ErrNoFleet) {
			return fmt.Errorf("no fleet %q", args[0])
		}
		return err
	}
	fmt.Fprintf(std.Out, "Default fleet is %s\n", args[0])
	return nil
}

// fleetCheck never runs an executable, only resolves it.
func fleetCheck(args []string, std IO) error {
	fs := newFlags("fleet check")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 1 {
		return usagef("usage: admiral fleet check [<key>]")
	}
	cfg, err := loadConfig()
	if err != nil {
		return err
	}
	fleets := cfg.Fleets
	if fs.NArg() == 1 {
		f, ok := cfg.Fleet(fs.Arg(0))
		if !ok {
			return fmt.Errorf("no fleet %q", fs.Arg(0))
		}
		fleets = []config.Fleet{f}
	}
	missing, unusable := 0, 0
	for _, f := range fleets {
		for _, h := range f.Harnesses {
			if p, ok := h.Resolve(); ok {
				fmt.Fprintf(std.Out, "%s %s ok %s\n", f.Key, h.Name, p)
			} else if why := config.Refused(runtime.GOOS, h.Name, h.ResolveError()); why != "" {
				unusable++
				fmt.Fprintf(std.Out, "%s %s unusable %s: %s\n", f.Key, h.Name, h.Executable, why)
			} else {
				missing++
				fmt.Fprintf(std.Out, "%s %s missing %s\n", f.Key, h.Name, h.Executable)
			}
		}
	}
	var failed []string
	if missing > 0 {
		failed = append(failed, fmt.Sprintf("%d executable(s) not found", missing))
	}
	if unusable > 0 {
		failed = append(failed, fmt.Sprintf("%d executable(s) unusable", unusable))
	}
	if len(failed) > 0 {
		return errors.New(strings.Join(failed, ", "))
	}
	return nil
}

// fleetChange: on edit, the --arg values given for a harness replace all its
// arguments, while --env and --unset-env touch one variable each.
func fleetChange(args []string, std IO, create bool) error {
	verb := "edit"
	if create {
		verb = "add"
	}
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return usagef("usage: admiral fleet %s <key> [flags]", verb)
	}
	key := args[0]
	fs := newFlags("fleet " + verb)
	name := fs.String("name", "", "the fleet's name")
	color := fs.String("color", "", "#RRGGBB")
	var roots, rmRoots, harness, exe, arg, env, unset list
	fs.Var(&roots, "search-root", "add a search root")
	fs.Var(&rmRoots, "remove-search-root", "remove a search root")
	fs.Var(&harness, "harness", "give the fleet a dock for claude, codex or copilot")
	fs.Var(&exe, "executable", "<harness>=<path>")
	fs.Var(&arg, "arg", "<harness>=<argument>")
	fs.Var(&env, "env", "<harness>=<NAME>=<value>")
	fs.Var(&unset, "unset-env", "<harness>=<NAME>")
	if err := parseFlags(fs, args[1:]); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("unexpected %q: the key comes first, then flags", fs.Arg(0))
	}
	if create && *name == "" {
		return usagef("fleet add needs --name")
	}

	dir, err := admiralHome()
	if err != nil {
		return err
	}
	fleets, err := config.Fleets(dir)
	if err != nil {
		return err
	}
	raw, exists := fleets.Get(key)
	switch {
	case create && exists:
		return fmt.Errorf("fleet %s already exists; use fleet edit", key)
	case !create && !exists:
		return fmt.Errorf("no fleet %q", key)
	}
	fleet := config.NewObject()
	if exists {
		if fleet, err = config.ParseObject(raw); err != nil {
			return err
		}
	}
	if *name != "" {
		fleet.SetValue("name", *name)
	}
	if *color != "" {
		fleet.SetValue("color", *color)
	}
	if len(roots) > 0 || len(rmRoots) > 0 || create {
		cur, has := fleet.Get("search_roots")
		kept := stringsOf(cur, has)
		home, _ := os.UserHomeDir()
		kept = slices.DeleteFunc(kept, func(r string) bool {
			return slices.ContainsFunc(rmRoots, func(rm string) bool {
				same, err := pathid.Same(expandTilde(rm, home), expandTilde(r, home))
				return rm == r || err == nil && same
			})
		})
		for _, r := range roots {
			if !slices.Contains(kept, r) {
				kept = append(kept, r)
			}
		}
		if kept == nil {
			kept = []string{}
		}
		fleet.SetValue("search_roots", kept)
	}

	docks := map[string]*config.Object{}
	var order []string
	use := func(h string) (*config.Object, error) {
		if d, ok := docks[h]; ok {
			return d, nil
		}
		d, err := dockOf(fleet, h)
		if err == nil {
			docks[h] = d
			order = append(order, h)
		}
		return d, err
	}
	for _, h := range harness {
		if !isHarness(h) {
			return usagef("--harness %q: want claude, codex or copilot", h)
		}
		if _, err := use(h); err != nil {
			return err
		}
	}
	for _, v := range exe {
		h, path, err := splitPair("executable", v)
		if err != nil {
			return err
		}
		d, err := use(h)
		if err != nil {
			return err
		}
		d.SetValue("executable", path)
	}
	given := map[string][]string{}
	var givenOrder []string
	for _, v := range arg {
		h, a, err := splitPair("arg", v)
		if err != nil {
			return err
		}
		if _, ok := given[h]; !ok {
			givenOrder = append(givenOrder, h)
		}
		given[h] = append(given[h], a)
	}
	for _, h := range givenOrder {
		d, err := use(h)
		if err != nil {
			return err
		}
		d.SetValue("args", given[h])
	}
	for _, v := range env {
		h, kv, err := splitPair("env", v)
		if err != nil {
			return err
		}
		n, val, ok := strings.Cut(kv, "=")
		if !ok || n == "" {
			return usagef("--env %q: want <harness>=<NAME>=<value>", v)
		}
		d, err := use(h)
		if err != nil {
			return err
		}
		e, err := envOf(d)
		if err != nil {
			return err
		}
		e.SetValue(n, val)
		d.Set("env", e.JSON())
	}
	for _, v := range unset {
		h, n, err := splitPair("unset-env", v)
		if err != nil {
			return err
		}
		d, err := use(h)
		if err != nil {
			return err
		}
		e, err := envOf(d)
		if err != nil {
			return err
		}
		e.Delete(n)
		if e.Len() == 0 {
			d.Delete("env")
		} else {
			d.Set("env", e.JSON())
		}
	}
	for _, h := range order {
		fleet.Set(h, docks[h].JSON())
	}

	fleets.Set(key, fleet.JSON())
	p, err := newPlan(dir, fleets, []string{key}, nil, nil)
	if err != nil {
		return err
	}
	if err := p.write(dir); err != nil {
		return err
	}
	done := "Updated"
	if create {
		done = "Added"
	}
	fmt.Fprintf(std.Out, "%s fleet %s\n", done, key)
	return nil
}
