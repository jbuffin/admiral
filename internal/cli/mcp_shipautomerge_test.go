// The launch_ship and set_ship_auto_merge tools' auto-merge: what they send and what AdmiralBot is told.
package cli

import (
	"encoding/json"
	"strings"
	"testing"
)

const launchReply = `{"ship":{"session":"saltpaw","auto_merge":true}}`

func TestLaunchShipPassesAutoMergeOnlyWhenTheModelGivesIt(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, launchReply })
	a.env(t, mcpToken)
	if _, _, err := serve(t,
		call(1, "launch_ship", launchArgs("none", `,"auto_merge":true`)),
		call(2, "launch_ship", launchArgs("none", "")),
		call(3, "launch_ship", launchArgs("none", `,"auto_merge":false`))); err != nil {
		t.Fatal(err)
	}
	got := a.requests()
	if len(got) != 3 {
		t.Fatalf("requests = %+v, want three", got)
	}
	// the server answers calls concurrently, so requests are told apart by what they carry
	seen := map[string]int{}
	for _, g := range got {
		v, ok := g.Body["auto_merge"]
		switch {
		case !ok:
			seen["left out"]++
		case v == true:
			seen["true"]++
			if g.Body["autopilot"] != true {
				t.Errorf("body = %v, want auto_merge on an autopilot launch", g.Body)
			}
		case v == false:
			seen["false"]++
		}
	}
	if seen["left out"] != 1 || seen["true"] != 1 || seen["false"] != 1 {
		t.Errorf("auto_merge across the three launches = %v, want one each of true, false and left out", seen)
	}
}

// A refusal or a sent flag are both fine; dropping it would launch a ship the engineer thinks merges itself.
func TestLaunchShipNeverDropsAutoMergeOnAShipThatTakesNone(t *testing.T) {
	for name, extra := range map[string]string{
		"a scout":    `,"scout":true,"auto_merge":true`,
		"a drafting": `,"drafting":true,"auto_merge":true`,
		"with me":    `,"with_me":true,"auto_merge":true`,
	} {
		t.Run(name, func(t *testing.T) {
			a := newStandIn(t, func(mcpReq) (int, string) { return 201, launchReply })
			a.env(t, mcpToken)
			args := launchArgs("none", extra)
			if strings.Contains(name, "drafting") {
				args = launchArgs("wayfinder", extra)
			}
			replies, _, err := serve(t, call(1, "launch_ship", args))
			if err != nil {
				t.Fatal(err)
			}
			tr := result(t, replies, "1")
			got := a.requests()
			if tr.IsError {
				if len(got) != 0 || !strings.Contains(tr.text(), "auto_merge") {
					t.Errorf("refusal = %q after %d requests, want it to name auto_merge and send nothing", tr.text(), len(got))
				}
				return
			}
			if len(got) != 1 || got[0].Body["auto_merge"] != true {
				t.Errorf("launch accepted but the request was %+v; want auto_merge true sent for the server to refuse", got)
			}
		})
	}
}

func TestLaunchShipTellsAdmiralBotHowToTurnAutoMergeOff(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, launchReply })
	a.env(t, mcpToken)
	replies, _, err := serve(t, call(1, "launch_ship", launchArgs("none", `,"auto_merge":true`)), call(2, "launch_ship", launchArgs("none", "")))
	if err != nil {
		t.Fatal(err)
	}
	on := strings.ToLower(result(t, replies, "1").text())
	for _, want := range []string{"ship page", "github", "failing or running"} {
		if !strings.Contains(on, want) {
			t.Errorf("result of a launch with auto_merge lacks %q: %q", want, on)
		}
	}
	if off := strings.ToLower(result(t, replies, "2").text()); strings.Contains(off, "ship page") {
		t.Errorf("result of a launch without auto_merge talks about turning it off: %q", off)
	}
}

type toolEntry struct {
	Name        string
	Description string
	InputSchema struct {
		Properties map[string]struct{ Type string }
		Required   []string
	} `json:"inputSchema"`
}

func listedTool(t *testing.T, name string) toolEntry {
	t.Helper()
	newStandIn(t, func(mcpReq) (int, string) { return 200, `{}` }).env(t, mcpToken)
	replies, _, err := serve(t, rpc(1, "tools/list", ""))
	if err != nil {
		t.Fatal(err)
	}
	var list struct{ Tools []toolEntry }
	if err := json.Unmarshal(replies["1"].Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name == name {
			return tl
		}
	}
	t.Fatalf("tools/list has no %s", name)
	return toolEntry{}
}

