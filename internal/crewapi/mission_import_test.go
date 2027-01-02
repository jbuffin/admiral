// Tests of importing a fleet mission from a source repo, and of browsing its missions/ folder.
package crewapi_test

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
)

var sweep = upstream{owner: "hubot", repo: "plans", name: "sweep", folder: "missions", text: validMission("sweep")}

type missionImp struct {
	*pubFixture
	dir string
}

func newMissionImp(t *testing.T, o impOpts) *missionImp {
	p := newImp(t, o)
	return &missionImp{pubFixture: p, dir: filepath.Join(p.home, "fleets", "work", "missions")}
}

func (m *missionImp) call(method, suffix string, body any) (int, map[string]any) {
	m.t.Helper()
	status, text := m.do(method, missionsURL+suffix, body)
	out := parse(m.t, text)
	if out == nil {
		out = map[string]any{"error": text}
	}
	return status, out
}

func (m *missionImp) preview(ref string) (int, map[string]any) {
	m.t.Helper()
	return m.call("POST", "/imports/preview", map[string]any{"ref": ref})
}

// importBody is what the page posts after a preview, with overrides.
func (m *missionImp) importBody(pv, extra map[string]any) (int, map[string]any) {
	m.t.Helper()
	body := map[string]any{"repo": str(pv, "owner") + "/" + str(pv, "repo"), "path": pv["path"], "commit": pv["commit"], "sha256": pv["sha256"]}
	for k, v := range extra {
		body[k] = v
	}
	return m.call("POST", "/imports", body)
}

func (m *missionImp) previewOK(u upstream) map[string]any {
	m.t.Helper()
	m.gh.seed(u)
	status, pv := m.preview(u.full() + "/missions/" + u.name)
	if status != 200 {
		m.t.Fatalf("preview %s: %d %v", u.name, status, pv)
	}
	return pv
}

func (m *missionImp) file(name string) string { return filepath.Join(m.dir, name+".md") }

func (m *missionImp) side(name string) string { return filepath.Join(m.dir, name+".shared.json") }

func (m *missionImp) readSide(name string, side *crewapi.Sidecar) {
	m.t.Helper()
	if err := json.Unmarshal([]byte(readFile(m.t, m.side(name))), side); err != nil {
		m.t.Fatal(err)
	}
}

// folder is every file of the fleet's missions directory with its bytes.
func (m *missionImp) folder() map[string]string {
	out := map[string]string{}
	entries, _ := os.ReadDir(m.dir)
	for _, e := range entries {
		if !e.IsDir() {
			out[e.Name()] = slurp(filepath.Join(m.dir, e.Name()))
		}
	}
	return out
}

func (m *missionImp) wantFolder(what string, want map[string]string) {
	m.t.Helper()
	if got := m.folder(); !reflect.DeepEqual(got, want) {
		m.t.Errorf("%s: missions directory = %q, want %q", what, got, want)
	}
}

