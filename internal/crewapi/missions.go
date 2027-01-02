package crewapi

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"unicode/utf8"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/fsguard"
)

// Behind a variable so a test can make removing one file fail after the other is written.
var removeMission = os.Remove

// Behind a variable so a test can change a file between the listing and the read of it.
var listMissions = crew.ListMissions

const (
	noCommodoreReason = "Commodore isn't installed for this dock"
	noMissionsReason  = "This Commodore has no built-in missions. Update it."
)

type missionFields struct {
	Name          string   `json:"name"`
	PickMeWhen    string   `json:"pick-me-when"`
	SourceOfTruth string   `json:"source-of-truth"`
	TaskForce     []string `json:"task-force"`
	Builder       string   `json:"builder"`
	Checker       string   `json:"checker"`
	StopRule      string   `json:"stop-rule"`
	Delivery      string   `json:"delivery"`
	Procedure     string   `json:"procedure"`
}

func fieldsOf(m crew.Mission) missionFields {
	force := m.TaskForce
	if force == nil {
		force = []string{}
	}
	return missionFields{m.Name, m.PickMeWhen, m.SourceOfTruth, force, m.Builder, m.Checker, m.StopRule, m.Delivery, m.Procedure}
}

type missionView struct {
	missionFields
	Revision string `json:"revision,omitempty"`
}

type brokenView struct {
	File     string         `json:"file"`
	Code     string         `json:"code"`
	Field    *string        `json:"field"`
	Message  string         `json:"message"`
	Ignored  bool           `json:"ignored"`
	Revision *string        `json:"revision"`
	Text     *string        `json:"text"`
	Fields   *missionFields `json:"fields"`
}

// missionFile is one read of a file in the missions folder, so its revision and its text never disagree.
type missionFile struct {
	raw      []byte  // nil when the file is a link or can't be read as text within the size limit
	revision *string // nil when there are no bytes and no link target to hash
	link     bool
	other    bool // neither a regular file nor a link
}

func revisionOf(sum []byte) *string {
	s := hex.EncodeToString(sum)
	return &s
}

// readMissionFile never follows a link; a file that isn't there is found false.
func readMissionFile(path string) (f missionFile, found bool, err error) {
	fi, err := os.Lstat(path)
	switch {
	case errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR):
		return f, false, nil
	case err != nil:
		return f, false, err
	case fi.Mode()&fs.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return f, false, err
		}
		sum := sha256.Sum256([]byte("link\x00" + target))
		return missionFile{revision: revisionOf(sum[:]), link: true}, true, nil
	case !fi.Mode().IsRegular():
		return missionFile{other: true}, true, nil
	}
	file, err := fsguard.OpenNoFollow(path, os.O_RDONLY|syscall.O_NONBLOCK, 0)
	if err != nil {
		return f, true, nil
	}
	defer file.Close()
	if fi, err := file.Stat(); err != nil || !fi.Mode().IsRegular() {
		return f, true, nil
	}
	hash := sha256.New()
	var head bytes.Buffer
	if _, err := io.Copy(hash, io.TeeReader(io.LimitReader(file, maxFile+1), &head)); err != nil {
		return f, true, nil
	}
	if _, err := io.Copy(hash, file); err != nil {
		return f, true, nil
	}
	f.revision = revisionOf(hash.Sum(nil))
	if raw := head.Bytes(); len(raw) <= maxFile && utf8.Valid(raw) {
		f.raw = append([]byte{}, raw...)
	}
	return f, true, nil
}

func deadLink(path string) bool {
	if fi, err := os.Lstat(path); err != nil || fi.Mode()&fs.ModeSymlink == 0 {
		return false
	}
	fi, err := os.Stat(path)
	return err != nil || !fi.Mode().IsRegular()
}

// missionsDir is the fleet's missions folder; found is false when it doesn't exist yet.
func (c fleetCrew) missionsDir(create bool) (dir string, found bool, err error) {
	return walk(c.home, create, "fleets", c.key, "missions")
}

// builtInMissionDir is empty when the dock's Commodore is missing or ships no missions.
func (c fleetCrew) builtInMissionDir() string {
	if c.builtInDir == "" {
		return ""
	}
	dir := filepath.Join(filepath.Dir(c.builtInDir), "missions")
	if fi, err := os.Stat(dir); err != nil || !fi.IsDir() {
		return ""
	}
	return dir
}

type missionsView struct {
	Harness         string             `json:"harness"`
	CommodoreReason string             `json:"commodore_reason,omitempty"`
	Missions        []fleetMissionView `json:"missions"`
	BuiltIn         []missionView      `json:"built_in"`
	BuiltInReason   *string            `json:"built_in_reason"`
	Broken          []brokenView       `json:"broken"`
	Warnings        []crew.Diagnostic  `json:"warnings"`
}

