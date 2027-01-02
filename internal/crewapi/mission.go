package crewapi

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/crew"
)

// builtInMissions are the names Commodore ships its own missions under; a fleet mission never takes one.
var builtInMissions = []string{"build", "pr-feedback", "review"}

// IsBuiltInMission says whether name is one of Commodore's built-in mission names.
func IsBuiltInMission(name string) bool { return slices.Contains(builtInMissions, name) }

// missionEditable is the code of a refusal that saving an edited mission can get past.
const missionEditable = "editable"

// MissionRefusedError is a mission that can't be saved, with nothing changed.
type MissionRefusedError struct {
	Msg    string
	Status int // 0 stands for a conflict
	Code   string
	Field  string
	// Problems and Fields are what an editor marks and fills; Fields is nil when the frontmatter can't be read.
	Problems []problem
	Fields   any
}

func (e *MissionRefusedError) Error() string { return e.Msg }

// KeepMission writes text to the fleet's missions directory as <name>.md, once: a file already there with the same
// bytes counts as kept (written false). Text that breaks the mission format, and a file with other bytes, are
// refused with a *MissionRefusedError.
func KeepMission(home, key string, builtIns []string, name, text string) (written bool, err error) {
	if !safeKey(key) || !crew.ValidName(name) {
		return false, errors.New("not a mission name")
	}
	if IsBuiltInMission(name) || slices.Contains(builtIns, name) {
		return false, fixable(text, name, "name", name+" is a built-in mission; a fleet mission never replaces one")
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	// A mission kept before the name rule still counts as kept.
	if crew.ReservedName(name) {
		dir, found, err := walk(home, false, "fleets", key, "missions")
		if err != nil {
			return false, unsafePath(err)
		}
		if _, err := os.Lstat(filepath.Join(dir, name+".md")); !found || err != nil {
			return false, fixable(text, name, "name", name+" "+reservedText)
		}
	}
	// Before walk creates anything, so a refusal leaves nothing behind.
	if _, _, problem := crew.CheckMission([]byte(text), name); problem != nil {
		p := problemOf(problem)
		return false, fixable(text, name, p.Field, "this mission can't be kept: "+refusalReason(problem)+"; nothing was changed")
	}
	dir, found, err := walk(home, false, "fleets", key, "missions")
	if err != nil {
		return false, unsafePath(err)
	}
	if found {
		entries, _, err := dirEntries(dir)
		if err != nil {
			return false, unsafePath(err)
		}
		// A disk that keeps names apart by case would otherwise get a second file beside that one.
		if _, err := os.Lstat(filepath.Join(dir, name+".md")); err != nil && slices.ContainsFunc(entries, func(e string) bool { return strings.EqualFold(e, name+".md") }) {
			return false, fixable(text, name, "name", "this fleet already has a file "+name+".md; nothing was changed")
		}
		if leftoverSidecar(dir, entries, name) {
			return false, fixable(text, name, "name", leftoverText(name)+"; nothing was changed")
		}
	}
	dir, _, err = walk(home, true, "fleets", key, "missions")
	if err != nil {
		return false, unsafePath(err)
	}
	dst := filepath.Join(dir, name+".md")
	// A link fails when the file exists, so a kept mission is never replaced.
	written, err = linkNew(dir, dst, []byte(text))
	if err != nil || written {
		return written, err
	}
	raw, found, rerr := readRegular(dst)
	switch {
	case errors.Is(rerr, errLink) || errors.Is(rerr, errUnreadable):
		return false, fixable(text, name, "name", name+".md: "+rerr.Error()+"; nothing was changed")
	case rerr != nil:
		return false, rerr
	case found && string(raw) == text:
		return false, nil
	}
	return false, fixable(text, name, "name", "this fleet already has a mission "+name+" with other text; nothing was changed")
}

// linkNew writes data to dst only when nothing is there; written is false when something is.
func linkNew(dir, dst string, data []byte) (written bool, err error) {
	tmp, err := os.CreateTemp(dir, ".mission-*.tmp")
	if err != nil {
		return false, err
	}
	defer os.Remove(tmp.Name())
	_, err = tmp.Write(data)
	if err == nil {
		err = tmp.Sync()
	}
	if cerr := tmp.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		return false, err
	}
	err = os.Link(tmp.Name(), dst)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	return err == nil, err
}

// fixable is a refused Keep whose proposal the editor can change into one that saves.
func fixable(text, name, field, msg string) *MissionRefusedError {
	e := &MissionRefusedError{Msg: msg, Code: missionEditable, Field: field}
	fields, d := ReadMission(text, name)
	e.Fields = fields
	p := problem{Field: field, Message: msg}
	// An unreadable file has no field to fix, whatever the name has wrong with it.
	if fields == nil && d != nil {
		e.Field, p = "", problem{Message: clip(d.Message)}
	} else if d != nil && d.Field != nil && *d.Field == field {
		p.Message = clip(d.Message)
	}
	e.Problems = []problem{p}
	// Every other problem too, so the editor marks them all at once.
	add := func(q problem) {
		if !slices.ContainsFunc(e.Problems, func(have problem) bool { return have.Field == q.Field }) {
			e.Problems = append(e.Problems, q)
		}
	}
	if m, ok := fields.(missionFields); ok {
		if d != nil && d.Field != nil {
			add(problem{Field: *d.Field, Message: d.Message})
		}
		for _, q := range m.problems() {
			add(q)
		}
	}
	return e
}

// ReadMission is a mission's text as an editor fills from it, under the name it was proposed as, and what is wrong
// with it. It is judged by the name it gives itself, as saving it would. fields is nil when the frontmatter can't be
// read.
func ReadMission(text, name string) (fields any, wrong *crew.Diagnostic) {
	m, _, _ := crew.CheckMission([]byte(text), "")
	_, _, d := crew.CheckMission([]byte(text), m.Name)
	if d != nil {
		d.Message = clip(d.Message)
		if d.Field != nil && *d.Field == "body" {
			procedure := "procedure"
			d.Field = &procedure
		}
		if d.Code == "bad-frontmatter" || d.Code == "too-large" {
			return nil, d
		}
	}
	f := fieldsOf(m)
	f.Name = name
	return f, d
}

// A message can repeat a key from the proposal, which has no length limit of its own.
func clip(message string) string {
	if len(message) > 300 {
		return strings.ToValidUTF8(message[:300], "") + "…"
	}
	return message
}

func refusalReason(problem *crew.Diagnostic) string {
	reason := clip(problem.Message)
	if problem.Code == "bad-frontmatter" {
		return "its frontmatter can't be read: " + reason
	}
	return reason
}

// unsafePath turns a link, a non-directory or an unreadable file on the path into a refusal, so it is a conflict and not a server error.
func unsafePath(err error) error {
	if errors.Is(err, errLink) || errors.Is(err, errNotDir) || errors.Is(err, errUnreadable) {
		return &MissionRefusedError{Msg: err.Error() + "; nothing was changed"}
	}
	return err
}
