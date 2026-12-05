package ships

// Only issues are claimed across the group.

import "testing"

func TestAPullRequestAnotherStationsShipHasIsNotAGroupClaim(t *testing.T) {
	f := claimRig(t)
	peerClaim(f.s, "https://github.com/acme/api/pull/7")
	if got := f.s.GroupClaims(); len(got) != 0 {
		t.Errorf("GroupClaims = %+v, want none: pull requests stay local", got)
	}
}
