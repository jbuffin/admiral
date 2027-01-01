package inbox_test

import (
	"reflect"
	"strings"
	"testing"
)

func TestARestoreOntoALeftoverSidecarIsRefused(t *testing.T) {
	r := newCrewRig(t)
	r.answered(missionID, "work", "sweep", missionText, "drop", droppedAt)
	r.putMission("sweep.shared.json", "{}\n")
	before := r.folder()

	code, body := r.restore(missionID, missionFields("sweep"))
	if msg, _ := body["error"].(string); code != 409 || !strings.Contains(msg, "sweep.shared.json") {
		t.Errorf("restore = %d %v, want 409 naming sweep.shared.json", code, body)
	}
	if now := r.folder(); !reflect.DeepEqual(now, before) {
		t.Errorf("missions dir = %q, want %q", now, before)
	}
	if got := r.droppedIDs(); !reflect.DeepEqual(got, []string{missionID}) {
		t.Errorf("dropped = %v, want it still listed", got)
	}
}
