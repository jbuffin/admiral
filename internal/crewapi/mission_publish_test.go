package crewapi_test

import (
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/testexe"
)

const (
	missionListingPath = "repos/octocat/admiral-crew/contents/missions"
	builtInRefused     = "Built-in missions can't be shared."
	importedRefused    = "Imported missions can't be shared. Make it yours first."
)

func missionPath(name string) string { return missionListingPath + "/" + name + ".md" }

// missionPub is a pubFixture whose fleet also has missions and one built-in mission.
type missionPub struct {
	*pubFixture
	dir string
}

func newMissionPub(t *testing.T, o pubOpts) *missionPub {
	t.Helper()
	testexe.SetHome(t, t.TempDir())
	p := newPub(t, o)
	writeFile(t, filepath.Join(filepath.Dir(p.builtIns), "missions", "build.md"), validMission("build"))
	return &missionPub{pubFixture: p, dir: filepath.Join(p.home, "fleets", "work", "missions")}
}

func (m *missionPub) put(name, text string) { writeFile(m.t, filepath.Join(m.dir, name+".md"), text) }

func (m *missionPub) call(method, suffix string, body any) (int, map[string]any) {
	m.t.Helper()
	status, text := m.do(method, missionsURL+suffix, body)
	out := parse(m.t, text)
	if out == nil {
		out = map[string]any{"error": text}
	}
	return status, out
}

func (m *missionPub) previewMission(name string) (int, map[string]any) {
	m.t.Helper()
	return m.call("POST", "/"+name+"/share/preview", map[string]any{})
}

func (m *missionPub) shareMission(name string, pv, extra map[string]any) (int, map[string]any) {
	m.t.Helper()
	body := map[string]any{"sha256": pv["sha256"], "repo": pv["repo"], "replaces_blob": pv["replaces_blob"]}
	if private, has := pv["private"]; has {
		body["private"] = private
	}
	for k, v := range extra {
		body[k] = v
	}
	return m.call("POST", "/"+name+"/share", body)
}

// ready is a healthy repo with nothing published, waiting for one mission.
func (m *missionPub) ready(name, text string) {
	m.put(name, text)
	m.gh.healthyRepo()
	m.gh.answer("GET", missionListingPath, 404, nil, ghNotFound)
	m.gh.answer("GET", missionPath(name), 404, nil, ghNotFound)
	m.gh.ok("PUT", missionPath(name), map[string]any{"commit": map[string]any{"sha": commitSHA}, "content": map[string]any{"sha": blobOf(name)}})
}

func missionWith(name, old, new string) string {
	return strings.Replace(validMission(name), old, new, 1)
}

func TestAMissionPreviewShowsTheCanonicalFileAndShareCommitsExactlyThoseBytes(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	// Hand-written: reordered, unquoted, a block list and trailing blank lines.
	m.ready("sweep", "---\nstop-rule: CI is green.\nname: sweep\npick-me-when:    Pick sweep.\nsource-of-truth: The issue.\n"+
		"task-force:\n  - implementer\n  - reviewer\nbuilder: implementer\nchecker: reviewer\ndelivery: A pull request.\n---\nRead the task.\n\n\n")
	const canonical = "---\nname: \"sweep\"\npick-me-when: \"Pick sweep.\"\nsource-of-truth: \"The issue.\"\ntask-force: [implementer, reviewer]\n" +
		"builder: \"implementer\"\nchecker: \"reviewer\"\nstop-rule: \"CI is green.\"\ndelivery: \"A pull request.\"\n---\n\nRead the task.\n"

	status, pv := m.previewMission("sweep")
	wantStatus(t, "preview", status, 200, pv)
	if pv["bytes"] != canonical || pv["path"] != "missions/sweep.md" || pv["repo"] != shareRepo || pv["sha256"] != hexSum(canonical) {
		t.Errorf("preview = %v, want the canonical bytes at missions/sweep.md in %s", pv, shareRepo)
	}
	if !reflect.DeepEqual(pv["mentions"], []any{}) {
		t.Errorf("mentions = %#v, want []", pv["mentions"])
	}
	wantNoWrites(t, m.pubFixture)

	status, out := m.shareMission("sweep", pv, nil)
	wantStatus(t, "share", status, 200, out)
	puts := m.gh.find("PUT", missionPath("sweep"))
	if len(puts) != 1 {
		t.Fatalf("writes = %+v, want one PUT of missions/sweep.md", m.gh.writes())
	}
	body := putBody(t, puts[0])
	if got := decodeContent(t, body); got != canonical || body["message"] != "Share mission sweep" {
		t.Errorf("committed %q with %v, want the previewed bytes with \"Share mission sweep\"", got, body["message"])
	}
}

