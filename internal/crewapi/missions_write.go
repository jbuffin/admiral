package crewapi

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jbuffin/admiral/internal/crew"
)

const engineerChecker = "engineer"

// normalized is the fields as the parser would read their text back.
func (m missionFields) normalized() missionFields {
	m.Procedure = trimBlankLines(strings.ReplaceAll(m.Procedure, "\r\n", "\n"))
	if m.TaskForce == nil {
		m.TaskForce = []string{}
	}
	return m
}

// file is the canonical text; it is only for fields that passed problems, which validates the roles.
func (m missionFields) file() []byte {
	return []byte("---\nname: " + quoted(m.Name) +
		"\npick-me-when: " + quoted(m.PickMeWhen) +
		"\nsource-of-truth: " + quoted(m.SourceOfTruth) +
		"\ntask-force: [" + strings.Join(m.TaskForce, ", ") + "]" +
		"\nbuilder: " + quoted(m.Builder) +
		"\nchecker: " + quoted(m.Checker) +
		"\nstop-rule: " + quoted(m.StopRule) +
		"\ndelivery: " + quoted(m.Delivery) +
		"\n---\n\n" + m.Procedure + "\n")
}

// problems tests every field on its own, so all of them come back together.
func (m missionFields) problems() []problem {
	var out []problem
	add := func(field, message string) { out = append(out, problem{field, message}) }
	line := func(field, value string) {
		switch {
		case strings.TrimSpace(value) == "":
			add(field, "is required")
		case strings.ContainsAny(value, "\r\n"):
			add(field, "must be one line")
		}
	}
	switch {
	case m.Name == "":
		add("name", "is required")
	case !crew.ValidName(m.Name):
		add("name", "must be a lowercase slug of at most 64 characters")
	}
	line("pick-me-when", m.PickMeWhen)
	line("source-of-truth", m.SourceOfTruth)
	force := forceProblem(m.TaskForce)
	if force != "" {
		add("task-force", force)
	}
	// A task force that is itself wrong says nothing about who may build or check.
	outside := func(role string) bool {
		return !slices.Contains(m.TaskForce, role) || !slices.Contains(crew.Roles(), role)
	}
	switch {
	case m.Builder == "":
		add("builder", "is required")
	case outside(m.Builder):
		add("builder", fmt.Sprintf("must be a role in the task force, not %q", m.Builder))
	}
	switch {
	case m.Checker == "":
		add("checker", "a mission needs a checker")
	case m.Checker != engineerChecker && outside(m.Checker):
		add("checker", fmt.Sprintf("must be a role in the task force, or the engineer, not %q", m.Checker))
	case m.Checker == m.Builder:
		add("checker", "can't be the builder")
	}
	line("stop-rule", m.StopRule)
	line("delivery", m.Delivery)
	if m.Procedure == "" {
		add("procedure", "is required")
	}
	return out
}

func forceProblem(force []string) string {
	if len(force) == 0 {
		return "needs at least one role"
	}
	seen := map[string]bool{}
	for _, role := range force {
		switch {
		case !slices.Contains(crew.Roles(), role):
			return fmt.Sprintf("holds something that is not a role: %q", role)
		case seen[role]:
			return "names a role twice"
		}
		seen[role] = true
	}
	return ""
}

// render is the file to write, or the problem Commodore would have with it.
func (m missionFields) render() ([]byte, *problem) {
	data := m.file()
	got, _, d := crew.CheckMission(data, m.Name)
	if d != nil {
		return nil, problemOf(d)
	}
	if field := m.differs(fieldsOf(got)); field != "" {
		return nil, &problem{field, "would be read back differently from what was sent"}
	}
	return data, nil
}

func problemOf(d *crew.Diagnostic) *problem {
	p := &problem{Message: d.Message}
	if d.Field != nil {
		p.Field = *d.Field
	}
	// The check names the text after the frontmatter, which the page calls the procedure.
	if p.Field == "body" {
		p.Field = "procedure"
	}
	return p
}

