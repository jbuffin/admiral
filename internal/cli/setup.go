package cli

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/childenv"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// Setup leaves alone fleets and keys the answers don't name.
func Setup(args []string, std IO) error {
	err := setup(args, std)
	if err != nil && os.Getenv(sessionhost.SetupTerminalEnv) != "" {
		// In the browser's setup terminal the session ends with setup, and the terminal
		// closes with it: hold the error on screen until it has been read.
		fmt.Fprintln(std.Err, "admiral:", err)
		fmt.Fprint(std.Out, "\nPress Enter to close.")
		_, _ = bufio.NewReader(std.In).ReadString('\n')
	}
	return err
}

func setup(args []string, std IO) error {
	fs := newFlags("setup")
	answers := fs.String("answers", "", "JSON file with the fleets to set up")
	yes := fs.Bool("yes", false, "write without asking (needs --answers)")
	dry := fs.Bool("dry-run", false, "show what would change and write nothing")
	if err := parseFlags(fs, args); err != nil {
		return err
	}
	if fs.NArg() > 0 {
		return usagef("setup takes no arguments, got %q", fs.Arg(0))
	}
	if *yes && *answers == "" {
		return usagef("--yes needs --answers: without answers setup has to ask")
	}
	dir, err := admiralHome()
	if err != nil {
		return err
	}
	userHome, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	current, err := config.Fleets(dir)
	if err != nil {
		return err
	}
	det := Detect(userHome, os.Getenv("PATH"), dir, identityDirsOf(dir))
	det.Report(std.Out)

	s := &session{io: std, det: det, dir: dir, fleets: current, answers: *answers != ""}
	if *answers != "" {
		if err := s.fromFile(*answers); err != nil {
			return err
		}
	} else if err := s.ask(); err != nil {
		return err
	}
	if err := s.checkGitBash(); err != nil {
		return err
	}
	if s.remote != nil && s.remote.tailscale {
		fmt.Fprintln(std.Out)
		go_, err := s.tailscaleStep(*yes, *dry)
		if err != nil || !go_ {
			return err
		}
	}
	if len(s.touched) == 0 && s.remote == nil && s.defaultFleet == nil {
		fmt.Fprintln(std.Out, "No changes.")
		if *dry {
			return nil
		}
		return s.probeAndOffer()
	}

	for {
		p, err := newPlan(dir, s.fleets, s.touched, s.remote, s.defaultFleet)
		if err != nil {
			return err
		}
		if !printDiff(std.Out, p.before, p.after) {
			if *dry {
				return nil
			}
			return s.probeAndOffer()
		}
		if *dry {
			fmt.Fprintln(std.Out, "Dry run: nothing was changed.")
			return nil
		}
		if !*yes {
			ok, err := confirm(s.reader(), std.Out, "Write config.json?")
			if err != nil {
				return err
			}
			if !ok {
				if s.served {
					fmt.Fprintln(std.Out, "tailscale serve was set up, but config.json was not written, so Tailscale mode stays off.")
				} else {
					fmt.Fprintln(std.Out, "Nothing changed.")
				}
				return nil
			}
		}
		if err = s.runServe(); err != nil {
			return err
		}
		err = p.write(dir)
		if errors.Is(err, errChanged) {
			// Someone edited the file while setup waited: plan again on what it holds now,
			// with the sharing check and (without --yes) the question.
			fmt.Fprintln(std.Out, "config.json changed while setup was running; planning again.")
			if err := s.replan(); err != nil {
				return err
			}
			if err := s.checkGitBash(); err != nil {
				return err
			}
			continue
		}
		if err != nil {
			return err
		}
		fmt.Fprintf(std.Out, "Saved %s\n", filepath.Join(dir, config.FileName))
		return s.probeAndOffer()
	}
}

// identityDirsOf includes the ones each harness would use from Admiral's own
// environment. Setup never lists what is inside them.
func identityDirsOf(dir string) []string {
	var dirs []string
	for _, h := range config.Harnesses() {
		dirs = append(dirs, config.IdentityDir(h, nil))
	}
	data, err := config.ReadConfig(dir)
	if err != nil {
		return dirs
	}
	if cfg, err := config.Parse(data); err == nil {
		for k := range identityInUse(cfg) {
			_, d, _ := strings.Cut(k, "\x00")
			dirs = append(dirs, d)
		}
	}
	return dirs
}

