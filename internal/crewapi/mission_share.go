package crewapi

import (
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/skillindex"
)

const (
	missionsFolder = "missions"
	builtInMission = "Built-in missions can't be shared."
	// Apart from the kind, whose canonical function returns it.
	importedMission = "Imported missions can't be shared. Make it yours first."
)

var missions = &sharedKind{
	folder: missionsFolder, noun: "mission", short: "mission", listed: "the published missions",
	changed: "The mission changed since the preview. Preview it again.",
	name:    missionName, canonical: canonicalMission, own: (*Service).missionOwn, mentions: missionMentions,
	badRef: badMissionRef, check: checkImportedMission, taken: fleetCrew.missionTaken,
	sidecarFailed: missionSidecarFailed, browseKey: "missions", emptyBrowse: true,
	updates: func(s *Service) *updateStore { return &s.missionUpdates }, goneIsRemoved: true,
}

// checkImportedMission keeps the file as its author wrote it, so a field Admiral doesn't know only warns.
func checkImportedMission(data []byte, stem string) (importedFile, string) {
	if problem := unreadableText(strings.Split(string(data), "\n")); problem != "" {
		return importedFile{}, problem
	}
	m, unknown, problem := crew.CheckMission(data, stem)
	if problem != nil {
		p := problemOf(problem)
		return importedFile{}, fieldMessage(p.Field, p.Message)
	}
	warnings := []string{}
	for _, w := range unknown {
		warnings = append(warnings, w.Message)
	}
	return importedFile{card: fieldsOf(m), warnings: warnings}, ""
}

func (c fleetCrew) missionTaken(name string) (bool, error) {
	dir, _, err := c.missionsDir(false)
	if err != nil {
		return false, err
	}
	taken, err := takenName(dir, name, "", builtInMissionsIn(c.builtInMissionDir()))
	return taken != "", err
}

func missionSidecarFailed(w http.ResponseWriter, name string, err error) {
	// The kind tells the page the mission was written, which a 500 alone does not.
	writeJSON(w, http.StatusInternalServerError, map[string]string{"kind": "sidecar", "error": "Imported " + name + ", but Admiral couldn't save who shared it: " + err.Error() + ". It is a plain fleet mission now."})
}

func (s *Service) missionOwn(w http.ResponseWriter, _ *http.Request, c fleetCrew, name string) (string, bool) {
	dir, _, ok := c.fileAt(w, name+".md", "no mission "+name+" in this fleet")
	return dir, ok
}

// canonicalMission is the file as Admiral writes it from the one on disk.
func canonicalMission(w http.ResponseWriter, sh *sharing, name string) ([]byte, bool) {
	if IsBuiltInMission(name) || slices.Contains(builtInMissionsIn(sh.c.builtInMissionDir()), name) {
		writeError(w, http.StatusConflict, builtInMission)
		return nil, false
	}
	notFound := "mission " + name + " not found"
	dir, f, ok := sh.c.fileAt(w, name+".md", notFound)
	if !ok {
		return nil, false
	}
	if f.link {
		refuse(w, errLink)
		return nil, false
	}
	parsed, _, problem := crew.CheckMission(f.raw, name)
	if f.raw == nil || problem != nil {
		writeError(w, http.StatusNotFound, notFound)
		return nil, false
	}
	present, err := SidecarPresent(dir, name)
	switch {
	case err != nil:
		refuse(w, err)
		return nil, false
	case present:
		writeError(w, http.StatusConflict, importedMission)
		return nil, false
	}
	// A file that is valid as written can break a rule once rendered.
	_, data, problems := checkFields(fieldsOf(parsed))
	if len(problems) > 0 {
		writeError(w, http.StatusUnprocessableEntity, fieldMessage(problems[0].Field, problems[0].Message))
		return nil, false
	}
	return data, true
}

type mention struct {
	Name string `json:"name"`
	Kind string `json:"kind"` // member or skill
}

var (
	codeSpan = regexp.MustCompile("`([^`\n]*)`")
	skillRun = regexp.MustCompile(`^[A-Za-z0-9._:-]+`)
)