func TestLaunchShipOffersAnOptionalBooleanAutoMerge(t *testing.T) {
	tl := listedTool(t, "launch_ship")
	if got := tl.InputSchema.Properties["auto_merge"].Type; got != "boolean" {
		t.Errorf("auto_merge type = %q, want boolean", got)
	}
	for _, r := range tl.InputSchema.Required {
		if r == "auto_merge" {
			t.Errorf("required = %v, want auto_merge optional", tl.InputSchema.Required)
		}
	}
}

func TestAutoMergeToolDescriptionsSayEngineersOwnWordsOnly(t *testing.T) {
	for _, name := range []string{"launch_ship", "set_ship_auto_merge"} {
		d := strings.ToLower(listedTool(t, name).Description)
		for _, want := range []string{"auto_merge", "own words", "issue", "pull request", "comment", "report"} {
			if name == "set_ship_auto_merge" && want == "auto_merge" {
				continue
			}
			if !strings.Contains(d, want) {
				t.Errorf("%s description lacks %q: %s", name, want, d)
			}
		}
	}
}

func TestSetShipAutoMergeRequiresTheSessionAndOn(t *testing.T) {
	tl := listedTool(t, "set_ship_auto_merge")
	if got := tl.InputSchema.Properties["on"].Type; got != "boolean" {
		t.Errorf("on type = %q, want boolean", got)
	}
	if got := tl.InputSchema.Properties["session"].Type; got != "string" {
		t.Errorf("session type = %q, want string", got)
	}
	if len(tl.InputSchema.Required) != 2 || !(tl.InputSchema.Required[0] == "session" && tl.InputSchema.Required[1] == "on" || tl.InputSchema.Required[0] == "on" && tl.InputSchema.Required[1] == "session") {
		t.Errorf("required = %v, want session and on", tl.InputSchema.Required)
	}
}

func TestSetShipAutoMergeSendsOnToTheShipSwitchAndSaysHowToTurnItOff(t *testing.T) {
	for _, c := range []struct {
		args string
		on   bool
	}{{`{"session":"saltpaw","on":true}`, true}, {`{"session":"saltpaw","on":false}`, false}} {
		a := newStandIn(t, func(mcpReq) (int, string) {
			return 200, `{"auto_merge":` + map[bool]string{true: "true", false: "false"}[c.on] + `}`
		})
		a.env(t, mcpToken)
		replies, _, err := serve(t, call(1, "set_ship_auto_merge", c.args))
		if err != nil {
			t.Fatal(err)
		}
		got := a.requests()
		if len(got) != 1 || got[0].Method != "PUT" || got[0].Path != "/api/ships/saltpaw/auto-merge" || got[0].Actor != mcpToken {
			t.Fatalf("requests = %+v, want one PUT /api/ships/saltpaw/auto-merge with the actor token", got)
		}
		if got[0].Body["on"] != c.on {
			t.Errorf("body = %v, want on %v sent even when false", got[0].Body, c.on)
		}
		tr := result(t, replies, "1")
		text := strings.ToLower(tr.text())
		if tr.IsError {
			t.Errorf("result = %q, want success", text)
		}
		if c.on {
			for _, want := range []string{"ship page", "github", "failing or running"} {
				if !strings.Contains(text, want) {
					t.Errorf("result of turning it on lacks %q: %q", want, text)
				}
			}
		}
	}
}

func TestSetShipAutoMergeRefusedByTheServerIsAToolError(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) {
		return 409, `{"error":"ship saltpaw only reviews pull requests, and a review ship does not merge them"}`
	})
	a.env(t, mcpToken)
	replies, _, err := serve(t, call(1, "set_ship_auto_merge", `{"session":"saltpaw","on":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if tr := result(t, replies, "1"); !tr.IsError || !strings.Contains(tr.text(), "only reviews") {
		t.Errorf("result = %+v, want isError with the server's reason", tr)
	}
}

func TestSetShipAutoMergeNeedsBothArguments(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 200, `{"auto_merge":true}` })
	a.env(t, mcpToken)
	replies, _, err := serve(t, call(1, "set_ship_auto_merge", `{"session":"saltpaw"}`), call(2, "set_ship_auto_merge", `{"on":true}`))
	if err != nil {
		t.Fatal(err)
	}
	if n := len(a.requests()); n != 0 {
		t.Errorf("requests = %d, want none: a missing on must not reach the server as a default", n)
	}
	for _, id := range []string{"1", "2"} {
		if tr := result(t, replies, id); !tr.IsError {
			t.Errorf("call %s = %+v, want a tool error", id, tr)
		}
	}
}
