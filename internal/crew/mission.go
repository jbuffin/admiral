package crew

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
)

// The engineer is no role: it may only be the checker.
const engineer = "engineer"

var missionFields = []string{"name", "pick-me-when", "source-of-truth", "task-force", "builder", "checker", "stop-rule", "delivery"}

// Mission is one mission resolved from a layer directory.
type Mission struct {
	Layer, File, Name, PickMeWhen, SourceOfTruth string
	TaskForce                                    []string
	Builder, Checker, StopRule, Delivery         string
	Procedure                                    string
}

// MissionInput is everything ListMissions reads.
type MissionInput struct {
	Admiral bool
	Layers  map[string]string // label to directory
}

// MissionResult is what the layers resolve to.
type MissionResult struct {
	Missions         []Mission
	Errors, Warnings []Diagnostic
}

// CheckMission reads one mission file's bytes. problem is the first rule it breaks, nil when valid.
func CheckMission(raw []byte, stem string) (m Mission, warnings []Diagnostic, problem *Diagnostic) {
	refuse := func(e *memberError) *Diagnostic {
		d := e.diagnostic("", "")
		return &d
	}
	if len(raw) > maxBytes {
		return m, nil, refuse(tooLarge())
	}
	fm, body, perr := parseMember(raw)
	if perr != nil {
		return m, nil, refuse(perr)
	}
	// Filled before the checks, so a refused file still gives an editor what it holds.
	text := func(key string) string {
		s, _ := fm.get(key).(string)
		return s
	}
	taskForce, _ := fm.get("task-force").([]string)
	m = Mission{
		Name: text("name"), PickMeWhen: text("pick-me-when"), SourceOfTruth: text("source-of-truth"),
		TaskForce: taskForce, Builder: text("builder"), Checker: text("checker"),
		StopRule: text("stop-rule"), Delivery: text("delivery"), Procedure: body,
	}
	if e := checkMissionFields(fm, stem); e != nil {
		return m, nil, refuse(e)
	}
	if body == "" {
		return m, nil, refuse(&memberError{"missing-field", "body", "the procedure after the frontmatter is empty"})
	}
	for _, key := range fm.keys {
		if !slices.Contains(missionFields, key) {
			warnings = append(warnings, newDiag("", "", "unknown-field", key, "unknown field "+key+", ignored"))
		}
	}
	return m, warnings, nil
}

func blankValue(v any) bool {
	s, ok := v.(string)
	return v == nil || (ok && trimBlank(s) == "")
}

func requiredString(fm frontmatter, key string) *memberError {
	v := fm.get(key)
	if blankValue(v) {
		return &memberError{"missing-field", key, key + " is required"}
	}
	if _, ok := v.(string); !ok {
		return &memberError{"bad-field", key, key + " must be a string"}
	}
	return nil
}

func checkMissionFields(fm frontmatter, stem string) *memberError {
	name := fm.get("name")
	switch {
	case blankValue(name):
		return &memberError{"missing-field", "name", "name is required"}
	case !isSlug(name):
		return &memberError{"bad-name", "name", "name must be a lowercase slug of at most 64 characters"}
	case name != stem:
		return &memberError{"name-mismatch", "name", "name " + name.(string) + " does not match the file name " + stem}
	}
	for _, key := range []string{"pick-me-when", "source-of-truth"} {
		if e := requiredString(fm, key); e != nil {
			return e
		}
	}
	if e := checkTaskForce(fm); e != nil {
		return e
	}
	force := fm.get("task-force").([]string)
	builder := fm.get("builder")
	if blankValue(builder) {
		return &memberError{"missing-field", "builder", "builder is required"}
	}
	if b, ok := builder.(string); !ok || !slices.Contains(force, b) {
		return &memberError{"bad-field", "builder", "builder must be a role in task-force"}
	}
	checker := fm.get("checker")
	if blankValue(checker) {
		return &memberError{"no-checker", "checker", "a mission needs a checker"}
	}
	if c, ok := checker.(string); !ok || (c != engineer && !slices.Contains(force, c)) {
		return &memberError{"bad-field", "checker", "checker must be a role in task-force or " + engineer}
	}
	if checker == builder {
		return &memberError{"checker-is-builder", "checker", "the checker can't be the builder"}
	}
	for _, key := range []string{"stop-rule", "delivery"} {
		if e := requiredString(fm, key); e != nil {
			return e
		}
	}
	return nil
}