// identityInUse maps harness+directory ("claude\x00/home/me/.claude") to the key of
// the fleet using it.
func identityInUse(cfg *config.Config) map[string]string {
	used := map[string]string{}
	for _, f := range cfg.Fleets {
		for _, h := range f.Harnesses {
			for _, dir := range config.IdentityDirs(h.Name, h.Env) {
				used[h.Name+"\x00"+dir] = f.Key
			}
		}
	}
	return used
}

// takenByOther reports whether a fleet other than key uses the folder dir for harness.
func takenByOther(taken map[string]string, harness, dir, key string) bool {
	for k, owner := range taken {
		h, used, _ := strings.Cut(k, "\x00")
		if h == harness && owner != key && config.SameIdentityDir(used, dir) {
			return true
		}
	}
	return false
}

type session struct {
	io      IO
	det     Detection
	dir     string
	fleets  *config.Object
	touched []string
	remote  *remoteAsk // nil when the person asked for nothing under remote
	// defaultFleet is nil when the person asked for nothing, which leaves the stored key alone.
	defaultFleet *string
	serve        bool       // serve still has to be set up
	served       bool       // setup ran tailscale serve
	log          []answered // what was answered, to plan again on a changed file
	in           *bufio.Reader
	answers      bool            // the answers came from --answers, so setup never asks to install
	install      map[string]bool // install_commodore by fleet key
}

type answered struct {
	key     string
	answers *config.Object
}

func (s *session) replan() error {
	fleets, err := config.Fleets(s.dir)
	if err != nil {
		return err
	}
	s.fleets, s.touched = fleets, nil
	for _, l := range s.log {
		if err := s.apply(l.key, l.answers); err != nil {
			return err
		}
	}
	return nil
}

func (s *session) reader() *bufio.Reader {
	if s.in == nil {
		s.in = bufio.NewReader(s.io.In)
	}
	return s.in
}

func (s *session) touch(key string) {
	for _, k := range s.touched {
		if k == key {
			return
		}
	}
	s.touched = append(s.touched, key)
}

func (s *session) fromFile(path string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	top, err := config.ParseObject(data)
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if raw, ok := top.Get("remote"); ok {
		if err := s.parseRemote(raw, path); err != nil {
			return err
		}
	}
	if raw, ok := top.Get("default_fleet"); ok {
		var key string
		if json.Unmarshal(raw, &key) != nil || key == "" {
			return fmt.Errorf("%s: default_fleet: want the key of a fleet", path)
		}
		s.defaultFleet = &key
	}
	raw, ok := top.Get("fleets")
	if !ok && (s.remote != nil || s.defaultFleet != nil) {
		return s.checkDefaultFleet(path)
	}
	if !ok {
		return fmt.Errorf(`%s: expected {"fleets": {...}}`, path)
	}
	answers, err := config.ParseObject(raw)
	if err != nil {
		return fmt.Errorf("%s: fleets: %w", path, err)
	}
	for _, key := range answers.Keys() {
		raw, _ := answers.Get(key)
		a, err := config.ParseObject(raw)
		if err != nil {
			return fmt.Errorf("%s: fleets.%s: %w", path, key, err)
		}
		if err := s.takeInstallAnswer(path, key, a); err != nil {
			return err
		}
		if a.Len() == 0 {
			continue
		}
		if err := s.merge(key, a); err != nil {
			return err
		}
	}
	return s.checkDefaultFleet(path)
}

// checkDefaultFleet refuses early so a Tailscale step never runs for answers that cannot be written.
func (s *session) checkDefaultFleet(path string) error {
	if s.defaultFleet == nil {
		return nil
	}
	if _, ok := s.fleets.Get(*s.defaultFleet); !ok {
		return fmt.Errorf("%s: default_fleet: no fleet %q", path, *s.defaultFleet)
	}
	return nil
}

func (s *session) merge(key string, a *config.Object) error {
	if err := s.apply(key, a); err != nil {
		return err
	}
	s.log = append(s.log, answered{key, a})
	return nil
}

