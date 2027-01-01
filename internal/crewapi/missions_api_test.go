// The mission routes of a fleet: what they list, what they write and what they refuse without touching a file.
package crewapi_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crew"
	"github.com/jbuffin/admiral/internal/crewapi"
	"github.com/jbuffin/admiral/internal/testexe"
)

const missionsURL = "/api/fleets/work/missions"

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
	Revision      string   `json:"revision"`
}

type brokenMission struct {
	File     string         `json:"file"`
	Code     string         `json:"code"`
	Field    *string        `json:"field"`
	Message  string         `json:"message"`
	Ignored  bool           `json:"ignored"`
	Revision *string        `json:"revision"`
	Text     *string        `json:"text"`
	Fields   *missionFields `json:"fields"`
}

type missionList struct {
	Harness         string            `json:"harness"`
	CommodoreReason *string           `json:"commodore_reason"`
	Missions        []missionFields   `json:"missions"`
	BuiltIn         []missionFields   `json:"built_in"`
	BuiltInReason   *string           `json:"built_in_reason"`
	Broken          []brokenMission   `json:"broken"`
	Warnings        []crew.Diagnostic `json:"warnings"`
}

type missionRig struct {
	*fixture
	dir     string // the fleet's missions folder
	builtIn string // Commodore's
}

func newMissions(t *testing.T) *missionRig {
	t.Helper()
	testexe.SetHome(t, t.TempDir())
	builtIn := filepath.Join(filepath.Dir(commodoreAt(t)), "missions")
	writeFile(t, filepath.Join(builtIn, "build.md"), validMission("build"))
	f := newFixture(t)
	return &missionRig{fixture: f, dir: filepath.Join(f.home, "fleets", "work", "missions"), builtIn: builtIn}
}

func (r *missionRig) put(file, text string) { writeFile(r.t, filepath.Join(r.dir, file), text) }

func (r *missionRig) link(file, target string) {
	r.t.Helper()
	if err := os.MkdirAll(r.dir, 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.Symlink(target, filepath.Join(r.dir, file)); err != nil {
		r.t.Fatal(err)
	}
}

func (r *missionRig) list() missionList {
	r.t.Helper()
	status, body := r.do("GET", missionsURL, nil)
	if status != 200 {
		r.t.Fatalf("GET missions: %d %s", status, body)
	}
	var out missionList
	if err := json.Unmarshal([]byte(body), &out); err != nil {
		r.t.Fatalf("GET missions: %v in %s", err, body)
	}
	return out
}

func (r *missionRig) revision(name string) string {
	r.t.Helper()
	for _, m := range r.list().Missions {
		if m.Name == name {
			if m.Revision == "" {
				r.t.Fatalf("%s has no revision", name)
			}
			return m.Revision
		}
	}
	r.t.Fatalf("no mission %s in the list", name)
	return ""
}

func (r *missionRig) broken(file string) brokenMission {
	r.t.Helper()
	all := r.list().Broken
	for _, b := range all {
		if b.File == file {
			return b
		}
	}
	r.t.Fatalf("no broken entry for %s in %+v", file, all)
	return brokenMission{}
}

// folder is every entry of the missions folder with its bytes or link target.
func (r *missionRig) folder() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(r.dir)
	if os.IsNotExist(err) {
		return out
	}
	if err != nil {
		r.t.Fatal(err)
	}
	for _, e := range entries {
		path := filepath.Join(r.dir, e.Name())
		if e.Type()&os.ModeSymlink != 0 {
			target, err := os.Readlink(path)
			if err != nil {
				r.t.Fatal(err)
			}
			out[e.Name()] = "link to " + target
			continue
		}
		out[e.Name()] = readFile(r.t, path)
	}
	return out
}

