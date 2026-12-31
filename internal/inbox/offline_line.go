package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/jbuffin/admiral/internal/savefile"
)

// OfflineLine is the facts of a station's offline line; Back is zero while the station is still offline.
type OfflineLine struct {
	Name    string    `json:"name"`
	Station string    `json:"station"`
	Since   time.Time `json:"since"`
	Drops   int       `json:"drops"`
	Back    time.Time `json:"back,omitzero"`
}

// OfflineLine is the offline line's facts, false for any other item.
func (it Item) OfflineLine() (OfflineLine, bool) {
	var n struct {
		Offline *OfflineLine `json:"offline"`
	}
	if it.Kind != KindNotice || json.Unmarshal(it.fields[KindNotice], &n) != nil || n.Offline == nil {
		return OfflineLine{}, false
	}
	return *n.Offline, true
}

const offlinePrefix = "offline-"

// standing is an offline line found on disk.
type standing struct {
	OfflineLine
	id      string
	created time.Time
}

// StationWentOffline starts the station's offline line, or counts one more drop on the line that stands.
// An event older than the last one applied to the station is ignored: the relay tells them from separate goroutines.
func (s *Service) StationWentOffline(station, name string, at time.Time) error {
	if !validStationID(station) {
		return errors.New("not a station id")
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	if !s.offlineEvent(station, at) {
		return nil
	}
	if err := os.MkdirAll(filepath.Join(s.Home, "inbox", AdmiralSession), 0o700); err != nil {
		return err
	}
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return err
	}
	defer dir.Close()
	line := standing{OfflineLine{Station: station, Name: name, Since: at, Drops: 1}, offlinePrefix + station + "-" + strconv.FormatInt(at.Unix(), 10), at}
	if old, ok := standingLine(dir, station); ok {
		old.Drops++
		old.Back, old.Name = time.Time{}, name
		line = old
	}
	return s.writeOfflineLine(dir, line)
}

// StationCameBack marks the station's standing line as over; with no line, or one already back, it does nothing,
// so a restart, which reads every stored station's first list as a return, leaves the first return's time.
func (s *Service) StationCameBack(station string, at time.Time) error {
	if !validStationID(station) {
		return errors.New("not a station id")
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	if !s.offlineEvent(station, at) {
		return nil
	}
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return nil
	}
	defer dir.Close()
	line, ok := standingLine(dir, station)
	if !ok || !line.Back.IsZero() {
		return nil
	}
	line.Back = at
	return s.writeOfflineLine(dir, line)
}

// StationRemoved takes the station's offline lines out of the Inbox; an event from before now can't bring one back.
func (s *Service) StationRemoved(station string) error {
	if !validStationID(station) {
		return errors.New("not a station id")
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	s.offlineEvent(station, time.Now())
	dir, err := openShipDir(s.Home, AdmiralSession)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer dir.Close()
	for {
		line, ok := standingLine(dir, station)
		if !ok {
			return nil
		}
		if err := dir.Remove(line.id + ".json"); err != nil {
			return err
		}
		s.Refresh()
	}
}

// offlineEvent records an event for the station and says whether it is newer than the last; answerMu is held.
func (s *Service) offlineEvent(station string, at time.Time) bool {
	if last, ok := s.offlineAt[station]; ok && at.Before(last) {
		return false
	}
	if s.offlineAt == nil {
		s.offlineAt = map[string]time.Time{}
	}
	s.offlineAt[station] = at
	return true
}

// standingLine reads the station's newest line.
func standingLine(dir *os.Root, station string) (standing, bool) {
	entries, _ := fs.ReadDir(dir.FS(), ".")
	prefix := offlinePrefix + station + "-"
	var best standing
	found := false
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !strings.HasPrefix(id, prefix) {
			continue
		}
		it, err := readItem(dir, AdmiralSession, id)
		if err != nil {
			continue
		}
		l, ok := it.OfflineLine()
		// More than one line for a station should not happen; the newest one is the one that moves on.
		if ok && (!found || it.Created.After(best.created)) {
			best, found = standing{l, id, it.Created}, true
		}
	}
	return best, found
}

// writeOfflineLine rewrites the line's file whole, keeping its id and created so it keeps its place, and puts it in the list.
func (s *Service) writeOfflineLine(dir *os.Root, l standing) error {
	title, body := l.Name+" went offline", ""
	clock := func(t time.Time) string { return t.UTC().Format("15:04") }
	switch {
	case !l.Back.IsZero():
		title = l.Name + " was offline"
		body = fmt.Sprintf("Was offline %s\u2013%s UTC", clock(l.Since), clock(l.Back))
		if l.Drops > 1 {
			body += fmt.Sprintf(", %d times", l.Drops)
		}
	case l.Drops > 1:
		body = fmt.Sprintf("Went offline %d times since %s UTC", l.Drops, clock(l.Since))
	default:
		body = fmt.Sprintf("Went offline at %s UTC", clock(l.Since))
	}
	b, err := json.Marshal(map[string]any{
		"version":  1,
		"id":       l.id,
		"kind":     KindNotice,
		"title":    title,
		"created":  l.created.UTC().Format(time.RFC3339),
		KindNotice: map[string]any{"body": body, "offline": l.OfflineLine},
	})
	if err != nil {
		return err
	}
	if err := savefile.WriteIn(dir, l.id+".json", b, savefile.Options{}); err != nil {
		return err
	}
	s.Refresh()
	return nil
}

func validStationID(id string) bool {
	if len(id) != 32 {
		return false
	}
	for _, c := range id {
		if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
