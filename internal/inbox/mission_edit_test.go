// Keeping an edited mission from the Inbox, and what a refused Keep tells the editor.
package inbox_test

import (
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

const missionRoute = "/api/inbox/_admiral/" + missionID + "/mission"

func missionFields(name string, changes ...any) map[string]any {
	f := map[string]any{
		"name": name, "pick-me-when": "Pick " + name + ".", "source-of-truth": "The issue.",
		"task-force": []string{"implementer", "reviewer"}, "builder": "implementer", "checker": "reviewer",
		"stop-rule": "CI is green.", "delivery": "A pull request.", "procedure": "Read the task.",
	}
	for i := 0; i+1 < len(changes); i += 2 {
		f[changes[i].(string)] = changes[i+1]
	}
	return f
}

func (r *crewRig) editMission(body map[string]any) (int, map[string]any) {
	r.t.Helper()
	req := map[string]any{"decision": "edit"}
	for k, v := range body {
		req[k] = v
	}
	return r.postJSON(missionRoute, req)
}

// folder is the missions folder as name to bytes, or to its target for a link.
func (r *crewRig) folder() map[string]string {
	r.t.Helper()
	out := map[string]string{}
	entries, err := os.ReadDir(r.missionsDir())
	if err != nil && !os.IsNotExist(err) {
		r.t.Fatal(err)
	}
	for _, e := range entries {
		p := filepath.Join(r.missionsDir(), e.Name())
		if e.Type()&fs.ModeSymlink != 0 {
			target, _ := os.Readlink(p)
			out[e.Name()] = "link to " + target
			continue
		}
		b, _ := os.ReadFile(p)
		out[e.Name()] = string(b)
	}
	return out
}

func (r *crewRig) putMission(file, text string) {
	r.t.Helper()
	if err := os.MkdirAll(r.missionsDir(), 0o700); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.missionsDir(), file), []byte(text), 0o600); err != nil {
		r.t.Fatal(err)
	}
}

func problemFields(body map[string]any) []string {
	var out []string
	list, _ := body["problems"].([]any)
	for _, p := range list {
		m, _ := p.(map[string]any)
		out = append(out, fmt.Sprint(m["field"]))
	}
	return out
}

func TestKeepingAnEditedMissionSavesItUnderItsNewNameAndLeavesTheProposalsBytesAlone(t *testing.T) {
	r := newCrewRig(t)
	r.seedMission("sweep", "fleet", nil, missionText)
	item := r.itemBytes(missionID)
	code, body := r.editMission(missionFields("night-sweep"))
	if code != 200 || body["answered"] != missionID || body["name"] != "night-sweep" || body["file_written"] != true {
		t.Fatalf("edit = %d %v, want 200 answered, name night-sweep, file_written true", code, body)
	}
	got := r.folder()
	if len(got) != 1 || !strings.Contains(got["night-sweep.md"], "\nRead the task.\n") || !strings.Contains(got["night-sweep.md"], "task-force: [implementer, reviewer]\n") {
		t.Errorf("missions dir = %q, want only night-sweep.md holding the edited mission", got)
	}
	if a := answerOf(t, r.home, missionID); a["decision"] != "keep" || a["name"] != "night-sweep" || a["file_written"] != true {
		t.Errorf("answer file = %v, want keep under night-sweep", a)
	}
	if rec := r.outcomeNames()["mission_kept"]; rec == nil || rec["name"] != "night-sweep" || rec["item"] != missionID {
		t.Errorf("mission_kept = %v, want the saved name", rec)
	}
	if now := r.itemBytes(missionID); now != item {
		t.Errorf("item = %s, want it unchanged", now)
	}
}

func TestKeepingRawTextSavesItByteForByteUnderTheNameInTheText(t *testing.T) {
	r := newCrewRig(t)
	r.seedMission("sweep", "fleet", nil, "no frontmatter here\n")
	// Past the 64 KiB a plain Keep reads, once the newlines are escaped.
	text := validMission("night-sweep") + strings.Repeat("- Go.\n", 10000)
	code, body := r.editMission(map[string]any{"text": text})
	if code != 200 || body["name"] != "night-sweep" {
		t.Fatalf("edit = %d %v, want 200 name night-sweep", code, body["error"])
	}
	if got := r.folder(); len(got) != 1 || got["night-sweep.md"] != text {
		t.Errorf("missions dir holds %d files, want night-sweep.md with the text's bytes", len(got))
	}
}

func TestAnEditedMissionThatBreaksTheFormatIsRefusedBesideItsFieldsAndLeavesTheItemOpen(t *testing.T) {
	for name, c := range map[string]struct {
		body  map[string]any
		field string
	}{
		"fields": {missionFields("sweep", "stop-rule", ""), "stop-rule"},
		"text":   {map[string]any{"text": strings.Replace(missionText, "checker: reviewer\n", "", 1)}, "checker"},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMission("sweep", "fleet", nil, missionText)
			code, body := r.editMission(c.body)
			if code != 400 || body["field"] != c.field || !reflect.DeepEqual(problemFields(body), []string{c.field}) {
				t.Errorf("edit = %d %v, want 400 with a problem on %s", code, body, c.field)
			}
			r.assertNoFleetDir()
			r.assertUnanswered(missionID)
		})
	}
}

