// Package riskaccept holds the engineer's risk acceptances (ADR 0074): the lists, the record and its API.
package riskaccept

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/capabilities"
	"github.com/jbuffin/admiral/internal/config"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/probes"
	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/sessionhost"
)

// ErrIDs refuses an accept that names an unknown id or leaves out a current one.
var ErrIDs = errors.New("riskaccept: those are not the risks to accept")

// FileName is the record's file under $ADMIRAL_HOME.
const FileName = "risk-acceptance.json"

type Risk struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Wording string `json:"wording"`
}

const guardRisk = "guard-unchecked"

var (
	harnesses     = []string{"codex", "copilot"}
	platforms     = []string{"darwin", "windows", "linux"}
	harnessNames  = map[string]string{"codex": "Codex", "copilot": "Copilot"}
	platformNames = map[string]string{"darwin": "Mac", "windows": "Windows", "linux": "Linux"}
)

// table is in the order the lists show; "on" names each harness and platform a risk applies to.
// The linux lists hold the three risks Admiral itself creates, plus Copilot's two and Codex's one whose cause does not depend on the OS, until a Linux probe proves otherwise.
var table = []struct {
	Risk
	on []string
}{
	{Risk{guardRisk, "Admiral's guard doesn't check its calls",
		"On Claude a hook checks every command before it runs and stops the dangerous ones: force pushes, deletes outside the checkout, reading secrets. {H} runs its commands without that check, attended or on autopilot."},
		[]string{"copilot/darwin", "copilot/windows", "copilot/linux", "codex/darwin", "codex/windows", "codex/linux"}},
	{Risk{"writer-no-sandbox", "Writers run without an OS sandbox",
		"A ship or crew boat that writes can change any file your user account can, not only its checkout. On Claude and on Codex on the Mac, the OS keeps it to the checkout."},
		[]string{"copilot/darwin", "copilot/windows", "copilot/linux"}},
	// Codex has a Windows sandbox of its own, so its row says what Admiral leaves to it.
	{Risk{"writer-no-sandbox", "Admiral doesn't make sure writers are sandboxed",
		"Admiral doesn't enable or verify Codex's Windows sandbox. Even with it on, commands in its `unelevated` mode can delete files outside the checkout. Starting Codex in your profile folder can leave lasting write access to AppData. Outside the sandbox, commands have your permissions."},
		[]string{"codex/windows"}},
	{Risk{"codex-reads-home", "Codex's sandbox can read Admiral's home",
		"Codex's Windows sandbox can read Admiral's home, including saved credentials, tokens, chats and logs. Command output reaches the model. Admiral refuses sandboxed callers to its local API. Commands you approve outside the sandbox run with your permissions."},
		[]string{"codex/windows"}},
	{Risk{"readonly-git-output", "A read-only teammate can still write a file",
		"Reviewers and scouts are read-only because of the tools they're given, not a sandbox. `git log --output=<file>` gets through that list and writes the file."},
		[]string{"copilot/darwin", "copilot/linux"}},
	{Risk{"readonly-codex-rules", "Your Codex allow rules run outside a read-only boat",
		"Read-only crew boats run without `--ignore-rules`, so a command an allow rule in ~/.codex/rules covers runs outside the read-only sandbox, with your permissions."},
		[]string{"codex/darwin", "codex/windows", "codex/linux"}},
	{Risk{"advisor-not-consulted", "The advisor isn't consulted",
		"Under autopilot, a Claude ship asks the advisor before it takes the default on a low-stakes call. A {H} ship takes the default on its own. High-stakes calls still come to your Inbox."},
		[]string{"copilot/darwin", "copilot/windows", "copilot/linux", "codex/darwin", "codex/windows", "codex/linux"}},
	{Risk{"role-is-label", "A crew member's role is only a label",
		"Launching a boat as a reviewer doesn't make it read-only. Read-only comes only from the flags its launcher passes."},
		[]string{"copilot/darwin", "copilot/windows", "copilot/linux", "codex/darwin", "codex/windows", "codex/linux"}},
}

// Risks is the full list for a harness on a platform; none for a harness or platform that has no list.
func Risks(harness, platform string) []Risk {
	var out []Risk
	for _, r := range table {
		if slices.Contains(r.on, harness+"/"+platform) {
			r.Wording = strings.ReplaceAll(r.Wording, "{H}", harnessNames[harness])
			out = append(out, r.Risk)
		}
	}
	return out
}

