// Package config loads, validates, watches and writes $ADMIRAL_HOME/config.json.
package config

import (
	"bytes"
	"encoding/json"
	"fmt"
	"maps"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/standing"
	"github.com/jbuffin/admiral/internal/station"
)

const Version = 1

type Config struct {
	Fleets []Fleet // file order is marina order
	// DefaultFleetKey is the top-level default_fleet as stored; DefaultFleet resolves it.
	DefaultFleetKey string
	// HomeStation mirrors the group's home station, which auth owns; "" when unset.
	HomeStation string
	Sources     json.RawMessage // as in the file; nil when there is no sources key
	SourceList  []Source        // Sources, in panel order
	// MaxShips counts every ship underway or needing you, hand launches included.
	MaxShips int
	// CampaignMaxShips is how many of one campaign's ships run at once unless the campaign sets its own.
	CampaignMaxShips int
	Resources        map[string]Resource
	Remote           Remote
	// UpdateCheck is the top-level update_check switch; on unless the file says false.
	UpdateCheck bool
	// ChatProbe reads the capability store for the AdmiralBot gate; nil reads as not checked everywhere.
	ChatProbe ChatProbe
	// DeveloperMode gates the Codex chat on Windows; nil means the platform needs no such setting.
	DeveloperMode DeveloperMode
	// HarnessModels reads the lists each dock's harness gave; nil reads as unlisted everywhere.
	HarnessModels HarnessModels
}

// Remote is Admiral-wide: the Tailscale mode and who may use it.
type Remote struct {
	Tailscale     bool
	AllowedLogins []string
}

// Allowing returns r with the mode on when on is set (it never turns off) and each login added once; blanks are skipped.
func (r Remote) Allowing(on bool, logins ...string) Remote {
	out := Remote{Tailscale: r.Tailscale || on, AllowedLogins: slices.Clone(r.AllowedLogins)}
	for _, l := range logins {
		if l != "" && !slices.Contains(out.AllowedLogins, l) {
			out.AllowedLogins = append(out.AllowedLogins, l)
		}
	}
	return out
}

type Fleet struct {
	Key           string
	Name          string
	Color         string // resolved: explicit, else the next in the default sequence
	Ink           string // text color on Color
	ColorIndex    *int   // position in the default sequence; nil for a custom Color
	SearchRoots   []string
	Owners        []string          // GitHub orgs and users whose work belongs to the fleet
	WakeReviewers []string          // GitHub logins whose feedback wakes a moored ship
	CloneRoot     string            // where the fleet's clones live; empty when unset
	Env           map[string]string // the fleet's own env, ~ expanded; plugin sources and gh calls start with it
	Harnesses     []Harness         // dock order: claude, copilot, codex, as present
	Chat          ChatSettings      // resolved: defaults filled in
	Notify        bool              // pushes and alerts for this fleet; on unless config.json says false
	Preset        standing.Preset   // work unless config.json says home
	Limits        standing.Limits   // resolved: the preset's values under the fleet's own
	Overridden    []string          // the Limits the fleet stores itself, as sentence field paths
	DraftingSkill string            // drafting.skill; empty means no skill
	CrewSharing   CrewSharing       // off, with no share repo or sources, unless config.json says otherwise
	MergeMethods  map[string]string // <owner>/<repo> to merge, squash or rebase; a repo without an entry merges with its GitHub default
}

// CrewSharing is the fleet's crew sharing settings.
type CrewSharing struct {
	Enabled   bool
	ShareRepo string   // <owner>/<name> the fleet publishes to; empty when none
	Sources   []string // <owner>/<name> share repos the fleet imports from
}

func (c *Config) clone() *Config {
	out := *c
	out.Sources = slices.Clone(c.Sources)
	out.Resources = c.cloneResources()
	out.Remote.AllowedLogins = slices.Clone(c.Remote.AllowedLogins)
	out.SourceList = make([]Source, len(c.SourceList))
	for i, s := range c.SourceList {
		out.SourceList[i] = s.clone()
	}
	out.Fleets = make([]Fleet, len(c.Fleets))
	for i, f := range c.Fleets {
		f.SearchRoots = slices.Clone(f.SearchRoots)
		f.Owners = slices.Clone(f.Owners)
		f.WakeReviewers = slices.Clone(f.WakeReviewers)
		f.Env = maps.Clone(f.Env)
		f.Limits = f.Limits.Clone()
		f.Overridden = slices.Clone(f.Overridden)
		f.CrewSharing.Sources = slices.Clone(f.CrewSharing.Sources)
		f.MergeMethods = maps.Clone(f.MergeMethods)
		f.Harnesses = slices.Clone(f.Harnesses)
		for j, h := range f.Harnesses {
			h.Args = slices.Clone(h.Args)
			h.Env = maps.Clone(h.Env)
			h.Warnings = slices.Clone(h.Warnings)
			f.Harnesses[j] = h
		}
		out.Fleets[i] = f
	}
	return &out
}