func (r *missionRig) names() []string {
	var out []string
	for name := range r.folder() {
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

type refusal struct {
	Error    string `json:"error"`
	Field    string `json:"field"`
	Code     string `json:"code"`
	Problems []struct {
		Field   string `json:"field"`
		Message string `json:"message"`
	} `json:"problems"`
}

// refused asserts the status and the named field or code, and that the folder is as it was.
func (r *missionRig) refused(method, url string, body any, status int, field, code string) refusal {
	r.t.Helper()
	before := r.folder()
	got, text := r.do(method, url, body)
	var out refusal
	err := json.Unmarshal([]byte(text), &out)
	if got != status || err != nil || out.Error == "" || out.Field != field || out.Code != code {
		r.t.Errorf("%s %s %v = %d %s, want %d with an error, field %q and code %q", method, url, body, got, text, status, field, code)
	}
	if after := r.folder(); !reflect.DeepEqual(before, after) {
		r.t.Errorf("%s %s changed the folder:\n before %q\n after %q", method, url, before, after)
	}
	return out
}

func (r *missionRig) wrote(method, url string, body any, status int, name string) {
	r.t.Helper()
	got, text := r.do(method, url, body)
	var out struct{ Name, Revision string }
	_ = json.Unmarshal([]byte(text), &out)
	if got != status || out.Name != name {
		r.t.Fatalf("%s %s = %d %s, want %d naming %s", method, url, got, text, status, name)
	}
	if method != "DELETE" {
		if now := r.revision(name); out.Revision != now {
			r.t.Errorf("%s %s answered revision %q, and the list then says %q", method, url, out.Revision, now)
		}
	}
}

// read is the file on disk, which must pass the format check.
func (r *missionRig) read(name string) (crew.Mission, []crew.Diagnostic) {
	r.t.Helper()
	m, warnings, problem := crew.CheckMission([]byte(readFile(r.t, filepath.Join(r.dir, name+".md"))), name)
	if problem != nil {
		r.t.Fatalf("%s.md breaks the format: %s", name, problem.Message)
	}
	return m, warnings
}

func fields(name string, changes ...any) map[string]any {
	out := map[string]any{
		"name": name, "pick-me-when": "Pick " + name + ".", "source-of-truth": "The issue.",
		"task-force": []string{"implementer", "reviewer"}, "builder": "implementer", "checker": "reviewer",
		"stop-rule": "CI is green.", "delivery": "A pull request.", "procedure": "Read the task.",
	}
	for i := 0; i < len(changes); i += 2 {
		out[changes[i].(string)] = changes[i+1]
	}
	return out
}

func noStopRule(name string) string {
	return strings.Replace(validMission(name), "stop-rule: CI is green.\n", "", 1)
}

func TestListMissionsGivesTheFleetsAndTheBuiltInsWithEveryField(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", strings.Replace(validMission("sweep"), "name: sweep\n", "name: sweep\nflavor: salt\n", 1))
	got := r.list()
	if len(got.Missions) != 1 || len(got.BuiltIn) != 1 || got.BuiltIn[0].Name != "build" || got.BuiltInReason != nil {
		t.Fatalf("list = %+v", got)
	}
	m := got.Missions[0]
	if m.Revision == "" || strings.TrimSpace(m.Procedure) != "Read the task." {
		t.Errorf("sweep = %+v", m)
	}
	m.Revision, m.Procedure = "", ""
	want := missionFields{Name: "sweep", PickMeWhen: "Pick sweep.", SourceOfTruth: "The issue.", TaskForce: []string{"implementer", "reviewer"},
		Builder: "implementer", Checker: "reviewer", StopRule: "CI is green.", Delivery: "A pull request."}
	if !reflect.DeepEqual(m, want) {
		t.Errorf("sweep = %+v, want %+v", m, want)
	}
	if got.BuiltIn[0].Revision != "" {
		t.Errorf("a built-in has revision %q", got.BuiltIn[0].Revision)
	}
	if got.Harness != "claude" || len(got.Broken) != 0 {
		t.Errorf("harness %q, broken %+v", got.Harness, got.Broken)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Code != "unknown-field" || got.Warnings[0].File == nil || *got.Warnings[0].File != "sweep.md" {
		t.Errorf("warnings = %+v, want the unknown field of sweep.md", got.Warnings)
	}
}

func TestListMissionsOfAFleetWithNoFolderIsEmptyAndCreatesNone(t *testing.T) {
	r := newMissions(t)
	if got := r.list(); len(got.Missions) != 0 || len(got.Broken) != 0 {
		t.Errorf("list = %+v", got)
	}
	if exists(r.dir) {
		t.Error("a GET created the missions folder")
	}
	for url, status := range map[string]int{"/api/fleets/nope/missions": 404, missionsURL + "?harness=copilot": 400} {
		got, body := r.do("GET", url, nil)
		var out refusal
		if err := json.Unmarshal([]byte(body), &out); got != status || err != nil || out.Error == "" {
			t.Errorf("GET %s = %d %s, want %d with an error", url, got, body, status)
		}
	}
}

func TestListMissionsWithoutCommodoreSaysWhyThereAreNoBuiltInsAndStillIgnoresTheirNames(t *testing.T) {
	r := newMissions(t)
	t.Setenv("CLAUDE_CONFIG_DIR", t.TempDir())
	r.put("build.md", validMission("build"))
	got := r.list()
	if len(got.BuiltIn) != 0 || got.BuiltInReason == nil || *got.BuiltInReason != "Commodore isn't installed for this dock" {
		t.Errorf("built_in = %+v, reason %v", got.BuiltIn, got.BuiltInReason)
	}
	if b := r.broken("build.md"); !b.Ignored || len(got.Missions) != 0 {
		t.Errorf("build.md = %+v, missions %+v, want it ignored", b, got.Missions)
	}
	r.wrote("POST", missionsURL, fields("sweep"), 201, "sweep")
}

func TestListMissionsReportsEveryFileCommodoreCantUseWithWhatCanBeDoneToIt(t *testing.T) {
	r := newMissions(t)
	writeFile(t, filepath.Join(r.builtIn, "triage.md"), validMission("triage"))
	outside := filepath.Join(r.home, "outside.md")
	writeFile(t, outside, validMission("linked"))
	r.put("fine.md", validMission("fine"))
	r.put("unruly.md", noStopRule("unruly"))
	r.put("prose.md", "Read every file.\n")
	r.put("huge.md", validMission("huge")+strings.Repeat("x", 70000))
	r.put("binary.md", validMission("binary")+"\xff\xfe\n")
	r.put("triage.md", validMission("triage"))
	r.link("linked.md", outside)

	got := r.list()
	var files []string
	for _, b := range got.Broken {
		files = append(files, b.File)
		if b.Revision == nil || *b.Revision == "" || b.Code == "" || b.Message == "" {
			t.Errorf("%s = %+v, want a code, a message and a revision", b.File, b)
		}
		if b.Ignored != (b.File == "triage.md") {
			t.Errorf("%s ignored = %v", b.File, b.Ignored)
		}
	}
	slices.Sort(files)
	if want := []string{"binary.md", "huge.md", "linked.md", "prose.md", "triage.md", "unruly.md"}; !slices.Equal(files, want) {
		t.Fatalf("broken = %v, want %v", files, want)
	}
	if len(got.Missions) != 1 || got.Missions[0].Name != "fine" {
		t.Errorf("missions = %+v, want the valid one still listed", got.Missions)
	}
	unruly := r.broken("unruly.md")
	if unruly.Field == nil || *unruly.Field != "stop-rule" || unruly.Text == nil || *unruly.Text != noStopRule("unruly") ||
		unruly.Fields == nil || unruly.Fields.Delivery != "A pull request." || unruly.Fields.StopRule != "" {
		t.Errorf("unruly.md = %+v", unruly)
	}
	if prose := r.broken("prose.md"); prose.Code != "bad-frontmatter" || prose.Fields != nil || prose.Text == nil || *prose.Text != "Read every file.\n" {
		t.Errorf("prose.md = %+v, want raw text and no fields", prose)
	}
	for _, file := range []string{"binary.md", "huge.md", "linked.md"} {
		if b := r.broken(file); b.Text != nil {
			t.Errorf("%s has text of %d bytes, want none", file, len(*b.Text))
		}
	}
}

func TestCreateMissionWritesAFileCommodoreReadsBackExactly(t *testing.T) {
	r := newMissions(t)
	pick := `Say "ahoy" # not a comment: really \ truly, [sic]`
	r.wrote("POST", missionsURL, fields("sweep", "pick-me-when", pick, "delivery", "'quoted' & {braced}",
		"procedure", "\r\n\r\nStep one.\r\n\r\n---\r\nStep two.\r\n\r\n"), 201, "sweep")
	m, warnings := r.read("sweep")
	if m.PickMeWhen != pick || m.Delivery != "'quoted' & {braced}" || len(warnings) != 0 {
		t.Errorf("sweep = %+v, warnings %+v", m, warnings)
	}
	if got := strings.TrimSpace(m.Procedure); got != "Step one.\n\n---\nStep two." {
		t.Errorf("procedure = %q, want LF endings and no outer blank lines", got)
	}
	res := crew.ListMissions(crew.MissionInput{Admiral: true, Layers: map[string]string{crew.LayerBuiltIn: r.builtIn, crew.LayerFleet: r.dir}})
	if len(res.Errors) != 0 || !slices.ContainsFunc(res.Missions, func(m crew.Mission) bool { return m.Name == "sweep" && m.PickMeWhen == pick }) {
		t.Errorf("mission.py would list %+v with errors %+v", res.Missions, res.Errors)
	}
}

func TestCreateMissionNamesEveryFieldThatBreaksARuleAndWritesNothing(t *testing.T) {
	r := newMissions(t)
	for name, c := range map[string]struct {
		changes []any
		field   string
	}{
		"no name":               {[]any{"name", ""}, "name"},
		"not a slug":            {[]any{"name", "Big Sweep"}, "name"},
		"a path":                {[]any{"name", "../sweep"}, "name"},
		"no pick-me-when":       {[]any{"pick-me-when", " "}, "pick-me-when"},
		"two lines":             {[]any{"source-of-truth", "a\nb"}, "source-of-truth"},
		"an unknown role":       {[]any{"task-force", []string{"implementer", "reviewer", "pilot"}}, "task-force"},
		"a role twice":          {[]any{"task-force", []string{"implementer", "reviewer", "reviewer"}}, "task-force"},
		"a builder not aboard":  {[]any{"builder", "scribe"}, "builder"},
		"no checker":            {[]any{"checker", ""}, "checker"},
		"the builder checks":    {[]any{"checker", "implementer"}, "checker"},
		"an unknown checker":    {[]any{"checker", "pilot"}, "checker"},
		"no stop rule":          {[]any{"stop-rule", ""}, "stop-rule"},
		"no delivery":           {[]any{"delivery", ""}, "delivery"},
		"an empty procedure":    {[]any{"procedure", " \r\n\r\n"}, "procedure"},
		"a file over the limit": {[]any{"procedure", strings.Repeat("x", 70000)}, ""},
	} {
		t.Run(name, func(t *testing.T) {
			r.t = t
			body := fields("sweep", c.changes...)
			if c.field == "" {
				if status, text := r.do("POST", missionsURL, body); status != 400 || len(r.folder()) != 0 {
					t.Errorf("= %d %.200s, want 400 and no file", status, text)
				}
				return
			}
			got := r.refused("POST", missionsURL, body, 400, c.field, "")
			if len(got.Problems) != 1 || got.Problems[0].Field != c.field || got.Problems[0].Message == "" {
				t.Errorf("problems = %+v, want one on %s", got.Problems, c.field)
			}
		})
	}
	r.t = t
	got := r.refused("POST", missionsURL, fields("sweep", "pick-me-when", "", "checker", "", "delivery", ""), 400, "pick-me-when", "")
	var all []string
	for _, p := range got.Problems {
		all = append(all, p.Field)
	}
	if want := []string{"pick-me-when", "checker", "delivery"}; !slices.Equal(all, want) {
		t.Errorf("problems = %v, want all of %v together", all, want)
	}
	// The engineer may check without being in the task force.
	r.wrote("POST", missionsURL, fields("sweep", "checker", "engineer"), 201, "sweep")
}

func TestASaveNamesARefusedNameAlongsideTheOtherProblems(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	r.put("prose.md", "Read every file.\n")
	fix := fields("sweep", "stop-rule", "", "revision", r.broken("prose.md").Revision)
	for _, got := range []refusal{
		r.refused("POST", missionsURL, fields("sweep", "stop-rule", ""), 400, "stop-rule", ""),
		r.refused("POST", missionsURL, fields("build", "stop-rule", ""), 400, "stop-rule", ""),
		r.refused("PUT", missionsURL+"/broken/prose.md", fix, 400, "stop-rule", ""),
	} {
		if len(got.Problems) != 2 || got.Problems[1].Field != "name" || got.Problems[1].Message == "" {
			t.Errorf("problems = %+v, want stop-rule and then name", got.Problems)
		}
	}
}

func TestARoleProblemNamesTheRole(t *testing.T) {
	r := newMissions(t)
	for _, c := range []struct {
		changes []any
		fields  []string
		names   []string // what each field's message holds
	}{
		{[]any{"task-force", []string{"implementer", "qa"}, "checker", "qa"}, []string{"task-force", "checker"}, []string{`"qa"`, `"qa"`}},
		{[]any{"task-force", []string{"qa", "reviewer"}, "builder", "qa"}, []string{"task-force", "builder"}, []string{`"qa"`, `"qa"`}},
		{[]any{"task-force", []string{"implementer", "qa"}}, []string{"task-force", "checker"}, []string{`"qa"`, `"reviewer"`}},
		{[]any{"checker", "scribe"}, []string{"checker"}, []string{`"scribe"`}},
		{[]any{"task-force", []string{}}, []string{"task-force", "builder", "checker"}, []string{"at least one", `"implementer"`, `"reviewer"`}},
	} {
		got := r.refused("POST", missionsURL, fields("sweep", c.changes...), 400, c.fields[0], "")
		var all []string
		for _, p := range got.Problems {
			all = append(all, p.Field)
		}
		if !slices.Equal(all, c.fields) {
			t.Errorf("%v: problems on %v, want %v", c.changes, all, c.fields)
			continue
		}
		for i, p := range got.Problems {
			if !strings.Contains(p.Message, c.names[i]) {
				t.Errorf("%v: %s says %q, want it to hold %s", c.changes, p.Field, p.Message, c.names[i])
			}
		}
	}
}

func TestCreateMissionRefusesAReservedBuiltInOrTakenName(t *testing.T) {
	r := newMissions(t)
	writeFile(t, filepath.Join(r.builtIn, "triage.md"), validMission("triage"))
	r.put("sweep.md", validMission("sweep"))
	r.put("Ship-It.md", "not a mission\n")
	r.link("gone.md", filepath.Join(r.home, "nowhere"))
	for _, name := range []string{"nul", "build", "review", "triage", "sweep", "ship-it", "gone"} {
		r.refused("POST", missionsURL, fields(name), 409, "name", "")
	}
}

func TestMissionWritesGoThroughNoLinkedFolder(t *testing.T) {
	r := newMissions(t)
	outside := t.TempDir()
	if err := os.MkdirAll(filepath.Dir(r.dir), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, r.dir); err != nil {
		t.Fatal(err)
	}
	status, body := r.do("POST", missionsURL, fields("sweep"))
	if entries, _ := os.ReadDir(outside); status != 409 || len(entries) != 0 {
		t.Errorf("POST = %d %s, outside holds %v", status, body, entries)
	}
}

func TestEditMissionSavesTheFieldsAndDropsWhatCommodoreDoesntKnow(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", strings.Replace(validMission("sweep"), "name: sweep\n", "name: sweep\nflavor: salt\n", 1))
	was := r.revision("sweep")
	r.wrote("PUT", missionsURL+"/sweep", fields("sweep", "delivery", "A report.", "revision", was), 200, "sweep")
	m, warnings := r.read("sweep")
	if m.Delivery != "A report." || len(warnings) != 0 {
		t.Errorf("sweep = %+v, warnings %+v", m, warnings)
	}
	if r.revision("sweep") == was {
		t.Error("the revision didn't change with the file")
	}
	r.refused("PUT", missionsURL+"/sweep", fields("sweep", "checker", "implementer", "revision", r.revision("sweep")), 400, "checker", "")
}

func TestAMissionWriteOverAFileThatChangedIsStaleAndChangesNothing(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	was := r.revision("sweep")
	r.put("sweep.md", validMission("sweep")+"A second step.\n")
	for _, revision := range []any{was, "", nil} {
		r.refused("PUT", missionsURL+"/sweep", fields("sweep", "revision", revision), 409, "", "stale")
		r.refused("POST", missionsURL+"/sweep/rename", map[string]any{"to": "tidy", "revision": revision}, 409, "", "stale")
		r.refused("DELETE", missionsURL+"/sweep", map[string]any{"revision": revision}, 409, "", "stale")
	}
}

func TestAMissionThatIsGoneIsNotFound(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	was := r.revision("sweep")
	r.refused("PUT", missionsURL+"/tidy", fields("tidy", "revision", was), 404, "", "")
	r.refused("POST", missionsURL+"/tidy/rename", map[string]any{"to": "neat", "revision": was}, 404, "", "")
	r.refused("DELETE", missionsURL+"/tidy", map[string]any{"revision": was}, 404, "", "")
}

func TestALinkIsNotWrittenThroughAndDeletingItLeavesItsTarget(t *testing.T) {
	r := newMissions(t)
	outside := filepath.Join(r.home, "outside.md")
	writeFile(t, outside, validMission("sweep"))
	r.link("sweep.md", outside)
	revision := r.broken("sweep.md").Revision
	r.refused("PUT", missionsURL+"/sweep", fields("sweep", "delivery", "A report.", "revision", revision), 409, "", "")
	r.refused("POST", missionsURL+"/sweep/rename", map[string]any{"to": "tidy", "revision": revision}, 409, "", "")
	r.refused("PUT", missionsURL+"/broken/sweep.md", fields("sweep", "revision", revision), 409, "", "")
	if got := readFile(t, outside); got != validMission("sweep") {
		t.Errorf("the link's target = %q", got)
	}
	r.wrote("DELETE", missionsURL+"/sweep", map[string]any{"revision": revision}, 200, "sweep")
	if got := r.names(); len(got) != 0 {
		t.Errorf("folder = %v, want the link gone", got)
	}
	if got := readFile(t, outside); got != validMission("sweep") {
		t.Errorf("the link's target after DELETE = %q", got)
	}
}

func TestAMissionRewrittenWhileTheListIsReadShowsTheNewTextWithItsRevision(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	after := strings.Replace(validMission("sweep"), "A pull request.", "A report.", 1)
	crewapi.AfterListingMissions(t, func() { r.put("sweep.md", strings.Replace(after, "---\n", "---\nowner: me\n", 1)) })
	got := r.list()
	if len(got.Missions) != 1 || got.Missions[0].Delivery != "A report." {
		t.Fatalf("missions = %+v, want the text the revision is of", got.Missions)
	}
	if len(got.Warnings) != 1 || got.Warnings[0].Code != "unknown-field" {
		t.Errorf("warnings = %+v, want the new text's unknown field", got.Warnings)
	}
}

func TestAMissionThatBreaksWhileTheListIsReadIsListedAsBroken(t *testing.T) {
	for name, text := range map[string]string{"invalid": "Read every file.\n", "too large": strings.Repeat("x", 70000)} {
		t.Run(name, func(t *testing.T) {
			r := newMissions(t)
			r.put("sweep.md", validMission("sweep"))
			crewapi.AfterListingMissions(t, func() { r.put("sweep.md", text) })
			got := r.list()
			if len(got.Missions) != 0 || len(got.Broken) != 1 || got.Broken[0].File != "sweep.md" || got.Broken[0].Message == "" {
				t.Errorf("missions = %+v, broken = %+v, want sweep.md in broken", got.Missions, got.Broken)
			}
		})
	}
}

func TestSavingABrokenFileAsTextNamesEveryFieldsProblem(t *testing.T) {
	r := newMissions(t)
	r.put("prose.md", "Read every file.\n")
	text := strings.NewReplacer("checker: reviewer", "checker: implementer", "stop-rule: CI is green.", `stop-rule: ""`, "delivery: A pull request.", `delivery: ""`).Replace(validMission("sweep"))
	got := r.refused("PUT", missionsURL+"/broken/prose.md", map[string]any{"text": text, "revision": r.broken("prose.md").Revision}, 400, "checker", "")
	var all []string
	for _, p := range got.Problems {
		all = append(all, p.Field)
		if !strings.Contains(p.Message, strings.TrimSuffix(p.Field, "procedure")) {
			t.Errorf("message %q doesn't say it is about %s", p.Message, p.Field)
		}
	}
	if want := []string{"checker", "stop-rule", "delivery"}; !slices.Equal(all, want) {
		t.Errorf("problems = %v, want %v", all, want)
	}
}

func TestRenameSaysBothFilesAreThereWhenItCantBeUndone(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	revision := r.revision("sweep")
	crewapi.FailRemovingMission(t, "sweep.md")
	crewapi.FailRemovingMission(t, "tidy.md")
	status, body := r.do("POST", missionsURL+"/sweep/rename", map[string]any{"to": "tidy", "revision": revision})
	if status != 409 || !strings.Contains(body, "both") || strings.Contains(body, "nothing changed") {
		t.Errorf("rename = %d %s, want a 409 saying both files are there", status, body)
	}
	if got := r.names(); !slices.Equal(got, []string{"sweep.md", "tidy.md"}) {
		t.Errorf("folder = %v", got)
	}
}

func TestRenameMissionMovesItUnderTheNewName(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	r.wrote("POST", missionsURL+"/sweep/rename", map[string]any{"to": "tidy", "revision": r.revision("sweep")}, 200, "tidy")
	if got := r.names(); !slices.Equal(got, []string{"tidy.md"}) {
		t.Fatalf("folder = %v", got)
	}
	if m, _ := r.read("tidy"); m.PickMeWhen != "Pick sweep." {
		t.Errorf("tidy = %+v", m)
	}
}

func TestRenameMissionRefusesAName(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	r.put("Tidy.md", "not a mission\n")
	was := r.revision("sweep")
	for name, status := range map[string]int{"tidy": 409, "build": 409, "nul": 409, "Big Sweep": 400, "../x": 400, "": 400, "sweep": 400} {
		r.refused("POST", missionsURL+"/sweep/rename", map[string]any{"to": name, "revision": was}, status, "name", "")
	}
}

func TestDeleteMissionRemovesItsFile(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	r.put("tidy.md", validMission("tidy"))
	r.wrote("DELETE", missionsURL+"/sweep", map[string]any{"revision": r.revision("sweep")}, 200, "sweep")
	if got := r.names(); !slices.Equal(got, []string{"tidy.md"}) {
		t.Errorf("folder = %v", got)
	}
}

// A mission may be called broken, beside the routes of that name.
func TestAMissionNamedBrokenIsEditedAndDeletedLikeAnyOther(t *testing.T) {
	r := newMissions(t)
	r.wrote("POST", missionsURL, fields("broken"), 201, "broken")
	r.wrote("PUT", missionsURL+"/broken", fields("broken", "revision", r.revision("broken")), 200, "broken")
	r.wrote("DELETE", missionsURL+"/broken", map[string]any{"revision": r.revision("broken")}, 200, "broken")
}

func TestFixingABrokenFileWithRawTextWritesItByteForByteUnderTheNameInIt(t *testing.T) {
	r := newMissions(t)
	r.put("prose.md", "Read every file.\n")
	text := strings.ReplaceAll(strings.Replace(validMission("sweep"), "name: sweep\n", "name: sweep\nflavor: salt\n", 1), "\n", "\r\n")
	r.wrote("PUT", missionsURL+"/broken/prose.md", map[string]any{"text": text, "revision": r.broken("prose.md").Revision}, 200, "sweep")
	if got := r.folder(); !reflect.DeepEqual(got, map[string]string{"sweep.md": text}) {
		t.Errorf("folder = %q", got)
	}
}

func TestFixingABrokenFileWithFieldsWritesAValidMission(t *testing.T) {
	r := newMissions(t)
	r.put("unruly.md", noStopRule("unruly"))
	url := missionsURL + "/broken/unruly.md"
	revision := r.broken("unruly.md").Revision
	r.refused("PUT", url, fields("unruly", "stop-rule", "", "revision", revision), 400, "stop-rule", "")
	r.wrote("PUT", url, fields("unruly", "revision", revision), 200, "unruly")
	if got := r.list(); len(got.Broken) != 0 || !slices.Equal(r.names(), []string{"unruly.md"}) {
		t.Errorf("broken = %+v, folder %v", got.Broken, r.names())
	}
}

// On a disk that ignores case both names are one file, so writing the new and removing the old would lose it.
func TestFixingAFileWhoseNameDiffersOnlyByCaseKeepsTheMission(t *testing.T) {
	r := newMissions(t)
	r.put("Foo.md", validMission("foo"))
	r.wrote("PUT", missionsURL+"/broken/Foo.md", map[string]any{"text": validMission("foo"), "revision": r.broken("Foo.md").Revision}, 200, "foo")
	if got := r.folder(); !reflect.DeepEqual(got, map[string]string{"foo.md": validMission("foo")}) {
		t.Errorf("folder = %q", got)
	}
}

func TestAWriteNeverTakesTheNameOfAFileThatDiffersOnlyByCase(t *testing.T) {
	r := newMissions(t)
	r.put("probe", "")
	if _, err := os.Lstat(filepath.Join(r.dir, "PROBE")); err == nil {
		t.Skip("this disk holds names that differ only by case as one file")
	}
	if err := os.Remove(filepath.Join(r.dir, "probe")); err != nil {
		t.Fatal(err)
	}
	r.put("Foo.md", noStopRule("foo"))
	r.put("foo.md", validMission("foo"))
	url, revision := missionsURL+"/broken/Foo.md", r.broken("Foo.md").Revision
	r.refused("PUT", url, map[string]any{"text": validMission("foo"), "revision": revision}, 409, "name", "")
	r.refused("PUT", url, fields("foo", "revision", revision), 409, "name", "")

	r.put("Sweep.md", validMission("sweep"))
	before := r.folder()
	written, err := crewapi.KeepMission(r.home, "work", nil, "sweep", validMission("sweep"))
	wantRefusedNaming(t, written, err, "sweep.md")
	assertSame(t, before, r.folder())

	// Here Foo.shared.json would belong to Foo.md, but foo.shared.json has no foo.md.
	if err := os.Remove(filepath.Join(r.dir, "foo.md")); err != nil {
		t.Fatal(err)
	}
	r.put("foo.shared.json", "{}")
	r.refusedForSidecar("PUT", url, map[string]any{"text": validMission("foo"), "revision": revision}, "foo")

	if err := os.Remove(filepath.Join(r.dir, "foo.shared.json")); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(r.dir, "Sweep.md")); err != nil {
		t.Fatal(err)
	}
	r.wrote("PUT", url, map[string]any{"text": validMission("foo"), "revision": revision}, 200, "foo")
	assertSame(t, map[string]string{"foo.md": validMission("foo")}, r.folder())
}

func TestFixingABrokenFileRefusesWithoutWritingAnything(t *testing.T) {
	r := newMissions(t)
	r.put("prose.md", "Read every file.\n")
	r.put("Tidy.md", "not a mission\n")
	r.put("sweep.md", validMission("sweep"))
	r.put("build.md", validMission("build"))
	url := missionsURL + "/broken/prose.md"
	revision := r.broken("prose.md").Revision
	for _, name := range []string{"sweep", "tidy", "review", "nul"} {
		r.refused("PUT", url, map[string]any{"text": validMission(name), "revision": revision}, 409, "name", "")
		r.refused("PUT", url, fields(name, "revision", revision), 409, "name", "")
	}
	// A file Commodore ignores for its name has to be given another.
	r.refused("PUT", missionsURL+"/broken/build.md", map[string]any{"text": validMission("build"), "revision": r.broken("build.md").Revision}, 409, "name", "")
	for _, text := range []string{"Still no frontmatter.\n", noStopRule("neat")} {
		if status, body := r.do("PUT", url, map[string]any{"text": text, "revision": revision}); status != 400 || len(r.folder()) != 4 {
			t.Errorf("invalid text = %d %s, folder %v", status, body, r.names())
		}
	}
	for _, old := range []any{"", "0000", nil} {
		r.refused("PUT", url, map[string]any{"text": validMission("neat"), "revision": old}, 409, "", "stale")
		r.refused("DELETE", url, map[string]any{"revision": old}, 409, "", "stale")
	}
	r.put("prose.md", "Edited since.\n")
	r.refused("PUT", url, map[string]any{"text": validMission("neat"), "revision": revision}, 409, "", "stale")
	r.refused("DELETE", url, map[string]any{"revision": revision}, 409, "", "stale")
}

func TestFixingUnderANewNameKeepsOnlyTheOldFileWhenItCantBeRemoved(t *testing.T) {
	r := newMissions(t)
	r.put("prose.md", "Read every file.\n")
	revision := r.broken("prose.md").Revision
	crewapi.FailRemovingMission(t, "prose.md")
	r.refused("PUT", missionsURL+"/broken/prose.md", map[string]any{"text": validMission("neat"), "revision": revision}, 409, "", "")
}

func TestRenameKeepsOnlyTheOldFileWhenItCantBeRemoved(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	revision := r.revision("sweep")
	crewapi.FailRemovingMission(t, "sweep.md")
	r.refused("POST", missionsURL+"/sweep/rename", map[string]any{"to": "tidy", "revision": revision}, 409, "", "")
}

func TestDeletingABrokenFileRemovesThatFileAlone(t *testing.T) {
	r := newMissions(t)
	outside := filepath.Join(r.home, "outside.md")
	writeFile(t, outside, "keep me\n")
	r.put("fine.md", validMission("fine"))
	r.put("prose.md", "Read every file.\n")
	r.put("huge.md", strings.Repeat("x", 70000))
	r.link("linked.md", outside)
	r.link("dangling.md", filepath.Join(r.home, "nowhere"))
	for _, file := range []string{"prose.md", "huge.md", "linked.md", "dangling.md"} {
		r.wrote("DELETE", missionsURL+"/broken/"+file, map[string]any{"revision": r.broken(file).Revision}, 200, strings.TrimSuffix(file, ".md"))
	}
	if got := r.names(); !slices.Equal(got, []string{"fine.md"}) {
		t.Errorf("folder = %v", got)
	}
	if got := readFile(t, outside); got != "keep me\n" {
		t.Errorf("the link's target = %q", got)
	}
}

func TestALinkPointedSomewhereElseIsStale(t *testing.T) {
	r := newMissions(t)
	r.link("linked.md", filepath.Join(r.home, "one"))
	revision := r.broken("linked.md").Revision
	if err := os.Remove(filepath.Join(r.dir, "linked.md")); err != nil {
		t.Fatal(err)
	}
	r.link("linked.md", filepath.Join(r.home, "two"))
	r.refused("DELETE", missionsURL+"/broken/linked.md", map[string]any{"revision": revision}, 409, "", "stale")
}

func TestAFileNoOneCanReadHasNoRevisionAndCanStillBeDeleted(t *testing.T) {
	testexe.NeedFileModes(t)
	r := newMissions(t)
	r.put("locked.md", validMission("locked"))
	path := filepath.Join(r.dir, "locked.md")
	if err := os.Chmod(path, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(path, 0o600) })
	b := r.broken("locked.md")
	if b.Revision != nil || b.Text != nil {
		t.Fatalf("locked.md = %+v, want no revision and no text", b)
	}
	if status, body := r.do("DELETE", missionsURL+"/broken/locked.md", map[string]any{"revision": nil}); status != 200 || exists(path) {
		t.Errorf("DELETE = %d %s", status, body)
	}
}

func TestABrokenFileNameReachesNothingOutsideTheFolder(t *testing.T) {
	r := newMissions(t)
	text := "Read every file.\n"
	r.put("prose.md", text)
	outside := filepath.Join(filepath.Dir(r.dir), "secret.md")
	writeFile(t, outside, text) // the same bytes, so the revision would pass
	revision := r.broken("prose.md").Revision
	for _, file := range []string{"..%2Fsecret.md", "%2E%2E%2Fsecret.md", "%2E%2E", "..%5Csecret.md", "sub%2Fprose.md", "PROSE.md", "prose"} {
		for _, method := range []string{"DELETE", "PUT"} {
			status, body := r.do(method, missionsURL+"/broken/"+file, map[string]any{"text": validMission("neat"), "revision": revision})
			var out refusal
			if err := json.Unmarshal([]byte(body), &out); (status != 400 && status != 404) || err != nil || out.Error == "" {
				t.Errorf("%s %s = %d %s, want it refused", method, file, status, body)
			}
		}
	}
	if !exists(outside) || readFile(t, outside) != text || !slices.Equal(r.names(), []string{"prose.md"}) {
		t.Errorf("outside or folder %v changed", r.names())
	}
}

func TestListMissionsWithACommodoreThatShipsNoMissionsSaysToUpdateIt(t *testing.T) {
	r := newMissions(t)
	if err := os.RemoveAll(r.builtIn); err != nil {
		t.Fatal(err)
	}
	got := r.list()
	if len(got.BuiltIn) != 0 || got.BuiltInReason == nil || *got.BuiltInReason != "This Commodore has no built-in missions. Update it." {
		t.Errorf("built_in = %+v, reason %v", got.BuiltIn, got.BuiltInReason)
	}
}

// The form is checked field by field and a raw file by Commodore's rules; both must blame the same field.
func TestTheFormAndTheFileCheckBlameTheSameField(t *testing.T) {
	r := newMissions(t)
	r.put("prose.md", "Read every file.\n")
	revision := r.broken("prose.md").Revision
	for _, c := range []struct {
		field, line, with string
		value             any
	}{
		{"pick-me-when", "pick-me-when: Pick sweep.", `pick-me-when: ""`, ""},
		{"source-of-truth", "source-of-truth: The issue.", `source-of-truth: ""`, ""},
		{"task-force", "task-force: [implementer, reviewer]", "task-force: [implementer, implementer]", []string{"implementer", "implementer"}},
		{"builder", "builder: implementer", "builder: scribe", "scribe"},
		{"checker", "checker: reviewer", "checker: implementer", "implementer"},
		{"stop-rule", "stop-rule: CI is green.", `stop-rule: ""`, ""},
		{"delivery", "delivery: A pull request.", `delivery: ""`, ""},
		{"procedure", "Read the task.", "", ""},
	} {
		text := strings.Replace(validMission("sweep"), c.line, c.with, 1)
		if c.field == "procedure" {
			text = strings.Replace(validMission("sweep"), "Read the task.\n", "", 1)
		}
		r.refused("POST", missionsURL, fields("sweep", c.field, c.value), 400, c.field, "")
		r.refused("PUT", missionsURL+"/broken/prose.md", map[string]any{"text": text, "revision": revision}, 400, c.field, "")
	}
}