func TestAnEditedMissionUnderATakenNameIsRefusedAndNothingIsOverwritten(t *testing.T) {
	older := validMission("sweep") + "Older.\n"
	for name, c := range map[string]struct {
		saveAs, says string
		before       func(t *testing.T, r *crewRig)
	}{
		"other text": {"sweep", "sweep.md", func(t *testing.T, r *crewRig) { r.putMission("sweep.md", older) }},
		"case only":  {"sweep", "sweep.md", func(t *testing.T, r *crewRig) { r.putMission("Sweep.md", older) }},
		"broken":     {"sweep", "sweep.md", func(t *testing.T, r *crewRig) { r.putMission("sweep.md", "not a mission\n") }},
		"link": {"sweep", "sweep.md", func(t *testing.T, r *crewRig) {
			outside := filepath.Join(t.TempDir(), "elsewhere.md")
			if err := os.WriteFile(outside, []byte("mine\n"), 0o600); err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(r.missionsDir(), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(outside, filepath.Join(r.missionsDir(), "sweep.md")); err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if b, _ := os.ReadFile(outside); string(b) != "mine\n" {
					t.Errorf("the link's target = %q, want it untouched", b)
				}
			})
		}},
		"built-in": {"review", "built-in", func(*testing.T, *crewRig) {}},
		"device":   {"con", "con", func(*testing.T, *crewRig) {}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMission("proposed", "fleet", nil, missionText)
			c.before(t, r)
			before := r.folder()
			code, body := r.editMission(missionFields(c.saveAs))
			msg := strings.ToLower(fmt.Sprint(body["error"]))
			if code != 409 || body["field"] != "name" || !strings.Contains(msg, c.says) || strings.Contains(msg, "already answered") {
				t.Errorf("edit = %d %v, want 409 on name saying %q", code, body, c.says)
			}
			if now := r.folder(); !reflect.DeepEqual(now, before) {
				t.Errorf("missions dir = %q, want %q", now, before)
			}
			r.assertUnanswered(missionID)
		})
	}
}

func TestAnEditedMissionSentWithDropIsRefused(t *testing.T) {
	r := newCrewRig(t)
	r.seedMission("sweep", "fleet", nil, missionText)
	body := missionFields("night-sweep")
	body["decision"] = "drop"
	if code, got := r.postJSON(missionRoute, body); code != 400 {
		t.Errorf("drop with a mission = %d %v, want 400", code, got)
	}
	r.assertNoFleetDir()
	r.assertUnanswered(missionID)
}

func TestAnEditedKeepStoppedBeforeItsAnswerFinishesWhenTriedAgain(t *testing.T) {
	r := newCrewRig(t)
	r.seedMission("sweep", "fleet", nil, missionText)
	if code, body := r.editMission(missionFields("night-sweep")); code != 200 {
		t.Fatalf("edit = %d %v", code, body)
	}
	written := r.folder()
	// What a stop between the mission and the answer file leaves on disk.
	forgetAnswer := func() {
		t.Helper()
		if err := os.Remove(filepath.Join(r.home, "inbox", inbox.AdmiralSession, missionID+".answer.json")); err != nil {
			t.Fatal(err)
		}
		r.s.Refresh()
	}
	forgetAnswer()
	code, body := r.editMission(missionFields("night-sweep"))
	if code != 200 || body["name"] != "night-sweep" || body["file_written"] != false {
		t.Fatalf("retry = %d %v, want 200 with file_written false", code, body)
	}
	if now := r.folder(); !reflect.DeepEqual(now, written) {
		t.Errorf("missions dir = %q, want %q", now, written)
	}
	if a := answerOf(t, r.home, missionID); a["decision"] != "keep" || a["name"] != "night-sweep" {
		t.Errorf("answer file = %v", a)
	}

	forgetAnswer()
	r.putMission("night-sweep.md", "changed by hand\n")
	if code, body := r.editMission(missionFields("night-sweep")); code != 409 || body["field"] != "name" {
		t.Errorf("retry over a changed file = %d %v, want 409 on name", code, body)
	}
	if got := r.folder()["night-sweep.md"]; got != "changed by hand\n" {
		t.Errorf("night-sweep.md = %q, want the hand change kept", got)
	}
	r.assertUnanswered(missionID)
}

