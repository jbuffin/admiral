package inbox

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// OfflineLine is the facts of a station's offline line; Back is zero while the station is still offline.
type OfflineLine struct {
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
	id, name string
	created  time.Time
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
	dir := filepath.Join(s.Home, "inbox", AdmiralSession)
	line := standing{OfflineLine{Station: station, Since: at, Drops: 1}, offlinePrefix + station + "-" + strconv.FormatInt(at.Unix(), 10), name, at}
	if old, ok := standingLine(dir, station); ok {
		old.Drops++
		old.Back, old.name = time.Time{}, name
		line = old
	} else if err := os.MkdirAll(dir, 0o700); err != nil {
		return err
	}
	return s.writeOfflineLine(dir, line)
}

// StationCameBack marks the station's standing line as over; with no line it does nothing.
func (s *Service) StationCameBack(station string, at time.Time) error {
	if !validStationID(station) {
		return errors.New("not a station id")
	}
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	if !s.offlineEvent(station, at) {
		return nil
	}
	line, ok := standingLine(filepath.Join(s.Home, "inbox", AdmiralSession), station)
	if !ok {
		return nil
	}
	line.Back = at
	return s.writeOfflineLine(filepath.Join(s.Home, "inbox", AdmiralSession), line)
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

// standingLine reads the station's newest line; the id carries the first drop, so it sorts by time.
func standingLine(dir, station string) (standing, bool) {
	entries, _ := os.ReadDir(dir)
	prefix := offlinePrefix + station + "-"
	var best standing
	found := false
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".json")
		if !ok || !strings.HasPrefix(id, prefix) {
			continue
		}
		b, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			continue
		}
		var f struct {
			Title   string    `json:"title"`
			Created time.Time `json:"created"`
			Notice  struct {
				Offline *OfflineLine `json:"offline"`
			} `json:"notice"`
		}
		if json.Unmarshal(b, &f) != nil || f.Notice.Offline == nil {
			continue
		}
		name := strings.TrimSuffix(strings.TrimSuffix(f.Title, " went offline"), " was offline")
		// More than one line for a station should not happen; the newest one is the one that moves on.
		if !found || f.Created.After(best.created) {
			best, found = standing{*f.Notice.Offline, id, name, f.Created}, true
		}
	}
	return best, found
}

// writeOfflineLine rewrites the line's file whole, keeping its id and created so it keeps its place, and puts it in the list.
func (s *Service) writeOfflineLine(dir string, l standing) error {
	title, body := l.name+" went offline", ""
	clock := func(t time.Time) string { return t.UTC().Format("15:04") }
	switch {
	case !l.Back.IsZero():
		title = l.name + " was offline"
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
	tmp, err := os.CreateTemp(dir, ".offline-*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp.Name(), filepath.Join(dir, l.id+".json")); err != nil {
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