// differs names the first field read back differently from what was sent.
func (m missionFields) differs(got missionFields) string {
	switch {
	case got.Name != m.Name:
		return "name"
	case got.PickMeWhen != m.PickMeWhen:
		return "pick-me-when"
	case got.SourceOfTruth != m.SourceOfTruth:
		return "source-of-truth"
	case !slices.Equal(got.TaskForce, m.TaskForce):
		return "task-force"
	case got.Builder != m.Builder:
		return "builder"
	case got.Checker != m.Checker:
		return "checker"
	case got.StopRule != m.StopRule:
		return "stop-rule"
	case got.Delivery != m.Delivery:
		return "delivery"
	case got.Procedure != m.Procedure:
		return "procedure"
	}
	return ""
}

func writeProblems(w http.ResponseWriter, problems []problem) {
	first := problems[0]
	body := map[string]any{"error": fieldMessage(first.Field, first.Message), "problems": problems}
	if first.Field != "" {
		body["field"] = first.Field
	}
	writeJSON(w, http.StatusBadRequest, body)
}

// checkFields normalizes the fields and renders them, or says which rules they break.
func checkFields(m missionFields) (missionFields, []byte, []problem) {
	m = m.normalized()
	if problems := m.problems(); len(problems) > 0 {
		return m, nil, problems
	}
	data, p := m.render()
	if p != nil {
		return m, nil, []problem{*p}
	}
	return m, data, nil
}

// checked is checkFields for a request, answering it when the fields break a rule.
func checked(w http.ResponseWriter, m missionFields) (missionFields, []byte, bool) {
	m, data, problems := checkFields(m)
	if len(problems) > 0 {
		writeProblems(w, problems)
		return m, nil, false
	}
	return m, data, true
}

// checkNamed is checkFields, and why the name can't be taken in dir, if it can't.
func (c fleetCrew) checkNamed(dir, except string, m missionFields) (missionFields, []byte, []problem, string, error) {
	m, data, problems := checkFields(m)
	// A name that is no slug already has its problem, and must not be looked up as a file.
	if !crew.ValidName(m.Name) {
		return m, data, problems, "", nil
	}
	taken, err := takenName(dir, m.Name, except, builtInMissionsIn(c.builtInMissionDir()))
	return m, data, problems, taken, err
}

// checkedNamed is checkNamed for a request, answering it when the fields or the name are refused.
func (c fleetCrew) checkedNamed(w http.ResponseWriter, dir, except string, m missionFields) (missionFields, []byte, bool) {
	m, data, problems, taken, err := c.checkNamed(dir, except, m)
	switch {
	case err != nil:
		refuse(w, err)
	case len(problems) > 0:
		if taken != "" {
			problems = append(problems, problem{"name", taken})
		}
		writeProblems(w, problems)
	case taken != "":
		nameTaken(w, taken)
	default:
		return m, data, true
	}
	return m, nil, false
}

func nameTaken(w http.ResponseWriter, message string) {
	writeJSON(w, http.StatusConflict, map[string]string{"error": fieldMessage("name", message), "field": "name"})
}

// takenName says why name can't be a new mission in dir, or nothing; except is the entry being replaced.
func takenName(dir, name, except string, builtIns []string) (string, error) {
	if crew.ReservedName(name) {
		return name + " " + reservedText, nil
	}
	if IsBuiltInMission(name) || slices.Contains(builtIns, name) {
		return name + " is a built-in mission", nil
	}
	entries, _, err := dirEntries(dir)
	if err != nil {
		return "", err
	}
	// Without case, since the disk may be one that holds both names as one file.
	if slices.ContainsFunc(entries, func(e string) bool { return e != except && strings.EqualFold(e, name+".md") }) {
		return "this fleet already has a file " + name + ".md", nil
	}
	if leftoverSidecar(dir, entries, name) {
		return leftoverText(name), nil
	}
	return "", nil
}

// leftoverSidecar says whether entries hold a sidecar for name with no file of its own, which a new file would take over.
func leftoverSidecar(dir string, entries []string, name string) bool {
	return slices.ContainsFunc(entries, func(e string) bool {
		if !strings.EqualFold(e, name+crew.SidecarSuffix) {
			return false
		}
		// The disk decides whether a name that differs by case is this sidecar's file.
		_, err := os.Lstat(filepath.Join(dir, e[:len(e)-len(crew.SidecarSuffix)]+".md"))
		return err != nil
	})
}