func (f Fleet) CanLaunch() bool { return len(f.SearchRoots) > 0 }

type Harness struct {
	Name       string // claude, copilot or codex
	Executable string // the resolved path when Found, else as configured
	Found      bool
	Args       []string
	Env        map[string]string // the fleet's own entries, ~ expanded
	Warnings   []string
}

func (h Harness) Environ() []string { return overlayEnv(h.Env) }

func (f Fleet) Environ() []string { return overlayEnv(f.Env) }

func overlayEnv(own map[string]string) []string { return mergeEnv(runtime.GOOS, childenv.Base(), own) }

// dockOrder is the prototype's order, whatever the file's.
var dockOrder = []string{"claude", "copilot", "codex"}

var (
	fleetKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
	// A GitHub login: letters, digits and single hyphens, none at either end; an app's [bot] suffix is allowed. The regexp cannot count the hyphens, so the 39-character bound is checked beside it.
	loginRe = regexp.MustCompile(`^[A-Za-z0-9](?:-?[A-Za-z0-9]){0,38}(?:\[bot\])?$`)
	colorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)
)

// ValidLogin is whether l has the shape of a GitHub login, an app's [bot] suffix included.
func ValidLogin(l string) bool {
	return loginRe.MatchString(l) && len(strings.TrimSuffix(l, "[bot]")) <= 39
}

// defaultConfig is what a config.json that sets no top-level key means; Open starts from it too, so a missing or invalid file gets the same defaults.
func defaultConfig() *Config {
	return &Config{MaxShips: DefaultMaxShips, CampaignMaxShips: DefaultCampaignMaxShips, UpdateCheck: true}
}

// Parse errors name the path of the bad value, without the file name.
func Parse(data []byte) (*Config, error) {
	top, err := members("", data)
	if err != nil {
		return nil, err
	}
	cfg := defaultConfig()
	var fleetsRaw json.RawMessage
	haveVersion := false
	for _, m := range top {
		switch m.key {
		case "version":
			haveVersion = true
			if err := checkVersion(m.raw); err != nil {
				return nil, err
			}
		case "fleets":
			fleetsRaw = m.raw
		case "default_fleet":
			if err := json.Unmarshal(m.raw, &cfg.DefaultFleetKey); err != nil {
				return nil, fmt.Errorf("default_fleet: must be a fleet key string, got %s", m.raw)
			}
		case "home_station":
			if err := json.Unmarshal(m.raw, &cfg.HomeStation); err != nil || cfg.HomeStation != "" && !station.ValidID(cfg.HomeStation) {
				return nil, fmt.Errorf("home_station: must be a station id, got %s", m.raw)
			}
		case "max_ships":
			if cfg.MaxShips, err = positiveInt("max_ships", m.raw); err != nil {
				return nil, err
			}
		case "campaign_max_ships":
			if cfg.CampaignMaxShips, err = boundedInt("campaign_max_ships", m.raw, 1, MaxCampaignMaxShips); err != nil {
				return nil, err
			}
		case "update_check":
			switch strings.TrimSpace(string(m.raw)) {
			case "true":
				cfg.UpdateCheck = true
			case "false":
				cfg.UpdateCheck = false
			default:
				return nil, fmt.Errorf("update_check: must be true or false, got %s", m.raw)
			}
		case "remote":
			if cfg.Remote, err = parseRemote(m.raw); err != nil {
				return nil, err
			}
		case "resources":
			if cfg.Resources, err = parseResources(m.raw); err != nil {
				return nil, err
			}
		case "sources":
			cfg.Sources = append(json.RawMessage(nil), m.raw...)
			if cfg.SourceList, err = parseSources(m.raw); err != nil {
				return nil, err
			}
		}
		// Anything else is kept in the file and ignored here.
	}
	if !haveVersion {
		return nil, fmt.Errorf("version: required, must be %d", Version)
	}
	if fleetsRaw != nil {
		if cfg.Fleets, err = parseFleets(fleetsRaw); err != nil {
			return nil, err
		}
	}
	if err := checkSourceFleets(cfg); err != nil {
		return nil, err
	}
	assignColors(cfg.Fleets)
	markSharedIdentities(cfg.Fleets)
	return cfg, nil
}