func (s *session) apply(key string, a *config.Object) error {
	fleet := config.NewObject()
	if raw, ok := s.fleets.Get(key); ok {
		var err error
		if fleet, err = config.ParseObject(raw); err != nil {
			return fmt.Errorf("fleets.%s: %w", key, err)
		}
	}
	for _, k := range a.Keys() {
		raw, _ := a.Get(k)
		if !isHarness(k) {
			fleet.Set(k, raw) // an unknown key is for the parser to refuse, naming its path
			continue
		}
		_, stored := fleet.Get(k)
		dock, err := dockOf(fleet, k)
		if err != nil {
			return fmt.Errorf("fleets.%s.%s: %w", key, k, err)
		}
		given, err := config.ParseObject(raw)
		if err != nil {
			return fmt.Errorf("fleets.%s.%s: %w", key, k, err)
		}
		if err := s.mergeDock(dock, given, k, !stored); err != nil {
			return fmt.Errorf("fleets.%s.%s: %w", key, k, err)
		}
		fleet.Set(k, dock.JSON())
	}
	s.fleets.Set(key, fleet.JSON())
	s.touch(key)
	return nil
}

func (s *session) mergeDock(dock, given *config.Object, harness string, added bool) error {
	for _, k := range given.Keys() {
		raw, _ := given.Get(k)
		switch k {
		case "env":
			env, err := envOf(dock)
			if err != nil {
				return err
			}
			add, err := config.ParseObject(raw)
			if err != nil {
				return fmt.Errorf("env: %w", err)
			}
			for _, name := range add.Keys() {
				v, _ := add.Get(name)
				env.Set(name, v)
			}
			dock.Set("env", env.JSON())
		case "executable":
			var exe string
			if json.Unmarshal(raw, &exe) == nil && exe != "" && !strings.Contains(exe, "/") {
				if p, ok := s.det.Lookup(exe); ok {
					raw = mustRaw(p)
				}
			}
			dock.Set(k, raw)
		default:
			dock.Set(k, raw)
		}
	}
	if _, ok := dock.Get("executable"); !ok {
		if p, found := s.det.Harness[harness]; found {
			dock.Set("executable", mustRaw(p))
		} else if why, refused := s.det.Refused[harness]; refused {
			fmt.Fprintf(s.io.Err, "setup: %s cannot be launched: %s\n", harness, why)
		} else {
			fmt.Fprintf(s.io.Err, "setup: %s was not found; the fleet will look it up when it launches\n", harness)
		}
	}
	v, dir, _ := config.IdentityVar(harness)
	if harness == "claude" {
		// Set, even to ~/.claude, it moves Claude Code's .claude.json and macOS login, so only a chosen one is written.
		if dir = inherited(v); !added || dir == "" {
			return nil
		}
	}
	return withIdentity(dock, harness, dir)
}

// inherited is what a harness gets for name when its dock doesn't set it.
func inherited(name string) string {
	v, _ := childenv.Lookup(childenv.Base(), name)
	return v
}

func mustRaw(v any) json.RawMessage {
	b, _ := json.Marshal(v)
	return b
}

// printDiff ignores a line that differs only in whitespace.
func printDiff(w io.Writer, before, after []byte) bool {
	a, b := splitLines(before), splitLines(after)
	trim := func(s string) string { return strings.TrimSpace(s) }
	n, m := len(a), len(b)
	lcs := make([][]int, n+1)
	for i := range lcs {
		lcs[i] = make([]int, m+1)
	}
	for i := n - 1; i >= 0; i-- {
		for j := m - 1; j >= 0; j-- {
			if trim(a[i]) == trim(b[j]) {
				lcs[i][j] = lcs[i+1][j+1] + 1
			} else {
				lcs[i][j] = max(lcs[i+1][j], lcs[i][j+1])
			}
		}
	}
	var out []string
	for i, j := 0, 0; i < n || j < m; {
		switch {
		case i < n && j < m && trim(a[i]) == trim(b[j]):
			i++
			j++
		case j < m && (i == n || lcs[i][j+1] >= lcs[i+1][j]):
			out = append(out, "+"+b[j])
			j++
		default:
			out = append(out, "-"+a[i])
			i++
		}
	}
	if len(out) == 0 {
		fmt.Fprintln(w, "No changes.")
		return false
	}
	fmt.Fprintln(w, "Changes to config.json:")
	for _, l := range out {
		fmt.Fprintln(w, l)
	}
	return true
}