func leftoverText(name string) string {
	return sidecarFile(name) + " is left over from a shared mission; remove it first"
}

// builtInMissionsIn names the missions a Commodore missions folder ships; dir may be empty.
func builtInMissionsIn(dir string) []string {
	if dir == "" {
		return nil
	}
	var names []string
	for _, m := range crew.ListMissions(crew.MissionInput{Admiral: true, Layers: map[string]string{crew.LayerBuiltIn: dir}}).Missions {
		names = append(names, m.Name)
	}
	return names
}

// freeName answers the request itself when name can't be a new mission; except is the entry being replaced.
func (c fleetCrew) freeName(w http.ResponseWriter, dir, name, except string) bool {
	message, err := takenName(dir, name, except, builtInMissionsIn(c.builtInMissionDir()))
	switch {
	case err != nil:
		refuse(w, err)
	case message != "":
		nameTaken(w, message)
	default:
		return true
	}
	return false
}

// dirEntries is the names in dir; found is false when there is no such directory.
func dirEntries(dir string) (names []string, found bool, err error) {
	entries, err := os.ReadDir(dir)
	if os.IsNotExist(err) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names, true, nil
}

// fileAt finds a file by its exact name in the fleet's missions folder, answering the request itself when there is none.
func (c fleetCrew) fileAt(w http.ResponseWriter, file, notFound string) (dir string, f missionFile, ok bool) {
	dir, found, err := c.missionsDir(false)
	var entries []string
	if err == nil && found {
		entries, _, err = dirEntries(dir)
	}
	// Lstat alone would find Foo.md for foo.md on a disk that ignores case.
	if err == nil && slices.Contains(entries, file) {
		f, found, err = readMissionFile(filepath.Join(dir, file))
	} else {
		found = false
	}
	switch {
	case err != nil:
		refuse(w, err)
	case !found:
		writeError(w, http.StatusNotFound, notFound)
	default:
		return dir, f, true
	}
	return "", f, false
}

// unchanged answers a stale 409 unless the file still has the revision the page read. A file with no revision
// matches only a request with none, and only where anyUnread says so.
func unchanged(w http.ResponseWriter, f missionFile, revision *string, anyUnread bool) bool {
	same := revision != nil && f.revision != nil && *revision == *f.revision
	if anyUnread && revision == nil && f.revision == nil {
		same = true
	}
	if !same {
		writeJSON(w, http.StatusConflict, map[string]string{"error": "the file changed since it was read; nothing changed", "code": "stale"})
	}
	return same
}

func missionName(w http.ResponseWriter, r *http.Request) (string, bool) {
	name := r.PathValue("name")
	if !crew.ValidName(name) {
		writeError(w, http.StatusBadRequest, "mission name "+name+" is not a lowercase slug of at most 64 characters")
		return "", false
	}
	return name, true
}

// saveMission writes data as name.md in dir and answers with its revision.
func saveMission(w http.ResponseWriter, status int, dir, name string, data []byte) {
	if err := writeAtomic(dir, name+".md", data); err != nil {
		refuse(w, err)
		return
	}
	saved(w, status, name, data)
}

func saved(w http.ResponseWriter, status int, name string, data []byte) {
	sum := sha256.Sum256(data)
	writeJSON(w, status, map[string]string{"name": name, "revision": *revisionOf(sum[:])})
}

