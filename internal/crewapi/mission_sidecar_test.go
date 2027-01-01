package crewapi_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/crewapi"
)

// missionSidecar is an attached sidecar for raw, as importing the mission would write it.
func missionSidecar(name, raw string) string {
	return strings.NewReplacer("crew/bosun.md", "missions/"+name+".md", `"upstream_name":"bosun"`, `"upstream_name":"`+name+`"`).Replace(sidecarFor(raw))
}

func (r *missionRig) sidecar(name string) string { return filepath.Join(r.dir, name+".shared.json") }

func (r *missionRig) refusedForSidecar(method, url string, body any, name string) {
	r.t.Helper()
	before := r.folder()
	status, text := r.do(method, url, body)
	if msg := errText(parse(r.t, text)); status != 409 || !strings.Contains(msg, name+".shared.json") {
		r.t.Errorf("%s %s = %d %s, want 409 naming %s.shared.json", method, url, status, text, name)
	}
	assertSame(r.t, before, r.folder())
}

func TestALeftoverSidecarKeepsANewMissionFromItsName(t *testing.T) {
	t.Run("create", func(t *testing.T) {
		r := newMissions(t)
		r.put("sweep.shared.json", "{}\n")
		r.refusedForSidecar("POST", missionsURL, fields("sweep"), "sweep")
	})
	t.Run("rename", func(t *testing.T) {
		r := newMissions(t)
		r.put("dust.md", validMission("dust"))
		r.put("sweep.shared.json", "{}\n")
		r.refusedForSidecar("POST", missionsURL+"/dust/rename", map[string]any{"to": "sweep", "revision": r.revision("dust")}, "sweep")
	})
	t.Run("fixing a broken file under a new name", func(t *testing.T) {
		r := newMissions(t)
		r.put("Foo.md", noStopRule("sweep"))
		r.put("sweep.shared.json", "{}\n")
		r.refusedForSidecar("PUT", missionsURL+"/broken/Foo.md", fields("sweep", "revision", r.broken("Foo.md").Revision), "sweep")
	})
	t.Run("keep", func(t *testing.T) {
		r := newMissions(t)
		r.put("sweep.shared.json", "{}\n")
		written, err := crewapi.KeepMission(r.home, "work", nil, "sweep", validMission("sweep"))
		wantRefusedNaming(t, written, err, "sweep.shared.json")
		if exists(filepath.Join(r.dir, "sweep.md")) {
			t.Error("sweep.md was written")
		}
	})
}

func TestKeepingTheSameBytesBesideAMissionsSidecarChangesNothing(t *testing.T) {
	r := newMissions(t)
	r.put("sweep.md", validMission("sweep"))
	r.put("sweep.shared.json", missionSidecar("sweep", validMission("sweep")))
	before := r.folder()
	written, err := crewapi.KeepMission(r.home, "work", nil, "sweep", validMission("sweep"))
	if written || err != nil {
		t.Errorf("keep = %v %v, want nothing written and no error", written, err)
	}
	assertSame(t, before, r.folder())
}

func TestRenamingAMissionMovesItsSidecarAndKeepsItAttachedOrDetached(t *testing.T) {
	// A hand-written file that a Rename re-renders, so an attached sidecar needs the hash of the new bytes.
	handWritten := strings.Replace(validMission("sweep"), "delivery: A pull request.", "delivery:    A pull request.", 1)
	for state, hashed := range map[string]string{"attached": handWritten, "detached": "something else"} {
		t.Run(state, func(t *testing.T) {
			r := newMissions(t)
			r.put("sweep.md", handWritten)
			was := missionSidecar("sweep", hashed)
			r.put("sweep.shared.json", was)
			r.wrote("POST", missionsURL+"/sweep/rename", map[string]any{"to": "night", "revision": r.revision("sweep")}, 200, "night")
			if exists(r.sidecar("sweep")) || !exists(r.sidecar("night")) {
				t.Fatalf("folder = %v, want the sidecar moved to night.shared.json", r.folder())
			}
			got := readSidecar(t, r.dir, "night")
			want := parse(t, was)["content_sha256"]
			if state == "attached" {
				want = hexSum(readFile(t, filepath.Join(r.dir, "night.md")))
			}
			if got["content_sha256"] != want || got["path"] != "missions/sweep.md" {
				t.Errorf("sidecar = %v, want content_sha256 %v and the upstream path kept", got, want)
			}
		})
	}
}

func TestDeletingOrFixingAMissionFileTakesItsSidecarWithIt(t *testing.T) {
	t.Run("delete", func(t *testing.T) {
		r := newMissions(t)
		r.put("sweep.md", validMission("sweep"))
		r.put("sweep.shared.json", missionSidecar("sweep", validMission("sweep")))
		if status, text := r.do("DELETE", missionsURL+"/sweep", map[string]any{"revision": r.revision("sweep")}); status != 200 {
			t.Fatalf("delete = %d %s", status, text)
		}
		if exists(r.sidecar("sweep")) {
			t.Error("sweep.shared.json is still there")
		}
	})
	t.Run("delete with a sidecar that can't be cleared", func(t *testing.T) {
		r := newMissions(t)
		r.put("sweep.md", validMission("sweep"))
		// A directory with something in it moves aside and then can't be removed.
		writeFile(t, filepath.Join(r.sidecar("sweep"), "held"), "")
		if status, text := r.do("DELETE", missionsURL+"/sweep", map[string]any{"revision": r.revision("sweep")}); status != 200 {
			t.Fatalf("delete = %d %s", status, text)
		}
		if exists(filepath.Join(r.dir, "sweep.md")) || exists(r.sidecar("sweep")) {
			t.Errorf("folder = %v, want the mission and its sidecar gone", r.folder())
		}
	})
	t.Run("delete broken", func(t *testing.T) {
		r := newMissions(t)
		r.put("Foo.md", noStopRule("sweep"))
		r.put("Foo.shared.json", "{}\n")
		if status, text := r.do("DELETE", missionsURL+"/broken/Foo.md", map[string]any{"revision": r.broken("Foo.md").Revision}); status != 200 {
			t.Fatalf("delete = %d %s", status, text)
		}
		if exists(r.sidecar("Foo")) {
			t.Error("Foo.shared.json is still there")
		}
	})
	t.Run("fix under a new name", func(t *testing.T) {
		r := newMissions(t)
		r.put("Foo.md", noStopRule("sweep"))
		r.put("Foo.shared.json", missionSidecar("sweep", "x"))
		r.wrote("PUT", missionsURL+"/broken/Foo.md", fields("sweep", "revision", r.broken("Foo.md").Revision), 200, "sweep")
		if exists(r.sidecar("Foo")) || !exists(r.sidecar("sweep")) {
			t.Errorf("folder = %v, want the sidecar moved to sweep.shared.json", r.folder())
		}
	})
}

func assertSame(t *testing.T, want, got any) {
	t.Helper()
	if !reflect.DeepEqual(want, got) {
		t.Errorf("folder = %v, want %v", got, want)
	}
}
