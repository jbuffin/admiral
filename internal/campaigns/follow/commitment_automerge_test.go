// The campaign view's auto-merge state, which the campaign page's switch shows.
package follow

import (
	"encoding/json"
	"testing"
)

func TestTheCampaignsCommitmentSaysWhetherAutoMergeIsOn(t *testing.T) {
	t.Parallel()
	r := newRig(t, fixtureTree())
	c := r.follow(rootURL)
	for _, on := range []bool{true, false} {
		r.svc.Commitment = func(string, string) (CampaignCommitment, bool) {
			return CampaignCommitment{ID: "cm-1", TS: r.clock.Now(), AutoMerge: on}, true
		}
		var got struct {
			AutoMerge bool `json:"auto_merge"`
		}
		if err := json.Unmarshal(r.rawGet(c.ID)["commitment"], &got); err != nil {
			t.Fatal(err)
		}
		if got.AutoMerge != on {
			t.Errorf("commitment auto_merge = %v, want %v", got.AutoMerge, on)
		}
	}
}