func TestSharingAMissionEditedAfterThePreviewIs409AndPutsNothing(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.ready("sweep", validMission("sweep"))
	status, pv := m.previewMission("sweep")
	wantStatus(t, "preview", status, 200, pv)
	m.put("sweep", missionWith("sweep", "Read the task.", "Read it twice."))
	status, out := m.shareMission("sweep", pv, nil)
	wantStatus(t, "share", status, 409, out)
	wantText(t, "share", out, "mission changed since the preview")
	wantNoWrites(t, m.pubFixture)
}

func TestABuiltInBrokenMissingOrImportedMissionCantBeShared(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.gh.healthyRepo()
	m.gh.answer("GET", missionListingPath, 404, nil, ghNotFound)
	m.put("broken", noStopRule("broken"))
	for name, sidecar := range map[string]string{
		"attached":   missionSidecar("attached", validMission("attached")),
		"detached":   missionSidecar("detached", "something else"),
		"unreadable": "not json",
	} {
		m.put(name, validMission(name))
		writeFile(t, filepath.Join(m.dir, name+".shared.json"), sidecar)
	}
	for _, c := range []struct {
		name   string
		status int
		text   string
	}{
		{"build", 409, builtInRefused},
		{"broken", 404, "mission broken not found"},
		{"nowhere", 404, "mission nowhere not found"},
		{"Not-A-Slug", 400, "not a lowercase slug"},
		{"attached", 409, importedRefused},
		{"detached", 409, importedRefused},
		{"unreadable", 409, importedRefused},
	} {
		status, out := m.previewMission(c.name)
		wantStatus(t, c.name+" preview", status, c.status, out)
		wantText(t, c.name+" preview", out, c.text)
		status, out = m.shareMission(c.name, map[string]any{"sha256": hexSum("x"), "repo": shareRepo, "private": false}, nil)
		wantStatus(t, c.name+" share", status, c.status, out)
		wantText(t, c.name+" share", out, c.text)
	}
	wantNoWrites(t, m.pubFixture)
}

func TestMakeMineDropsTheSidecarSoTheMissionCanBeShared(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.ready("sweep", validMission("sweep"))
	sidecar := filepath.Join(m.dir, "sweep.shared.json")
	writeFile(t, sidecar, missionSidecar("sweep", validMission("sweep")))

	status, out := m.call("POST", "/sweep/make-mine", map[string]any{})
	wantStatus(t, "make mine", status, 200, out)
	if out["name"] != "sweep" || exists(sidecar) || readFile(t, filepath.Join(m.dir, "sweep.md")) != validMission("sweep") {
		t.Errorf("make mine = %v, want the sidecar gone and the mission untouched", out)
	}
	status, pv := m.previewMission("sweep")
	wantStatus(t, "preview", status, 200, pv)
	status, out = m.call("POST", "/sweep/make-mine", map[string]any{})
	wantStatus(t, "make mine again", status, 404, out)
	wantText(t, "make mine again", out, "sweep.shared.json", "shared mission")
}

func TestAMissionThatFailsTheFormatOnceRenderedIsRefusedBeforeThePrivacyChecks(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	// Valid as written, over 64 KiB once every quote is escaped.
	m.ready("sweep", missionWith("sweep", "stop-rule: CI is green.", "stop-rule: '"+strings.Repeat(`"`, 40000)+"'")+
		"Read "+m.home+"/secrets.txt first.\n")
	status, text := m.do("GET", missionsURL, nil)
	if status != 200 || !strings.Contains(text, `"name":"sweep"`) || strings.Contains(text, `"file":"sweep.md"`) {
		t.Fatalf("list = %d, want sweep listed as a working mission before it is shared", status)
	}
	status, out := m.previewMission("sweep")
	wantStatus(t, "preview", status, 422, out)
	if out["check"] != nil || errText(out) == "" {
		t.Errorf("preview = %v, want the format's refusal, not a privacy check's", out)
	}
	wantNoWrites(t, m.pubFixture)
}

