package crewapi

import (
	"errors"
	"net/http"
	"path/filepath"

	"github.com/jbuffin/admiral/internal/crew"
)

// MissionDraft is a mission an editor sends: its fields, or the whole file as Text.
type MissionDraft struct {
	missionFields
	Text *string `json:"text"`
}

// SaveMission writes an edited mission to the fleet's missions directory under the name it gives itself, once: that
// name already holding the same bytes counts as saved (written false). builtIns are the installed Commodore's
// mission names. Anything else that stops it is a *MissionRefusedError, with nothing changed.
func SaveMission(home, key string, builtIns []string, draft MissionDraft) (name string, written bool, err error) {
	name, data, refused := draft.file()
	if refused != nil {
		return "", false, refused
	}
	if !safeKey(key) || !crew.ValidName(name) {
		return "", false, errors.New("not a mission name")
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, _, err := walk(home, false, "fleets", key, "missions")
	if err != nil {
		return "", false, unsafePath(err)
	}
	saved, err := savedAs(dir, name, data, builtIns)
	if err != nil || saved {
		return name, false, err
	}
	if dir, _, err = walk(home, true, "fleets", key, "missions"); err != nil {
		return "", false, unsafePath(err)
	}
	written, err = linkNew(dir, filepath.Join(dir, name+".md"), data)
	if err == nil && !written {
		err = takenRefusal("this fleet already has a file " + name + ".md")
	}
	return name, written, err
}

// savedAs says whether data is already saved under name, and refuses a name that can't take it.
func savedAs(dir, name string, data []byte, builtIns []string) (bool, error) {
	message, err := takenName(dir, name, name+".md", builtIns)
	if err != nil {
		return false, unsafePath(err)
	}
	if message != "" {
		return false, takenRefusal(message)
	}
	entries, _, err := dirEntries(dir)
	if err != nil {
		return false, unsafePath(err)
	}
	for _, entry := range entries {
		if entry != name+".md" {
			continue
		}
		raw, found, rerr := readRegular(filepath.Join(dir, entry))
		if rerr == nil && found && string(raw) == string(data) {
			return true, nil
		}
		return false, takenRefusal("this fleet already has a file " + entry)
	}
	return false, nil
}

func takenRefusal(message string) *MissionRefusedError {
	return &MissionRefusedError{Msg: fieldMessage("name", message), Field: "name"}
}

func (d MissionDraft) file() (name string, data []byte, refused *MissionRefusedError) {
	var problems []problem
	if d.Text != nil {
		data = []byte(*d.Text)
		name, problems = checkText(data)
	} else {
		var m missionFields
		m, data, problems = checkFields(d.missionFields)
		name = m.Name
	}
	if len(problems) == 0 {
		return name, data, nil
	}
	first := problems[0]
	return "", nil, &MissionRefusedError{Msg: fieldMessage(first.Field, first.Message), Status: http.StatusBadRequest,
		Field: first.Field, Problems: problems}
}