func parseRemote(raw json.RawMessage) (Remote, error) {
	ms, err := members("remote", raw)
	if err != nil {
		return Remote{}, err
	}
	var r Remote
	for _, m := range ms {
		p := "remote." + m.key
		switch m.key {
		case "tailscale":
			if err = json.Unmarshal(m.raw, &r.Tailscale); err != nil {
				return Remote{}, fmt.Errorf("%s: must be true or false", p)
			}
		case "allowedLogins":
			if r.AllowedLogins, err = stringList(p, m.raw); err != nil {
				return Remote{}, err
			}
			// Trimmed like the request's login, so a hand-padded entry still matches.
			for i, l := range r.AllowedLogins {
				r.AllowedLogins[i] = strings.TrimSpace(l)
			}
		default:
			return Remote{}, fmt.Errorf("%s: unknown key", p)
		}
	}
	return r, nil
}

func checkVersion(raw json.RawMessage) error {
	n, err := strconv.ParseInt(string(bytes.TrimSpace(raw)), 10, 64)
	if err != nil {
		return fmt.Errorf("version: must be an integer, got %s", raw)
	}
	switch {
	case n > Version:
		return fmt.Errorf("version: file is version %d, but this Admiral reads version %d at most", n, Version)
	case n < 1:
		return fmt.Errorf("version: must be %d or higher, got %d", Version, n)
	}
	return nil
}

func parseFleets(raw json.RawMessage) ([]Fleet, error) {
	ms, err := members("fleets", raw)
	if err != nil {
		return nil, err
	}
	fleets := []Fleet{}
	for _, m := range ms {
		path := "fleets." + m.key
		if !fleetKeyRe.MatchString(m.key) {
			return nil, fmt.Errorf("%s: fleet keys may hold only letters, digits, - and _", path)
		}
		f, err := parseFleet(path, m.key, m.raw)
		if err != nil {
			return nil, err
		}
		fleets = append(fleets, f)
	}
	return fleets, nil
}

func parseDrafting(path string, raw json.RawMessage) (string, error) {
	ms, err := members(path, raw)
	if err != nil {
		return "", err
	}
	skill := ""
	for _, m := range ms {
		p := path + "." + m.key
		if m.key != "skill" {
			return "", fmt.Errorf("%s: unknown key", p)
		}
		if skill, err = str(p, m.raw); err != nil {
			return "", err
		}
	}
	return skill, nil
}

