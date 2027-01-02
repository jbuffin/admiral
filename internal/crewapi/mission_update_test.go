// Updates of imported missions at the routes, with a fake gh and an injected clock.
package crewapi_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/crewapi"
)

var (
	oldSweep = validMission("sweep")
	newSweep = missionWith("sweep", "Read the task.", "Read the task twice.")
)

// mAtt is an imported mission as it sits on disk.
type mAtt struct {
	name, upstreamName, repo, blob, text string
}

func (a mAtt) filled() mAtt {
	if a.name == "" {
		a.name = "sweep"
	}
	if a.upstreamName == "" {
		a.upstreamName = a.name
	}
	if a.repo == "" {
		a.repo = "hubot/plans"
	}
	if a.blob == "" {
		a.blob = blobOf(a.upstreamName + "-old")
	}
	if a.text == "" {
		a.text = validMission(a.name)
	}
	return a
}

func (m *missionImp) attachMission(a mAtt) string {
	m.t.Helper()
	a = a.filled()
	writeFile(m.t, m.file(a.name), a.text)
	b, err := json.Marshal(map[string]any{
		"version": 1, "host": "github.com", "repo": a.repo, "path": "missions/" + a.upstreamName + ".md",
		"upstream_name": a.upstreamName, "commit": commit40, "tag": nil, "upstream_blob": a.blob,
		"content_sha256": hexSum(a.text), "imported_at": "2026-11-20T10:00:00Z", "updated_at": "2026-11-20T10:00:00Z",
		"from_elsewhere": "keep me",
	})
	if err != nil {
		m.t.Fatal(err)
	}
	writeFile(m.t, m.side(a.name), string(b))
	return a.text
}

func (g *ghFake) missionsUpstream(full string, blobs map[string]string) {
	g.t.Helper()
	var names []string
	for n := range blobs {
		names = append(names, n)
	}
	sort.Strings(names)
	var list []map[string]any
	for _, n := range names {
		list = append(list, map[string]any{"name": n + ".md", "path": "missions/" + n + ".md", "type": "file", "sha": blobs[n]})
	}
	g.ok("GET", "repos/"+full+"/contents/missions", list)
}

func (g *ghFake) missionListings() []string {
	g.t.Helper()
	var out []string
	for _, c := range g.calls() {
		if c.Method == "GET" && strings.HasSuffix(c.Endpoint, "/contents/missions") {
			out = append(out, strings.ToLower(c.Endpoint))
		}
	}
	return out
}

func (m *missionImp) states() map[string]string {
	m.t.Helper()
	status, out := m.call("GET", "/updates", nil)
	wantStatus(m.t, "mission updates", status, 200, out)
	states := map[string]string{}
	got, ok := out["updates"].(map[string]any)
	if !ok {
		m.t.Fatalf("mission updates = %v, want an updates object", out)
	}
	for k, v := range got {
		states[k], _ = v.(string)
	}
	return states
}

func (m *missionImp) wantStates(what string, want map[string]string) {
	m.t.Helper()
	if got := m.states(); !reflect.DeepEqual(got, want) {
		m.t.Errorf("%s: states = %v, want %v", what, got, want)
	}
}

// row is a fleet mission as GET missions lists it.
func (m *missionImp) row(name string) map[string]any {
	m.t.Helper()
	status, out := m.call("GET", "", nil)
	wantStatus(m.t, "missions", status, 200, out)
	rows, _ := out["missions"].([]any)
	for _, r := range rows {
		if row, _ := r.(map[string]any); row["name"] == name {
			return row
		}
	}
	m.t.Fatalf("no mission %s in %v", name, out)
	return nil
}

func (m *missionImp) wantRowUpdate(name string, want any) {
	m.t.Helper()
	got, present := m.row(name)["update"]
	if !present || got != want {
		m.t.Errorf("%s row update = %v (present %v), want %v", name, got, present, want)
	}
}

// --- states ---