func (s *Service) serveMissions(w http.ResponseWriter, r *http.Request) {
	c, ok := s.fleetCrew(w, r)
	if !ok {
		return
	}
	dir, found, err := c.missionsDir(false)
	if err != nil {
		refuse(w, err)
		return
	}
	layers := map[string]string{}
	if found {
		layers[crew.LayerFleet] = dir
	}
	if builtIn := c.builtInMissionDir(); builtIn != "" {
		layers[crew.LayerBuiltIn] = builtIn
	}
	res := listMissions(crew.MissionInput{Admiral: true, Layers: layers})
	out := missionsView{Harness: c.harness, CommodoreReason: c.commodoreReason,
		Missions: []fleetMissionView{}, BuiltIn: []missionView{}, Broken: []brokenView{}, Warnings: []crew.Diagnostic{}}
	published := s.publishedNames(r, c, missionsFolder)
	add := func(file string, f missionFile, problem crew.Diagnostic, ignored bool) {
		v := brokenView{File: file, Code: problem.Code, Field: problem.Field, Message: problem.Message, Ignored: ignored, Revision: f.revision}
		if f.raw != nil {
			text := string(f.raw)
			v.Text = &text
			m, _, p := crew.CheckMission(f.raw, strings.TrimSuffix(file, ".md"))
			if p == nil || p.Code != "bad-frontmatter" {
				fields := fieldsOf(m)
				v.Fields = &fields
			}
		}
		out.Broken = append(out.Broken, v)
	}
	broken := func(file string, problem crew.Diagnostic, ignored bool) error {
		f, there, err := readMissionFile(filepath.Join(dir, file))
		if err == nil && there {
			add(file, f, problem, ignored)
		}
		return err
	}
	shadowed := func(name string) crew.Diagnostic {
		return crew.Diagnostic{Code: "builtin-name", Message: "name " + name + " is a built-in mission, so the saved file is ignored"}
	}
	reread := map[string]bool{}
	list := func(v missionView, raw []byte) {
		view, err := marked(v, dir, raw, published)
		if view.Shared != nil {
			state := updateNone
			if !view.Shared.Detached {
				state = s.missionUpdates.state(c.key, v.Name)
			}
			view.Update = &state
		}
		out.Missions = append(out.Missions, view)
		if err != nil {
			file := v.Name + crew.SidecarSuffix
			out.Warnings = append(out.Warnings, crew.Diagnostic{Layer: crew.LayerFleet, File: &file, Code: "shared-unreadable", Message: err.Error()})
		}
	}
	for _, m := range res.Missions {
		switch {
		case m.Layer == crew.LayerBuiltIn:
			out.BuiltIn = append(out.BuiltIn, missionView{missionFields: fieldsOf(m)})
		case IsBuiltInMission(m.Name):
			err = broken(m.File, shadowed(m.Name), true)
		default:
			// The fields, the warnings and the revision all come from this one read.
			var f missionFile
			var there bool
			f, there, err = readMissionFile(filepath.Join(dir, m.File))
			switch {
			case !there || f.other:
			case f.link:
				list(missionView{fieldsOf(m), *f.revision}, f.raw)
			case f.raw == nil:
				reread[m.File] = true
				add(m.File, f, crew.Diagnostic{Code: "unreadable", Message: "file can't be read as text of at most 65536 bytes"}, false)
			default:
				reread[m.File] = true
				now, warnings, problem := crew.CheckMission(f.raw, strings.TrimSuffix(m.File, ".md"))
				if problem != nil {
					add(m.File, f, *problem, false)
					continue
				}
				list(missionView{fieldsOf(now), *f.revision}, f.raw)
				for _, d := range warnings {
					file := m.File
					d.Layer, d.File = crew.LayerFleet, &file
					out.Warnings = append(out.Warnings, d)
				}
			}
		}
		if err != nil {
			refuse(w, err)
			return
		}
	}
	if found {
		// The listing leaves out a link that leads to no file, and the engineer still has to be able to remove it.
		entries, _, err := dirEntries(dir)
		if err != nil {
			refuse(w, err)
			return
		}
		for _, name := range entries {
			path := filepath.Join(dir, name)
			if !strings.HasSuffix(name, ".md") || strings.HasPrefix(name, ".") || !deadLink(path) {
				continue
			}
			if err := broken(name, crew.Diagnostic{Code: "unreadable", Message: "Commodore ignores it: the link doesn't lead to a file"}, true); err != nil {
				refuse(w, err)
				return
			}
		}
	}
	for _, e := range res.Errors {
		if e.Layer != crew.LayerFleet {
			continue
		}
		if e.File == nil {
			writeError(w, http.StatusInternalServerError, e.Message)
			return
		}
		if err := broken(*e.File, e, false); err != nil {
			refuse(w, err)
			return
		}
	}
	for _, d := range res.Warnings {
		switch {
		case d.Layer != crew.LayerFleet:
		case d.Code == "builtin-name":
			if err := broken(*d.File, d, true); err != nil {
				refuse(w, err)
				return
			}
		case d.Code == "unknown-field" && reread[*d.File]:
		default:
			out.Warnings = append(out.Warnings, d)
		}
	}
	if len(out.BuiltIn) == 0 {
		reason := noMissionsReason
		switch {
		case c.commodoreReason != "":
			reason = c.commodoreReason
		case c.builtInDir == "":
			reason = noCommodoreReason
		}
		out.BuiltInReason = &reason
	}
	writeJSON(w, http.StatusOK, out)
}
