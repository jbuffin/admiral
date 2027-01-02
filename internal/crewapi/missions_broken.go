package crewapi

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/savefile"
)

// entryAt finds a file or link the mission list can name, answering the request itself when there is none.
func (c fleetCrew) entryAt(w http.ResponseWriter, file string) (dir string, f missionFile, ok bool) {
	notFound := "no such file in this fleet's missions"
	if !strings.HasSuffix(file, ".md") || strings.HasPrefix(file, ".") {
		writeError(w, http.StatusNotFound, notFound)
		return "", f, false
	}
	dir, f, ok = c.fileAt(w, file, notFound)
	if ok && f.other {
		writeError(w, http.StatusNotFound, notFound)
		return "", f, false
	}
	return dir, f, ok
}

// checkText reads the name a whole mission file gives itself, or every problem Commodore would have with it.
func checkText(raw []byte) (string, []problem) {
	m, _, _ := crew.CheckMission(raw, "")
	_, _, d := crew.CheckMission(raw, m.Name)
	if d == nil {
		return m.Name, nil
	}
	problems := []problem{*problemOf(d)}
	// Only a problem with a field means the frontmatter was read, so the other fields can be tested too.
	if d.Field != nil {
		for _, p := range fieldsOf(m).problems() {
			if p.Field != problems[0].Field {
				p.Message = fieldMessage(p.Field, p.Message)
				problems = append(problems, p)
			}
		}
	}
	return "", problems
}

// checkedText is the name in a raw mission text, answering the request itself when the text breaks a rule.
func checkedText(w http.ResponseWriter, raw []byte) (name string, ok bool) {
	name, problems := checkText(raw)
	if problems != nil {
		writeProblems(w, problems)
		return "", false
	}
	return name, true
}

func (s *Service) serveFixMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	file := r.PathValue("file")
	var body struct {
		missionFields
		Text     *string `json:"text"`
		Revision *string `json:"revision"`
	}
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, f, ok := c.entryAt(w, file)
	if !ok {
		return
	}
	if f.link {
		refuse(w, errLink)
		return
	}
	if !unchanged(w, f, body.Revision, false) {
		return
	}
	var name string
	var data []byte
	if body.Text != nil {
		data = []byte(*body.Text)
		name, ok = checkedText(w, data)
		ok = ok && c.freeName(w, dir, name, file)
	} else {
		var m missionFields
		m, data, ok = c.checkedNamed(w, dir, file, body.missionFields)
		name = m.Name
	}
	if !ok {
		return
	}
	target := name + ".md"
	// A fix is an edit, so the sidecar moves as it is and no longer matches the file.
	present, err := SidecarPresent(dir, strings.TrimSuffix(file, ".md"))
	if err != nil {
		refuse(w, err)
		return
	}
	move := sidecarMove{present: present}
	if target != file {
		s.missionUpdates.forget(c.key, strings.TrimSuffix(file, ".md"))
		s.missionUpdates.forget(c.key, name)
	}
	switch {
	case target == file:
		saveMission(w, http.StatusOK, dir, name, data)
	case sameFile(filepath.Join(dir, file), filepath.Join(dir, target)):
		// On a disk that ignores case the two names are one file, so it is renamed in place.
		recaseMission(w, dir, file, name, data, move)
	default:
		replaceMission(w, dir, file, name, data, move)
	}
}

func sameFile(a, b string) bool {
	fa, err := os.Lstat(a)
	if err != nil {
		return false
	}
	fb, err := os.Lstat(b)
	return err == nil && os.SameFile(fa, fb)
}

func recaseMission(w http.ResponseWriter, dir, file, name string, data []byte, move sidecarMove) {
	from, to := filepath.Join(dir, file), filepath.Join(dir, name+".md")
	if err := savefile.Rename(from, to, nil); err != nil {
		refuse(w, err)
		return
	}
	undoSidecar, err := move.place(dir, strings.TrimSuffix(file, ".md"), name)
	if err != nil {
		_ = savefile.Rename(to, from, nil)
		refuse(w, err)
		return
	}
	if err := writeAtomic(dir, name+".md", data); err != nil {
		undoSidecar()
		_ = savefile.Rename(to, from, nil)
		refuse(w, err)
		return
	}
	saved(w, http.StatusOK, name, data)
}

func (s *Service) serveDeleteBrokenMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	file := r.PathValue("file")
	var body struct {
		Revision *string `json:"revision"`
	}
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, f, ok := c.entryAt(w, file)
	// A file that can't be read has no revision, and must still be deletable.
	if !ok || !unchanged(w, f, body.Revision, true) {
		return
	}
	// The name matched a directory entry exactly, and removing a link leaves its target.
	if err := removeWithSidecar(dir, file, removeMission); err != nil {
		refuse(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"name": strings.TrimSuffix(file, ".md")})
}