func TestAMissionImportsFromAShortRefATagAndABlobURL(t *testing.T) {
	for name, c := range map[string]struct {
		ref, gitRef, branch, repoPath string
		tags                          []string
		tag                           any
	}{
		"short ref":         {ref: "hubot/plans/missions/sweep"},
		"short ref with md": {ref: "hubot/plans/missions/sweep.md"},
		"at a tag":          {ref: "hubot/plans/missions/sweep@v2", gitRef: "v2", tags: []string{"v2"}, tag: "v2"},
		"blob URL":          {ref: "https://github.com/hubot/plans/blob/trunk/missions/sweep.md", gitRef: "trunk", branch: "trunk"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMissionImp(t, impOpts{})
			u := sweep
			u.ref, u.branch, u.tags = c.gitRef, c.branch, c.tags
			m.gh.seed(u)

			status, pv := m.preview(c.ref)
			wantStatus(t, "preview", status, 200, pv)
			for field, want := range map[string]any{"owner": "hubot", "repo": "plans", "path": "missions/sweep.md",
				"commit": commitSHA, "tag": c.tag, "bytes": u.text, "sha256": hexSum(u.text), "clash": nil} {
				if !reflect.DeepEqual(pv[field], want) {
					t.Errorf("preview %s = %#v, want %#v", field, pv[field], want)
				}
			}
			if blob := str(pv, "blob"); blob != u.blob() {
				t.Errorf("preview blob = %q, want %q", blob, u.blob())
			}
			if _, ok := pv["missing_skills"]; ok {
				t.Error("a mission preview carries missing_skills")
			}
			card := cardOf(pv)
			for field, want := range map[string]string{"name": "sweep", "pick-me-when": "Pick sweep.", "source-of-truth": "The issue.",
				"builder": "implementer", "checker": "reviewer", "stop-rule": "CI is green.", "delivery": "A pull request."} {
				if got := str(card, field); got != want {
					t.Errorf("card %s = %q, want %q", field, got, want)
				}
			}
			if !reflect.DeepEqual(card["task-force"], []any{"implementer", "reviewer"}) || strings.TrimSpace(str(card, "procedure")) != "Read the task." {
				t.Errorf("card task-force and procedure = %v, %q", card["task-force"], card["procedure"])
			}
			m.wantFolder("after preview", map[string]string{})

			status, out := m.importBody(pv, nil)
			wantStatus(t, "import", status, 200, out)
			if got := readFile(t, m.file("sweep")); got != u.text {
				t.Errorf("imported file = %q, want the upstream bytes", got)
			}
			var side crewapi.Sidecar
			m.readSide("sweep", &side)
			if side.Repo != "hubot/plans" || side.Path != "missions/sweep.md" || side.UpstreamName != "sweep" ||
				side.Commit != commitSHA || side.UpstreamBlob != u.blob() || side.ContentSHA256 != hexSum(u.text) || side.Host != "github.com" {
				t.Errorf("sidecar = %+v", side)
			}
			if tag := c.tag; (side.Tag == nil) != (tag == nil) || (side.Tag != nil && *side.Tag != tag) {
				t.Errorf("sidecar tag = %v, want %v", side.Tag, tag)
			}
			status, got := m.call("GET", "", nil)
			wantStatus(t, "the missions", status, 200, got)
			var listed map[string]any
			for _, r := range missionRows(got) {
				if row, _ := r.(map[string]any); row["name"] == "sweep" {
					listed = row
				}
			}
			if listed == nil || listed["shared"] == nil || listed["shared_url"] == nil {
				t.Errorf("listed mission = %v, want sweep with its shared mark and link", listed)
			}
		})
	}
}

func TestImportingUnderAMissionsOwnNameKeepsItsBytesWithUnknownFieldsAndAWarning(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	u := sweep
	u.text = missionWith("sweep", "name: sweep\n", "# kept\nname: sweep\ncadence: weekly\n")
	pv := m.previewOK(u)

	if !reflect.DeepEqual(pv["warnings"], []any{"unknown field cadence, ignored"}) {
		t.Errorf("warnings = %v", pv["warnings"])
	}
	status, out := m.importBody(pv, map[string]any{"name": "sweep"})
	wantStatus(t, "import", status, 200, out)
	if got := readFile(t, m.file("sweep")); got != u.text {
		t.Errorf("imported file = %q, want %q", got, u.text)
	}
}

func TestImportingUnderAnotherNameChangesOnlyTheNameLine(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	u := sweep
	u.text = missionWith("sweep", "\nRead the task.\n", "\nRead the task.\nname: sweep\n")
	pv := m.previewOK(u)

	status, out := m.importBody(pv, map[string]any{"name": "tidy"})
	wantStatus(t, "import", status, 200, out)
	lines := strings.Split(readFile(t, m.file("tidy")), "\n")
	want := strings.Split(u.text, "\n")
	if len(lines) != len(want) {
		t.Fatalf("imported file = %q", lines)
	}
	for i := range want {
		if i == 1 {
			if lines[i] != `name: tidy` && lines[i] != `name: "tidy"` {
				t.Errorf("name line = %q", lines[i])
			}
		} else if lines[i] != want[i] {
			t.Errorf("line %d = %q, want %q", i+1, lines[i], want[i])
		}
	}
	var side crewapi.Sidecar
	m.readSide("tidy", &side)
	if side.Path != "missions/sweep.md" || side.UpstreamName != "sweep" || side.ContentSHA256 != hexSum(readFile(t, m.file("tidy"))) {
		t.Errorf("sidecar = %+v", side)
	}
}

