// Package skillindex is the one place that reads inside a harness's identity
// directory, and only its skill and plugin locations.
package skillindex

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"unicode"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/pathid"
	"github.com/jbuffin/admiral/internal/savefile"
)

// skill is an invocation name and the folder holding its SKILL.md. plugin is
// the registry key of the plugin it came from, and version the plugin manifest's.
type skill struct{ name, dir, plugin, version string }

func Installed(harness string, environ []string, dir string) []string {
	user, project := locations(harness, environ, dir)
	set := map[string]bool{}
	for _, sk := range append(user, project...) {
		set[sk.name] = true
	}
	out := make([]string, 0, len(set))
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// Skill is an installed skill as a person picks it: the name typed after the
// harness's Mark, and the description from its SKILL.md.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// List is Installed with each skill's description, read from the copy the
// harness would load: the user's own before the project's.
func List(harness string, environ []string, dir string) []Skill {
	user, project := locations(harness, environ, dir)
	seen := map[string]bool{}
	var out []Skill
	for _, sk := range append(user, project...) {
		if seen[sk.name] {
			continue
		}
		seen[sk.name] = true
		out = append(out, Skill{sk.name, describe(filepath.Join(sk.dir, "SKILL.md"))})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// Mark is what a harness types before a skill's name: $ for Codex, / for Claude Code and Copilot.
func Mark(harness string) string {
	if harness == "codex" {
		return "$"
	}
	return "/"
}

// The user's own locations come before the project's, so a cloned repository
// cannot shadow the Commodore skill (ADR 0010).
func FindCommodore(harness string, environ []string, dir string) (string, bool) {
	sk, ok := findCommodore(harness, environ, dir)
	return sk.name, ok
}

// CommodoreDir is the directory of the Commodore skill FindCommodore picks, the one holding its SKILL.md.
func CommodoreDir(harness string, environ []string, dir string) (string, bool) {
	sk, ok := findCommodore(harness, environ, dir)
	return sk.dir, ok
}

// Commodore is the Commodore skill a launch would use. Plugin is the registry
// key of the plugin it comes from, empty for a loose skill; Version is that
// plugin manifest's version, empty when it has none.
type Commodore struct{ Name, Dir, Plugin, Version string }

// LookupCommodore is FindCommodore and CommodoreDir with where it came from.
func LookupCommodore(harness string, environ []string, dir string) (Commodore, bool) {
	sk, ok := findCommodore(harness, environ, dir)
	if !ok {
		return Commodore{}, false
	}
	return Commodore{Name: sk.name, Dir: sk.dir, Plugin: sk.plugin, Version: sk.version}, true
}

func findCommodore(harness string, environ []string, dir string) (skill, bool) {
	user, project := locations(harness, environ, dir)
	if sk, ok := pickCommodore(user); ok {
		return sk, true
	}
	// A Commodore plugin the user turned off, or a project turned off for them,
	// does not make room for the project's own (ADR 0040).
	if _, ok := pickCommodore(userPlugins(harness, environ, dir)); ok {
		return skill{}, false
	}
	return pickCommodore(project)
}

// userPlugins is the skills of every plugin installed at user level, turned on or off.
func userPlugins(harness string, environ []string, dir string) []skill {
	env := envMap(environ)
	identity := config.IdentityDir(harness, env)
	switch harness {
	case "claude":
		return claudePlugins(env, identity, dir, false, true)
	case "codex":
		return codexPlugins(identity, true)
	case "copilot":
		return copilotPlugins(identity, true)
	}
	return nil
}

// PluginSkills is the skill folder names in the user-level install of the plugin key, turned off or not.
func PluginSkills(harness string, environ []string, key string) ([]string, error) {
	var out []string
	for _, sk := range userPlugins(harness, environ, "") {
		if sk.plugin == key && !slices.Contains(out, bareName(sk.name)) {
			out = append(out, bareName(sk.name))
		}
	}
	if len(out) == 0 {
		return nil, fmt.Errorf("found no skills for the plugin %s in the %s configuration directory", key, harness)
	}
	sort.Strings(out)
	return out, nil
}

// LooseDir is a user folder a harness reads loose skills from; Label names it inside a backup.
type LooseDir struct{ Label, Dir string }

// LooseDirs lists a harness's loose skill folders in the order it reads them.
func LooseDirs(harness string, environ []string) []LooseDir {
	env := envMap(environ)
	home, _ := childenv.Get(env, "HOME")
	if home == "" {
		home, _ = os.UserHomeDir()
	}
	identity := LooseDir{"identity-skills", filepath.Join(config.IdentityDir(harness, env), "skills")}
	agents := LooseDir{"agents-skills", filepath.Join(home, ".agents", "skills")}
	switch harness {
	case "claude":
		return []LooseDir{identity}
	case "codex":
		return []LooseDir{agents, identity}
	case "copilot":
		return []LooseDir{identity, agents}
	}
	return nil
}

func pickCommodore(skills []skill) (skill, bool) {
	var best skill
	for _, sk := range skills {
		plugin, name, namespaced := strings.Cut(sk.name, ":")
		switch {
		case sk.name == "commodore":
			return sk, true
		case namespaced && name == "commodore" && (best.name == "" || plugin < strings.TrimSuffix(best.name, ":commodore")):
			best = sk
		}
	}
	return best, best.name != ""
}

func locations(harness string, environ []string, dir string) (user, project []skill) {
	env := envMap(environ)
	identity := config.IdentityDir(harness, env)
	for _, d := range LooseDirs(harness, environ) {
		// Claude Code alone loads a skills-directory plugin from its skill folder.
		user = append(user, scanDir(d.Dir, harness == "claude")...)
	}
	switch harness {
	case "claude":
		user = append(user, claudePlugins(env, identity, dir, true, false)...)
		project = projectSkills(dir, ".claude", true)
	case "codex":
		user = append(user, codexPlugins(identity, false)...)
		project = projectSkills(dir, ".agents", false)
	case "copilot":
		user = append(user, copilotPlugins(identity, false)...)
		for _, d := range []string{".github", ".agents", ".claude"} {
			project = append(project, projectSkills(dir, d, false)...)
		}
	}
	return user, project
}

// projectSkills reads nothing for an empty dir, which would otherwise mean the working directory.
func projectSkills(dir, parent string, plugins bool) []skill {
	if dir == "" {
		return nil
	}
	return scanDir(filepath.Join(dir, parent, "skills"), plugins)
}

func envMap(environ []string) map[string]string {
	env := map[string]string{}
	for _, kv := range environ {
		if k, v, ok := strings.Cut(kv, "="); ok {
			env[k] = v
		}
	}
	return env
}

// SafeInvocation says name is safe to type after / or $ and to keep in a tmux option.
func SafeInvocation(name string) bool {
	plugin, skill, namespaced := strings.Cut(name, ":")
	if !namespaced {
		return validName(name)
	}
	return validName(plugin) && validName(skill)
}

// No colon: plugin names are kebab-case.
func validName(n string) bool {
	return n != "" && strings.IndexFunc(n, func(r rune) bool { return r < 0x20 || r == 0x7f || unicode.IsSpace(r) || r == ':' }) < 0
}

// A folder holding .claude-plugin/plugin.json is a skills-directory plugin.
func scanDir(dir string, plugins bool) []skill {
	ents, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var out []skill
	for _, e := range ents {
		p := filepath.Join(dir, e.Name())
		if !isDir(p) {
			continue
		}
		switch {
		case isFile(filepath.Join(p, "SKILL.md")):
			if validName(e.Name()) {
				out = append(out, skill{name: e.Name(), dir: p})
			}
		case plugins && isFile(filepath.Join(p, ".claude-plugin", "plugin.json")):
			out = append(out, pluginSkills(p, "")...)
		}
	}
	return out
}

func isDir(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.IsDir()
}

func isFile(p string) bool {
	st, err := os.Stat(p)
	return err == nil && st.Mode().IsRegular()
}

type manifest struct {
	Name           string          `json:"name"`
	Skills         json.RawMessage `json:"skills"`
	Version        string          `json:"version"`
	DefaultEnabled *bool           `json:"defaultEnabled"`
}

func readManifest(root string) (manifest, bool) {
	var m manifest
	data, err := savefile.ReadFile(filepath.Join(root, ".claude-plugin", "plugin.json"))
	if err != nil || json.Unmarshal(data, &m) != nil {
		return m, false
	}
	return m, true
}

// "." in a manifest's paths is the plugin root holding one SKILL.md.
func pluginSkills(root, fallbackName string) []skill {
	m, ok := readManifest(root)
	if !ok {
		return nil
	}
	return namespaced(root, m, fallbackName)
}

func namespaced(root string, m manifest, fallbackName string) []skill {
	version := m.Version
	name := m.Name
	if name == "" {
		name = fallbackName
	}
	if !validName(name) {
		return nil
	}
	var out []skill
	found := func(skillName, dir string) {
		if validName(skillName) {
			out = append(out, skill{name: name + ":" + skillName, dir: dir, version: version})
		}
	}
	for _, s := range findSkills(filepath.Join(root, "skills")) {
		found(s.name, s.dir)
	}
	var declared []string
	if json.Unmarshal(m.Skills, &declared) != nil {
		var one string
		if json.Unmarshal(m.Skills, &one) == nil {
			declared = []string{one}
		}
	}
	for _, d := range declared {
		p := filepath.Join(root, filepath.Clean("/"+d)) // never above the plugin
		if filepath.Clean("/"+d) == "/" {
			if isFile(filepath.Join(root, "SKILL.md")) {
				found(name, root)
			}
			continue
		}
		for _, s := range findSkills(p) {
			found(s.name, s.dir)
		}
	}
	return out
}

const maxDepth = 4

// A skill's own folder is not searched further.
func findSkills(dir string) []skill {
	var out []skill
	var walk func(d string, depth int)
	walk = func(d string, depth int) {
		ents, err := os.ReadDir(d)
		if err != nil {
			return
		}
		for _, e := range ents {
			p := filepath.Join(d, e.Name())
			if !isDir(p) {
				continue
			}
			if isFile(filepath.Join(p, "SKILL.md")) {
				out = append(out, skill{name: e.Name(), dir: p})
			} else if depth < maxDepth {
				walk(p, depth+1)
			}
		}
	}
	walk(dir, 1)
	return out
}

// sameProject reports whether a recorded project path is dir; a relative or vanished one matches nothing.
func sameProject(recorded, dir string) bool {
	if dir == "" || !filepath.IsAbs(recorded) {
		return false
	}
	if _, err := os.Stat(recorded); err != nil {
		return false
	}
	same, err := pathid.Same(recorded, dir)
	return err == nil && same
}

// claudePlugins lists the skills of the installed, enabled plugins, as
// https://code.claude.com/docs/en/plugins-reference lays them out. Plugins
// synced from claude.ai are left out: they are not on disk.
//
// blocking lists a plugin the user's settings turn off too.
func claudePlugins(env map[string]string, identity, dir string, projectSettings, blocking bool) []skill {
	root := filepath.Join(identity, "plugins")
	if v, _ := childenv.Get(env, "CLAUDE_CODE_PLUGIN_CACHE_DIR"); v != "" {
		root = v
	}
	var installed struct {
		Plugins map[string]json.RawMessage `json:"plugins"`
	}
	data, err := savefile.ReadFile(filepath.Join(root, "installed_plugins.json"))
	if err != nil || json.Unmarshal(data, &installed) != nil {
		return nil
	}
	enabled := enabledPlugins(identity, dir, projectSettings)
	keys := make([]string, 0, len(installed.Plugins))
	for k := range installed.Plugins {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []skill
	for _, key := range keys {
		for _, in := range installs(installed.Plugins[key]) {
			if in.InstallPath == "" || (in.Scope != "" && in.Scope != "user" && !sameProject(in.ProjectPath, dir)) {
				continue
			}
			path := in.InstallPath
			if !filepath.IsAbs(path) {
				path = filepath.Join(root, path)
			}
			m, ok := readManifest(path)
			if !ok {
				continue
			}
			on, listed := enabled[key]
			if !listed {
				on = m.DefaultEnabled == nil || *m.DefaultEnabled
			} else if blocking {
				on = true
			}
			if on {
				name, _, _ := strings.Cut(key, "@")
				for _, sk := range namespaced(path, m, name) {
					sk.plugin = key
					out = append(out, sk)
				}
			}
		}
	}
	return out
}

type install struct {
	Scope       string `json:"scope"`
	InstallPath string `json:"installPath"`
	ProjectPath string `json:"projectPath"`
}

func installs(raw json.RawMessage) []install {
	var list []install
	if json.Unmarshal(raw, &list) == nil {
		return list
	}
	var one install
	if json.Unmarshal(raw, &one) == nil {
		return []install{one}
	}
	return nil
}

// Nothing else in those files is decoded: they can hold env and apiKeyHelper.
func enabledPlugins(identity, dir string, projectSettings bool) map[string]bool {
	out := map[string]bool{}
	files := []string{filepath.Join(identity, "settings.json")}
	if projectSettings && dir != "" {
		files = append(files, filepath.Join(dir, ".claude", "settings.json"), filepath.Join(dir, ".claude", "settings.local.json"))
	}
	for _, f := range files {
		data, err := savefile.ReadFile(f)
		if err != nil {
			continue
		}
		var s struct {
			EnabledPlugins map[string]json.RawMessage `json:"enabledPlugins"`
		}
		if json.Unmarshal(data, &s) != nil {
			continue
		}
		for k, raw := range s.EnabledPlugins {
			var b bool
			if json.Unmarshal(raw, &b) == nil {
				out[k] = b
			}
		}
	}
	return out
}

// HarnessSkills is one dock's installed skills.
type HarnessSkills struct {
	Harness string
	Skills  []Skill
}

// Entry is one skill across docks, under the name a crew member saves.
// Aliases is every name the skill is installed under, Name included, sorted.
type Entry struct {
	Name        string   `json:"name"`
	Description string   `json:"description"`
	Harnesses   []string `json:"harnesses"`
	Aliases     []string `json:"aliases"`
}

// Merge folds the docks' lists into entries; lists are in dock order, which decides whose description is kept.
func Merge(lists []HarnessSkills) []Entry {
	byName := map[string]*Entry{}
	for _, l := range lists {
		bare := map[string]int{}
		for _, sk := range l.Skills {
			bare[bareName(sk.Name)]++
		}
		for _, sk := range l.Skills {
			name := sk.Name
			if b := bareName(name); bare[b] == 1 {
				name = b
			}
			e := byName[name]
			if e == nil {
				e = &Entry{Name: name, Aliases: []string{name}}
				byName[name] = e
			}
			if !slices.Contains(e.Aliases, sk.Name) {
				e.Aliases = append(e.Aliases, sk.Name)
			}
			if e.Description == "" {
				e.Description = sk.Description
			}
			if !slices.Contains(e.Harnesses, l.Harness) {
				e.Harnesses = append(e.Harnesses, l.Harness)
			}
		}
	}
	out := make([]Entry, 0, len(byName))
	for _, e := range byName {
		sort.Strings(e.Harnesses)
		sort.Strings(e.Aliases)
		out = append(out, *e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

func bareName(n string) string {
	_, b, ok := strings.Cut(n, ":")
	if !ok {
		return n
	}
	return b
}

// Carrying returns the installed invocation names on a harness that carry name: the installed name equals it, or its part after "plugin:" does.
func Carrying(harness string, environ []string, dir, name string) []string {
	var out []string
	for _, n := range Installed(harness, environ, dir) {
		if n == name || bareName(n) == name {
			out = append(out, n)
		}
	}
	return out
}
