package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jbuffin/admiral/internal/fsnotify"
	"github.com/jbuffin/admiral/internal/savefile"
	"github.com/jbuffin/admiral/internal/standing"
)

const FileName = "config.json"

// reloadDelay lets an editor finish its write-and-rename before we read.
const reloadDelay = 100 * time.Millisecond

type Manager struct {
	// RoutineNamer returns a fleet's routine-name lookup for its Limit sentences; wired by the server.
	RoutineNamer func(fleet string) standing.RoutineNamer

	path    string
	watcher *fsnotify.Watcher
	done    chan struct{}

	edit    sync.Mutex // serializes a fleet edit's read-modify-write; held across the file write, so never with mu
	load    sync.Mutex // held from a reload's read to its store, so an earlier read never lands over a later one
	mu      sync.Mutex
	cur     *Config
	probe   ChatProbe     // wired by the server; every reload carries it onto the new config
	models  HarnessModels // wired by the server; carried like probe
	devMode DeveloperMode // wired on a Windows station; carried like probe
	repos   RepoLookup    // wired by the server; checks a saved repo allowlist
	errMsg  string        // empty when the file is fine
	existed bool          // the file has been seen; a later absence is an error
	watched map[string]bool
	target  string // base name of the resolved file, when config.json is a symlink
	subs    map[chan struct{}]struct{}
}

// Open does not fail on an invalid or missing file: that shows up in View.
func Open(dir string) (*Manager, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("watch %s: %w", dir, err)
	}
	m := &Manager{
		path:    filepath.Join(dir, FileName),
		watcher: w,
		done:    make(chan struct{}),
		watched: map[string]bool{},
		subs:    map[chan struct{}]struct{}{},
		cur:     defaultConfig(),
	}
	m.reload()
	go m.watch()
	return m, nil
}

func (m *Manager) Close() {
	_ = m.watcher.Close()
	<-m.done
}

// Current is a copy; callers may change it freely.
func (m *Manager) Current() *Config {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.cur.clone()
}

// SetDefaultFleet reloads before it returns.
func (m *Manager) SetDefaultFleet(key string) error {
	if err := SetDefaultFleet(filepath.Dir(m.path), key); err != nil {
		return err
	}
	m.reload()
	return nil
}

// SetHomeStation reloads before it returns.
func (m *Manager) SetHomeStation(stationID string) error {
	if err := SetHomeStation(filepath.Dir(m.path), stationID); err != nil {
		return err
	}
	m.reload()
	return nil
}

// SetShipCaps reloads before it returns.
func (m *Manager) SetShipCaps(maxShips, campaignMaxShips int) error {
	if err := SetShipCaps(filepath.Dir(m.path), maxShips, campaignMaxShips); err != nil {
		return err
	}
	m.reload()
	return nil
}

// SetRemote reloads before it returns.
func (m *Manager) SetRemote(r Remote) error {
	if err := SetRemote(filepath.Dir(m.path), r); err != nil {
		return err
	}
	m.reload()
	return nil
}

// SetSources reloads before it returns, and refuses a value the parser would
// refuse, so a bad write never leaves the file invalid.
func (m *Manager) SetSources(sources json.RawMessage) error {
	if _, err := parseSources(sources); err != nil {
		return err
	}
	if err := SetSources(filepath.Dir(m.path), sources); err != nil {
		return err
	}
	m.reload()
	return nil
}

// RepoLookup lists the owner/name identities of the repos a fleet's search roots find.
type RepoLookup func(fleet string) []string

// SetRepoLookup wires the repo finder into the save-time check of a Limit repo allowlist; nil checks nothing.
// Parsing never uses it, so a moved checkout cannot take the config down.
func (m *Manager) SetRepoLookup(l RepoLookup) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.repos = l
}

// SetFleetFields reloads before it returns, so the next View already carries the change.
func (m *Manager) SetFleetFields(key string, f FleetFields) error {
	m.edit.Lock()
	defer m.edit.Unlock()
	m.mu.Lock()
	repos := m.repos
	m.mu.Unlock()
	if err := editFleet(filepath.Dir(m.path), key, f, m.Current(), repos); err != nil {
		return err
	}
	m.reload()
	return nil
}

// SetMergeMethod saves the merge method for one repo of a fleet, replacing an entry that differs only by case; an empty method
// removes it. It reloads before it returns.
func (m *Manager) SetMergeMethod(fleet, repo, method string) error {
	if !ValidRepoRef(repo) {
		return fmt.Errorf("%q is not <owner>/<name>", repo)
	}
	if method != "" && !ValidMergeMethod(method) {
		return fmt.Errorf("%q is not merge, squash or rebase", method)
	}
	m.edit.Lock()
	defer m.edit.Unlock()
	err := rewriteFleet(filepath.Dir(m.path), fleet, func(_, f *Object) error {
		saved := NewObject()
		if raw, ok := f.Get("merge_methods"); ok {
			var err error
			if saved, err = ParseObject(raw); err != nil {
				return fmt.Errorf("%w: %w", ErrConflict, err)
			}
		}
		for _, k := range saved.Keys() {
			if strings.EqualFold(k, repo) {
				saved.Delete(k)
			}
		}
		if method != "" {
			saved.Set(repo, json.RawMessage(strconv.Quote(method)))
		}
		if saved.Len() == 0 {
			f.Delete("merge_methods")
		} else {
			f.Set("merge_methods", saved.JSON())
		}
		return nil
	})
	if err != nil {
		return err
	}
	m.reload()
	return nil
}