func TestAMissionFileThatBreaksARuleIsRefusedOnPreviewAndOnImport(t *testing.T) {
	// validMission's procedure is line 12.
	const task = "Read the task."
	for name, c := range map[string]struct {
		text, name string
		want       []string
	}{
		"not UTF-8":               {text: missionWith("sweep", task, task+" \xff"), want: []string{"UTF-8", "line 12"}},
		"a bidi override":         {text: missionWith("sweep", task, task+"\u202e"), want: []string{"U+202E", "line 12"}},
		"a tag character":         {text: missionWith("sweep", task, task+"\U000E0100"), want: []string{"U+E0100", "line 12"}},
		"a filler in a comment":   {text: missionWith("sweep", "name: sweep\n", "# \u3164\nname: sweep\n"), want: []string{"U+3164", "line 2"}},
		"a byte order mark":       {text: "\ufeff" + validMission("sweep"), want: []string{"U+FEFF", "line 1"}},
		"CRLF":                    {text: strings.ReplaceAll(validMission("sweep"), "\n", "\r\n"), want: []string{"U+000D", "line 1"}},
		"too large":               {text: validMission("sweep") + strings.Repeat("a", 64<<10), want: []string{"64 KiB"}},
		"no delivery":             {text: missionWith("sweep", "delivery: A pull request.\n", ""), want: []string{"delivery"}},
		"another name than stem":  {text: validMission("tidy"), want: []string{"name"}},
		"renamed to its bad name": {text: validMission("tidy"), name: "tidy", want: []string{"name"}},
		"renamed to a YAML bool":  {text: validMission("sweep"), name: "true", want: []string{"name"}},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMissionImp(t, impOpts{})
			u := sweep
			u.text = c.text
			m.gh.seed(u)
			wantRefused := func(step string, status int, out map[string]any) {
				t.Helper()
				wantStatus(t, step, status, 422, out)
				for _, want := range c.want {
					if !strings.Contains(strings.ToLower(errText(out)), strings.ToLower(want)) {
						t.Errorf("%s error = %q, want it to say %s", step, errText(out), want)
					}
				}
			}
			// A case with a new name is about the import alone.
			if c.name == "" {
				status, out := m.preview("hubot/plans/missions/sweep")
				wantRefused("preview", status, out)
			}
			body := map[string]any{"repo": "hubot/plans", "path": "missions/sweep.md", "commit": commitSHA, "sha256": hexSum(u.text)}
			if c.name != "" {
				body["name"] = c.name
			}
			status, out := m.call("POST", "/imports", body)
			wantRefused("import", status, out)
			m.wantFolder("after a refusal", map[string]string{})
		})
	}
}

func TestATakenMissionNameIsRefusedWithASuggestionAndNothingIsOverwritten(t *testing.T) {
	const theirs = "not a mission\n"
	for name, c := range map[string]struct {
		upstream  string
		have      map[string]string // fleet files present before
		builtIn   string
		suggested any
	}{
		"a fleet mission":          {upstream: "sweep", have: map[string]string{"sweep.md": validMission("sweep")}, suggested: "sweep-hubot"},
		"a name differing in case": {upstream: "sweep", have: map[string]string{"Sweep.md": theirs}, suggested: "sweep-hubot"},
		"identical bytes edited":   {upstream: "sweep", have: map[string]string{"sweep.md": theirs}, suggested: "sweep-hubot"},
		"a leftover sidecar":       {upstream: "sweep", have: map[string]string{"sweep.shared.json": theirs}, suggested: "sweep-hubot"},
		"a built-in of the dock":   {upstream: "sweep", builtIn: "sweep", suggested: "sweep-hubot"},
		"a fixed built-in name":    {upstream: "build", suggested: "build-hubot"},
		"the suggestion too": {upstream: "sweep", have: map[string]string{"sweep.md": theirs, "sweep-hubot.md": theirs},
			suggested: nil},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMissionImp(t, impOpts{})
			for file, text := range c.have {
				writeFile(t, filepath.Join(m.dir, file), text)
			}
			if c.builtIn != "" {
				writeFile(t, filepath.Join(filepath.Dir(m.builtIns), "missions", c.builtIn+".md"), validMission(c.builtIn))
			}
			before := m.folder()
			u := sweep
			u.name, u.text = c.upstream, validMission(c.upstream)
			pv := m.previewOK(u)

			clash, _ := pv["clash"].(map[string]any)
			if clash == nil || clash["name"] != c.upstream || clash["suggested"] != c.suggested {
				t.Errorf("clash = %v, want %s suggesting %v", pv["clash"], c.upstream, c.suggested)
			}
			status, out := m.importBody(pv, nil)
			wantStatus(t, "import", status, 409, out)
			if want := "A mission named " + c.upstream + " is already in this fleet. Choose another name."; errText(out) != want {
				t.Errorf("error = %q, want %q", errText(out), want)
			}
			if got, ok := out["suggested"]; !ok || got != c.suggested {
				t.Errorf("suggested = %v (present %v), want %v", got, ok, c.suggested)
			}
			m.wantFolder("after the refusal", before)
		})
	}
}

