// A fleet's dropped missions: the list and Restore.
package inbox_test

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jbuffin/admiral/internal/inbox"
)

const droppedRoute = "/api/fleets/work/missions/dropped"

func (r *crewRig) getDropped(fleet string) (int, map[string]any) {
	r.t.Helper()
	res, err := http.Get(r.srv.URL + "/api/fleets/" + fleet + "/missions/dropped")
	if err != nil {
		r.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	var out map[string]any
	_ = json.Unmarshal(b, &out)
	return res.StatusCode, out
}

func (r *crewRig) dropped() []map[string]any {
	r.t.Helper()
	code, body := r.getDropped("work")
	list, ok := body["dropped"].([]any)
	if code != 200 || !ok {
		r.t.Fatalf("GET %s = %d %v, want 200 with a dropped list", droppedRoute, code, body)
	}
	out := []map[string]any{}
	for _, e := range list {
		out = append(out, e.(map[string]any))
	}
	return out
}

func (r *crewRig) droppedIDs() []string {
	r.t.Helper()
	ids := []string{}
	for _, e := range r.dropped() {
		ids = append(ids, fmt.Sprint(e["id"]))
	}
	return ids
}

func (r *crewRig) restore(id string, body map[string]any) (int, map[string]any) {
	r.t.Helper()
	return r.postJSON(droppedRoute+"/"+id+"/restore", body)
}

// answered writes an item and its answer file as the Inbox left them at that time.
func (r *crewRig) answered(id, fleet, name, text, decision string, at time.Time) {
	r.t.Helper()
	r.seed(seededMission(id, fleet, name, "fleet", nil, text))
	writeItem(r.t, shipDir(r.t, r.home, inbox.AdmiralSession), id+".answer.json", map[string]any{
		"version": 1, "id": id, "kind": "mission", "answered": at.Format(time.RFC3339), "decision": decision, "file_written": decision == "keep"})
	r.s.Refresh()
}

var droppedAt = time.Date(2026, 11, 12, 10, 0, 0, 0, time.UTC)

func missionItemID(n int) string { return fmt.Sprintf("mission-%016x", n) }

func TestTheDroppedListHoldsThisFleetsDroppedAndRemovedMissionsNewestFirst(t *testing.T) {
	r := newCrewRig(t)
	noStopRule := strings.Replace(missionText, "stop-rule: CI is green.\n", "", 1)
	r.answered(missionItemID(2), "work", "second", missionText, "drop", droppedAt)
	r.answered(missionItemID(1), "work", "first", noStopRule, "drop", droppedAt)
	r.answered(missionItemID(3), "work", "prose", "just prose\n", "drop", droppedAt.Add(time.Hour))
	r.answered(missionItemID(4), "work", "kept", missionText, "keep", droppedAt)
	r.answered(missionItemID(5), "personal", "theirs", missionText, "drop", droppedAt)
	// An answer file that is a link is not read.
	r.answered(missionItemID(6), "work", "linked", missionText, "drop", droppedAt)
	answer := filepath.Join(r.home, "inbox", inbox.AdmiralSession, missionItemID(6)+".answer.json")
	outside := filepath.Join(t.TempDir(), "answer.json")
	if err := os.Rename(answer, outside); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, answer); err != nil {
		t.Fatal(err)
	}
	r.seed(seededMission(missionItemID(7), "work", "open", "fleet", nil, missionText))
	r.seed(seededMission(missionItemID(8), "work", "removed", "repo", "acme/widgets", missionText))
	if code, body := r.postJSON("/api/inbox/_admiral/"+missionItemID(8)+"/remove", map[string]any{}); code != 200 {
		t.Fatalf("remove = %d %v", code, body)
	}

	// The removed one is answered now, after the seeded times.
	want := []string{missionItemID(8), missionItemID(3), missionItemID(1), missionItemID(2)}
	if got := r.droppedIDs(); !reflect.DeepEqual(got, want) {
		t.Fatalf("dropped = %v, want %v", got, want)
	}
	list := r.dropped()
	first := list[2]
	if first["name"] != "first" || first["ship"] != "Saltpaw" || first["run_date"] != "2026-11-10" || first["dropped"] != "2026-11-12T10:00:00Z" ||
		first["scope"] != "fleet" || first["repo"] != nil || first["text"] != noStopRule {
		t.Errorf("entry = %v", first)
	}
	if fields, _ := first["fields"].(map[string]any); fields["source-of-truth"] != "The issue." {
		t.Errorf("fields = %v, want the text's", first["fields"])
	}
	if p, _ := first["problem"].(map[string]any); p["field"] != "stop-rule" || p["message"] == "" {
		t.Errorf("problem = %v, want one on stop-rule", first["problem"])
	}
	if prose := list[1]; prose["fields"] != nil || prose["problem"] == nil {
		t.Errorf("unreadable entry = %v, want no fields and a problem", prose)
	}
	if valid := list[3]; valid["problem"] != nil {
		t.Errorf("valid entry's problem = %v, want null", valid["problem"])
	}
	if removed := list[0]; removed["scope"] != "repo" || removed["repo"] != "acme/widgets" {
		t.Errorf("removed entry = %v", removed)
	}
	// A fleet that isn't configured has no list.
	if code, body := r.getDropped("nowhere"); code != 404 || body["error"] == nil {
		t.Errorf("unknown fleet = %d %v, want 404 with an error", code, body)
	}
}

