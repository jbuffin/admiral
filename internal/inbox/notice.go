package inbox

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// AdmiralSession is a pseudo-session for Admiral's own notices, the way `_chat` is the chat's.
const AdmiralSession = "_admiral"

// NoticeEntry is a view autopilot entry a migration removed: the source's key and name and the panel id.
type NoticeEntry struct {
	Key   string `json:"key"`
	Name  string `json:"name"`
	Panel string `json:"panel"`
	// Fleet is the fleet the source fed, a note on disk may carry it.
	Fleet string `json:"fleet,omitempty"`
}

// WriteNotice posts a read-only item the engineer can only dismiss; entries ride in the notice object for the shell to link.
func WriteNotice(home, title, body string, entries ...NoticeEntry) (string, error) {
	return writeNotice(home, time.Now().UTC(), title, body, entries...)
}

func writeNotice(home string, now time.Time, title, body string, entries ...NoticeEntry) (string, error) {
	notice := map[string]any{"body": body}
	if len(entries) > 0 {
		notice["entries"] = entries
	}
	dir := filepath.Join(home, "inbox", AdmiralSession)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", err
	}
	// Reserving the name creates it exclusively, so no notice replaces another; the scan skips it while empty.
	reserved, err := os.CreateTemp(dir, "notice-"+now.Format("20060102T150405")+"-*.json")
	if err != nil {
		return "", err
	}
	path := reserved.Name()
	id := strings.TrimSuffix(filepath.Base(path), ".json")
	written := false
	defer func() {
		if !written {
			os.Remove(path)
		}
	}()
	if err := reserved.Close(); err != nil {
		return "", err
	}
	b, err := json.Marshal(map[string]any{
		"version":  1,
		"id":       id,
		"kind":     KindNotice,
		"title":    title,
		"created":  now.Format(time.RFC3339),
		KindNotice: notice,
	})
	if err != nil {
		return "", err
	}
	tmp, err := os.CreateTemp(dir, ".notice-*")
	if err != nil {
		return "", err
	}
	defer os.Remove(tmp.Name()) // no-op after the rename
	if _, err := tmp.Write(b); err != nil {
		tmp.Close()
		return "", err
	}
	if err := tmp.Close(); err != nil {
		return "", err
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return "", err
	}
	written = true
	return id, nil
}

// OpenNotices lists the notices not yet dismissed, oldest first.
func OpenNotices(home string) []Item {
	var out []Item
	for _, it := range scan(home) {
		if it.Session == AdmiralSession && it.Kind == KindNotice {
			out = append(out, it)
		}
	}
	return out
}

// NoticeBody is the body of a notice item.
func (it Item) NoticeBody() string {
	var n struct {
		Body string `json:"body"`
	}
	_ = json.Unmarshal(it.fields[KindNotice], &n)
	return n.Body
}

// NoticeEntries are the migrated entries a notice carries; none for a plain note.
func (it Item) NoticeEntries() []NoticeEntry {
	var n struct {
		Entries []NoticeEntry `json:"entries"`
	}
	_ = json.Unmarshal(it.fields[KindNotice], &n)
	return n.Entries
}
