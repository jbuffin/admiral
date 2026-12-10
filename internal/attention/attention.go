// Package attention works out what waits on the engineer and serves the count on the WebSocket.
package attention

import (
	"bytes"
	"encoding/hex"
	"encoding/json"
	"log"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"

	"github.com/jbuffin/admiral/internal/inbox"
	"github.com/jbuffin/admiral/internal/server"
	"github.com/jbuffin/admiral/internal/ships"
)

// Count is how many things wait on the engineer across every fleet: inbox items other than notices,
// ships stopped for you, waiting crew boats, ready-to-merge ships and re-review ships. A stop counts
// whether or not it was seen; a ready-to-merge ship drops once seen.
func Count(shipList []ships.Ship, items []inbox.Item) int {
	return len(counted(shipList, items))
}

// counted is one element per counted entry: the keys that name it, none while they cannot be told. Viewed state is kept by key.
func counted(shipList []ships.Ship, items []inbox.Item) [][]string {
	var out [][]string
	for _, it := range items {
		if it.Kind != inbox.KindNotice {
			out = append(out, []string{"item:" + it.Session + "/" + it.ID})
		}
	}
	for _, s := range shipList {
		if s.Status == ships.StatusNeedsYou && s.Reason != ships.ReasonCrew {
			var keys []string
			if !s.StopUnknown {
				keys = []string{"stop:" + s.Session + "@" + s.StopSince}
			}
			out = append(out, keys)
		}
		if s.Status != ships.StatusSailingOff {
			for _, c := range s.Crew {
				if c.Status == ships.StatusNeedsYou {
					out = append(out, []string{"crew:" + s.Session + "/" + c.Name})
				}
			}
		}
		if s.Status != ships.StatusMoored {
			continue
		}
		reviewing := false
		var responded []string
		for _, p := range s.PRs {
			if p.Reviewing {
				reviewing = true
				if p.Responded && p.State == "OPEN" {
					responded = append(responded, "rereview:"+s.Session+"/"+p.URL)
				}
			}
		}
		if s.StackReady && !reviewing && !s.ReadySeen {
			out = append(out, []string{"stack:" + s.Session})
		}
		// A ship's re-reviews count once, and another PR responding makes that entry new.
		if len(responded) > 0 {
			out = append(out, responded)
		}
	}
	return out
}

// Remote is what one connected station says waits on the engineer there.
type Remote = inbox.StationAttention

// remoteKey is the viewed key of another station's entry. A station ID is 32 hex characters, so it is never a local key.
func remoteKey(station, key string) string { return station + ":" + key }

func splitRemoteKey(k string) (station, key string, ok bool) {
	station, key, ok = strings.Cut(k, ":")
	if _, err := hex.DecodeString(station); !ok || err != nil || len(station) != 32 {
		return "", "", false
	}
	return station, key, true
}

// Service sends the count to every client on connect and whenever it changes.
type Service struct {
	Hub   *server.Hub
	Ships func() []ships.Ship
	Items func() []inbox.Item
	// Remote is the stations that are not offline and have sent their entries.
	Remote func() []Remote
	// Paired is the ID of every paired station.
	Paired func() []string
	// Ready is whether the ships and the inbox are known; until then no count is sent, since an empty list would read as zero. Nil means ready.
	Ready func() bool
	// Complete is whether every tmux server's ships are known. While not, a ship missing from the list is unknown, so
	// what was viewed of it stays. Nil means complete.
	Complete func() bool
	// Home is $ADMIRAL_HOME, where what was viewed is kept; empty keeps it in memory only.
	Home string
	// Moved is called after the viewed POST has marked what was viewed, with no lock held, so push followers can send the new badge.
	Moved func()

	// mu guards what follows. Lists are read under it where they decide what to forget or mark.
	mu     sync.Mutex
	loaded bool
	viewed map[string]bool
	saved  []byte
}

func (s *Service) Routes(mux *http.ServeMux) {
	mux.HandleFunc("POST /api/inbox/viewed", func(w http.ResponseWriter, _ *http.Request) {
		if s.ready() {
			if err := s.markViewed(); err != nil {
				log.Printf("attention: %v", err)
			}
			s.Changed()
			if s.Moved != nil {
				s.Moved()
			}
		}
		w.WriteHeader(http.StatusNoContent)
	})
}

