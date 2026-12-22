// launch_ship carries known_closed and shows what the server said about merged, closed and unread items.
package cli

import (
	"encoding/json"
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

func TestOnlyLaunchShipOffersKnownClosed(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, commitmentReply })
	a.env(t, mcpToken)
	replies, _, err := serve(t, rpc(1, "tools/list", ""), call(2, "make_commitment", commitArgs(`,"known_closed":["`+closedItem+`"]`)))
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
	for _, tool := range list.Tools {
		schema, _ := json.Marshal(tool.InputSchema.Properties)
		if tool.Name == "make_commitment" && strings.Contains(string(schema), "known_closed") {
			t.Errorf("make_commitment's schema names known_closed: %s", schema)
		}
		if tool.Name != "launch_ship" {
			continue
		}
		var p struct{ Type, Description string }
		_ = json.Unmarshal(tool.InputSchema.Properties["known_closed"], &p)
		if p.Type != "array" || !strings.Contains(p.Description, "purpose") {
			t.Errorf("launch_ship known_closed = %+v, want an array for what the text names on purpose", p)
		}
		for _, want := range []string{"merged", "closed", "known_closed"} {
			if !strings.Contains(tool.Description, want) {
				t.Errorf("launch_ship description lacks %q: %s", want, tool.Description)
			}
		}
	}
	if n := len(a.requests()); n != 1 {
		t.Errorf("requests = %d, want the commitment's one", n)
	}
	for _, r := range a.requests() {
		if strings.Contains(mustJSON(r.Body), "known_closed") {
			t.Errorf("make_commitment sent known_closed: %v", r.Body)
		}
	}
}