func TestTheDroppedListHoldsTheNewestHundred(t *testing.T) {
	r := newCrewRig(t)
	for i := 0; i <= 100; i++ {
		r.answered(missionItemID(i), "work", "sweep", missionText, "drop", droppedAt.Add(time.Duration(i)*time.Second))
	}
	got := r.droppedIDs()
	if len(got) != 100 || got[0] != missionItemID(100) || got[99] != missionItemID(1) {
		t.Errorf("dropped holds %d, want the 100 newest", len(got))
	}
}

func TestRestoringADroppedMissionWritesItAndTakesItOffTheListOnce(t *testing.T) {
	r := newCrewRig(t)
	r.seedMission("sweep", "fleet", nil, missionText)
	if code, body := r.answerMission(missionID, "drop"); code != 200 {
		t.Fatalf("drop = %d %v", code, body)
	}
	item := r.itemBytes(missionID)
	answer := filepath.Join(r.home, "inbox", inbox.AdmiralSession, missionID+".answer.json")
	dropAnswer, err := os.ReadFile(answer)
	if err != nil {
		t.Fatal(err)
	}

	code, body := r.restore(missionID, missionFields("night-sweep"))
	if code != 200 || body["name"] != "night-sweep" {
		t.Fatalf("restore = %d %v, want 200 name night-sweep", code, body)
	}
	written := r.folder()
	if len(written) != 1 || !strings.Contains(written["night-sweep.md"], "\nRead the task.\n") {
		t.Errorf("missions dir = %q, want night-sweep.md", written)
	}
	if got := r.droppedIDs(); len(got) != 0 {
		t.Errorf("dropped = %v, want none", got)
	}
	if now, err := os.ReadFile(answer); err != nil || string(now) != string(dropAnswer) || r.itemBytes(missionID) != item {
		t.Errorf("the item or its first answer changed: %s (%v)", now, err)
	}
	if code, body := r.restore(missionID, missionFields("another")); code != 409 {
		t.Errorf("second restore = %d %v, want 409", code, body)
	}
	if now := r.folder(); !reflect.DeepEqual(now, written) {
		t.Errorf("missions dir = %q, want %q", now, written)
	}
	rec := r.outcomeNames()["mission_restored"]
	if rec == nil || rec["item"] != missionID || rec["kind"] != "mission" || rec["name"] != "night-sweep" || rec["ship"] != "Saltpaw" {
		t.Errorf("mission_restored = %v, want item, kind, name and ship", rec)
	}
}

func TestARefusedRestoreStaysListedAndCanBeTriedAgain(t *testing.T) {
	r := newCrewRig(t)
	r.answered(missionID, "work", "sweep", missionText, "drop", droppedAt)
	r.putMission("sweep.md", "older\n")
	before := r.folder()
	code, body := r.restore(missionID, map[string]any{"text": missionText})
	if code != 409 || body["field"] != "name" {
		t.Fatalf("restore over another mission = %d %v, want 409 on name", code, body)
	}
	if code, body := r.restore(missionID, missionFields("night-sweep", "stop-rule", "")); code != 400 || !reflect.DeepEqual(problemFields(body), []string{"stop-rule"}) {
		t.Errorf("restore without a stop rule = %d %v, want 400 on stop-rule", code, body)
	}
	if now := r.folder(); !reflect.DeepEqual(now, before) {
		t.Errorf("missions dir = %q, want %q", now, before)
	}
	if got := r.droppedIDs(); !reflect.DeepEqual(got, []string{missionID}) {
		t.Errorf("dropped = %v, want it still listed", got)
	}
	if code, body := r.restore(missionID, map[string]any{"text": validMission("night-sweep")}); code != 200 || r.folder()["night-sweep.md"] != validMission("night-sweep") {
		t.Errorf("restore under another name = %d %v", code, body)
	}
}

