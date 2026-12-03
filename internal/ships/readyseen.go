package ships

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jbuffin/admiral/internal/moor"
)

const readySeenFile = "ready-seen.json"

// mooringID is how a mooring is named to clients and in the seen store: its served moored_at.
func mooringID(r moor.Record) string { return r.MooredAt.UTC().Format(time.RFC3339) }

// loadReadySeen reads which mooring of each ship was seen ready; the caller holds mooredMu.
func (s *Service) loadReadySeen() {
	s.readySeen = map[string]string{}
	b, err := os.ReadFile(filepath.Join(s.Launcher.Home, readySeenFile))
	if os.IsNotExist(err) {
		return
	}
	if err == nil {
		err = json.Unmarshal(b, &s.readySeen)
	}
	if err != nil || s.readySeen == nil {
		fmt.Fprintf(s.log(), "admiral: the seen Ready to merge entries cannot be read: %v\n", err)
		s.readySeen = map[string]string{}
	}
}

// saveReadySeen writes the store; the caller holds mooredMu.
func (s *Service) saveReadySeen() error {
	b, err := json.Marshal(s.readySeen)
	if err != nil {
		return err
	}
	path := filepath.Join(s.Launcher.Home, readySeenFile)
	if err := os.WriteFile(path+".tmp", b, 0o600); err != nil {
		return err
	}
	return os.Rename(path+".tmp", path)
}

// forgetReadySeen makes the ship's next Ready to merge a new entry; the caller holds mooredMu.
func (s *Service) forgetReadySeen(session string) {
	if _, ok := s.readySeen[session]; !ok {
		return
	}
	delete(s.readySeen, session)
	if err := s.saveReadySeen(); err != nil {
		fmt.Fprintf(s.log(), "admiral: ship %s: its seen Ready to merge entry cannot be cleared: %v\n", session, err)
	}
}

// markReadySeen records that the mooring named by mooredAt was seen ready to merge, and reports whether that is news.
func (s *Service) markReadySeen(session, mooredAt string) (changed bool, err error) {
	s.mooredMu.Lock()
	defer s.mooredMu.Unlock()
	s.loadMoored()
	for _, r := range s.notLive(s.moored) {
		if r.Session != session {
			continue
		}
		prs := s.prsOf(r)
		ready, _ := moor.StackReady(prs)
		if !ready || reviewsAny(prs) || mooringID(r) != mooredAt {
			return false, errNotReady
		}
		if s.readySeen[session] == mooredAt {
			return false, nil
		}
		s.readySeen[session] = mooredAt
		if err := s.saveReadySeen(); err != nil {
			delete(s.readySeen, session)
			return false, err
		}
		return true, nil
	}
	if _, ok := s.find(session); ok {
		return false, errNotReady
	}
	return false, ErrNotFound
}

func reviewsAny(prs []moor.PR) bool {
	return slices.ContainsFunc(prs, func(p moor.PR) bool { return p.Reviewing })
}

var errNotReady = errors.New("not ready to merge")

func (s *Service) serveReadySeen(w http.ResponseWriter, r *http.Request) {
	var body struct {
		MooredAt string `json:"moored_at"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<10)).Decode(&body); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	session := r.PathValue("session")
	changed, err := s.markReadySeen(session, body.MooredAt)
	switch {
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "ship "+session+" not found")
	case errors.Is(err, errNotReady):
		writeError(w, http.StatusConflict, "ship "+session+" is not ready to merge as of that mooring")
	case err != nil:
		writeError(w, http.StatusInternalServerError, "the entry cannot be marked seen")
		fmt.Fprintf(s.log(), "admiral: ship %s: its Ready to merge entry cannot be marked seen: %v\n", session, err)
	default:
		if changed {
			s.broadcast()
		}
		w.WriteHeader(http.StatusNoContent)
	}
}