func TestAMissionPreviewRunsCrewsPrivacyChecksAndPutsNothing(t *testing.T) {
	checks := map[string]string{"hidden": "hidden", "path": "paths", "allow": "gitleaks-allow"}
	for _, c := range privacyCases {
		t.Run(c.name, func(t *testing.T) {
			m := newMissionPub(t, pubOpts{})
			m.ready("sweep", missionWith("sweep", "Read the task.", c.bodyIn(m.home)))
			status, out := m.previewMission("sweep")
			wantStatus(t, c.name, status, 422, out)
			wantText(t, c.name, out, c.want...)
			if out["check"] != checks[c.name] {
				t.Errorf("check = %v, want %s", out["check"], checks[c.name])
			}
			wantNoWrites(t, m.pubFixture)
			if exists(filepath.Join(m.leaks, "last")) {
				t.Error("gitleaks ran after a privacy check failed")
			}
		})
	}
}

func TestAMissionGoesThroughTheSecretScan(t *testing.T) {
	t.Run("hit", func(t *testing.T) {
		m := newMissionPub(t, pubOpts{})
		m.ready("sweep", missionWith("sweep", "Read the task.", "Token "+decoy+" here."))
		status, text := m.do("POST", missionsURL+"/sweep/share/preview", map[string]any{})
		out := parse(t, text)
		wantStatus(t, "preview", status, 422, out)
		if scan, _ := out["scan"].(map[string]any); scan["state"] != "hit" || strings.Contains(text, decoy) {
			t.Errorf("preview = %s, want a hit that never repeats the secret", text)
		}
		wantNoWrites(t, m.pubFixture)
	})
	t.Run("no gitleaks", func(t *testing.T) {
		m := newMissionPub(t, pubOpts{noGitleak: true})
		m.ready("sweep", validMission("sweep"))
		status, pv := m.previewMission("sweep")
		wantStatus(t, "preview", status, 200, pv)
		status, out := m.shareMission("sweep", pv, nil)
		wantStatus(t, "share without the opt-out", status, 422, out)
		wantNoWrites(t, m.pubFixture)
		status, out = m.shareMission("sweep", pv, map[string]any{"skip_secret_scan": true})
		wantStatus(t, "share with the opt-out", status, 200, out)
	})
}

func TestMissionSharingNeedsTheFleetsSwitch(t *testing.T) {
	m := newMissionPub(t, pubOpts{off: true})
	m.put("sweep", validMission("sweep"))
	for _, path := range []string{"/sharing/repo", "/sweep/share/preview", "/sweep/share"} {
		status, out := m.call("POST", path, map[string]any{"repo": shareRepo, "name": "admiral-crew", "sha256": "x"})
		wantStatus(t, path, status, 403, out)
		wantText(t, path, out, offText)
	}
	if n := len(m.gh.calls()); n != 0 {
		t.Errorf("gh was called %d times with sharing off", n)
	}
}

func TestUnpublishingAMissionWorksWithSharingOffAndLeavesTheFileAlone(t *testing.T) {
	m := newMissionPub(t, pubOpts{off: true})
	m.put("sweep", validMission("sweep"))
	m.gh.healthyRepo()
	m.gh.ok("GET", missionPath("sweep"), map[string]any{"name": "sweep.md", "sha": blobOf("sweep"), "size": 9, "encoding": "base64", "content": b64("published")})
	m.gh.ok("DELETE", missionPath("sweep"), map[string]any{"commit": map[string]any{"sha": commitSHA}})

	status, seen := m.call("GET", "/published/sweep", nil)
	wantStatus(t, "published", status, 200, seen)
	if seen["bytes"] != "published" || seen["blob"] != blobOf("sweep") || seen["repo"] != shareRepo {
		t.Errorf("published = %v", seen)
	}
	status, out := m.call("DELETE", "/published/sweep", map[string]any{"blob": seen["blob"], "repo": seen["repo"]})
	wantStatus(t, "unpublish", status, 200, out)
	dels := m.gh.find("DELETE", missionPath("sweep"))
	if len(dels) != 1 || putBody(t, dels[0])["message"] != "Unpublish mission sweep" {
		t.Errorf("writes = %+v, want one DELETE with \"Unpublish mission sweep\"", m.gh.writes())
	}
	if readFile(t, filepath.Join(m.dir, "sweep.md")) != validMission("sweep") {
		t.Error("the local mission changed")
	}
}

// missionListing cans the missions/ folder of the share repo.
func (m *missionPub) missionListing(names ...string) {
	list := []map[string]any{}
	for _, n := range names {
		list = append(list, map[string]any{"name": n + ".md", "path": "missions/" + n + ".md", "type": "file", "sha": blobOf(n)})
	}
	m.gh.ok("GET", missionListingPath, list)
}