func splitLines(b []byte) []string {
	s := strings.TrimRight(string(b), "\n")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\n")
}

var fleetKeyRe = regexp.MustCompile(`^[A-Za-z0-9_-]+$`)
var colorRe = regexp.MustCompile(`^#[0-9A-Fa-f]{6}$`)

var errInputEnded = errors.New("input ended before setup was finished")

func prompt(in *bufio.Reader, w io.Writer, label, def string) (string, error) {
	answer, _, err := promptTyped(in, w, label, def)
	return answer, err
}

// promptTyped also reports whether the person typed the answer rather than taking def.
func promptTyped(in *bufio.Reader, w io.Writer, label, def string) (string, bool, error) {
	if def != "" {
		fmt.Fprintf(w, "%s [%s]: ", label, def)
	} else {
		fmt.Fprintf(w, "%s: ", label)
	}
	line, err := in.ReadString('\n')
	if err != nil && line == "" {
		if errors.Is(err, io.EOF) {
			return "", false, errInputEnded
		}
		return "", false, err
	}
	if line = strings.TrimSpace(line); line != "" {
		return line, true, nil
	}
	return def, false, nil
}

func confirm(in *bufio.Reader, w io.Writer, label string) (bool, error) {
	for {
		a, err := prompt(in, w, label+" [y/N]", "")
		if err != nil {
			return false, err
		}
		switch strings.ToLower(a) {
		case "y", "yes":
			return true, nil
		case "", "n", "no":
			return false, nil
		}
	}
}

func (s *session) ask() error {
	if err := s.askFleets(); err != nil {
		return err
	}
	if err := s.askDefaultFleet(); err != nil {
		return err
	}
	return s.askRemote()
}

func (s *session) askFleets() error {
	in, w := s.reader(), s.io.Out
	fmt.Fprintln(w, "\nAdmiral setup. Press Enter to take the answer in [brackets].")
	taken := s.identityDirsInUse()
	if keys := s.fleets.Keys(); len(keys) > 0 {
		fmt.Fprintf(w, "Fleets in config.json: %s. Give a key to change one or add another; Enter alone finishes.\n", strings.Join(keys, ", "))
	}
	for {
		key, err := s.askKey(in)
		if err != nil {
			return err
		}
		if key == "" {
			return nil
		}
		a, err := s.askFleet(in, key, taken)
		if err != nil {
			return err
		}
		if err := s.merge(key, a); err != nil {
			return err
		}
		more, err := confirm(in, w, "Add another fleet")
		if err != nil {
			return err
		}
		if !more {
			return nil
		}
	}
}

// Enter keeps the stored key (not the shown default), so a re-run answering Enter everywhere changes nothing.
func (s *session) askDefaultFleet() error {
	keys := s.fleets.Keys()
	if len(keys) < 2 {
		return nil
	}
	stored := ""
	if data, err := config.ReadConfig(s.dir); err == nil {
		if top, err := config.ParseObject(data); err == nil {
			if raw, ok := top.Get("default_fleet"); ok {
				_ = json.Unmarshal(raw, &stored)
			}
		}
	}
	shown := keys[0]
	if _, ok := s.fleets.Get(stored); ok && stored != "" {
		shown = stored
	}
	in, w := s.reader(), s.io.Out
	for {
		fmt.Fprintf(w, "Default fleet [%s]: ", shown)
		line, err := in.ReadString('\n')
		if err != nil && line == "" {
			if errors.Is(err, io.EOF) {
				return errInputEnded
			}
			return err
		}
		key := strings.TrimSpace(line)
		if key == "" {
			return nil
		}
		if _, ok := s.fleets.Get(key); ok {
			s.defaultFleet = &key
			return nil
		}
		fmt.Fprintf(w, "No fleet %q; the fleets are %s.\n", key, strings.Join(keys, ", "))
	}
}

