package commodore

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"

	toml "github.com/pelletier/go-toml/v2"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/skillindex"
)

// Marketplace is the name the dock registers jbuffin/skills under, read from its own records.
// A dock that has not registered it gets the name `plugin marketplace add jbuffin/skills` gives.
func Marketplace(dock config.Harness) string {
	names := registeredMarketplaces(dock.Name, envMap(dock.Environ()))
	if len(names) == 0 {
		return marketplaceName
	}
	if c, ok := detectedPlugin(dock); ok {
		if _, m, _ := strings.Cut(c.Plugin, "@"); slices.Contains(names, m) {
			return m
		}
	}
	if slices.Contains(names, marketplaceName) {
		return marketplaceName
	}
	return names[0]
}

// PluginKey is the Commodore plugin's key on the dock, under the marketplace name the dock uses.
func PluginKey(dock config.Harness) string { return pluginName + "@" + Marketplace(dock) }

// registeredMarketplaces lists, sorted, every name the identity registers a jbuffin/skills marketplace under.
func registeredMarketplaces(harness string, env map[string]string) []string {
	identity := config.IdentityDir(harness, env)
	var names []string
	add := func(name string, ok bool) {
		if ok && name != "" && !slices.Contains(names, name) {
			names = append(names, name)
		}
	}
	switch harness {
	case "codex":
		var cfg struct {
			Marketplaces map[string]struct {
				Source string `toml:"source"`
			} `toml:"marketplaces"`
		}
		if data, err := savefile.ReadFile(filepath.Join(identity, "config.toml")); err == nil && toml.Unmarshal(data, &cfg) == nil {
			for name, m := range cfg.Marketplaces {
				add(name, isOurRepo(m.Source))
			}
		}
	case "claude":
		root := filepath.Join(identity, "plugins")
		if v, _ := childenv.Get(env, "CLAUDE_CODE_PLUGIN_CACHE_DIR"); v != "" {
			root = v
		}
		var known map[string]struct {
			Source marketplaceSource `json:"source"`
		}
		if readJSON(filepath.Join(root, "known_marketplaces.json"), &known) {
			for name, m := range known {
				add(name, m.Source.ours())
			}
		}
		for _, name := range settingsMarketplaces(identity) {
			add(name, true)
		}
	case "copilot":
		var cfg struct {
			InstalledPlugins []struct {
				Name        string            `json:"name"`
				Marketplace string            `json:"marketplace"`
				Source      marketplaceSource `json:"installed_source"`
			} `json:"installedPlugins"`
		}
		if readJSON(filepath.Join(identity, "config.json"), &cfg) {
			for _, p := range cfg.InstalledPlugins {
				add(p.Marketplace, p.Name == pluginName && p.Source.ours())
			}
		}
		for _, name := range settingsMarketplaces(identity) {
			add(name, true)
		}
	}
	slices.Sort(names)
	return names
}

// settingsMarketplaces is the names settings.json's extraKnownMarketplaces gives jbuffin/skills.
func settingsMarketplaces(identity string) []string {
	var settings struct {
		Extra map[string]struct {
			Source marketplaceSource `json:"source"`
		} `json:"extraKnownMarketplaces"`
	}
	if !readJSON(filepath.Join(identity, "settings.json"), &settings) {
		return nil
	}
	var out []string
	for name, m := range settings.Extra {
		if m.Source.ours() {
			out = append(out, name)
		}
	}
	return out
}

// marketplaceSource is a marketplace's source as Claude Code and Copilot record it: a GitHub repo or a git URL.
type marketplaceSource struct {
	Repo string `json:"repo"`
	URL  string `json:"url"`
}

func (s marketplaceSource) ours() bool { return isOurRepo(s.Repo) || isOurRepo(s.URL) }

// isOurRepo says a repo or git URL names jbuffin/skills, however it is spelled.
func isOurRepo(s string) bool {
	s = strings.ToLower(strings.TrimSpace(s))
	for _, p := range []string{"https://", "http://", "ssh://", "git@", "www."} {
		s = strings.TrimPrefix(s, p)
	}
	s = strings.TrimPrefix(s, "github.com")
	s = strings.TrimLeft(s, ":/")
	s = strings.TrimSuffix(strings.TrimSuffix(s, "/"), ".git")
	return s == marketplaceRepo
}

func readJSON(path string, v any) bool {
	data, err := savefile.ReadFile(path)
	return err == nil && json.Unmarshal(skillindex.DropLeadingComments(data), v) == nil
}