// Badge is the group's badge count for these lists of this Admiral's ships and inbox: entries not yet viewed, with the connected stations' entries read live.
func (s *Service) Badge(shipList []ships.Ship, items []inbox.Item) int {
	entries := counted(shipList, items)
	for _, r := range s.remote() {
		entries = append(entries, remoteEntries(r)...)
	}
	return s.notViewed(entries)
}

// RemoteChanged is for when a station's entries come or go: it broadcasts the change and tells the followers the badge may have moved.
func (s *Service) RemoteChanged() {
	s.Changed()
	if s.Moved != nil {
		s.Moved()
	}
}

func (s *Service) ready() bool { return s.Ready == nil || s.Ready() }

func (s *Service) complete() bool { return s.Complete == nil || s.Complete() }

// load reads the viewed keys once; a missing or corrupt file means nothing was viewed. Callers hold mu.
func (s *Service) load() {
	if s.loaded {
		return
	}
	s.loaded, s.viewed = true, map[string]bool{}
	if s.Home == "" {
		return
	}
	b, err := os.ReadFile(filepath.Join(s.Home, viewedFile))
	var keys []string
	if err != nil || json.Unmarshal(b, &keys) != nil {
		return
	}
	for _, k := range keys {
		s.viewed[k] = true
	}
	s.saved = b
}

const viewedFile = "inbox-viewed.json"

// save writes the viewed keys when they differ from the file. Callers hold mu.
func (s *Service) save() error {
	if s.Home == "" {
		return nil
	}
	keys := slices.AppendSeq([]string{}, maps.Keys(s.viewed)) // never nil, which marshals as null
	slices.Sort(keys)
	b, err := json.Marshal(keys)
	if err != nil || bytes.Equal(b, s.saved) {
		return err
	}
	path := filepath.Join(s.Home, viewedFile)
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	if err := os.Rename(path+".tmp", path); err != nil {
		return err
	}
	s.saved = b
	return nil
}

func (s *Service) markViewed() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for _, keys := range counted(s.Ships(), s.Items()) {
		for _, k := range keys {
			s.viewed[k] = true
		}
	}
	for _, r := range s.remote() {
		for _, keys := range r.Entries {
			for _, k := range keys {
				s.viewed[remoteKey(r.Station, k)] = true
			}
		}
	}
	return s.save()
}

func (s *Service) remote() []Remote {
	if s.Remote == nil {
		return nil
	}
	return s.Remote()
}

// matchesUnread reads one of a station's unread entries as unread would: a stack one names its key whole, so that one
// ship's does not cover another whose name it starts; the rest are prefixes.
func matchesUnread(key, p string) bool {
	if strings.HasPrefix(p, "stack:") {
		return key == p
	}
	return p != "" && strings.HasPrefix(key, p)
}

// unreadPrefixes is what unread matches, for a station that holds the viewed keys of this Admiral's entries.
func unreadPrefixes(shipList []ships.Ship) []string {
	out := []string{}
	for _, s := range shipList {
		if s.StopUnknown {
			out = append(out, "stop:"+s.Session+"@")
		}
		if s.Status == ships.StatusMoored && s.PolledAt == "" {
			out = append(out, "stack:"+s.Session, "rereview:"+s.Session+"/")
		}
	}
	return out
}

// unread says whether a viewed key rests on something a ship has not been read for yet, so its absence means nothing.
func unread(shipList []ships.Ship, key string) bool {
	return slices.ContainsFunc(shipList, func(s ships.Ship) bool {
		if s.StopUnknown && strings.HasPrefix(key, "stop:"+s.Session+"@") {
			return true
		}
		// A moored ship reads as neither ready nor responded to until a poll since boot has answered.
		return s.Status == ships.StatusMoored && s.PolledAt == "" &&
			(key == "stack:"+s.Session || strings.HasPrefix(key, "rereview:"+s.Session+"/"))
	})
}

