package inbox_test

import (
	"encoding/json"
	"net/http"
	"reflect"
	"testing"

	"github.com/jbuffin/admiral/internal/inbox"
)

func TestAnOldConsolidationItemIsListedUnderItsFleetAndNoOther(t *testing.T) {
	s, home, mux := actorInbox(t)
	s.Fleet = func(key string) (inbox.FleetInfo, bool) {
		return inbox.FleetInfo{Key: key, Name: "Fleet " + key, Color: "#336699"}, key == "work" || key == "personal"
	}
	const work, mine = "consolidation-aaaaaaaaaaaaaaaa", "consolidation-bbbbbbbbbbbbbbbb"
	for id, fleet := range map[string]string{work: "work", mine: "personal"} {
		writeItem(t, shipDir(t, home, inbox.AdmiralSession), id+".json", map[string]any{
			"version": 1, "id": id, "kind": "consolidation", "created": "2026-11-10T10:00:00Z", "title": "Consolidate crew notes",
			"consolidation": map[string]any{"fleet": fleet, "changes": []any{}},
		})
	}
	s.Refresh()

	rec := asActor(mux, "personal", http.MethodGet, "/api/inbox", "")

	var got struct{ Items []map[string]any }
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusOK {
		t.Fatalf("list = %d %s", rec.Code, rec.Body)
	}
	if ids := idsOf(got.Items); !reflect.DeepEqual(ids, []string{mine}) {
		t.Fatalf("an actor for personal sees %v, want only its own", ids)
	}
	it := got.Items[0]
	if it["fleet"] != "personal" || it["fleet_name"] != "Fleet personal" || it["fleet_color"] != "#336699" {
		t.Errorf("fleet = %v %v %v", it["fleet"], it["fleet_name"], it["fleet_color"])
	}
}
