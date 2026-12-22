// Package state holds what Admiral remembers besides config and tmux, in $ADMIRAL_HOME/state.json.
package state

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"
)

const FileName = "state.json"

const Version = 1

const settle = time.Second

// Position is in fractions 0–1 of the open water.
type Position struct {
	X float64 `json:"x"`
	Y float64 `json:"y"`
}

type file struct {
	Version   int                  `json:"version"`
	Positions map[string]Position  `json:"positions"`              // by tmux session
	LastDirs  map[string]string    `json:"last_dirs"`              // by DockKey
	DirsUsed  map[string]time.Time `json:"dirs_used"`              // by directory
	Kept      map[string]KeptShip  `json:"kept_inboxes,omitempty"` // by tmux session
	// Optional, so Version stays 1.
	Resumes map[string]Resume `json:"resume_orders,omitempty"`
	// Here and not a tmux option, which any ship can set. A moored ship has no session and keeps it, so KeepShips prunes it, not Keep.
	AutoMerge map[string]bool `json:"auto_merge,omitempty"` // by tmux session
	// When this server first launched each session's ship; the tmux stamp is one a ship can rewrite.
	FirstLaunches map[string]time.Time `json:"first_launches,omitempty"`
	// The commitment key each session's ship was launched with; the tmux option is one a ship can rewrite.
	CommitmentKeys map[string]string `json:"commitment_keys,omitempty"`
	// The PR and stack URLs the server launched or ordered each session's ship on; auto-merge leaves them.
	LaunchedOn map[string][]string `json:"launched_on,omitempty"`
	// The Codex thread each session's own app-server reported; a pane can rewrite its options but not this.
	CodexThreads map[string]codexThread `json:"codex_threads,omitempty"`
	// Keyed per claim, so a second launch of one order never overwrites the first's.
	SentOrders         map[string]SentOrder           `json:"sent_orders,omitempty"`
	AdmiralBotMessages map[string][]AdmiralBotMessage `json:"admiralbot_messages,omitempty"` // by tmux session
	// Outlives its ship, so ForgetShip and KeepShips leave it and PruneBuildRecords drops it.
	BuildRecords map[string]BuildRecord `json:"build_records,omitempty"` // by session and first launch
}

// SentOrder is an order launched on another station, held until that station's ship for it ends.
type SentOrder struct {
	Source      string    `json:"source"`
	OrderID     string    `json:"order_id"`
	Station     string    `json:"station"`
	StationName string    `json:"station_name"`
	Session     string    `json:"session,omitempty"`
	Seen        bool      `json:"seen,omitempty"`
	At          time.Time `json:"at"` // when the call to the station last ended, or was made
	Stack       bool      `json:"stack,omitempty"`
	Told        bool      `json:"told,omitempty"` // the source was told it launched
}

// Text outlives the report's deletion and a restart. Once typed (or finished for good) Done is
// set and Text dropped, and the entry stays so the same report never resumes twice.
type Resume struct {
	Session string `json:"session"`
	Text    string `json:"text,omitempty"`
	Done    bool   `json:"done,omitempty"`
}

// KeptShip is a ship that sailed off with an unanswered inbox item: enough to name it in the
// inbox and find its dock for gh once the tmux session is gone.
type KeptShip struct {
	Name       string `json:"name"`
	Fleet      string `json:"fleet"`
	FleetName  string `json:"fleet_name,omitempty"`
	FleetColor string `json:"fleet_color,omitempty"`
	Harness    string `json:"harness"`
}

func DockKey(fleet, harness string) string { return fleet + "/" + harness }

type Store struct {
	path string

	mu    sync.Mutex
	data  file
	timer *time.Timer
	// When each LaunchedOn URL was last added, in this process only, so a reset can keep what came after its mark.
	seq   uint64
	added map[string]map[string]uint64 // by session, then URL

	flushMu sync.Mutex // one write at a time, so an older snapshot never lands last
	closed  bool       // under flushMu: once set, the settle timer writes nothing
}

