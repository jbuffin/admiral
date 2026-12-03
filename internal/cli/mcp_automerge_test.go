// The work_on_campaign tool's auto-merge argument.
package cli

import (
	"encoding/json"
	"testing"
)

func TestWorkOnCampaignPassesAutoMergeOnlyWhenTheModelGivesIt(t *testing.T) {
	a := newStandIn(t, func(mcpReq) (int, string) { return 201, workOnReply })
	a.env(t, mcpToken)
	if _, _, err := serve(t, call(1, "work_on_campaign", `{"reference":"acme/widgets#20","auto_merge":true}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := serve(t, call(2, "work_on_campaign", `{"reference":"acme/widgets#20"}`)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := serve(t, call(3, "work_on_campaign", `{"reference":"acme/widgets#20","auto_merge":false}`)); err != nil {
		t.Fatal(err)
	}
	got := a.requests()
	if len(got) != 3 {
		t.Fatalf("requests = %+v, want three", got)
	}
	if got[2].Body["auto_merge"] != false {
		t.Errorf("body = %v, want auto_merge false sent", got[2].Body)
	}
	if got[0].Body["auto_merge"] != true {
		t.Errorf("body = %v, want auto_merge true", got[0].Body)
	}
	if v, ok := got[1].Body["auto_merge"]; ok {
		t.Errorf("body without the argument carries auto_merge %v, want it left out", v)
	}
}

func TestWorkOnCampaignOffersAnOptionalBooleanAutoMerge(t *testing.T) {
	newStandIn(t, func(mcpReq) (int, string) { return 200, `{}` }).env(t, mcpToken)
	replies, _, err := serve(t, rpc(1, "tools/list", ""))
	if err != nil {
		t.Fatal(err)
	}
	var list struct {
		Tools []struct {
			Name        string
			InputSchema struct {
				Properties map[string]struct{ Type string }
				Required   []string
			} `json:"inputSchema"`
		}
	}
	if err := json.Unmarshal(replies["1"].Result, &list); err != nil {
		t.Fatal(err)
	}
	for _, tl := range list.Tools {
		if tl.Name != "work_on_campaign" {
			continue
		}
		if got := tl.InputSchema.Properties["auto_merge"].Type; got != "boolean" {
			t.Errorf("auto_merge type = %q, want boolean", got)
		}
		if len(tl.InputSchema.Required) != 1 || tl.InputSchema.Required[0] != "reference" {
			t.Errorf("required = %v, want only reference", tl.InputSchema.Required)
		}
		return
	}
	t.Fatal("tools/list has no work_on_campaign")
}