// AppendSkip adds entry to a fleet's skip list ("senders" or "dedupe_keys") unless it is there, reading the list under the edit lock
// so a racing save cannot drop it. It says whether the entry was added.
func (m *Manager) AppendSkip(key, list string, entry standing.Scoped) (bool, error) {
	m.edit.Lock()
	defer m.edit.Unlock()
	f, ok := m.Current().Fleet(key)
	if !ok {
		return false, fmt.Errorf("no such fleet %q", key)
	}
	var have []standing.Scoped
	switch list {
	case "senders":
		have = f.Limits.Skip.Senders
	case "dedupe_keys":
		have = f.Limits.Skip.DedupeKeys
	default:
		return false, fmt.Errorf("no skip list %q", list)
	}
	if slices.Contains(have, entry) {
		return false, nil
	}
	raw, err := json.Marshal(map[string]any{list: append(slices.Clone(have), entry)})
	if err != nil {
		return false, err
	}
	m.mu.Lock()
	repos := m.repos
	m.mu.Unlock()
	if err := editFleet(filepath.Dir(m.path), key, FleetFields{Limits: map[string]json.RawMessage{"skip": raw}}, m.Current(), repos); err != nil {
		return false, err
	}
	m.reload()
	return true, nil
}

// Subscribe fires after every reload, whether or not anything changed.
// Notifications coalesce; call View or Current for the state.
func (m *Manager) Subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	m.mu.Lock()
	m.subs[ch] = struct{}{}
	m.mu.Unlock()
	return ch, func() {
		m.mu.Lock()
		delete(m.subs, ch)
		m.mu.Unlock()
	}
}

func (m *Manager) watch() {
	defer close(m.done)
	timer := time.NewTimer(time.Hour)
	timer.Stop()
	for {
		select {
		case ev, ok := <-m.watcher.Events:
			if !ok {
				return
			}
			if m.relevant(ev.Name) {
				timer.Reset(reloadDelay)
			}
		case <-m.watcher.Errors:
			// Nothing to do; the next event reloads.
		case <-timer.C:
			m.reload()
		}
	}
}

func (m *Manager) relevant(name string) bool {
	base := filepath.Base(name)
	m.mu.Lock()
	defer m.mu.Unlock()
	return base == FileName || (m.target != "" && base == m.target)
}

// Reload reads the file now, for a caller that just wrote it behind the watcher's delay.
func (m *Manager) Reload() { m.reload() }

// reload keeps the last good config on any failure.
func (m *Manager) reload() {
	m.load.Lock()
	defer m.load.Unlock()
	data, err := savefile.ReadFile(m.path)
	m.syncWatches()

	m.mu.Lock()
	switch {
	case errors.Is(err, fs.ErrNotExist):
		if m.existed {
			m.errMsg = "file not found"
		}
	case err != nil:
		m.errMsg = err.Error()
		m.existed = true
	default:
		m.existed = true
		if cfg, perr := Parse(data); perr != nil {
			m.errMsg = perr.Error()
		} else {
			cfg.ChatProbe = m.probe
			cfg.HarnessModels = m.models
			cfg.DeveloperMode = m.devMode
			m.cur, m.errMsg = cfg, ""
		}
	}
	m.mu.Unlock()
	m.notify()
}

// notify wakes every subscriber; one that has not read its last wake keeps it.
func (m *Manager) notify() {
	m.mu.Lock()
	var subs []chan struct{}
	for ch := range m.subs {
		subs = append(subs, ch)
	}
	m.mu.Unlock()

	for _, ch := range subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

// syncWatches also watches a symlink target's directory, since edits there never touch ours.
func (m *Manager) syncWatches() {
	want := map[string]bool{filepath.Dir(m.path): true}
	target := ""
	if resolved := resolveLink(m.path); resolved != m.path {
		want[filepath.Dir(resolved)] = true
		target = filepath.Base(resolved)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.target = target
	for dir := range m.watched {
		if !want[dir] {
			_ = m.watcher.Remove(dir)
			delete(m.watched, dir)
		}
	}
	for dir := range want {
		if !m.watched[dir] && m.watcher.Add(dir) == nil {
			m.watched[dir] = true
		}
	}
}

// resolveLink follows the links by hand when the target is gone, so the
// directory it will come back in stays watched.
func resolveLink(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	for range 10 {
		dest, err := os.Readlink(path)
		if err != nil {
			break
		}
		if !filepath.IsAbs(dest) {
			dest = filepath.Join(filepath.Dir(path), dest)
		}
		path = dest
	}
	return path
}