// A file that is corrupt or has another version is moved to state.json.bad and the store starts empty.
func Open(dir string) (*Store, error) {
	s := &Store{path: filepath.Join(dir, FileName), data: file{Version: Version,
		Positions: map[string]Position{}, LastDirs: map[string]string{}, DirsUsed: map[string]time.Time{}}}
	raw, err := os.ReadFile(s.path)
	if errors.Is(err, fs.ErrNotExist) {
		return s, nil
	}
	if err != nil {
		return nil, err
	}
	var f file
	if json.Unmarshal(raw, &f) != nil || f.Version != Version {
		if err := os.Rename(s.path, s.path+".bad"); err != nil {
			return nil, err
		}
		return s, nil
	}
	if f.Positions != nil {
		s.data.Positions = f.Positions
	}
	if f.LastDirs != nil {
		s.data.LastDirs = f.LastDirs
	}
	if f.DirsUsed != nil {
		s.data.DirsUsed = f.DirsUsed
	}
	if f.Kept != nil {
		s.data.Kept = f.Kept
	}
	s.data.AutoMerge = f.AutoMerge
	s.data.FirstLaunches = f.FirstLaunches
	s.data.CommitmentKeys = f.CommitmentKeys
	s.data.LaunchedOn = f.LaunchedOn
	s.data.CodexThreads = f.CodexThreads
	s.data.SentOrders = f.SentOrders
	s.data.AdmiralBotMessages = f.AdmiralBotMessages
	s.data.BuildRecords = f.BuildRecords
	if f.Resumes != nil {
		s.data.Resumes = f.Resumes
	}
	return s, nil
}

type codexThread struct {
	Launched string `json:"launched"`
	Thread   string `json:"thread"`
}

// CodexThread is the Codex thread recorded for the ship launched at launched.
func (s *Store) CodexThread(session, launched string) (string, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	// A relaunch resets the launched stamp, so the record reads as none until the observer reconnects.
	t, ok := s.data.CodexThreads[session]
	if !ok || t.Launched != launched {
		return "", false
	}
	return t.Thread, true
}

// SetCodexThread records the ship's Codex thread and writes the file now.
func (s *Store) SetCodexThread(session, launched, thread string) error {
	t := codexThread{Launched: launched, Thread: thread}
	s.mu.Lock()
	if s.data.CodexThreads[session] == t {
		s.mu.Unlock()
		return nil
	}
	if s.data.CodexThreads == nil {
		s.data.CodexThreads = map[string]codexThread{}
	}
	s.data.CodexThreads[session] = t
	s.mu.Unlock()
	return s.Flush()
}

// KeepInbox writes the file now: a lost record would let a new launch reuse the name and clear the inbox.
func (s *Store) KeepInbox(session string, k KeptShip) error {
	s.mu.Lock()
	if s.data.Kept == nil {
		s.data.Kept = map[string]KeptShip{}
	}
	s.data.Kept[session] = k
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) KeptInbox(session string) (KeptShip, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k, ok := s.data.Kept[session]
	return k, ok
}

func (s *Store) KeptInboxes() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]string, 0, len(s.data.Kept))
	for session := range s.data.Kept {
		out = append(out, session)
	}
	return out
}

func (s *Store) DropInbox(session string) error {
	s.mu.Lock()
	_, ok := s.data.Kept[session]
	delete(s.data.Kept, session)
	s.mu.Unlock()
	if !ok {
		return nil
	}
	return s.Flush()
}

func (s *Store) AutoMerge(session string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.AutoMerge[session]
}

// SetAutoMerge writes the file now, so a restart cannot bring back a switch the engineer turned off.
func (s *Store) SetAutoMerge(session string, on bool) error {
	s.mu.Lock()
	if s.data.AutoMerge[session] == on {
		s.mu.Unlock()
		return nil
	}
	if s.data.AutoMerge == nil {
		s.data.AutoMerge = map[string]bool{}
	}
	if on {
		s.data.AutoMerge[session] = true
	} else {
		delete(s.data.AutoMerge, session)
	}
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) FirstLaunch(session string) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at, ok := s.data.FirstLaunches[session]
	return at, ok
}

func (s *Store) SetFirstLaunch(session string, at time.Time) error {
	s.mu.Lock()
	if s.data.FirstLaunches == nil {
		s.data.FirstLaunches = map[string]time.Time{}
	}
	s.data.FirstLaunches[session] = at
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) CommitmentKey(session string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.CommitmentKeys[session]
}

