package inbox

import (
	"cmp"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/fsguard"
	"github.com/jbuffin/admiral/internal/outcomes"
)

const (
	maxDroppedListed = 100
	// Under the 8 MiB a paired station's relay takes in one answer.
	maxDroppedBytes = 6 << 20
)

type droppedMission struct {
	ID      string           `json:"id"`
	Name    string           `json:"name"`
	Ship    string           `json:"ship"`
	RunDate string           `json:"run_date"`
	Dropped string           `json:"dropped"`
	Scope   string           `json:"scope"`
	Repo    *string          `json:"repo"`
	Text    string           `json:"text"`
	Fields  any              `json:"fields"`
	Problem *crew.Diagnostic `json:"problem"`
}

func restoredName(id string) string { return id + ".restored.json" }

// droppedAnswer is when a mission item was dropped; ok is false for any other answer, or one that can't be read.
func droppedAnswer(dir *os.Root, id string) (when string, ok bool) {
	f, err := fsguard.OpenNoFollowIn(dir, answerName(id), os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return "", false
	}
	defer f.Close()
	if fi, err := f.Stat(); err != nil || !fi.Mode().IsRegular() {
		return "", false
	}
	var a struct {
		Kind     string `json:"kind"`
		Decision string `json:"decision"`
		Answered string `json:"answered"`
	}
	b, err := io.ReadAll(io.LimitReader(f, maxItem))
	if err != nil || json.Unmarshal(b, &a) != nil || a.Kind != KindMission || a.Decision != "drop" {
		return "", false
	}
	return a.Answered, true
}

// droppedItem is a mission item of the fleet that was dropped, restored since or not.
func droppedItem(dir *os.Root, fleetKey, id string) (o MissionObject, when string, ok bool) {
	if when, ok = droppedAnswer(dir, id); !ok {
		return o, "", false
	}
	it, err := readItem(dir, AdmiralSession, id)
	if err != nil || it.Kind != KindMission {
		return o, "", false
	}
	o, ok = it.MissionObject()
	return o, when, ok && o.Fleet == fleetKey
}

func isRestored(dir *os.Root, id string) bool {
	_, err := dir.Lstat(restoredName(id))
	return err == nil
}

// droppedMissions is the fleet's dropped missions that weren't restored, newest first.
func (s *Service) droppedMissions(fleetKey string) ([]droppedMission, error) {
	out := []droppedMission{}
	dir, err := openShipDir(s.Home, AdmiralSession)
	// Nothing was ever proposed on this home.
	if errors.Is(err, ErrNotFound) {
		return out, nil
	}
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	names, _ := listDir(dir)
	for _, n := range names {
		id, ok := strings.CutSuffix(n, ".answer.json")
		if !ok || !idPattern.MatchString(id) || isRestored(dir, id) {
			continue
		}
		o, when, ok := droppedItem(dir, fleetKey, id)
		if !ok {
			continue
		}
		fields, problem := crewapi.ReadMission(o.Text, o.Name)
		out = append(out, droppedMission{id, o.Name, o.Ship, o.RunDate, when, o.Scope, o.Repo, o.Text, fields, problem})
	}
	slices.SortFunc(out, func(a, b droppedMission) int {
		return cmp.Or(answeredAt(b.Dropped).Compare(answeredAt(a.Dropped)), strings.Compare(a.ID, b.ID))
	})
	return sized(out[:min(len(out), maxDroppedListed)])
}

// sized cuts the list where its JSON would pass maxDroppedBytes.
func sized(list []droppedMission) ([]droppedMission, error) {
	size := 0
	for i, m := range list {
		b, err := json.Marshal(m)
		if err != nil {
			return nil, err
		}
		if size += len(b) + 1; size > maxDroppedBytes {
			return list[:i], nil
		}
	}
	return list, nil
}

// answeredAt reads an answer's time, which another writer may have given an offset.
func answeredAt(s string) time.Time {
	t, _ := time.Parse(time.RFC3339, s)
	return t
}

// restoreMission saves draft and marks the dropped item restored. The item and its answer file stay as they are.
func (s *Service) restoreMission(fleetKey, id string, draft crewapi.MissionDraft) (name string, written bool, err error) {
	s.answerMu.Lock()
	defer s.answerMu.Unlock()
	proposalMu.Lock()
	defer proposalMu.Unlock()
	if !idPattern.MatchString(id) {
		return "", false, ErrNotFound
	}
	dir, err := openShipDir(s.Home, AdmiralSession)
	if err != nil {
		return "", false, ErrNotFound
	}
	defer dir.Close()
	o, _, ok := droppedItem(dir, fleetKey, id)
	if !ok {
		return "", false, ErrNotFound
	}
	again := &RefusedError{"this dropped mission was already restored"}
	if isRestored(dir, id) {
		return "", false, again
	}
	name, written, err = crewapi.SaveMission(s.Home, fleetKey, s.builtInMissions(fleetKey), draft)
	if err != nil {
		return "", false, err
	}
	err = writeOnce(dir, restoredName(id), struct {
		Version  int    `json:"version"`
		ID       string `json:"id"`
		Restored string `json:"restored"`
		Name     string `json:"name"`
	}{1, id, time.Now().UTC().Format(time.RFC3339), name})
	if errors.Is(err, fs.ErrExist) {
		return "", false, again
	}
	if err != nil {
		return "", false, err
	}
	if s.Outcomes != nil {
		s.Outcomes.EnqueueAll([]outcomes.Record{{Ship: o.Ship, Event: "mission_restored", Fields: map[string]any{"item": id, "kind": KindMission, "name": name}}})
	}
	return name, written, nil
}

// missionFleet answers 404 itself when the route's fleet isn't configured.
func (s *Service) missionFleet(w http.ResponseWriter, r *http.Request) (FleetInfo, bool) {
	fleet, err := s.crewFleet(CrewObject{Fleet: r.PathValue("fleet")})
	if err != nil {
		writeError(w, http.StatusNotFound, "no fleet "+r.PathValue("fleet"))
	}
	return fleet, err == nil
}

func (s *Service) serveDroppedMissions(w http.ResponseWriter, r *http.Request) {
	fleet, ok := s.missionFleet(w, r)
	if !ok {
		return
	}
	dropped, err := s.droppedMissions(fleet.Key)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"dropped": dropped})
}

func (s *Service) serveRestoreMission(w http.ResponseWriter, r *http.Request) {
	fleet, ok := s.missionFleet(w, r)
	if !ok {
		return
	}
	var draft crewapi.MissionDraft
	if !decode(w, r, 1<<20, &draft) {
		return
	}
	id := r.PathValue("id")
	name, written, err := s.restoreMission(fleet.Key, id, draft)
	var refused *crewapi.MissionRefusedError
	var restored *RefusedError
	switch {
	case err == nil:
		writeJSON(w, http.StatusOK, map[string]any{"name": name, "file_written": written})
	case errors.As(err, &refused):
		writeMissionRefusal(w, refused)
	case errors.As(err, &restored):
		writeError(w, http.StatusConflict, restored.Msg)
	case errors.Is(err, ErrNotFound):
		writeError(w, http.StatusNotFound, "no dropped mission "+id+" in fleet "+fleet.Key)
	default:
		writeError(w, http.StatusInternalServerError, err.Error())
	}
}
