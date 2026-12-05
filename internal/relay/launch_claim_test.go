package relay_test

// A held issue refuses a relayed order launch with the same body a local launch gets.

import (
	"encoding/json"
	"maps"
	"net/http"
	"testing"

	"github.com/jbuffin/admiral/internal/launcher"
)

func TestARelayedOrderRefusedForAHeldIssueSaysWhoHoldsIt(t *testing.T) {
	t.Parallel()
	b := launched(t)
	o := &ownOrders{refuse: &launcher.Error{Status: http.StatusConflict, Msg: "this issue already has a ship (Saltpaw)",
		Cause: launcher.CauseIssueHeld, HeldBy: "saltpaw"}}
	rec := orderBoard(t, b, o, linkedToBarnacle()).launch(t, anOrder())
	var got map[string]string
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil || rec.Code != http.StatusConflict {
		t.Fatalf("answered %d %s, want a 409 JSON body", rec.Code, rec.Body)
	}
	want := map[string]string{"error": "this issue already has a ship (Saltpaw)", "cause": "issue_held", "held_by": "saltpaw"}
	if !maps.Equal(got, want) {
		t.Errorf("body = %v, want %v", got, want)
	}
	b.none(t)
}
