// The tools that write to a ship carry known_closed and show what the server said about merged, closed and unread items.
package cli

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

const closedItem = "https://github.com/acme/widgets/pull/21"

func TestLaunchShipSendsKnownClosedOnlyWhenGiven(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, `{"ship":{"session":"saltpaw"}}` })
	a.env(t, mcpToken)
	if _, _, err := serve(t, call(1, "launch_ship", launchArgs("none", `,"known_closed":["`+closedItem+`"]`)),
		call(2, "launch_ship", launchArgs("none", ""))); err != nil {
		t.Fatal(err)
	}
	got := a.requests()
	if len(got) != 2 {
		t.Fatalf("requests = %+v, want two", got)
	}
	var sent, unsent int
	for _, r := range got {
		switch v, ok := r.Body["known_closed"]; {
		case !ok:
			unsent++
		case mustJSON(v) == `["`+closedItem+`"]`:
			sent++
		}
	}
	if sent != 1 || unsent != 1 {
		t.Errorf("bodies = %v and %v, want known_closed on the launch that gave it and on no other", got[0].Body, got[1].Body)
	}
}

func TestLaunchShipPassesOnTheRefusalAndTheUncheckedItems(t *testing.T) {
	refusal := "nothing was launched: " + closedItem + " is merged"
	a := newStandIn(t, func(mcpReq) (int, string) {
		return 409, `{"error":"` + refusal + `","cause":"closed_urls"}`
	})
	a.env(t, mcpToken)
	replies, _, err := serve(t, call(1, "launch_ship", launchArgs("none", "")))
	if err != nil {
		t.Fatal(err)
	}
	if tr := result(t, replies, "1"); !tr.IsError || !strings.Contains(tr.text(), refusal) {
		t.Errorf("result = %+v, want the refusal as it came", tr)
	}
	if n := len(a.requests()); n != 1 {
		t.Errorf("requests = %d, want 1: a refusal is not retried", n)
	}

	b := newStandIn(t, func(mcpReq) (int, string) {
		return 201, `{"ship":{"session":"saltpaw"},"unchecked_urls":[{"url":"` + closedItem + `","reason":"API rate limit exceeded"}]}`
	})
	b.env(t, mcpToken)
	replies, _, err = serve(t, call(1, "launch_ship", launchArgs("none", "")))
	if err != nil {
		t.Fatal(err)
	}
	tr := result(t, replies, "1")
	for _, want := range []string{"unchecked_urls", closedItem, "API rate limit exceeded"} {
		if tr.IsError || !strings.Contains(tr.text(), want) {
			t.Errorf("result = %+v, want %q in it", tr, want)
		}
	}
}

// shipTextArgs is each tool that sends a ship text, with the argument that names the ship.
var shipTextArgs = []struct{ tool, ship string }{{"next_prompt", "session"}, {"message_ship", "ship"}, {"wake_ship", "session"}}

func TestStaleLinksShipTextToolsSendKnownClosedOnlyWhenGiven(t *testing.T) {
	for _, c := range shipTextArgs {
		t.Run(c.tool, func(t *testing.T) {
			a := newStandIn(t, func(mcpReq) (int, string) { return 200, `{"ok":true}` })
			a.env(t, mcpToken)
			args := `{"` + c.ship + `":"saltpaw","text":`
			if _, _, err := serve(t, call(1, c.tool, args+`"with","known_closed":["`+closedItem+`"]}`),
				call(2, c.tool, args+`"without"}`)); err != nil {
				t.Fatal(err)
			}
			var bodies []string
			for _, r := range a.requests() {
				bodies = append(bodies, mustJSON(r.Body))
			}
			slices.Sort(bodies)
			want := []string{`{"known_closed":["` + closedItem + `"],"text":"with"}`, `{"text":"without"}`}
			if !slices.Equal(bodies, want) {
				t.Errorf("bodies = %q, want %q", bodies, want)
			}
		})
	}
}

func TestStaleLinksShipTextToolsPassOnTheRefusalAndTheUncheckedItems(t *testing.T) {
	for _, c := range shipTextArgs {
		t.Run(c.tool, func(t *testing.T) {
			args := `{"` + c.ship + `":"saltpaw","text":"go"}`
			refusal := "nothing was sent: " + closedItem + " is merged"
			a := newStandIn(t, func(mcpReq) (int, string) { return 409, `{"error":"` + refusal + `","cause":"closed_urls"}` })
			a.env(t, mcpToken)
			replies, _, err := serve(t, call(1, c.tool, args))
			if err != nil {
				t.Fatal(err)
			}
			if tr := result(t, replies, "1"); !tr.IsError || !strings.Contains(tr.text(), refusal) {
				t.Errorf("result = %+v, want the refusal as it came", tr)
			}
			if n := len(a.requests()); n != 1 {
				t.Errorf("requests = %d, want 1: a refusal is not retried", n)
			}

			b := newStandIn(t, func(mcpReq) (int, string) {
				return 200, `{"unchecked_urls":[{"url":"` + closedItem + `","reason":"API rate limit exceeded"}]}`
			})
			b.env(t, mcpToken)
			replies, _, err = serve(t, call(1, c.tool, args))
			if err != nil {
				t.Fatal(err)
			}
			tr := result(t, replies, "1")
			for _, want := range []string{"unchecked_urls", closedItem, "API rate limit exceeded"} {
				if tr.IsError || !strings.Contains(tr.text(), want) {
					t.Errorf("result = %+v, want %q in it", tr, want)
				}
			}
		})
	}
}

func TestStaleLinksOnlyToolsThatWriteToAShipOfferKnownClosed(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, commitmentReply })
	a.env(t, mcpToken)
	known := `,"known_closed":["` + closedItem + `"]`
	replies, _, err := serve(t, rpc(1, "tools/list", ""), call(2, "make_commitment", commitArgs(known)),
		call(3, "stop_ship", `{"session":"saltpaw"`+known+`}`), call(4, "dismiss_ship", `{"session":"saltpaw"`+known+`}`))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name, Description string
			InputSchema       struct {
				Properties map[string]json.RawMessage
			}
		}
	}
	if err := json.Unmarshal(replies["1"].Result, &list); err != nil {
		t.Fatal(err)
	}
	offer := []string{"launch_ship", "message_ship", "next_prompt", "wake_ship"}
	var found []string
	for _, tool := range list.Tools {
		schema, _ := json.Marshal(tool.InputSchema.Properties)
		if !slices.Contains(offer, tool.Name) {
			if strings.Contains(string(schema), "known_closed") {
				t.Errorf("%s's schema names known_closed: %s", tool.Name, schema)
			}
			continue
		}
		found = append(found, tool.Name)
		var p struct{ Type, Description string }
		_ = json.Unmarshal(tool.InputSchema.Properties["known_closed"], &p)
		if p.Type != "array" || !strings.Contains(p.Description, "purpose") {
			t.Errorf("%s known_closed = %+v, want an array for what the text names on purpose", tool.Name, p)
		}
		for _, want := range []string{"merged", "closed", "known_closed", "could not be checked"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("%s description lacks %q: %s", tool.Name, want, tool.Description)
			}
		}
	}
	slices.Sort(found)
	if !slices.Equal(found, offer) {
		t.Errorf("tools found = %q, want %q", found, offer)
	}
	if n := len(a.requests()); n != 3 {
		t.Errorf("requests = %d, want the commitment's, the stop's and the dismissal's", n)
	}
	for _, r := range a.requests() {
		if strings.Contains(mustJSON(r.Body), "known_closed") {
			t.Errorf("%s sent known_closed: %v", r.Path, r.Body)
		}
	}
}