func TestARestoreStoppedBeforeItsMarkerFinishesWhenTriedAgain(t *testing.T) {
	r := newCrewRig(t)
	r.answered(missionID, "work", "sweep", missionText, "drop", droppedAt)
	if code, body := r.restore(missionID, missionFields("sweep")); code != 200 {
		t.Fatalf("restore = %d %v", code, body)
	}
	written := r.folder()
	// What a stop between the mission and the marker leaves on disk.
	forgetMarker := func() {
		t.Helper()
		if err := os.Remove(filepath.Join(r.home, "inbox", inbox.AdmiralSession, missionID+".restored.json")); err != nil {
			t.Fatal(err)
		}
		r.s.Refresh()
	}
	forgetMarker()
	if got := r.droppedIDs(); !reflect.DeepEqual(got, []string{missionID}) {
		t.Fatalf("dropped = %v, want it listed until marked", got)
	}
	if code, body := r.restore(missionID, missionFields("sweep")); code != 200 || body["name"] != "sweep" {
		t.Fatalf("retry = %d %v, want 200", code, body)
	}
	if now := r.folder(); !reflect.DeepEqual(now, written) || len(r.droppedIDs()) != 0 {
		t.Errorf("missions dir = %q, want %q and nothing listed", now, written)
	}

	forgetMarker()
	r.putMission("sweep.md", "changed by hand\n")
	if code, body := r.restore(missionID, missionFields("sweep")); code != 409 || body["field"] != "name" {
		t.Errorf("retry over a changed file = %d %v, want 409 on name", code, body)
	}
	if got := r.folder()["sweep.md"]; got != "changed by hand\n" {
		t.Errorf("sweep.md = %q, want the hand change kept", got)
	}
}

func TestTwoRestoresOfOneItemAtOnceSaveOneMission(t *testing.T) {
	r := newCrewRig(t)
	r.answered(missionID, "work", "sweep", missionText, "drop", droppedAt)
	var wg sync.WaitGroup
	codes := make(chan int, 2)
	for _, name := range []string{"morning-sweep", "night-sweep"} {
		b, _ := json.Marshal(missionFields(name))
		wg.Add(1)
		go func() {
			defer wg.Done()
			res, err := http.Post(r.srv.URL+droppedRoute+"/"+missionID+"/restore", "application/json", strings.NewReader(string(b)))
			if err != nil {
				t.Error(err)
				return
			}
			res.Body.Close()
			codes <- res.StatusCode
		}()
	}
	wg.Wait()
	close(codes)
	got := map[int]int{}
	for c := range codes {
		got[c]++
	}
	if got[200] != 1 || got[409] != 1 {
		t.Errorf("answers = %v, want one 200 and one 409", got)
	}
	if now := r.folder(); len(now) != 1 {
		t.Errorf("missions dir = %q, want one mission", now)
	}
}

func TestOnlyThisFleetsDroppedMissionsCanBeRestored(t *testing.T) {
	r := newCrewRig(t)
	r.s.Fleet = func(key string) (inbox.FleetInfo, bool) {
		return inbox.FleetInfo{Key: key}, key == "work" || key == "personal"
	}
	r.answered(missionItemID(1), "personal", "theirs", missionText, "drop", droppedAt)
	r.answered(missionItemID(2), "work", "kept", missionText, "keep", droppedAt)
	r.seed(seededMission(missionItemID(3), "work", "open", "fleet", nil, missionText))
	for name, id := range map[string]string{"another fleet's": missionItemID(1), "kept": missionItemID(2), "open": missionItemID(3), "unknown": missionItemID(4)} {
		if code, body := r.restore(id, missionFields("night-sweep")); code != 404 || body["error"] == nil {
			t.Errorf("%s: restore = %d %v, want 404 with an error", name, code, body)
		}
	}
	r.assertNoFleetDir()
	r.assertUnanswered(missionItemID(3))
}

func TestAFleetWithNoInboxYetHasAnEmptyDroppedList(t *testing.T) {
	r := newCrewRig(t)
	if got := r.dropped(); len(got) != 0 {
		t.Fatalf("dropped = %v, want none", got)
	}
}

func TestTheDroppedListStaysSmallEnoughToBeRelayed(t *testing.T) {
	r := newCrewRig(t)
	// The list carries a long procedure twice: in the text and in the fields.
	long := missionText + strings.Repeat("Sweep the deck again.\n", 2500)
	for i := range 100 {
		r.answered(missionItemID(i), "work", "sweep", long, "drop", droppedAt.Add(time.Duration(i)*time.Second))
	}
	res, err := http.Get(r.srv.URL + droppedRoute)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	// A paired station's relay answers 502 past 8 MiB.
	if res.StatusCode != 200 || len(body) >= 8<<20 {
		t.Fatalf("GET = %d with %d bytes, want 200 under 8 MiB", res.StatusCode, len(body))
	}
	got := r.droppedIDs()
	if len(got) < 20 || len(got) >= 100 {
		t.Fatalf("dropped holds %d, want a cut list", len(got))
	}
	for i, id := range got {
		if id != missionItemID(99-i) {
			t.Fatalf("entry %d is %s, want the newest without gaps", i, id)
		}
	}
}