// replaceMission writes data as name.md, carries old's sidecar to it as move says, and removes old; when old can't
// be removed, what was written is taken back.
func replaceMission(w http.ResponseWriter, dir, old, name string, data []byte, move sidecarMove) {
	if err := writeAtomic(dir, name+".md", data); err != nil {
		refuse(w, err)
		return
	}
	undoSidecar, err := move.place(dir, strings.TrimSuffix(old, ".md"), name)
	if err != nil {
		_ = removeMission(filepath.Join(dir, name+".md"))
		refuse(w, err)
		return
	}
	if err := removeWithSidecar(dir, old, removeMission); err != nil {
		undoSidecar()
		left := "nothing changed"
		if back := removeMission(filepath.Join(dir, name+".md")); back != nil && !errors.Is(back, fs.ErrNotExist) {
			left = name + ".md was written too, so both files are there"
		}
		writeError(w, http.StatusConflict, old+" can't be removed: "+err.Error()+"; "+left)
		return
	}
	saved(w, http.StatusOK, name, data)
}

func (s *Service) serveCreateMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	var body missionFields
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, _, err := c.missionsDir(false)
	if err != nil {
		refuse(w, err)
		return
	}
	m, data, ok := c.checkedNamed(w, dir, "", body)
	if !ok {
		return
	}
	if dir, _, err = c.missionsDir(true); err != nil {
		refuse(w, err)
		return
	}
	saveMission(w, http.StatusCreated, dir, m.Name, data)
}

func (s *Service) servePutMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	name, ok := missionName(w, r)
	if !ok {
		return
	}
	var body struct {
		missionFields
		Revision *string `json:"revision"`
	}
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, f, ok := c.fileAt(w, name+".md", "no mission "+name+" in this fleet")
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
	body.Name = name
	m, data, ok := checked(w, body.missionFields)
	switch {
	case !ok:
	case keepsImport(dir, name, f.raw, m):
		saved(w, http.StatusOK, name, f.raw)
	default:
		saveMission(w, http.StatusOK, dir, name, data)
	}
}

// keepsImport says whether m changes no field of an attached import, whose bytes are then left as their author wrote them.
func keepsImport(dir, name string, raw []byte, m missionFields) bool {
	side := readSidecar(missionsFolder, dir, name)
	if side.kind != usableSidecar || side.shared.Detached {
		return false
	}
	parsed, _, problem := crew.CheckMission(raw, name)
	return problem == nil && m.differs(fieldsOf(parsed).normalized()) == ""
}

func (s *Service) serveRenameMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	name, ok := missionName(w, r)
	if !ok {
		return
	}
	var body struct {
		To       string  `json:"to"`
		Revision *string `json:"revision"`
	}
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, f, ok := c.fileAt(w, name+".md", "no mission "+name+" in this fleet")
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
	switch {
	case !crew.ValidName(body.To):
		writeProblems(w, []problem{{"name", "must be a lowercase slug of at most 64 characters"}})
		return
	case body.To == name:
		writeProblems(w, []problem{{"name", "is the mission's own name"}})
		return
	}
	if !c.freeName(w, dir, body.To, "") {
		return
	}
	parsed, _, problem := crew.CheckMission(f.raw, name)
	if problem != nil {
		writeError(w, http.StatusConflict, "the file can't be renamed: "+refusalReason(problem))
		return
	}
	m := fieldsOf(parsed)
	m.Name = body.To
	_, data, ok := checked(w, m)
	if !ok {
		return
	}
	move, err := prepareSidecarMove(missionsFolder, dir, name, f.raw, data)
	if err != nil {
		writeError(w, http.StatusConflict, err.Error())
		return
	}
	s.missionUpdates.forget(c.key, name)
	s.missionUpdates.forget(c.key, body.To)
	replaceMission(w, dir, name+".md", body.To, data, move)
}

func (s *Service) serveDeleteMission(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	name, ok := missionName(w, r)
	if !ok {
		return
	}
	var body struct {
		Revision *string `json:"revision"`
	}
	if !decode(w, r, &body) {
		return
	}
	writeMu.Lock()
	defer writeMu.Unlock()
	dir, f, ok := c.fileAt(w, name+".md", "no mission "+name+" in this fleet")
	if !ok || !unchanged(w, f, body.Revision, false) {
		return
	}
	if err := removeWithSidecar(dir, name+".md", removeMission); err != nil {
		refuse(w, err)
		return
	}
	s.missionUpdates.forget(c.key, name)
	writeJSON(w, http.StatusOK, map[string]string{"name": name})
}