// missionMentions names the fleet's own members and skills the mission's text refers to, which an importer may lack.
func missionMentions(sh *sharing, name string, data []byte) []mention {
	m, _, _ := crew.CheckMission(data, name)
	texts := []string{m.PickMeWhen, m.SourceOfTruth, m.StopRule, m.Delivery, m.Procedure}
	own := map[string]bool{}
	if dir, found, err := sh.c.memberDir(false); err == nil && found {
		entries, _, _ := dirEntries(dir)
		builtIns := sh.c.builtIns()
		for _, e := range entries {
			stem, md := strings.CutSuffix(e, ".md")
			if md && crew.ValidName(stem) && builtIns[stem].Name == "" && !slices.Contains(crew.Roles(), stem) {
				own[stem] = true
			}
		}
	}
	named := map[string]bool{}
	for _, t := range texts {
		for _, span := range codeSpan.FindAllStringSubmatch(t, -1) {
			named[strings.TrimSpace(span[1])] = true
		}
		invoked(t, named)
	}
	out := []mention{}
	for member := range own {
		if named[member] || slices.ContainsFunc(texts, func(t string) bool { return hasWord(t, member) }) {
			out = append(out, mention{member, "member"})
		}
	}
	// Each dock's own names, since the merged list shortens a plugin's skill to its bare half.
	skills := map[string]bool{}
	for _, dock := range sh.fleet.Harnesses {
		for _, sk := range skillindex.List(dock.Name, dock.Environ(), "") {
			skills[sk.Name] = crew.ValidSkillName(sk.Name)
		}
	}
	for skill, ok := range skills {
		if ok && named[skill] && !own[skill] {
			out = append(out, mention{skill, "skill"})
		}
	}
	slices.SortFunc(out, func(a, b mention) int { return strings.Compare(a.Name, b.Name) })
	return out
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsDigit(r) || r == '_' || r == '-'
}

// hasWord says whether word is in t with no name character on either side of it.
func hasWord(t, word string) bool {
	for at := 0; ; {
		i := strings.Index(t[at:], word)
		if i < 0 {
			return false
		}
		i += at
		before, _ := utf8.DecodeLastRuneInString(t[:i])
		after, _ := utf8.DecodeRuneInString(t[i+len(word):])
		if !wordRune(before) && !wordRune(after) {
			return true
		}
		at = i + 1
	}
}

// invoked adds to named each name t calls as /name or $name, leaving paths and longer words alone.
func invoked(t string, named map[string]bool) {
	for i := 0; i < len(t); i++ {
		if t[i] != '/' && t[i] != '$' {
			continue
		}
		before, _ := utf8.DecodeLastRuneInString(t[:i])
		if wordRune(before) || strings.ContainsRune("./~", before) {
			continue
		}
		run := skillRun.FindString(t[i+1:])
		if strings.HasPrefix(t[i+1+len(run):], "/") {
			continue
		}
		named[strings.TrimRight(run, ".:-")] = true
	}
}

type fleetMissionView struct {
	missionView
	Shared *crew.Shared `json:"shared"`
	// SidecarUnreadable is true when the mission's sidecar is there but can't be used.
	SidecarUnreadable bool `json:"sidecar_unreadable"`
	// Published is true when the fleet's share repo holds a mission of this name.
	Published bool    `json:"published"`
	SharedURL *string `json:"shared_url"`
	// Update is the last update check's answer, or nil for a mission nobody shared.
	Update *string `json:"update"`
}

// marked is a fleet mission with what its sidecar, beside the raw bytes just read, and the share repo say of it.
func marked(v missionView, dir string, raw []byte, published map[string]bool) (fleetMissionView, error) {
	layer, err := filepath.EvalSymlinks(dir)
	if err != nil {
		layer = filepath.Clean(dir)
	}
	shared, err := crew.ReadSidecarIn(missionsFolder, dir, layer, v.Name, raw)
	return fleetMissionView{missionView: v, Shared: shared, SidecarUnreadable: err != nil,
		Published: published[v.Name], SharedURL: sharedURL(missionsFolder, dir, v.Name, shared)}, err
}