func parseFleet(path, key string, raw json.RawMessage) (Fleet, error) {
	ms, err := members(path, raw)
	if err != nil {
		return Fleet{}, err
	}
	f := Fleet{Key: key, SearchRoots: []string{}, Chat: defaultChat(), Notify: true, Preset: standing.Work}
	var limitsRaw json.RawMessage
	harnesses := map[string]Harness{}
	haveName := false
	for _, m := range ms {
		p := path + "." + m.key
		switch m.key {
		case "name":
			haveName = true
			if f.Name, err = str(p, m.raw); err != nil {
				return Fleet{}, err
			}
			if strings.TrimSpace(f.Name) == "" {
				return Fleet{}, fmt.Errorf("%s: must not be empty", p)
			}
		case "color":
			if f.Color, err = str(p, m.raw); err != nil {
				return Fleet{}, err
			}
			if !colorRe.MatchString(f.Color) {
				return Fleet{}, fmt.Errorf("%s: must look like #RRGGBB, got %q", p, f.Color)
			}
		case "search_roots":
			if f.SearchRoots, err = searchRoots(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "owners":
			if f.Owners, err = stringList(p, m.raw); err != nil {
				return Fleet{}, err
			}
			for i, o := range f.Owners {
				if strings.TrimSpace(o) == "" {
					return Fleet{}, fmt.Errorf("%s[%d]: must not be empty", p, i)
				}
			}
		case "wake_reviewers":
			if f.WakeReviewers, err = stringList(p, m.raw); err != nil {
				return Fleet{}, err
			}
			for i, l := range f.WakeReviewers {
				if !ValidLogin(l) {
					return Fleet{}, fmt.Errorf("%s[%d]: must be a GitHub login, got %q", p, i, l)
				}
			}
		case "clone_root":
			if f.CloneRoot, err = str(p, m.raw); err != nil {
				return Fleet{}, err
			}
			if !strings.HasPrefix(f.CloneRoot, "~/") && !filepath.IsAbs(f.CloneRoot) {
				return Fleet{}, fmt.Errorf("%s: must be an absolute path or start with ~/, got %q", p, f.CloneRoot)
			}
			f.CloneRoot = filepath.Clean(expandHome(f.CloneRoot))
		case "env":
			if f.Env, err = envMap(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "chat":
			if f.Chat, err = parseFleetChat(p, m.raw, false, DefaultChatHarness); err != nil {
				return Fleet{}, err
			}
		case "notify":
			if f.Notify, err = boolean(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "drafting":
			if f.DraftingSkill, err = parseDrafting(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "crew_sharing":
			if f.CrewSharing, err = parseCrewSharing(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "merge_methods":
			if f.MergeMethods, err = parseMergeMethods(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "preset":
			if f.Preset, err = parsePreset(p, m.raw); err != nil {
				return Fleet{}, err
			}
		case "limits":
			limitsRaw = m.raw
		case "claude", "codex", "copilot":
			if harnesses[m.key], err = parseHarness(p, m.key, m.raw); err != nil {
				return Fleet{}, err
			}
		default:
			return Fleet{}, fmt.Errorf("%s: unknown key", p)
		}
	}
	if !haveName {
		return Fleet{}, fmt.Errorf("%s.name: required", path)
	}
	for _, name := range dockOrder {
		if h, ok := harnesses[name]; ok {
			f.Harnesses = append(f.Harnesses, h)
		}
	}
	if limitsRaw == nil {
		limitsRaw = json.RawMessage("{}")
	}
	if f.Limits, err = parseLimits(path+".limits", limitsRaw, f.Preset); err != nil {
		return Fleet{}, err
	}
	f.Overridden = overriddenPaths(limitsRaw)
	return f, nil
}

// ValidFleetKey reports whether key can name a fleet.
func ValidFleetKey(key string) bool { return fleetKeyRe.MatchString(key) }

var repoRefRe = regexp.MustCompile(`^[A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+$`)

// ValidRepoRef is whether s is <owner>/<name>, each segment of [A-Za-z0-9_.-]+ and neither "." nor "..".
func ValidRepoRef(s string) bool {
	owner, name, _ := strings.Cut(s, "/")
	return repoRefRe.MatchString(s) && owner != "." && owner != ".." && name != "." && name != ".."
}

// ValidMergeMethod is whether s is one of GitHub's three merge methods.
func ValidMergeMethod(s string) bool { return s == "merge" || s == "squash" || s == "rebase" }

func parseMergeMethods(path string, raw json.RawMessage) (map[string]string, error) {
	ms, err := members(path, raw)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	lower := map[string]bool{}
	for _, m := range ms {
		p := path + "." + m.key
		if !ValidRepoRef(m.key) {
			return nil, fmt.Errorf("%s: the key must be <owner>/<name>", p)
		}
		// GitHub ignores case in owner and repo names.
		if lower[strings.ToLower(m.key)] {
			return nil, fmt.Errorf("%s: %s is listed twice", p, m.key)
		}
		lower[strings.ToLower(m.key)] = true
		method, err := str(p, m.raw)
		if err != nil {
			return nil, err
		}
		if !ValidMergeMethod(method) {
			return nil, fmt.Errorf("%s: must be merge, squash or rebase, got %q", p, method)
		}
		out[m.key] = method
	}
	return out, nil
}

func parseCrewSharing(path string, raw json.RawMessage) (CrewSharing, error) {
	ms, err := members(path, raw)
	if err != nil {
		return CrewSharing{}, err
	}
	cs := CrewSharing{Sources: []string{}}
	for _, m := range ms {
		p := path + "." + m.key
		switch m.key {
		case "enabled":
			if cs.Enabled, err = boolean(p, m.raw); err != nil {
				return CrewSharing{}, err
			}
		case "share_repo":
			if cs.ShareRepo, err = str(p, m.raw); err != nil {
				return CrewSharing{}, err
			}
			if cs.ShareRepo != "" && !ValidRepoRef(cs.ShareRepo) {
				return CrewSharing{}, fmt.Errorf("%s: must be empty or <owner>/<name>, got %q", p, cs.ShareRepo)
			}
		case "sources":
			if cs.Sources, err = stringList(p, m.raw); err != nil {
				return CrewSharing{}, err
			}
			for i, s := range cs.Sources {
				if !ValidRepoRef(s) {
					return CrewSharing{}, fmt.Errorf("%s[%d]: must be <owner>/<name>, got %q", p, i, s)
				}
				// GitHub ignores case in owner and repo names.
				if slices.ContainsFunc(cs.Sources[:i], func(earlier string) bool { return strings.EqualFold(earlier, s) }) {
					return CrewSharing{}, fmt.Errorf("%s[%d]: %s is listed twice", p, i, s)
				}
			}
		default:
			return CrewSharing{}, fmt.Errorf("%s: unknown key", p)
		}
	}
	return cs, nil
}

func parseHarness(path, name string, raw json.RawMessage) (Harness, error) {
	ms, err := members(path, raw)
	if err != nil {
		return Harness{}, err
	}
	h := Harness{Name: name, Args: []string{}, Env: map[string]string{}}
	exe := name
	for _, m := range ms {
		p := path + "." + m.key
		switch m.key {
		case "executable":
			if exe, err = str(p, m.raw); err != nil {
				return Harness{}, err
			}
			if exe == "" {
				return Harness{}, fmt.Errorf("%s: must not be empty", p)
			}
			exe = expandHome(exe)
		case "args":
			if h.Args, err = stringList(p, m.raw); err != nil {
				return Harness{}, err
			}
		case "env":
			if h.Env, err = envMap(p, m.raw); err != nil {
				return Harness{}, err
			}
		default:
			return Harness{}, fmt.Errorf("%s: unknown key", p)
		}
	}
	h.Executable, h.Found = resolveExecutable(exe, h.Env)
	return h, nil
}

func searchRoots(path string, raw json.RawMessage) ([]string, error) {
	roots, err := stringList(path, raw)
	if err != nil {
		return nil, err
	}
	for i, r := range roots {
		if !strings.HasPrefix(r, "~/") && !filepath.IsAbs(r) {
			return nil, fmt.Errorf("%s[%d]: must be an absolute path or start with ~/, got %q", path, i, r)
		}
		roots[i] = filepath.Clean(expandHome(r))
	}
	return roots, nil
}

func envMap(path string, raw json.RawMessage) (map[string]string, error) {
	ms, err := members(path, raw)
	if err != nil {
		return nil, err
	}
	env := map[string]string{}
	for _, m := range ms {
		v, err := str(path+"."+m.key, m.raw)
		if err != nil {
			return nil, err
		}
		key := m.key
		if name := envName(runtime.GOOS, key); name != key {
			// One variable in any spelling; the usual one wins over the others.
			if _, set := env[name]; set {
				continue
			}
			key = name
		}
		env[key] = expandEnvValue(key, v)
	}
	return env, nil
}

type member struct {
	key string
	raw json.RawMessage
}

func members(path string, raw []byte) ([]member, error) {
	dec := json.NewDecoder(bytes.NewReader(raw))
	tok, err := dec.Token()
	if err != nil {
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	if d, ok := tok.(json.Delim); !ok || d != '{' {
		return nil, pathErr(path, "must be an object")
	}
	var out []member
	seen := map[string]bool{}
	for dec.More() {
		kt, err := dec.Token()
		if err != nil {
			return nil, fmt.Errorf("invalid JSON: %v", err)
		}
		key := kt.(string)
		var v json.RawMessage
		if err := dec.Decode(&v); err != nil {
			return nil, fmt.Errorf("invalid JSON: %v", err)
		}
		if seen[key] {
			return nil, pathErr(join(path, key), "duplicate key")
		}
		seen[key] = true
		out = append(out, member{key, v})
	}
	if _, err := dec.Token(); err != nil { // closing }
		return nil, fmt.Errorf("invalid JSON: %v", err)
	}
	if _, err := dec.Token(); err == nil {
		return nil, fmt.Errorf("invalid JSON: unexpected data after the top-level object")
	}
	return out, nil
}

func join(path, key string) string {
	if path == "" {
		return key
	}
	return path + "." + key
}

func pathErr(path, msg string) error {
	if path == "" {
		return fmt.Errorf("the top level %s", msg)
	}
	return fmt.Errorf("%s: %s", path, msg)
}

func str(path string, raw json.RawMessage) (string, error) {
	var s string
	if len(raw) == 0 || raw[0] != '"' || json.Unmarshal(raw, &s) != nil {
		return "", fmt.Errorf("%s: must be a string", path)
	}
	return s, nil
}

func boolean(path string, raw json.RawMessage) (bool, error) {
	var b bool
	if string(raw) != "true" && string(raw) != "false" || json.Unmarshal(raw, &b) != nil {
		return false, fmt.Errorf("%s: must be true or false", path)
	}
	return b, nil
}

func stringList(path string, raw json.RawMessage) ([]string, error) {
	var items []json.RawMessage
	if len(raw) == 0 || raw[0] != '[' || json.Unmarshal(raw, &items) != nil {
		return nil, fmt.Errorf("%s: must be an array of strings", path)
	}
	out := make([]string, 0, len(items))
	for i, it := range items {
		s, err := str(fmt.Sprintf("%s[%d]", path, i), it)
		if err != nil {
			return nil, err
		}
		out = append(out, s)
	}
	return out, nil
}