func (s *session) askKey(in *bufio.Reader) (string, error) {
	for {
		key, err := prompt(in, s.io.Out, "Fleet key (letters, digits, - and _)", "")
		if err != nil {
			return "", err
		}
		if key == "" || fleetKeyRe.MatchString(key) {
			return key, nil
		}
	}
}

// known holds the defaults of a re-run, so answering every question with Enter
// changes nothing.
type known struct {
	name, color string
	roots       []string
	harnesses   []string
	exe, dir    map[string]string // by harness: executable, identity directory
}

func (s *session) known(key string) known {
	k := known{exe: map[string]string{}, dir: map[string]string{}}
	raw, ok := s.fleets.Get(key)
	if !ok {
		return k
	}
	fleet, err := config.ParseObject(raw)
	if err != nil {
		return k
	}
	str := func(o *config.Object, field string) string {
		var v string
		if r, ok := o.Get(field); ok {
			_ = json.Unmarshal(r, &v)
		}
		return v
	}
	k.name, k.color = str(fleet, "name"), str(fleet, "color")
	r, has := fleet.Get("search_roots")
	k.roots = stringsOf(r, has)
	for _, h := range config.Harnesses() {
		dock, err := dockOf(fleet, h)
		if err != nil {
			continue
		}
		if _, has := fleet.Get(h); !has {
			continue
		}
		k.harnesses = append(k.harnesses, h)
		k.exe[h] = str(dock, "executable")
		if env, err := envOf(dock); err == nil {
			v, _, _ := config.IdentityVar(h)
			k.dir[h] = str(env, v)
		}
	}
	return k
}