func (s *Store) SetCommitmentKey(session, key string) error {
	s.mu.Lock()
	if s.data.CommitmentKeys[session] == key {
		s.mu.Unlock()
		return nil
	}
	if s.data.CommitmentKeys == nil {
		s.data.CommitmentKeys = map[string]string{}
	}
	if key != "" {
		s.data.CommitmentKeys[session] = key
	} else {
		delete(s.data.CommitmentKeys, session)
	}
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) LaunchedOn(session string) []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.data.LaunchedOn[session])
}

// AddLaunchedOn never removes, and writes the file only when something is new.
func (s *Store) AddLaunchedOn(session string, urls ...string) error {
	s.mu.Lock()
	s.stampLaunchedOn(session, urls)
	was := s.data.LaunchedOn[session]
	now := union(slices.Clone(was), urls)
	if len(now) == len(was) {
		s.mu.Unlock()
		return nil
	}
	s.setLaunchedOn(session, now)
	s.mu.Unlock()
	return s.Flush()
}

// ResetLaunchedOn replaces the record, so a reused name inherits nothing.
func (s *Store) ResetLaunchedOn(session string, urls []string) error {
	return s.ResetLaunchedOnSince(session, urls, math.MaxUint64)
}

// LaunchedOnMark is taken before a launch, for its ResetLaunchedOnSince.
func (s *Store) LaunchedOnMark() uint64 {
	if s == nil { // a launch that is refused needs no store
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.seq
}

// ResetLaunchedOnSince is ResetLaunchedOn that also keeps what was added after mark.
func (s *Store) ResetLaunchedOnSince(session string, urls []string, mark uint64) error {
	s.mu.Lock()
	now := union(nil, urls)
	for _, u := range s.data.LaunchedOn[session] {
		if s.added[session][u] > mark {
			now = union(now, []string{u})
		}
	}
	s.setLaunchedOn(session, now)
	s.mu.Unlock()
	return s.Flush()
}

// Stamps a URL already on the record too: a reused name's old entry can be added again for the new ship.
func (s *Store) stampLaunchedOn(session string, urls []string) {
	if s.added == nil {
		s.added = map[string]map[string]uint64{}
	}
	if s.added[session] == nil {
		s.added[session] = map[string]uint64{}
	}
	s.seq++
	for _, u := range urls {
		s.added[session][u] = s.seq
	}
}

func (s *Store) setLaunchedOn(session string, urls []string) {
	if len(urls) == 0 {
		delete(s.data.LaunchedOn, session)
		return
	}
	if s.data.LaunchedOn == nil {
		s.data.LaunchedOn = map[string][]string{}
	}
	s.data.LaunchedOn[session] = urls
}

func union(into, urls []string) []string {
	for _, u := range urls {
		if u != "" && !slices.Contains(into, u) {
			into = append(into, u)
		}
	}
	return into
}

func (s *Store) SentOrders() map[string]SentOrder {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.data.SentOrders)
}

// SetSentOrder writes the file now: a lost record would let a restart launch the order twice.
func (s *Store) SetSentOrder(id string, o SentOrder) error {
	s.mu.Lock()
	if s.data.SentOrders == nil {
		s.data.SentOrders = map[string]SentOrder{}
	}
	s.data.SentOrders[id] = o
	s.mu.Unlock()
	return s.Flush()
}

func (s *Store) DropSentOrder(id string) error {
	s.mu.Lock()
	delete(s.data.SentOrders, id)
	s.mu.Unlock()
	return s.Flush()
}

// QueueResume ignores a known key, pending or done, and writes the file now: the report may be
// deleted right after.
func (s *Store) QueueResume(key, session, text string) (bool, error) {
	s.mu.Lock()
	if _, seen := s.data.Resumes[key]; seen {
		s.mu.Unlock()
		return false, nil
	}
	if s.data.Resumes == nil {
		s.data.Resumes = map[string]Resume{}
	}
	s.data.Resumes[key] = Resume{Session: session, Text: text}
	s.mu.Unlock()
	return true, s.Flush()
}

func (s *Store) PendingResumes() map[string]Resume {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := map[string]Resume{}
	for k, r := range s.data.Resumes {
		if !r.Done {
			out[k] = r
		}
	}
	return out
}