// Messages name an item by position: its text is untrusted and reaches the engineer's screen.
func checkTaskForce(fm frontmatter) *memberError {
	bad := func(message string) *memberError { return &memberError{"bad-field", "task-force", message} }
	v := fm.get("task-force")
	if v == nil {
		return &memberError{"missing-field", "task-force", "task-force is required"}
	}
	force, ok := v.([]string)
	if !ok || len(force) == 0 {
		return bad("task-force must be a list of roles")
	}
	seen := map[string]bool{}
	for _, role := range force {
		if seen[role] {
			return bad("task-force names a role twice")
		}
		seen[role] = true
	}
	for i, role := range force {
		if !slices.Contains(roles, role) {
			return bad(fmt.Sprintf("task-force item %d is not one of the roles: %s", i+1, strings.Join(roles, ", ")))
		}
	}
	return nil
}

// ListMissions resolves the layered mission directories. Missions holds the valid ones even beside errors.
func ListMissions(in MissionInput) MissionResult {
	var res MissionResult
	standing := map[string]Mission{}
	builtIn := map[string]bool{}
	for _, label := range []string{LayerBuiltIn, LayerFleet, LayerUserGlobal, LayerRepo} {
		dir := in.Layers[label]
		if dir == "" || ignoredLayer(label, in.Admiral) {
			continue
		}
		names, err := missionFiles(dir, label == LayerBuiltIn)
		if err != nil {
			res.Errors = append(res.Errors, newDiag(label, "", "unreadable", "", "mission directory can't be listed: "+strerror(err)))
			continue
		}
		for _, file := range names {
			m, warnings, problem := readMission(dir, file)
			if problem != nil {
				res.Errors = append(res.Errors, problem.diagnostic(label, file))
				continue
			}
			for _, w := range warnings {
				w.Layer, w.File = label, strPtr(file)
				res.Warnings = append(res.Warnings, w)
			}
			m.Layer, m.File = label, file
			if label == LayerBuiltIn {
				builtIn[m.Name] = true
			} else if builtIn[m.Name] {
				res.Warnings = append(res.Warnings, newDiag(label, file, "builtin-name", "",
					"name "+m.Name+" is a built-in mission, so the saved file is ignored"))
				continue
			}
			standing[m.Name] = m
		}
	}
	for _, m := range standing {
		res.Missions = append(res.Missions, m)
	}
	sort.Slice(res.Missions, func(i, j int) bool { return res.Missions[i].Name < res.Missions[j].Name })
	sortDiagnostics(res.Errors)
	sortDiagnostics(res.Warnings)
	return res
}

// A built-in directory that isn't there is a broken install, where a saved one is just empty.
func missionFiles(dir string, required bool) ([]string, error) {
	if required {
		if _, err := os.ReadDir(dir); err != nil {
			return nil, err
		}
	}
	return memberFiles(dir)
}

func readMission(dir, file string) (Mission, []Diagnostic, *memberError) {
	path := filepath.Join(dir, file)
	if !within(path, dir) {
		return Mission{}, nil, &memberError{code: "outside-layer", message: "file resolves outside its layer directory"}
	}
	raw, err := readBounded(path)
	if errors.Is(err, errTooLarge) {
		return Mission{}, nil, tooLarge()
	}
	if err != nil {
		return Mission{}, nil, unreadable(err)
	}
	m, warnings, problem := CheckMission(raw, strings.TrimSuffix(file, ".md"))
	if problem != nil {
		return Mission{}, nil, &memberError{problem.Code, derefString(problem.Field), problem.Message}
	}
	return m, warnings, nil
}
