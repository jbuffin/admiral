package relay

import (
	"bytes"
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/server"
)

// FileStore keeps every other paired station's last-known ships in the file at Path.
type FileStore struct{ Path string }

type storedStation struct {
	Seen  time.Time         `json:"seen"`
	Ships []json.RawMessage `json:"ships"`
}

func (s *FileStore) load() (map[string]storedStation, error) {
	data, err := os.ReadFile(s.Path)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var stations map[string]storedStation
	if err := json.Unmarshal(data, &stations); err != nil {
		return nil, err
	}
	return stations, nil
}

// save replaces the file whole, readable by its owner alone.
func (s *FileStore) save(stations map[string]storedStation) error {
	// Not json.Marshal, which would escape the HTML in a ship.
	data, err := server.Encode(stations)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(filepath.Dir(s.Path), filepath.Base(s.Path)+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err = errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), s.Path)
}

// loadStore reads the stored stations, leaving out what a live ships message would not have been allowed to hold.
func (r *Relay) loadStore() {
	stations, err := r.Store.load()
	if err != nil {
		log.Printf("admiral: the stations' last-known ships could not be read: %v", err)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.stored = map[string]storedStation{}
	for id, st := range stations {
		data, err := server.Encode(st.Ships)
		if err != nil || len(st.Ships) > r.maxShips() || int64(len(data)) > r.maxMessage() {
			log.Printf("admiral: station %s: dropped its stored ships: more than one station may have", id)
			r.storeChanged()
			continue
		}
		st.Ships = own(st.Ships, id)
		r.stored[id] = st
	}
}

// keep stores the ships of f's station if they differ, or with seen if when it was last seen does. r.mu is held.
func (r *Relay) keep(f *stationFeed, seen bool) {
	if r.Store == nil || f.seen.IsZero() {
		return
	}
	was, ok := r.stored[f.station.ID]
	if ok && sameMessages(was.Ships, f.ships) && (!seen || was.Seen.Equal(f.seen)) {
		return
	}
	r.stored[f.station.ID] = storedStation{Seen: f.seen, Ships: f.ships}
	r.storeChanged()
}

// storeChanged asks for a write; one already asked for will carry this change too.
func (r *Relay) storeChanged() {
	select {
	case r.unwritten <- struct{}{}:
	default:
	}
}

// writeStore is the store's only writer, so an older list never lands on a newer one. A change still unwritten when
// quit closes is written before it returns.
func (r *Relay) writeStore(quit <-chan struct{}) {
	failed := false
	write := func() {
		r.mu.Lock()
		stations := maps.Clone(r.stored)
		r.mu.Unlock()
		err := r.Store.save(stations)
		if err != nil && !failed {
			log.Printf("admiral: the stations' last-known ships could not be saved: %v", err)
		}
		failed = err != nil
	}
	for {
		select {
		case <-r.unwritten:
			write()
		case <-quit:
			if len(r.unwritten) > 0 {
				write()
			}
			return
		}
	}
}

func sameMessages(a, b []json.RawMessage) bool {
	return slices.EqualFunc(a, b, func(a, b json.RawMessage) bool { return bytes.Equal(a, b) })
}