// forget drops the viewed keys no longer counted, so an entry that comes back is new.
func (s *Service) forget() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	if !s.complete() {
		return nil
	}
	shipList := s.Ships()
	kept := map[string]bool{}
	for _, keys := range counted(shipList, s.Items()) {
		for _, k := range keys {
			if s.viewed[k] {
				kept[k] = true
			}
		}
	}
	for k := range s.viewed {
		if unread(shipList, k) {
			kept[k] = true
		}
	}
	s.keepRemote(kept)
	s.viewed = kept
	return s.save()
}

// keepRemote adds to kept the viewed keys of other stations' entries that still stand. A paired station that has sent
// nothing says nothing about its keys, so they stay. Callers hold mu.
func (s *Service) keepRemote(kept map[string]bool) {
	var paired []string
	if s.Paired != nil {
		paired = s.Paired()
	}
	reported := map[string]Remote{}
	for _, r := range s.remote() {
		reported[r.Station] = r
	}
	for k := range s.viewed {
		station, key, ok := splitRemoteKey(k)
		if !ok || !slices.Contains(paired, station) {
			continue
		}
		r, sent := reported[station]
		if !sent ||
			slices.ContainsFunc(r.Entries, func(keys []string) bool { return slices.Contains(keys, key) }) ||
			slices.ContainsFunc(r.Unread, func(p string) bool { return matchesUnread(key, p) }) {
			kept[k] = true
		}
	}
}

func isAdmiralItem(key string) bool {
	rest, ok := strings.CutPrefix(key, "item:")
	session, _, _ := strings.Cut(rest, "/")
	return ok && strings.EqualFold(session, inbox.AdmiralSession)
}

// message is the group's count, with the badge count, the entries not yet viewed.
// A station gets this Admiral's own entries, to count them itself; the classic UI gets this Admiral's count.
func (s *Service) message(c *server.Client) any {
	shipList := s.Ships()
	entries := counted(shipList, s.Items())
	if _, station := c.Station(); station {
		// A station drops Admiral's own items, so it is not sent them.
		entries = slices.DeleteFunc(entries, func(keys []string) bool {
			return slices.ContainsFunc(keys, isAdmiralItem)
		})
		for i := range entries {
			if entries[i] == nil {
				entries[i] = []string{}
			}
		}
		if entries == nil {
			entries = [][]string{}
		}
		unread := unreadPrefixes(shipList)
		if !s.complete() {
			// Any ship key may belong to an unread server; "stack" with no colon matches as a prefix.
			unread = []string{"stop:", "crew:", "rereview:", "stack"}
		}
		return map[string]any{"type": "attention", "count": len(entries), "entries": entries, "unread": unread}
	}
	count := len(entries)
	if c.Versioned() {
		for _, r := range s.remote() {
			count += r.Count
			entries = append(entries, remoteEntries(r)...)
		}
	}
	return map[string]any{"type": "attention", "count": count, "badge": s.notViewed(entries)}
}

// remoteEntries is one station's entries, their keys prefixed with the station.
func remoteEntries(r Remote) [][]string {
	var entries [][]string
	for _, keys := range r.Entries {
		prefixed := make([]string, len(keys))
		for i, k := range keys {
			prefixed[i] = remoteKey(r.Station, k)
		}
		entries = append(entries, prefixed)
	}
	return entries
}

// notViewed is how many entries have a key not yet viewed.
func (s *Service) notViewed(entries [][]string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	badge := 0
	for _, keys := range entries {
		if slices.ContainsFunc(keys, func(k string) bool { return !s.viewed[k] }) {
			badge++
		}
	}
	return badge
}

func (s *Service) Connected(c *server.Client) {
	if s.ready() {
		_ = c.SendOnce("attention", func() any { return s.message(c) })
	}
}

// Changed re-works the counts after a ships, inbox or viewed change. A client that follows push events gets its count from them.
func (s *Service) Changed() {
	if !s.ready() {
		return
	}
	// Forgetting here, not while building a message, also covers a change no window was open for.
	if err := s.forget(); err != nil {
		log.Printf("attention: %v", err)
	}
	s.Hub.BroadcastOnceWindows("attention", s.message)
}
