package crewapi

import (
	_ "embed"
	"errors"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/judge"
)

const (
	// The two files of the dock's Commodore that the writer reads, from its skill folder.
	missionRules   = "references/mission-files.md"
	missionExample = "missions/pr-feedback.md"

	cantDraftReason = "This Commodore can't draft missions yet. Update it."

	maxListed     = 100
	maxListedPick = 300
)

//go:embed missionwriter.md
var missionWriter string

const missionSchema = `{"type":"object","properties":{` +
	`"name":{"type":"string","maxLength":64},` +
	`"pick-me-when":{"type":"string","maxLength":300},` +
	`"source-of-truth":{"type":"string","maxLength":500},` +
	`"task-force":{"type":"array","items":{"type":"string","maxLength":64}},` +
	`"builder":{"type":"string","maxLength":64},` +
	`"checker":{"type":"string","maxLength":64},` +
	`"stop-rule":{"type":"string","maxLength":500},` +
	`"delivery":{"type":"string","maxLength":500},` +
	`"procedure":{"type":"string","maxLength":12000}` +
	`},"required":["name","pick-me-when","source-of-truth","task-force","builder","checker","stop-rule","delivery","procedure"],"additionalProperties":false}`

// missingFrom is why dir, the dock's Commodore, lacks what drafting needs; a file that can't be read is not missing.
func (c fleetCrew) missingFrom(dir string) string {
	there := func(path string) bool {
		_, err := os.Lstat(filepath.Join(dir, path))
		return !errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
	}
	switch {
	case c.commodoreReason != "":
		return c.commodoreReason
	case c.builtInDir == "":
		return noCommodoreReason
	case c.builtInMissionDir() == "" || !there(missionExample):
		return noMissionsReason
	case !there(missionRules):
		return cantDraftReason
	}
	return ""
}

// missionsInUse lists the built-in and then the fleet's valid missions; cut says that some were left out.
func (c fleetCrew) missionsInUse(dir string, found bool) (list string, cut bool) {
	layers := map[string]string{crew.LayerBuiltIn: c.builtInMissionDir()}
	if found {
		layers[crew.LayerFleet] = dir
	}
	var builtIn, own []crew.Mission
	for _, m := range listMissions(crew.MissionInput{Admiral: true, Layers: layers}).Missions {
		switch {
		case m.Layer == crew.LayerBuiltIn:
			builtIn = append(builtIn, m)
		case !IsBuiltInMission(m.Name):
			own = append(own, m)
		}
	}
	all := append(builtIn, own...)
	if len(all) > maxListed {
		all, cut = all[:maxListed], true
	}
	var b strings.Builder
	for _, m := range all {
		pick := []rune(m.PickMeWhen)
		b.WriteString(m.Name + ": " + string(pick[:min(len(pick), maxListedPick)]) + "\n")
	}
	return b.String(), cut
}

// missionPrompt is built by joining, so no text read or typed is ever expanded as a placeholder.
func missionPrompt(description, list string, cut bool, rules, example string) string {
	note := ""
	if cut {
		note = "\nThe list is cut: this fleet has more missions than are shown.\n"
	}
	return strings.Replace(missionWriter, "{{roles}}", strings.Join(crew.Roles(), ", "), 1) +
		"\nThe missions already in use, one a line:\n\n" + fenced(list) + note +
		"\nCommodore's " + missionRules + ", for the field rules:\n\n" + fenced(rules) +
		"\nCommodore's " + missionExample + ", an example procedure:\n\n" + fenced(example) +
		"\nThe engineer's description:\n\n" + fenced(description)
}

var lineBreaks = regexp.MustCompile(`\s*[\r\n]\s*`)

// readMissionDraft takes the judge's fields as the editor holds them; ok is false for a reply of the wrong shape.
func readMissionDraft(fields map[string]any) (m missionFields, ok bool) {
	ok = true
	str := func(k string) string {
		s, is := fields[k].(string)
		ok = ok && is
		return s
	}
	// A text input drops a line break the engineer then can't see or remove.
	line := func(k string) string {
		return strings.TrimSpace(lineBreaks.ReplaceAllString(str(k), " "))
	}
	m = missionFields{Name: line("name"), PickMeWhen: line("pick-me-when"), SourceOfTruth: line("source-of-truth"),
		Builder: str("builder"), Checker: str("checker"), StopRule: line("stop-rule"), Delivery: line("delivery"),
		Procedure: str("procedure"), TaskForce: []string{}}
	force, isList := fields["task-force"].([]any)
	for _, v := range force {
		role, is := v.(string)
		ok = ok && is
		m.TaskForce = append(m.TaskForce, role)
	}
	return m, ok && isList
}

// serveMissionDraft writes nothing, not even the missions folder.
func (s *Service) serveMissionDraft(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	commodore := filepath.Dir(c.builtInDir)
	if reason := c.missingFrom(commodore); reason != "" {
		writeError(w, http.StatusConflict, reason)
		return
	}
	description, ok := readDescription(w, r, "mission")
	if !ok {
		return
	}
	dir, found, err := c.missionsDir(false)
	if err != nil {
		refuse(w, err)
		return
	}
	var files [2]string
	for i, path := range []string{missionRules, missionExample} {
		raw, there, err := readRegular(filepath.Join(commodore, path))
		if err != nil || !there {
			writeError(w, http.StatusConflict, "Can't read this Commodore's "+path+".")
			return
		}
		files[i] = string(raw)
	}
	list, cut := c.missionsInUse(dir, found)
	fields, ok := s.draftCall(w, r, c, missionPrompt(description, list, cut, files[0], files[1]), missionSchema)
	if !ok {
		return
	}
	m, ok := readMissionDraft(fields)
	if !ok {
		draftFailed(w, judge.KindBadReply)
		return
	}
	m, _, problems, taken, err := c.checkNamed(dir, "", m)
	if err != nil {
		refuse(w, err)
		return
	}
	if taken != "" {
		problems = append(problems, problem{"name", taken})
	}
	if problems == nil {
		problems = []problem{}
	}
	writeJSON(w, http.StatusOK, map[string]any{"draft": m, "problems": problems})
}
