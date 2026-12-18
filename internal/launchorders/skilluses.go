package launchorders

import (
	"encoding/json"
	"errors"
	"io/fs"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode"
)

const (
	skillUsesFile   = "skill-uses.json"
	maxSkillUses    = 50
	maxSkillNameLen = 200
)

type skillUse struct {
	Name     string    `json:"name"`
	Count    int       `json:"count"`
	LastUsed time.Time `json:"last_used"`
}

type skillUses struct {
	Uses []skillUse `json:"uses"`
}

// readSkillUses treats a file it can't read as no uses: the list is a convenience.
func (s *Service) readSkillUses() skillUses {
	out := skillUses{Uses: []skillUse{}}
	data, err := os.ReadFile(filepath.Join(s.Home, skillUsesFile))
	if errors.Is(err, fs.ErrNotExist) {
		return out
	}
	var stored skillUses
	if err == nil {
		err = json.Unmarshal(data, &stored)
	}
	if err != nil {
		log.Printf("skill uses: %v", err)
		return out
	}
	if stored.Uses != nil {
		return stored
	}
	return out
}

// writeSkillUses renames over the file, so a reader sees the old one or the new one.
func (s *Service) writeSkillUses(u skillUses) error {
	data, err := json.Marshal(u)
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(s.Home, "."+skillUsesFile+".*")
	if err != nil {
		return err
	}
	defer os.Remove(tmp.Name()) // no-op after a successful rename
	_, err = tmp.Write(data)
	if err := errors.Join(err, tmp.Sync(), tmp.Close()); err != nil {
		return err
	}
	return os.Rename(tmp.Name(), filepath.Join(s.Home, skillUsesFile))
}

func (s *Service) recordSkillUse(name string) error {
	s.using.Lock()
	defer s.using.Unlock()
	u := s.readSkillUses()
	// Two uses inside one tick of the clock still order.
	at := time.Now().UTC()
	for _, use := range u.Uses {
		if !at.After(use.LastUsed) {
			at = use.LastUsed.Add(time.Nanosecond)
		}
	}
	i := slices.IndexFunc(u.Uses, func(use skillUse) bool { return use.Name == name })
	if i < 0 {
		u.Uses = append(u.Uses, skillUse{Name: name})
		i = len(u.Uses) - 1
	}
	u.Uses[i].Count++
	u.Uses[i].LastUsed = at
	slices.SortFunc(u.Uses, func(a, b skillUse) int { return b.LastUsed.Compare(a.LastUsed) })
	u.Uses = u.Uses[:min(len(u.Uses), maxSkillUses)]
	return s.writeSkillUses(u)
}

func (s *Service) serveSkillUses(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, s.readSkillUses())
}

// unprintable also covers bidi and zero-width characters, which are not Cc.
func unprintable(r rune) bool { return unicode.IsControl(r) || unicode.Is(unicode.Cf, r) }

func (s *Service) serveRecordSkillUse(w http.ResponseWriter, r *http.Request) {
	if s.StationOf != nil && s.StationOf(r) != "" {
		writeError(w, http.StatusForbidden, "a station can't record skill uses on another station")
		return
	}
	var req struct {
		Name string `json:"name"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20)).Decode(&req); err != nil {
		writeError(w, http.StatusBadRequest, "request is not valid JSON: "+err.Error())
		return
	}
	if req.Name == "" || len(req.Name) > maxSkillNameLen || strings.Contains(req.Name, "/") || strings.ContainsFunc(req.Name, unprintable) {
		writeError(w, http.StatusBadRequest, "a skill name is 1 to 200 bytes with no slash, control or format character")
		return
	}
	if err := s.recordSkillUse(req.Name); err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