func TestARefusedKeepSaysWhetherTheEditorCanFixItAndWhatToFill(t *testing.T) {
	noStopRule := strings.Replace(missionText, "stop-rule: CI is green.\n", "", 1)
	keep := func(t *testing.T, r *crewRig) map[string]any {
		t.Helper()
		code, body := r.answerMission(missionID, "keep")
		if code != 409 {
			t.Fatalf("keep = %d %v, want 409", code, body)
		}
		r.assertUnanswered(missionID)
		return body
	}
	for name, c := range map[string]struct {
		propose, text, field string
		readable             bool
		before               func(r *crewRig)
	}{
		"bad format":     {"sweep", noStopRule, "stop-rule", true, nil},
		"no frontmatter": {"sweep", "just prose\n", "", false, nil},
		"name in use":    {"sweep", missionText, "name", true, func(r *crewRig) { r.putMission("sweep.md", "older\n") }},
		"built-in":       {"review", validMission("review"), "name", true, nil},
		"device":         {"con", validMission("con"), "name", true, nil},
		"link at name": {"sweep", missionText, "name", true, func(r *crewRig) {
			if err := os.MkdirAll(r.missionsDir(), 0o700); err != nil {
				r.t.Fatal(err)
			}
			if err := os.Symlink(filepath.Join(r.t.TempDir(), "elsewhere.md"), filepath.Join(r.missionsDir(), "sweep.md")); err != nil {
				r.t.Fatal(err)
			}
		}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMission(c.propose, "fleet", nil, c.text)
			if c.before != nil {
				c.before(r)
			}
			body := keep(t, r)
			if body["code"] != "editable" {
				t.Errorf("code = %v, want editable in %v", body["code"], body)
			}
			if c.field != "" && body["field"] != c.field {
				t.Errorf("field = %v, want %s in %v", body["field"], c.field, body)
			}
			fields, _ := body["fields"].(map[string]any)
			if c.readable && (fields["name"] != c.propose || fields["source-of-truth"] != "The issue.") {
				t.Errorf("fields = %v, want the proposal's", body["fields"])
			}
			if v, ok := body["fields"]; !c.readable && (!ok || v != nil) {
				t.Errorf("fields = %v (present %v), want null", v, ok)
			}
			problems, _ := body["problems"].([]any)
			switch name {
			case "bad format":
				if !reflect.DeepEqual(problemFields(body), []string{"stop-rule"}) {
					t.Errorf("problems = %v, want one on stop-rule", body["problems"])
				}
			case "no frontmatter":
				if p, _ := append(problems, nil)[0].(map[string]any); p["field"] != "" || p["message"] == nil {
					t.Errorf("problems = %v, want one with a message and no field", body["problems"])
				}
			}
		})
	}
	// A refusal the editor can't fix, beside one it can, so a code on everything fails.
	for name, before := range map[string]func(t *testing.T, r *crewRig){
		"fleet gone": func(_ *testing.T, r *crewRig) {
			r.s.Fleet = func(string) (inbox.FleetInfo, bool) { return inbox.FleetInfo{}, false }
		},
		"linked folder": func(t *testing.T, r *crewRig) {
			if err := os.MkdirAll(filepath.Dir(r.missionsDir()), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(t.TempDir(), r.missionsDir()); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMission("sweep", "fleet", nil, noStopRule)
			if body := keep(t, r); body["code"] != "editable" {
				t.Errorf("code = %v, want editable for the bad format", body["code"])
			}
			before(t, r)
			r.seed(seededMission(missionID, "work", "sweep", "fleet", nil, missionText))
			if body := keep(t, r); body["code"] != nil || body["fields"] != nil {
				t.Errorf("keep = %v, want no code and no fields", body)
			}
		})
	}
}

func TestKeepAndRestoreRefuseABuiltInNameOfTheInstalledCommodore(t *testing.T) {
	const shipped = "freshly-shipped"
	for name, send := range map[string]func(r *crewRig) (int, map[string]any){
		"keep": func(r *crewRig) (int, map[string]any) {
			r.seedMission(shipped, "fleet", nil, validMission(shipped))
			return r.answerMission(missionID, "keep")
		},
		"edited keep": func(r *crewRig) (int, map[string]any) {
			r.seedMission("sweep", "fleet", nil, missionText)
			return r.editMission(missionFields(shipped))
		},
		"restore": func(r *crewRig) (int, map[string]any) {
			r.answered(missionID, "work", "sweep", missionText, "drop", droppedAt)
			return r.restore(missionID, missionFields(shipped))
		},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.s.BuiltInMissions = func(string) []string { return []string{shipped} }
			code, body := send(r)
			if code != 409 || body["field"] != "name" || !strings.Contains(fmt.Sprint(body["error"]), "built-in") {
				t.Errorf("%s = %d %v, want 409 on name as a built-in", name, code, body)
			}
			r.assertNoFleetDir()
		})
	}
}

func TestARefusedKeepSendsEveryProblem(t *testing.T) {
	bare := strings.NewReplacer("stop-rule: CI is green.\n", "", "delivery: A pull request.\n", "").Replace(missionText)
	for name, c := range map[string]struct {
		propose, text string
		want          []string
	}{
		"two fields":        {"sweep", bare, []string{"stop-rule", "delivery"}},
		"a name and fields": {"review", strings.Replace(bare, "name: sweep", "name: review", 1), []string{"name", "stop-rule", "delivery"}},
	} {
		t.Run(name, func(t *testing.T) {
			r := newCrewRig(t)
			r.seedMission(c.propose, "fleet", nil, c.text)
			code, body := r.answerMission(missionID, "keep")
			if code != 409 || body["field"] != c.want[0] || !reflect.DeepEqual(problemFields(body), c.want) {
				t.Errorf("keep = %d %v, want 409 with problems on %v", code, body, c.want)
			}
		})
	}
}