var semver = regexp.MustCompile(`\d+\.\d+\.\d+(-[0-9A-Za-z-]+(\.[0-9A-Za-z-]+)*)?`)

// Semver is the bare version in a harness's version line, or "" when it holds none.
func Semver(line string) string { return semver.FindString(line) }

type Record struct {
	IDs     []string  `json:"ids"`
	Version string    `json:"version"`
	Date    time.Time `json:"date"`
}

// State is where one fleet, harness and platform stand. Risks is the current list.
type State struct {
	Risks  []Risk   `json:"risks"`
	Record *Record  `json:"record"`
	Counts bool     `json:"counts"`
	New    []string `json:"new"`
}

// Store is the record under Home, read fresh on every call. A nil Now is time.Now; a nil Proven reads the guard probe's result under Home.
type Store struct {
	Home   string
	Now    func() time.Time
	Proven func(fleet, harness string) bool
}

type entryRecord struct {
	Fleet    string `json:"fleet"`
	Harness  string `json:"harness"`
	Platform string `json:"platform"`
	Record
}

func (r *entryRecord) is(fleet, harness, platform string) bool {
	return r.Fleet == fleet && r.Harness == harness && r.Platform == platform
}

type file struct {
	Records []entryRecord `json:"records"`
	// CopilotVersions is the version each fleet's newest Copilot ship was seen running.
	CopilotVersions map[string]seenVersion `json:"copilot_versions,omitempty"`
}

// seenVersion is a version with the launch stamp of the ship it came from, so an older ship never replaces it.
type seenVersion struct {
	Version  string `json:"version"`
	Launched string `json:"launched"`
}

// State answers a corrupt or unreadable file as nothing accepted, with the error.
func (s *Store) State(fleet, harness, platform string) (State, error) {
	f, err := s.load()
	return s.state(f, fleet, harness, platform), err
}

func (s *Store) current(fleet, harness, platform string) []Risk {
	risks := Risks(harness, platform)
	proven := s.Proven
	if proven == nil {
		// Not autopilotgate.Proven: that package imports this one.
		proven = func(fleet, harness string) bool {
			return slices.Contains(probes.GuardHarnesses(), harness) && capabilities.Open(s.Home).Proven(fleet, harness, capabilities.AutopilotGuard)
		}
	}
	if len(risks) > 0 && proven(fleet, harness) {
		risks = slices.DeleteFunc(risks, func(r Risk) bool { return r.ID == guardRisk })
	}
	return risks
}

func (s *Store) state(f *file, fleet, harness, platform string) State {
	st := State{Risks: s.current(fleet, harness, platform), New: []string{}}
	if st.Risks == nil {
		st.Risks = []Risk{}
	}
	for _, r := range f.Records {
		if r.is(fleet, harness, platform) {
			st.Record = &r.Record
		}
	}
	for _, r := range st.Risks {
		if st.Record == nil || !slices.Contains(st.Record.IDs, r.ID) {
			st.New = append(st.New, r.ID)
		}
	}
	st.Counts = len(st.New) == 0
	return st
}

// Accept replaces the record with ids, which must cover the current list and name nothing off the full one.
func (s *Store) Accept(fleet, harness, platform string, ids []string, version string) (State, error) {
	var keep []string
	for _, r := range Risks(harness, platform) {
		if slices.Contains(ids, r.ID) {
			keep = append(keep, r.ID)
		}
	}
	unknown := slices.ContainsFunc(ids, func(id string) bool { return !slices.Contains(keep, id) })
	missing := slices.ContainsFunc(s.current(fleet, harness, platform), func(r Risk) bool { return !slices.Contains(keep, r.ID) })
	if unknown || missing || len(keep) == 0 {
		return State{}, ErrIDs
	}
	now := s.Now
	if now == nil {
		now = time.Now
	}
	var st State
	err := s.update(func(f *file) {
		f.drop(fleet, harness, platform)
		f.Records = append(f.Records, entryRecord{fleet, harness, platform, Record{IDs: keep, Version: version, Date: now().UTC()}})
		st = s.state(f, fleet, harness, platform)
	})
	return st, err
}