func TestAMissionUpdateStateIsWhatTheListingSays(t *testing.T) {
	for name, tc := range map[string]struct {
		upstream func(g *ghFake)
		want     string
	}{
		"same blob": {func(g *ghFake) { g.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-old")}) }, "none"},
		"new blob":  {func(g *ghFake) { g.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-new")}) }, "available"},
		"file gone": {func(g *ghFake) { g.missionsUpstream("hubot/plans", map[string]string{"other": blobOf("x")}) }, "removed"},
		"folder gone from a readable repo": {func(g *ghFake) {
			g.answer("GET", "repos/hubot/plans/contents/missions", 404, nil, ghNotFound)
			g.ok("GET", "repos/hubot/plans", repoAs("hubot/plans", "main"))
		}, "removed"},
		"repo gone": {func(g *ghFake) {
			g.answer("GET", "repos/hubot/plans/contents/missions", 404, nil, ghNotFound)
			g.answer("GET", "repos/hubot/plans", 404, nil, ghNotFound)
		}, "no_access"},
		"folder gone and the repo unreadable for now": {func(g *ghFake) {
			g.answer("GET", "repos/hubot/plans/contents/missions", 404, nil, ghNotFound)
			g.answer("GET", "repos/hubot/plans", 500, nil, "gh: HTTP 500")
		}, "unknown"},
	} {
		t.Run(name, func(t *testing.T) {
			m := newMissionImp(t, impOpts{})
			m.attachMission(mAtt{})
			tc.upstream(m.gh)
			m.wantStates("check", map[string]string{"sweep": tc.want})
			m.wantRowUpdate("sweep", tc.want)
		})
	}
}

func TestAMissionListCarriesUpdateWithoutCallingGitHub(t *testing.T) {
	// No share repo: the published marks would ask GitHub on their own.
	m := newMissionImp(t, impOpts{pubOpts: pubOpts{noRepo: true}})
	m.attachMission(mAtt{})
	status, out := m.call("POST", "", map[string]any{"name": "plain", "pick-me-when": "Pick plain.", "source-of-truth": "The issue.",
		"task-force": []any{"implementer", "reviewer"}, "builder": "implementer", "checker": "reviewer", "stop-rule": "CI is green.",
		"delivery": "A pull request.", "procedure": "Read the task."})
	wantStatus(t, "create", status, 201, out)

	m.wantRowUpdate("sweep", "unknown")
	m.wantRowUpdate("plain", nil)
	m.wantCalls("listing the missions", 0)

	writeFile(t, m.file("sweep"), newSweep)
	m.wantRowUpdate("sweep", "none")
}

// --- checking ---

func TestMissionsAndCrewAreEachCheckedByTheirOwnPage(t *testing.T) {
	m := newMissionImp(t, impOpts{pubOpts: pubOpts{noRepo: true}})
	m.attach(att{name: "scout", repo: "hubot/plans"})
	m.attachMission(mAtt{})
	m.attachMission(mAtt{name: "audit", repo: "Hubot/Plans"})
	m.gh.upstreamListing("hubot/plans", map[string]string{"scout": blobOf("scout-old")})
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-new"), "audit": blobOf("audit-old")})
	m.gh.missionsUpstream("Hubot/Plans", map[string]string{"sweep": blobOf("sweep-new"), "audit": blobOf("audit-old")})

	m.wantStates("missions", map[string]string{"sweep": "available", "audit": "none"})
	if crew, missions := len(m.gh.listings()), len(m.gh.missionListings()); crew != 0 || missions != 1 {
		t.Errorf("opening Missions listed crew %d times and missions %d times, want 0 and 1", crew, missions)
	}
	if _, states := m.updates(); !reflect.DeepEqual(states, map[string]string{"scout": "none"}) {
		t.Errorf("crew states = %v, want scout alone", states)
	}
	if crew, missions := len(m.gh.listings()), len(m.gh.missionListings()); crew != 1 || missions != 1 {
		t.Errorf("after opening Crew: crew %d and missions %d listings, want 1 and 1", crew, missions)
	}
}

func TestOneBackgroundCheckCoversCrewAndMissions(t *testing.T) {
	t.Setenv("ADMIRAL_CREW_UPDATE_FIRST_CHECK", "1m")
	m := newMissionImp(t, impOpts{})
	clk := m.clockIt(t)
	m.gh.published("bosun")
	m.attach(att{name: "scout"})
	m.attachMission(mAtt{name: "scout"})
	m.gh.upstreamListing("hubot/crew", map[string]string{"scout": blobOf("scout-old")})
	m.gh.missionsUpstream("hubot/plans", map[string]string{"scout": blobOf("scout-new")})

	m.runChecker()
	eventually(t, "the first check to be scheduled", func() bool { return len(clk.pending()) == 1 })
	clk.fire()
	eventually(t, "the next check to be scheduled", func() bool { return reflect.DeepEqual(clk.pending(), []time.Duration{24 * time.Hour}) })

	if got := m.gh.missionListings(); !reflect.DeepEqual(got, []string{"repos/hubot/plans/contents/missions"}) {
		t.Errorf("mission listings = %v, want the source's alone and never the share repo's", got)
	}
	// A member and a mission of one name keep their own states.
	m.wantRowUpdate("scout", "available")
	if got := m.peekUpdate("scout"); got != "none" {
		t.Errorf("member scout = %q, want none", got)
	}
}

func TestAMissionCheckIsReusedForFiveMinutes(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	clk := m.clockIt(t)
	m.attachMission(mAtt{})
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-old"), "audit": blobOf("audit-new")})
	m.states()
	clk.advance(4*time.Minute + 59*time.Second)
	m.states()
	if n := len(m.gh.missionListings()); n != 1 {
		t.Fatalf("%d listings inside five minutes, want 1", n)
	}

	m.attachMission(mAtt{name: "audit"})
	m.wantStates("with a mission never checked", map[string]string{"sweep": "none", "audit": "available"})

	clk.advance(5*time.Minute + time.Second)
	m.states()
	if n := len(m.gh.missionListings()); n != 2 {
		t.Errorf("%d listings, want 2", n)
	}
}

func TestAMissionRepoWithoutAccessIsCheckedAgainAtOnce(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	clk := m.clockIt(t)
	m.attachMission(mAtt{})
	m.gh.answer("GET", "repos/hubot/plans/contents/missions", 404, nil, ghNotFound)
	m.gh.answer("GET", "repos/hubot/plans", 404, nil, ghNotFound)
	m.wantStates("no access", map[string]string{"sweep": "no_access"})
	m.gh.unseed()
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-new")})
	clk.advance(time.Minute) // past the listing's 30 seconds, inside the five minutes
	m.wantStates("next visit", map[string]string{"sweep": "available"})
}

func TestAnUnknownMissionStateIsCheckedAgainAtOnce(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	clk := m.clockIt(t)
	m.attachMission(mAtt{})
	m.gh.answer("GET", "repos/hubot/plans/contents/missions", 403, nil, "gh: API rate limit exceeded for user ID 1. Try again in 42 minutes. (HTTP 403)")
	m.wantStates("rate limited", map[string]string{"sweep": "unknown"})
	m.gh.unseed()
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-new")})
	clk.advance(time.Minute) // past the listing's 30 seconds, inside the five minutes
	m.wantStates("next visit", map[string]string{"sweep": "available"})
}

func TestMissionUpdatesWithNothingImportedAskNothing(t *testing.T) {
	m := newMissionImp(t, impOpts{pubOpts: pubOpts{noGitHub: true}})
	writeFile(t, m.file("plain"), validMission("plain"))
	m.wantStates("nothing imported", map[string]string{})
	m.wantCalls("nothing imported", 0)

	m.attachMission(mAtt{})
	status, out := m.call("GET", "/updates", nil)
	wantStatus(t, "no client", status, 409, out)
	wantText(t, "no client", out, connectText)
}

func TestMissionUpdatesWorkWithSharingOff(t *testing.T) {
	m := newMissionImp(t, impOpts{pubOpts: pubOpts{off: true}})
	m.attachMission(mAtt{})
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": blobOf("sweep-new")})
	m.wantStates("sharing off", map[string]string{"sweep": "available"})
}

func TestABotCannotCheckPreviewOrApplyAMissionUpdate(t *testing.T) {
	m := newMissionImp(t, impOpts{})
	m.attachMission(mAtt{})
	for _, r := range [][2]string{{"GET", "/updates"}, {"POST", "/sweep/update/preview"}, {"POST", "/sweep/update"}} {
		status, body := m.asBotAt(r[0], missionsURL+r[1])
		if status != http.StatusForbidden || !strings.Contains(body, "Only the engineer") {
			t.Errorf("%s %s as a bot = %d %s, want 403", r[0], r[1], status, body)
		}
	}
	m.wantCalls("a bot", 0)
}

// --- preview and Apply ---

// upd is an imported sweep with a changed upstream.
type upd struct {
	*missionImp
	up upstream
}

func newUpd(t *testing.T, a mAtt, text string) *upd {
	t.Helper()
	m := newMissionImp(t, impOpts{})
	m.attachMission(a)
	u := sweep
	u.text, u.commit = text, newSHA
	m.gh.seed(u)
	m.gh.missionsUpstream("hubot/plans", map[string]string{"sweep": u.blob()})
	return &upd{m, u}
}

func (u *upd) previewUpdate(name string) (int, map[string]any) {
	u.t.Helper()
	return u.call("POST", "/"+name+"/update/preview", nil)
}

func (u *upd) previewUpdateOK(name string) map[string]any {
	u.t.Helper()
	status, pv := u.previewUpdate(name)
	if status != 200 {
		u.t.Fatalf("preview of %s's update = %d %v", name, status, pv)
	}
	return pv
}

func (u *upd) apply(name string, pv map[string]any) (int, map[string]any) {
	u.t.Helper()
	return u.call("POST", "/"+name+"/update", map[string]any{"commit": pv["commit"], "sha256": pv["sha256"], "current_sha256": pv["current_sha256"]})
}

func TestAMissionUpdatePreviewReadsTheDefaultBranchAndWritesNothing(t *testing.T) {
	text := missionWith("sweep", "delivery: A pull request.", "delivery: A pull request.\ncadence: weekly")
	u := newUpd(t, mAtt{}, text)
	before := u.folder()

	pv := u.previewUpdateOK("sweep")
	for k, want := range map[string]any{"name": "sweep", "repo": "hubot/plans", "path": "missions/sweep.md", "current_bytes": oldSweep,
		"current_sha256": hexSum(oldSweep), "bytes": text, "sha256": hexSum(text), "commit": newSHA, "tag": nil, "up_to_date": false} {
		if pv[k] != want {
			t.Errorf("%s = %v, want %v", k, pv[k], want)
		}
	}
	if w, _ := json.Marshal(pv["warnings"]); !strings.Contains(string(w), "cadence") {
		t.Errorf("warnings = %s, want the unknown field named", w)
	}
	want := []string{"GET repos/hubot/plans", "GET repos/hubot/plans/commits/main", "GET repos/hubot/plans/contents/missions/sweep.md?ref=" + newSHA, "GET repos/hubot/plans/tags?per_page=100"}
	if got := endpoints(u.gh.calls()); !reflect.DeepEqual(got, want) {
		t.Errorf("calls = %v, want %v", got, want)
	}
	u.wantFolder("after a preview", before)
}

func TestApplyingAMissionUpdateWritesTheFileAndItsSidecar(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	u.wantStates("before", map[string]string{"sweep": "available"})
	status, out := u.apply("sweep", u.previewUpdateOK("sweep"))
	wantStatus(t, "apply", status, 200, out)
	if out["name"] != "sweep" || out["commit"] != newSHA {
		t.Errorf("apply = %v", out)
	}
	if got := readFile(t, u.file("sweep")); got != newSweep {
		t.Errorf("mission = %q, want the upstream bytes", got)
	}
	side := readSidecarMap(t, u.side("sweep"))
	for k, want := range map[string]any{"repo": "hubot/plans", "path": "missions/sweep.md", "commit": newSHA, "upstream_blob": u.up.blob(),
		"content_sha256": hexSum(newSweep), "imported_at": "2026-11-20T10:00:00Z", "from_elsewhere": "keep me"} {
		if side[k] != want {
			t.Errorf("sidecar %s = %v, want %v", k, side[k], want)
		}
	}
	u.wantRowUpdate("sweep", "none")
}

func TestAMissionUpdateKeepsTheLocalName(t *testing.T) {
	u := newUpd(t, mAtt{name: "nightly", upstreamName: "sweep"}, newSweep)
	want := strings.Replace(newSweep, "name: sweep", "name: nightly", 1)
	pv := u.previewUpdateOK("nightly")
	if pv["bytes"] != want {
		t.Errorf("bytes = %q, want them under the local name", pv["bytes"])
	}
	status, out := u.apply("nightly", pv)
	wantStatus(t, "apply", status, 200, out)
	if got := readFile(t, u.file("nightly")); got != want {
		t.Errorf("mission = %q, want %q", got, want)
	}
}

func TestAMissionUpdateThatFailsACheckIsRefused(t *testing.T) {
	for name, tc := range map[string]struct{ text, says string }{
		"hidden character": {missionWith("sweep", "Read the task.", "Read the\u200b task."), "a character a reader can't see"},
		"another name":     {validMission("mop"), "mop"},
		"missing field":    {missionWith("sweep", "stop-rule: CI is green.\n", ""), "stop-rule"},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpd(t, mAtt{}, tc.text)
			before := u.folder()
			status, out := u.previewUpdate("sweep")
			wantStatus(t, "preview", status, 422, out)
			wantText(t, "preview", out, tc.says)
			status, out = u.apply("sweep", map[string]any{"commit": newSHA, "sha256": hexSum(tc.text), "current_sha256": hexSum(oldSweep)})
			wantStatus(t, "apply", status, 422, out)
			wantText(t, "apply", out, tc.says)
			u.wantFolder("after a refused update", before)
		})
	}
}

func TestApplyAnswersChangedWhenEitherSideMovedSinceThePreview(t *testing.T) {
	for name, move := range map[string]func(u *upd){
		"the mission": func(u *upd) { u.attachMission(mAtt{text: missionWith("sweep", "Read the task.", "Read it all.")}) },
		"the upstream": func(u *upd) {
			u.up.text = newSweep + "More.\n"
			u.gh.unseed()
			u.gh.seed(u.up)
		},
	} {
		t.Run(name, func(t *testing.T) {
			u := newUpd(t, mAtt{}, newSweep)
			pv := u.previewUpdateOK("sweep")
			move(u)
			before := u.folder()
			status, out := u.apply("sweep", pv)
			wantStatus(t, "apply", status, 409, out)
			if out["kind"] != "changed" {
				t.Errorf("apply = %v, want kind changed", out)
			}
			u.wantFolder("after a changed Apply", before)
		})
	}
}

func TestAFailedSidecarWritePutsTheMissionBack(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	pv := u.previewUpdateOK("sweep")
	before := u.folder()
	crewapi.FailSidecarWrites(t)
	status, out := u.apply("sweep", pv)
	wantStatus(t, "apply", status, 500, out)
	wantText(t, "apply", out, "nothing changed")
	u.wantFolder("after a failed sidecar write", before)
}

func TestAMissionWithNoImportHasNoUpdates(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	writeFile(t, u.file("plain"), validMission("plain"))
	for _, path := range []string{"/plain/update/preview", "/plain/update"} {
		status, out := u.call("POST", path, map[string]any{"commit": newSHA, "sha256": hexSum(newSweep), "current_sha256": hexSum(oldSweep)})
		wantStatus(t, path, status, 404, out)
		wantText(t, path, out, "imported mission")
	}
	u.wantCalls("a mission never imported", 0)
}

// --- detached ---

func wantEdited(t *testing.T, u *upd, what string) {
	t.Helper()
	for _, path := range []string{"/sweep/update/preview", "/sweep/update"} {
		status, out := u.call("POST", path, map[string]any{"commit": newSHA, "sha256": hexSum(newSweep), "current_sha256": hexSum(oldSweep)})
		wantStatus(t, what+" "+path, status, 409, out)
		wantText(t, what+" "+path, out, "Edited here, so it no longer gets updates from hubot/plans.")
	}
}

func TestAnEditedImportGetsNoCheckUntilItsBytesAreBack(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	writeFile(t, u.file("sweep"), missionWith("sweep", "Read the task.", "Mine now."))

	wantEdited(t, u, "edited")
	u.wantStates("edited", map[string]string{})
	u.wantRowUpdate("sweep", "none")
	u.wantCalls("an edited import", 0)

	writeFile(t, u.file("sweep"), oldSweep)
	u.wantStates("restored on disk", map[string]string{"sweep": "available"})
}

// sweepFields is the editor's save of sweep as it is on disk, with one procedure.
func (u *upd) sweepFields(procedure string) map[string]any {
	u.t.Helper()
	row := u.row("sweep")
	body := map[string]any{"revision": row["revision"], "procedure": procedure}
	for _, k := range []string{"name", "pick-me-when", "source-of-truth", "task-force", "builder", "checker", "stop-rule", "delivery"} {
		body[k] = row[k]
	}
	return body
}

func TestSavingAnImportWithNoChangeWritesNothingAndKeepsItAttached(t *testing.T) {
	// A hand-written order and an unknown field: Admiral would write different bytes.
	raw := missionWith("sweep", "delivery: A pull request.", "delivery: A pull request.\ncadence: weekly")
	u := newUpd(t, mAtt{text: raw}, newSweep)
	revision := u.row("sweep")["revision"]

	status, out := u.call("PUT", "/sweep", u.sweepFields("Read the task."))
	wantStatus(t, "save", status, 200, out)
	if out["revision"] != revision {
		t.Errorf("revision = %v, want the current %v", out["revision"], revision)
	}
	if got := readFile(t, u.file("sweep")); got != raw {
		t.Errorf("mission = %q, want its bytes untouched", got)
	}
	u.wantStates("after the save", map[string]string{"sweep": "available"})
}

func TestSavingYourOwnMissionWithNoChangeStillWritesCanonicalBytes(t *testing.T) {
	raw := missionWith("sweep", "delivery: A pull request.", "delivery: A pull request.\ncadence: weekly")
	u := newUpd(t, mAtt{text: raw}, newSweep)
	status, out := u.call("POST", "/sweep/make-mine", nil)
	wantStatus(t, "make mine", status, 200, out)

	status, out = u.call("PUT", "/sweep", u.sweepFields("Read the task."))
	wantStatus(t, "save", status, 200, out)
	if got := readFile(t, u.file("sweep")); strings.Contains(got, "cadence") {
		t.Errorf("mission = %q, want it written as Admiral writes it", got)
	}
}

func TestUndoingAnEditInTheFormAttachesAnAdmiralWrittenImportAgain(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	// Save once so the file holds the bytes Admiral writes, then import those.
	status, out := u.call("PUT", "/sweep", u.sweepFields("Canonical."))
	wantStatus(t, "first save", status, 200, out)
	u.attachMission(mAtt{text: readFile(t, u.file("sweep"))})

	status, out = u.call("PUT", "/sweep", u.sweepFields("Mine now."))
	wantStatus(t, "edit", status, 200, out)
	u.wantStates("edited", map[string]string{})
	status, out = u.call("PUT", "/sweep", u.sweepFields("Canonical."))
	wantStatus(t, "undo", status, 200, out)
	u.wantStates("undone", map[string]string{"sweep": "available"})
}

// --- a name that changed hands ---

// checkedSweep leaves sweep with a stored "available" state.
func checkedSweep(t *testing.T) *upd {
	t.Helper()
	u := newUpd(t, mAtt{}, newSweep)
	u.wantStates("first check", map[string]string{"sweep": "available"})
	return u
}

func TestAnActionOnAMissionDropsItsStoredState(t *testing.T) {
	for name, tc := range map[string]struct {
		act    func(u *upd) (int, map[string]any)
		status int
		reuse  string
	}{
		"delete": {func(u *upd) (int, map[string]any) {
			return u.call("DELETE", "/sweep", map[string]any{"revision": u.row("sweep")["revision"]})
		}, 200, "sweep"},
		"make mine": {func(u *upd) (int, map[string]any) { return u.call("POST", "/sweep/make-mine", nil) }, 200, "sweep"},
		"rename, old name": {func(u *upd) (int, map[string]any) {
			return u.call("POST", "/sweep/rename", map[string]any{"to": "nightly", "revision": u.row("sweep")["revision"]})
		}, 200, "sweep"},
	} {
		t.Run(name, func(t *testing.T) {
			u := checkedSweep(t)
			status, out := tc.act(u)
			wantStatus(t, name, status, tc.status, out)
			u.attachMission(mAtt{name: tc.reuse})
			u.wantRowUpdate(tc.reuse, "unknown")
		})
	}
}

func TestFixingAMissionUnderANewNameDropsAStateLeftUnderIt(t *testing.T) {
	u := checkedSweep(t)
	for _, p := range []string{u.file("sweep"), u.side("sweep")} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	writeFile(t, u.file("Foo"), noStopRule("sweep"))
	var broken any
	_, list := u.call("GET", "", nil)
	for _, b := range list["broken"].([]any) {
		broken = b.(map[string]any)["revision"]
	}
	status, out := u.call("PUT", "/broken/Foo.md", fields("sweep", "revision", broken))
	wantStatus(t, "fix", status, 200, out)
	u.attachMission(mAtt{})
	u.wantRowUpdate("sweep", "unknown")
}

func TestRenamingAMissionDropsAStateLeftUnderTheNewName(t *testing.T) {
	u := checkedSweep(t)
	u.attachMission(mAtt{name: "nightly"})
	u.states()
	u.wantRowUpdate("nightly", "removed")
	// Gone by hand, so the store still holds its state.
	for _, p := range []string{u.file("nightly"), u.side("nightly")} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	status, out := u.call("POST", "/sweep/rename", map[string]any{"to": "nightly", "revision": u.row("sweep")["revision"]})
	wantStatus(t, "rename", status, 200, out)
	u.wantRowUpdate("nightly", "unknown")
}

func TestImportingAMissionDropsAStateLeftUnderItsName(t *testing.T) {
	u := checkedSweep(t)
	for _, p := range []string{u.file("sweep"), u.side("sweep")} {
		if err := os.Remove(p); err != nil {
			t.Fatal(err)
		}
	}
	status, out := u.importBody(u.previewOK(u.up), nil)
	wantStatus(t, "import", status, 200, out)
	u.wantRowUpdate("sweep", "unknown")
}

func TestACheckThatBeganBeforeADeleteDoesNotWriteItsStateBack(t *testing.T) {
	u := newUpd(t, mAtt{}, newSweep)
	gate := filepath.Join(u.gh.dir, "rest.gate")
	if out, err := exec.Command("mkfifo", gate).CombinedOutput(); err != nil {
		t.Fatalf("mkfifo: %v %s", err, out)
	}
	answered := make(chan struct{})
	rec := httptest.NewRecorder()
	go func() {
		defer close(answered)
		u.srv.Config.Handler.ServeHTTP(rec, httptest.NewRequest("GET", missionsURL+"/updates", nil))
	}()
	// Opening for writing returns only once gh is reading.
	held := make(chan *os.File, 1)
	go func() {
		f, err := os.OpenFile(gate, os.O_WRONLY, 0)
		if err != nil {
			t.Error(err)
		}
		held <- f
	}()
	var f *os.File
	select {
	case f = <-held:
	case <-answered:
		// Free the writer before failing.
		if r, err := os.OpenFile(gate, os.O_RDONLY, 0); err == nil {
			_ = (<-held).Close()
			_ = r.Close()
		}
		t.Fatalf("the check ended without listing the repo: %d %s", rec.Code, rec.Body)
	}
	if err := os.Remove(gate); err != nil {
		t.Fatal(err)
	}
	status, out := u.call("DELETE", "/sweep", map[string]any{"revision": u.row("sweep")["revision"]})
	wantStatus(t, "delete", status, 200, out)
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	<-answered

	u.attachMission(mAtt{})
	u.wantRowUpdate("sweep", "unknown")
}
