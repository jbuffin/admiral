package cli

// A launch refused for another station's claim sends AdmiralBot to the engineer.

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestALaunchRefusedForAnotherStationsClaimTellsAdmiralBotToAskTheEngineer(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) {
		return 409, `{"error":"this issue already has a ship (a ship in fleet Work on Studio Mac)","cause":"issue_held",` +
			`"held_station":"Studio Mac","held_station_id":"22222222222222222222222222222222"}`
	})
	a.env(t, mcpToken)
	replies, _, err := serve(t, call(1, "launch_ship", launchArgs("commodore", `,"anyway":true`)))
	if err != nil {
		t.Fatal(err)
	}
	r := result(t, replies, "1")
	text := r.text()
	low := strings.ToLower(text)
	if !r.IsError || !strings.Contains(text, "a ship in fleet Work on Studio Mac") {
		t.Errorf("result = %v %q, want an error naming the holder", r.IsError, text)
	}
	if !strings.Contains(low, "ask the engineer") && !strings.Contains(low, "ask_question") {
		t.Errorf("result %q does not tell AdmiralBot to ask the engineer", text)
	}
	if !strings.Contains(low, "anyway") || !strings.Contains(low, "by hand") || !strings.Contains(low, "leave") {
		t.Errorf("result %q does not offer launching anyway by hand or leaving it", text)
	}
	// AdmiralBot has no shell, so the CLI form of the question is no use to it.
	if strings.Contains(low, "admiral chat ask") {
		t.Errorf("result %q teaches a shell command", text)
	}
	// The server ignores AdmiralBot's anyway; the tool must not try again by itself.
	if got := a.requests(); len(got) != 1 {
		t.Errorf("requests = %+v, want one launch and no relaunch", got)
	}
}

func TestTheLaunchToolSaysWhatToDoWhenAnotherStationHoldsTheIssue(t *testing.T) {
	newStandIn(t, nil).env(t, mcpToken)
	replies, _, err := serve(t, rpc(1, "tools/list", ""))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct{ Name, Description string }
	}
	if err := json.Unmarshal(replies["1"].Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name != "launch_ship" {
			continue
		}
		low := strings.ToLower(tl.Description)
		if !strings.Contains(low, "another station") || strings.Contains(low, "admiral chat ask") || !strings.Contains(low, "by hand") ||
			(!strings.Contains(low, "ask the engineer") && !strings.Contains(low, "ask_question")) {
			t.Errorf("launch_ship description does not say to ask the engineer when another station holds the issue:\n%s", tl.Description)
		}
		return
	}
	t.Fatal("no launch_ship tool")
}
