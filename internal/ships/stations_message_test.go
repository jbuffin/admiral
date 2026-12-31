package ships

import "testing"

func TestStationGroupTheShipsMessageListsThePairedStations(t *testing.T) {
	t.Parallel()
	f, _, dial := mergeFixture(t)
	paired := map[string]string{otherStation: "Far"}
	f.s.PairedStations = func() map[string]string { return paired }

	if got := string(dial.raw("/ws/v1", "")()["paired"]); got != `["`+otherStation+`"]` {
		t.Fatalf("paired = %s", got)
	}
	clear(paired)
	if got := string(dial.raw("/ws/v1", "")()["paired"]); got != `[]` {
		t.Fatalf("paired after the group is cleared = %s", got)
	}
}