func (f *file) drop(fleet, harness, platform string) {
	f.Records = slices.DeleteFunc(f.Records, func(r entryRecord) bool { return r.is(fleet, harness, platform) })
}

// Withdraw deletes the record, so every current risk asks again.
func (s *Store) Withdraw(fleet, harness, platform string) error {
	return s.update(func(f *file) { f.drop(fleet, harness, platform) })
}

// SeeShips keeps the Copilot version of each fleet's newest Copilot ship, which outlives the ship.
func (s *Store) SeeShips(ships []sessionhost.Session) error {
	seen := map[string]seenVersion{}
	for _, sh := range ships {
		v, fleet, launched := Semver(sh.Options[sessionhost.OptCopilotVersion]), sh.Options["fleet"], sh.Options["launched"]
		if v == "" || !sh.IsShip() || sh.Options["harness"] != "copilot" || launched < seen[fleet].Launched {
			continue
		}
		seen[fleet] = seenVersion{v, launched}
	}
	if len(seen) == 0 {
		return nil
	}
	f, err := s.load()
	if err == nil && !f.newer(seen) {
		return nil
	}
	return s.update(func(f *file) {
		if f.CopilotVersions == nil {
			f.CopilotVersions = map[string]seenVersion{}
		}
		for fleet, v := range seen {
			if cur, ok := f.CopilotVersions[fleet]; !ok || v.Launched > cur.Launched {
				f.CopilotVersions[fleet] = v
			}
		}
	})
}

// newer reports whether any of seen is from a ship launched after the one the file holds, or from a fleet it has none for.
func (f *file) newer(seen map[string]seenVersion) bool {
	for fleet, v := range seen {
		if cur, ok := f.CopilotVersions[fleet]; !ok || v.Launched > cur.Launched {
			return true
		}
	}
	return false
}

// versionTimeout bounds asking a harness for its version while the engineer waits.
const versionTimeout = 10 * time.Second

// Version is the version a record for the fleet's harness keeps, "" when it can't be told. A Copilot ship's own
// version wins; else the one detected for the fleet, asked of the harness when none is recorded.
func (s *Store) Version(ctx context.Context, fleet config.Fleet, harness string) string {
	if harness == "copilot" {
		f, _ := s.load()
		if v := f.CopilotVersions[fleet.Key].Version; v != "" {
			return v
		}
	}
	line, _, _ := capabilities.Open(s.Home).Version(fleet.Key, harness)
	if line == "" {
		line, _ = capabilities.DetectVersion(ctx, fleet, harness, versionTimeout)
	}
	return Semver(line)
}

func (s *Store) path() string { return filepath.Join(s.Home, FileName) }

// corruptError is a file that is there and readable but is not a record.
type corruptError struct{ err error }

func (e corruptError) Error() string { return e.err.Error() }
func (e corruptError) Unwrap() error { return e.err }

// load reads the file; a missing one is empty, a corrupt or unreadable one is empty and an error.
func (s *Store) load() (*file, error) {
	raw, err := savefile.ReadFile(s.path())
	if errors.Is(err, fs.ErrNotExist) {
		return &file{}, nil
	}
	if err != nil {
		return &file{}, err
	}
	var f file
	if err := json.Unmarshal(raw, &f); err != nil {
		return &file{}, corruptError{fmt.Errorf("%s is corrupt: %w", s.path(), err)}
	}
	return &f, nil
}

// update re-reads the file under the lock, applies change and writes it back.
func (s *Store) update(change func(*file)) error {
	if err := os.MkdirAll(s.Home, 0o700); err != nil {
		return err
	}
	lock, err := os.OpenFile(s.path()+".lock", os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer lock.Close()
	unlock, err := fsguard.Lock(lock)
	if err != nil {
		return err
	}
	defer unlock()

	f, err := s.load()
	if err != nil {
		var bad corruptError
		if !errors.As(err, &bad) {
			return err // a read error says nothing about the file's content
		}
		// The bad file is kept for the engineer.
		if err := os.Rename(s.path(), s.path()+".bad"); err != nil {
			return err
		}
	}
	change(f)
	return s.write(f)
}

func (s *Store) write(f *file) error {
	raw, err := json.MarshalIndent(f, "", "  ")
	if err != nil {
		return err
	}
	return savefile.Write(s.path(), append(raw, '\n'), savefile.Options{Sync: true})
}