func (s *Store) FinishResume(key string) error {
	s.mu.Lock()
	r, ok := s.data.Resumes[key]
	if ok {
		s.data.Resumes[key] = Resume{Session: r.Session, Done: true}
	}
	s.mu.Unlock()
	if !ok {
		return nil
	}
	return s.Flush()
}

// KeepResumes drops done entries of sessions with no report, so a name drawn again starts clean.
func (s *Store) KeepResumes(withReport map[string]bool) {
	s.mu.Lock()
	changed := false
	for k, r := range s.data.Resumes {
		if r.Done && !withReport[r.Session] {
			delete(s.data.Resumes, k)
			changed = true
		}
	}
	s.mu.Unlock()
	if changed {
		_ = s.Flush()
	}
}

func (s *Store) Position(session string) (Position, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	p, ok := s.data.Positions[session]
	return p, ok
}

func (s *Store) SetPosition(session string, p Position) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.Positions[session] = p
	s.changed()
}

func (s *Store) Keep(sessions map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.data.Positions {
		if !sessions[name] {
			delete(s.data.Positions, name)
			s.changed()
		}
	}
}

// KeepShips forgets the per-ship entries of every ship not in ships, which must name moored ones too.
func (s *Store) KeepShips(ships map[string]bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for name := range s.data.AutoMerge {
		if !ships[name] {
			s.forgetShip(name)
		}
	}
	for name := range s.data.FirstLaunches {
		if !ships[name] {
			s.forgetShip(name)
		}
	}
	for name := range s.data.CommitmentKeys {
		if !ships[name] {
			s.forgetShip(name)
		}
	}
	for name := range s.data.LaunchedOn {
		if !ships[name] {
			s.forgetShip(name)
		}
	}
	for name := range s.data.CodexThreads {
		if !ships[name] {
			s.forgetShip(name)
		}
	}
}

// ForgetShip drops the per-ship entries of a ship that is over.
func (s *Store) ForgetShip(session string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.forgetShip(session)
}

func (s *Store) forgetShip(session string) {
	_, auto := s.data.AutoMerge[session]
	_, first := s.data.FirstLaunches[session]
	_, key := s.data.CommitmentKeys[session]
	_, launched := s.data.LaunchedOn[session]
	_, thread := s.data.CodexThreads[session]
	if !auto && !first && !key && !launched && !thread {
		return
	}
	delete(s.data.AutoMerge, session)
	delete(s.data.FirstLaunches, session)
	delete(s.data.CommitmentKeys, session)
	delete(s.data.LaunchedOn, session)
	delete(s.data.CodexThreads, session)
	delete(s.added, session)
	s.changed()
}

func (s *Store) LastDir(fleet, harness string) string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.data.LastDirs[DockKey(fleet, harness)]
}

// SetLastDir also records that dir was used now, on any dock.
func (s *Store) SetLastDir(fleet, harness, dir string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.data.LastDirs[DockKey(fleet, harness)] = dir
	s.data.DirsUsed[dir] = time.Now()
	s.changed()
}

// DirsUsed is when each directory was last launched into, under the spelling it was launched with.
func (s *Store) DirsUsed() map[string]time.Time {
	s.mu.Lock()
	defer s.mu.Unlock()
	return maps.Clone(s.data.DirsUsed)
}

// Every change pushes the write back, so a burst makes one.
func (s *Store) changed() {
	if s.timer == nil {
		s.timer = time.AfterFunc(settle, func() { _ = s.flush(false) })
		return
	}
	s.timer.Reset(settle)
}

func (s *Store) Flush() error { return s.flush(false) }

// Close writes what the store holds now and stops the pending write, so nothing reaches the file after it returns.
func (s *Store) Close() error { return s.flush(true) }

func (s *Store) flush(closing bool) error {
	s.flushMu.Lock()
	defer s.flushMu.Unlock()
	if s.closed {
		return nil
	}
	if closing {
		s.closed = true
		s.mu.Lock()
		if s.timer != nil {
			s.timer.Stop()
		}
		s.mu.Unlock()
	}
	s.mu.Lock()
	raw, err := json.MarshalIndent(s.data, "", "  ")
	s.mu.Unlock()
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.path), FileName+".tmp*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(append(raw, '\n'))
	if werr == nil {
		werr = tmp.Sync() // on disk before the rename makes it the file
	}
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Chmod(tmp.Name(), 0o600); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return os.Rename(tmp.Name(), s.path)
}