func TestAReservedMissionNameIs422WithNoSuggestion(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	pv := m.previewOK(sweep)

	status, out := m.importBody(pv, map[string]any{"name": "con"})

	wantStatus(t, "import", status, 422, out)
	wantText(t, "import", out, "con")
	if _, ok := out["suggested"]; ok {
		t.Errorf("suggested = %v for a reserved name", out["suggested"])
	}
	m.wantFolder("after the refusal", map[string]string{})
}

func TestAMissionThatChangedSinceThePreviewIs409(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	pv := m.previewOK(sweep)
	changed := sweep
	changed.text = missionWith("sweep", "Read the task.", "Do something else.")
	m.gh.unseed()
	m.gh.seed(changed)

	status, out := m.importBody(pv, nil)

	wantStatus(t, "import", status, 409, out)
	if errText(out) != "The file changed since the preview. Preview it again." || str(out, "kind") != "changed" {
		t.Errorf("answer = %v", out)
	}
	m.wantFolder("after the refusal", map[string]string{})
}

func TestAMissionImportPathOutsideMissionsIs400AndReadsNothing(t *testing.T) {
	m := newMissionImp(t, impOpts{})

	status, out := m.call("POST", "/imports", map[string]any{"repo": "hubot/plans", "path": "crew/sweep.md", "commit": commitSHA, "sha256": hexSum("x")})

	wantStatus(t, "import", status, 400, out)
	wantText(t, "import", out, "path must be missions/<name>.md")
	if n := len(m.gh.calls()); n != 0 {
		t.Errorf("%d gh calls", n)
	}
}

func TestAMissionWhoseSidecarCannotBeWrittenStaysAPlainMissionAndTheAnswerSaysSo(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	pv := m.previewOK(sweep)
	crewapi.FailSidecarWrites(t)

	status, out := m.importBody(pv, nil)

	wantStatus(t, "import", status, 500, out)
	const want = "Imported sweep, but Admiral couldn't save who shared it: the disk is full. It is a plain fleet mission now."
	if errText(out) != want {
		t.Errorf("error = %q, want %q", errText(out), want)
	}
	if out["kind"] != "sidecar" {
		t.Errorf("kind = %v, want sidecar, which tells the page the mission was written", out["kind"])
	}
	m.wantFolder("after the failure", map[string]string{"sweep.md": sweep.text})
}

func TestAnActorGets403OnEveryMissionImportRoute(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	for _, route := range []struct{ method, path string }{
		{"POST", "/imports/preview"}, {"POST", "/imports"}, {"GET", "/sources/hubot/plans"},
	} {
		req, _ := http.NewRequest(route.method, m.srv.URL+missionsURL+route.path, strings.NewReader("{}"))
		req.Header.Set(botHeader, "work")
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		status, text := resp.StatusCode, string(body)
		if status != 403 || !strings.Contains(text, "Only the engineer can import missions.") {
			t.Errorf("%s %s = %d %s", route.method, route.path, status, text)
		}
	}
}

func TestAnotherKindsRefIs400SayingWhichPageBeforeAnyGitHubQuestion(t *testing.T) {
	m := newMissionImp(t, impOpts{pubOpts: pubOpts{noGitHub: true}})
	for name, c := range map[string]struct {
		preview func(string) (int, map[string]any)
		ref     string
		want    string
	}{
		"a mission on Crew": {m.importPreview, "hubot/plans/missions/sweep",
			`"hubot/plans/missions/sweep" is a mission. Import it from the Missions page.`},
		"a member on Missions": {m.preview, "hubot/crew/scout",
			`"hubot/crew/scout" is a crew member. Import it from the Crew page.`},
	} {
		status, out := c.preview(c.ref)
		if status != 400 || errText(out) != c.want {
			t.Errorf("%s = %d %q, want 400 %q", name, status, errText(out), c.want)
		}
	}
	status, out := m.preview("nonsense")
	wantStatus(t, "nonsense", status, 400, out)
	wantText(t, "nonsense", out, "<owner>/<repo>/missions/<name>")
	if n := len(m.gh.calls()); n != 0 {
		t.Errorf("%d gh calls", n)
	}
}

// --- browse ---

func listing(g *ghFake, full, folder string, names ...string) {
	var list []map[string]any
	for _, n := range names {
		list = append(list, map[string]any{"name": n, "path": folder + "/" + n, "type": "file", "sha": blobOf(strings.TrimSuffix(n, ".md") + "-upstream")})
	}
	g.ok("GET", "repos/"+full+"/contents/"+folder, list)
}

