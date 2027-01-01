package inbox

import (
	"net/http"
	"reflect"
	"time"

	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/outcomes"
)

// AnswerMission keeps or drops a proposed mission. fileWritten says whether this Keep created the file; one already
// there with the same text counts as kept without a write.
func (s *Service) AnswerMission(id, decision string) (fileWritten bool, err error) {
	_, fileWritten, err = s.answerMission(id, decision, nil, true)
	return fileWritten, err
}

// answerMission asks for a configured fleet only to Keep, so Remove works with the fleet gone. The decision edit keeps
// draft in place of the proposal, and is its own decision so an Admiral that can't apply a draft refuses it.
func (s *Service) answerMission(id, decision string, draft *crewapi.MissionDraft, needFleet bool) (name string, fileWritten bool, err error) {
	switch {
	case decision != "keep" && decision != "drop" && decision != "edit":
		return "", false, invalid("decision is keep, edit or drop")
	case decision == "edit" && draft == nil:
		return "", false, invalid("edit comes with the mission's fields or its text")
	case decision != "edit" && draft != nil:
		return "", false, invalid("a mission's fields and text go with the decision edit")
	}
	err = s.writeAnswered(AdmiralSession, id, KindMission, func(it Item) (any, []outcomes.Record, error) {
		o, _ := it.MissionObject()
		name = o.Name
		recorded := decision
		if decision != "drop" {
			var fleet FleetInfo
			if s.Fleet != nil {
				fleet, _ = s.Fleet(o.Fleet)
			}
			if fleet.Key == "" {
				return nil, nil, &crewRefusedError{Msg: "fleet " + o.Fleet + " is no longer configured; nothing was changed"}
			}
			var err error
			if draft == nil {
				fileWritten, err = crewapi.KeepMission(s.Home, fleet.Key, o.Name, o.Text)
			} else {
				recorded = "keep"
				name, fileWritten, err = crewapi.SaveMission(s.Home, fleet.Key, s.builtInMissions(fleet.Key), *draft)
			}
			if err != nil {
				return nil, nil, err
			}
		}
		file := struct {
			Version     int    `json:"version"`
			ID          string `json:"id"`
			Kind        string `json:"kind"`
			Answered    string `json:"answered"`
			Decision    string `json:"decision"`
			Name        string `json:"name"`
			FileWritten bool   `json:"file_written"`
		}{1, id, KindMission, time.Now().UTC().Format(time.RFC3339), recorded, name, fileWritten}
		return file, []outcomes.Record{{Ship: o.Ship, Event: "mission_" + crewVerb[recorded], Fields: map[string]any{"item": id, "kind": KindMission, "name": name}}}, nil
	})
	if err == nil {
		s.Refresh()
	}
	return name, fileWritten, err
}

func (s *Service) builtInMissions(fleetKey string) []string {
	if s.BuiltInMissions == nil {
		return nil
	}
	return s.BuiltInMissions(fleetKey)
}

// writeMissionRefusal sends the code, and what the editor fills from, only when saving an edit can get past it.
func writeMissionRefusal(w http.ResponseWriter, e *crewapi.MissionRefusedError) {
	body := map[string]any{"error": e.Msg}
	if e.Field != "" {
		body["field"] = e.Field
	}
	if len(e.Problems) > 0 {
		body["problems"] = e.Problems
	}
	if e.Code != "" {
		body["code"], body["fields"] = e.Code, e.Fields
	}
	status := e.Status
	if status == 0 {
		status = http.StatusConflict
	}
	writeJSON(w, status, body)
}

func (s *Service) serveMission(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	var req struct {
		Decision string `json:"decision"`
		crewapi.MissionDraft
	}
	if !decode(w, r, 1<<20, &req) {
		return
	}
	var draft *crewapi.MissionDraft
	if !reflect.ValueOf(req.MissionDraft).IsZero() {
		draft = &req.MissionDraft
	}
	name, written, err := s.answerMission(id, req.Decision, draft, true)
	if err != nil {
		respond(w, AdmiralSession, id, ReviewResult{}, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"answered": id, "name": name, "file_written": written})
}