func TestTheMissionListMarksPublishedAndSharedMissionsAndNeverAsksGitHubForABot(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.gh.healthyRepo()
	m.missionListing("sweep")
	for _, name := range []string{"sweep", "theirs", "edited", "odd"} {
		m.put(name, validMission(name))
	}
	writeFile(t, filepath.Join(m.dir, "theirs.shared.json"), missionSidecar("theirs", validMission("theirs")))
	writeFile(t, filepath.Join(m.dir, "edited.shared.json"), missionSidecar("edited", "what was imported"))
	writeFile(t, filepath.Join(m.dir, "odd.shared.json"), sidecarFor(validMission("odd")))

	marks := func(text string) map[string]map[string]any {
		out := map[string]map[string]any{}
		list, _ := parse(t, text)["missions"].([]any)
		for _, v := range list {
			row, _ := v.(map[string]any)
			out[str(row, "name")] = row
		}
		return out
	}
	status, text := m.do("GET", missionsURL, nil)
	if status != 200 {
		t.Fatalf("list = %d %s", status, text)
	}
	got := marks(text)
	if got["sweep"]["published"] != true || got["theirs"]["published"] != false {
		t.Errorf("published: sweep %v, theirs %v", got["sweep"]["published"], got["theirs"]["published"])
	}
	for name, detached := range map[string]bool{"theirs": false, "edited": true} {
		shared, _ := got[name]["shared"].(map[string]any)
		if shared["owner"] != "octocat" || shared["repo"] != "admiral-crew" || shared["detached"] != detached {
			t.Errorf("%s shared = %v, want octocat/admiral-crew, detached %v", name, shared, detached)
		}
	}
	if want := "https://github.com/octocat/admiral-crew/blob/" + commit40 + "/missions/theirs.md"; got["theirs"]["shared_url"] != want {
		t.Errorf("theirs shared_url = %v, want %s", got["theirs"]["shared_url"], want)
	}
	if got["odd"]["sidecar_unreadable"] != true {
		t.Errorf("odd = %v, want sidecar_unreadable for a sidecar naming a crew path", got["odd"])
	}
	warned := ""
	warnings, _ := parse(t, text)["warnings"].([]any)
	for _, v := range warnings {
		if row, _ := v.(map[string]any); row["code"] == "shared-unreadable" {
			warned += str(row, "file") + " "
		}
	}
	if warned != "odd.shared.json " {
		t.Errorf("shared-unreadable warnings = %q, want one, for odd.shared.json", warned)
	}

	before := len(m.gh.calls())
	req, _ := http.NewRequest("GET", m.srv.URL+missionsURL, nil)
	req.Header.Set(botHeader, "work")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != 200 || len(m.gh.calls()) != before {
		t.Errorf("bot list = %d with %d gh calls, want 200 and none", resp.StatusCode, len(m.gh.calls())-before)
	}
}

func TestTheMissionSharingViewListsOnlyTheMissionsFolder(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.gh.healthyRepo()
	m.gh.answer("GET", missionListingPath, 404, nil, ghNotFound)
	status, out := m.call("GET", "/sharing", nil)
	wantStatus(t, "sharing with no missions/ folder", status, 200, out)
	if !reflect.DeepEqual(out["published"], []any{}) || out["published_error"] != "" {
		t.Errorf("sharing = %v, want an empty listing and no error", out)
	}
}

func TestSharingAMissionDropsOnlyTheMissionsListing(t *testing.T) {
	m := newMissionPub(t, pubOpts{})
	m.ready("sweep", validMission("sweep"))
	m.gh.published("bosun")
	reload := func() {
		for _, url := range []string{m.base() + "/sharing", missionsURL + "/sharing"} {
			if status, text := m.do("GET", url, nil); status != 200 {
				t.Fatalf("GET %s = %d %s", url, status, text)
			}
		}
	}
	listed := func() (crew, missions int) {
		return len(m.gh.find("GET", listingPath)), len(m.gh.find("GET", missionListingPath))
	}
	reload()
	_, pv := m.previewMission("sweep")
	status, out := m.shareMission("sweep", pv, nil)
	wantStatus(t, "share", status, 200, out)
	crewBefore, missionsBefore := listed()
	reload()
	crewAfter, missionsAfter := listed()
	if crewAfter != crewBefore || missionsAfter != missionsBefore+1 {
		t.Errorf("listings after a mission's Share: crew %d more, missions %d more, want 0 and 1", crewAfter-crewBefore, missionsAfter-missionsBefore)
	}
}