func (s *session) askFleet(in *bufio.Reader, key string, taken map[string]string) (*config.Object, error) {
	w := s.io.Out
	have := s.known(key)
	a := config.NewObject()
	defName := strings.ToUpper(key[:1]) + key[1:]
	if have.name != "" {
		defName = have.name
	}
	name, err := prompt(in, w, "Fleet name", defName)
	if err != nil {
		return nil, err
	}
	a.SetValue("name", name)

	next := config.PaletteColor(s.fleets.Len())
	if _, exists := s.fleets.Get(key); exists {
		next = have.color // a fleet without a color keeps the next palette color it is given
	}
	for {
		color, err := prompt(in, w, "Color", next)
		if err != nil {
			return nil, err
		}
		if color == "" {
			break
		}
		if colorRe.MatchString(color) {
			a.SetValue("color", color)
			break
		}
		fmt.Fprintln(w, "A color looks like #RRGGBB.")
	}

	detected := have.harnesses
	if len(detected) == 0 {
		for _, h := range harnessNames {
			if _, ok := s.det.Harness[h]; ok {
				detected = append(detected, h)
			}
		}
	}
	var chosen []string
	for len(chosen) == 0 {
		answer, err := prompt(in, w, "Harnesses (comma-separated)", strings.Join(detected, ","))
		if err != nil {
			return nil, err
		}
		for _, h := range strings.Split(answer, ",") {
			if h = strings.TrimSpace(h); isHarness(h) {
				chosen = append(chosen, h)
			}
		}
	}
	docks := map[string]*config.Object{}
	for _, h := range chosen {
		dock := config.NewObject()
		defExe := s.det.Harness[h]
		if wrapper, ok := s.det.WrapperFor(h, key); ok {
			defExe = wrapper // claude-<key>: the wrapper made for this fleet
		}
		if have.exe[h] != "" {
			defExe = have.exe[h]
		}
		if others := s.det.WrappersOf(h); len(others) > 0 {
			fmt.Fprintf(w, "Wrappers for %s: %s\n", h, strings.Join(others, ", "))
		}
		exe, err := prompt(in, w, "Executable for "+h, defExe)
		if err != nil {
			return nil, err
		}
		if exe != "" {
			dock.SetValue("executable", exe)
		}
		v, def, _ := config.IdentityVar(h)
		stored, has := have.dir[h]
		shell := ""
		if h == "claude" {
			shell = inherited(v)
		}
		suggest := def
		if stored != "" {
			suggest = stored
		} else if h == "claude" && has {
			if shell != "" {
				suggest = shell // the folder it runs on now
			}
		} else if shell != "" && !takenByOther(taken, h, expandTilde(shell, s.det.Home), key) {
			suggest = shell
		} else if s.det.hasIdentity(expandTilde(def+"-"+key, s.det.Home)) && !takenByOther(taken, h, expandTilde(def+"-"+key, s.det.Home), key) {
			suggest = def + "-" + key // the detected ~/.<harness>-<key> made for this fleet
		} else if takenByOther(taken, h, expandTilde(def, s.det.Home), key) {
			suggest = def + "-" + key
		}
		dirAnswer, typed, err := promptTyped(in, w, "Identity directory for "+h, suggest)
		if err != nil {
			return nil, err
		}
		env := config.NewObject()
		// Enter writes no Claude folder for a stored dock without one, nor for the plain default.
		if h != "claude" || typed || stored != "" || (!has && (shell != "" || suggest != def)) {
			env.SetValue(v, dirAnswer)
		}
		fmt.Fprintf(w, "Extra variables for %s (NAME=value lines, blank to finish):\n", h)
		for {
			line, err := prompt(in, w, "  NAME=value", "")
			if err != nil {
				return nil, err
			}
			if line == "" {
				break
			}
			n, val, ok := strings.Cut(line, "=")
			if !ok || n == "" {
				fmt.Fprintln(w, "Write it as NAME=value.")
				continue
			}
			env.SetValue(n, val)
		}
		if env.Len() > 0 {
			dock.Set("env", env.JSON())
		}
		docks[h] = dock
		used := []string{dirAnswer}
		if _, written := env.Get(v); !written && h == "claude" {
			used = append(used, def, shell)
		}
		for _, dir := range used {
			if dir != "" {
				taken[h+"\x00"+expandTilde(dir, s.det.Home)] = key
			}
		}
	}

	if len(s.det.Suggested) > 0 {
		fmt.Fprintln(w, "Folders under your home that hold git checkouts (none is picked for you):")
		for _, p := range s.det.Suggested {
			fmt.Fprintf(w, "  %s\n", p)
		}
	}
	roots := []string{}
	for {
		answer, err := prompt(in, w, "Search roots (comma-separated)", strings.Join(have.roots, ", "))
		if err != nil {
			return nil, err
		}
		roots = roots[:0]
		bad := ""
		for _, r := range strings.Split(answer, ",") {
			if r = strings.TrimSpace(r); r == "" {
				continue
			}
			if r != "~" && !strings.HasPrefix(r, "~/") && !filepath.IsAbs(r) {
				bad = r
			}
			roots = append(roots, r)
		}
		if bad == "" {
			break
		}
		fmt.Fprintf(w, "%q is not an absolute path or one starting with ~/.\n", bad)
	}
	a.SetValue("search_roots", roots)
	for _, h := range chosen {
		a.Set(h, docks[h].JSON())
	}
	return a, nil
}

func expandTilde(p, userHome string) string {
	if p == "~" || strings.HasPrefix(p, "~/") {
		return filepath.Join(userHome, p[1:])
	}
	return filepath.Clean(p)
}

// checkGitBash refuses a Claude fleet this run sets up that could never launch, and warns about the others.
func (s *session) checkGitBash() error {
	cfg, err := config.Parse([]byte(`{"version":1,"fleets":` + string(s.fleets.JSON()) + `}`))
	if err != nil {
		return nil // planning reports it
	}
	for _, f := range cfg.Fleets {
		if err := missingGitBash(f); err != nil {
			if slices.Contains(s.touched, f.Key) {
				return fmt.Errorf("fleet %s: %w", f.Key, err)
			}
			fmt.Fprintf(s.io.Out, "warning: fleet %s: %v\n", f.Key, err)
		}
	}
	return nil
}

func (s *session) identityDirsInUse() map[string]string {
	cfg, err := config.Parse([]byte(`{"version":1,"fleets":` + string(s.fleets.JSON()) + `}`))
	if err != nil {
		return map[string]string{}
	}
	return identityInUse(cfg)
}