func missionRows(out map[string]any) []any {
	rows, _ := out["missions"].([]any)
	return rows
}

func TestBrowsingASourcesMissionsListsTheValidFilesWithWhatIsImported(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	pv := m.previewOK(sweep)
	status, out := m.importBody(pv, map[string]any{"name": "tidy"})
	wantStatus(t, "import", status, 200, out)
	m.gh.ok("GET", "repos/hubot/plans", repoAs("hubot/plans", "main"))
	listing(m.gh, "hubot/plans", "crew", "audit.md")
	listing(m.gh, "hubot/plans", "missions", "sweep.md", "audit.md", "Not A Name.md", "notes.txt")

	// Crew's listing of the same repo comes first, so a shared cache would show here.
	status, out = m.getJSON("/sources/hubot/plans")
	wantStatus(t, "crew browse", status, 200, out)
	status, out = m.call("GET", "/sources/hubot/plans", nil)

	wantStatus(t, "browse", status, 200, out)
	want := []any{
		map[string]any{"name": "audit", "path": "missions/audit.md", "imported": nil, "update": nil},
		map[string]any{"name": "sweep", "path": "missions/sweep.md", "imported": "tidy", "update": "unknown"},
	}
	rows := missionRows(out)
	if len(rows) != len(want) {
		t.Fatalf("rows = %v", out)
	}
	byName := map[string]map[string]any{}
	for _, r := range rows {
		row, _ := r.(map[string]any)
		byName[str(row, "name")] = row
	}
	for _, w := range want {
		w := w.(map[string]any)
		row := byName[str(w, "name")]
		if row == nil || row["path"] != w["path"] || row["imported"] != w["imported"] || row["update"] != w["update"] || row["blob"] == nil {
			t.Errorf("row = %v, want %v with a blob", row, w)
		}
	}
}

func TestBrowsingAReadableRepoWithNoMissionsFolderIsAnEmptyList(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	m.gh.ok("GET", "repos/hubot/crew", repoAs("hubot/crew", "main"))
	m.gh.answer("GET", "repos/hubot/crew/contents/missions", 404, nil, ghNotFound)

	status, text := m.do("GET", missionsURL+"/sources/hubot/crew", nil)

	if status != 200 || !strings.Contains(strings.ReplaceAll(text, " ", ""), `"missions":[]`) {
		t.Errorf("browse = %d %s, want 200 with an empty missions list", status, text)
	}
}

func TestBrowsingMissionsOfARepoGitHubWontShowIsNoAccess(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	m.gh.noAccessTo("hubot/plans")
	m.gh.answer("GET", "repos/hubot/plans/contents/missions", 404, nil, ghNotFound)

	status, out := m.call("GET", "/sources/hubot/plans", nil)

	wantStatus(t, "browse", status, 403, out)
	if str(out, "code") != "no_access" {
		t.Errorf("answer = %v", out)
	}
}

// --- sources ---

func TestASourceNeedsOnlyOneOfCrewAndMissions(t *testing.T) {
	for name, c := range map[string]struct{ crew, missions bool }{
		"only crew": {crew: true}, "only missions": {missions: true}, "both": {crew: true, missions: true},
	} {
		t.Run(name, func(t *testing.T) {
			p := newImp(t, impOpts{})
			p.gh.ok("GET", "repos/a/b", repoAs("a/b", "main"))
			for folder, has := range map[string]bool{"crew": c.crew, "missions": c.missions} {
				if has {
					listing(p.gh, "a/b", folder, "x.md")
				} else {
					p.gh.answer("GET", "repos/a/b/contents/"+folder, 404, nil, ghNotFound)
				}
			}

			status, out := p.put("/sources", map[string]any{"sources": []string{"a/b"}})

			wantStatus(t, "add", status, 200, out)
			if got := p.savedSources(); !reflect.DeepEqual(got, []string{"a/b"}) {
				t.Errorf("saved = %v", got)
			}
		})
	}
}

func TestAPreviewOfAFolderURLIsASourceOnBothPages(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	for _, ref := range []string{"https://github.com/hubot/plans", "https://github.com/hubot/plans/tree/main/missions",
		"https://github.com/hubot/plans/tree/main/crew"} {
		for page, preview := range map[string]func(string) (int, map[string]any){"crew": m.importPreview, "missions": m.preview} {
			status, out := preview(ref)
			if status != 200 || out["source"] != "hubot/plans" {
				t.Errorf("%s on %s = %d %v, want source hubot/plans", ref, page, status, out)
			}
		}
	}
}