func TestTheShareRepoReadmeCoversBothFolders(t *testing.T) {
	m := newMissionPub(t, pubOpts{noRepo: true})
	status, out := m.call("POST", "/sharing/repo", map[string]any{"preview": true, "owner": "octocat", "name": "admiral-crew"})
	wantStatus(t, "readme preview", status, 200, out)
	wantText := str(out, "readme")
	for _, want := range []string{"crew/", "missions/"} {
		if !strings.Contains(wantText, want) {
			t.Errorf("readme = %q, want it to name %s", wantText, want)
		}
	}
}

func TestAMissionPreviewNamesTheFleetsOwnMembersAndSkillsItMentions(t *testing.T) {
	skills := newSkillHome(t)
	m := newMissionPub(t, pubOpts{})
	// The dock's identity is the one that holds Commodore, so its skills go there.
	skills.claude = os.Getenv("CLAUDE_CONFIG_DIR")
	for _, name := range []string{"triage", "deploy", "both", "unused"} {
		skillMD(t, filepath.Join(skills.claude, "skills"), name, "x")
	}
	skills.claudePlugin(t, "kit", map[string]string{"lint": "x"})

	for _, name := range []string{"bosun", "cooper", "sailmaker", "both", "implementer", "mate", "Quartermaster"} {
		m.fleetMember(strings.ToLower(name), "triager", "Picks.", "")
	}
	builtInMember(t, m.builtIns, "mate", "triager", "A built-in the fleet customized.")
	m.ready("sweep", validMission("sweep"))
	member := func(name string) map[string]any { return map[string]any{"name": name, "kind": "member"} }
	skill := func(name string) map[string]any { return map[string]any{"name": name, "kind": "skill"} }

	for _, c := range []struct {
		why, procedure string
		want           []any
	}{
		{"a member as a whole word", "Ask bosun's view.", []any{member("bosun")}},
		{"not inside a longer word", "Ask bosun-two, bosun_x and xbosun.", []any{}},
		{"case matters", "Ask Bosun.", []any{}},
		{"sorted, one entry each", "cooper then bosun then cooper", []any{member("bosun"), member("cooper")}},
		{"not a role or a built-in", "The implementer asks mate.", []any{}},
		{"a slash or dollar skill", "Run /triage then $deploy.", []any{skill("deploy"), skill("triage")}},
		{"a sentence may end after it", "Run /triage.", []any{skill("triage")}},
		{"a backtick span", "Use `triage` and `/deploy --all`.", []any{skill("deploy"), skill("triage")}},
		{"a span with more than the name", "Use `triage --all`.", []any{}},
		{"not a bare word", "Do the triage.", []any{}},
		{"not in a path or URL", "See src/triage, /triage/notes and https://example.com/triage.", []any{}},
		{"a plugin skill by its full name", "Run /kit:lint.", []any{skill("kit:lint")}},
		{"not a plugin skill's bare half", "Run /lint.", []any{}},
		{"a skill that isn't installed", "Run /missing.", []any{}},
		{"member and skill is a member", "Run /both.", []any{member("both")}},
	} {
		m.put("sweep", missionWith("sweep", "Read the task.", c.procedure))
		status, pv := m.previewMission("sweep")
		if status != 200 || !reflect.DeepEqual(pv["mentions"], c.want) {
			t.Errorf("%s (%q): %d mentions %v, want %v", c.why, c.procedure, status, pv["mentions"], c.want)
		}
	}

	// Every prose field is searched; name, task-force, builder and checker are not.
	m.put("sweep", "---\nname: sweep\npick-me-when: Ask bosun.\nsource-of-truth: Ask cooper.\ntask-force: [implementer, reviewer]\n"+
		"builder: implementer\nchecker: reviewer\nstop-rule: Run /triage.\ndelivery: Run /deploy.\n---\n\nWork.\n")
	status, pv := m.previewMission("sweep")
	if status != 200 {
		t.Fatalf("preview = %d %v", status, pv)
	}
	want := []any{member("bosun"), member("cooper"), skill("deploy"), skill("triage")}
	if !reflect.DeepEqual(pv["mentions"], want) {
		t.Errorf("mentions across the fields = %v, want %v", pv["mentions"], want)
	}
}
