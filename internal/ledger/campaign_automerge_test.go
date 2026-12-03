// Auto-merge on a campaign commitment, as the ledger records and folds it.
package ledger

import "testing"

func addCampaign(t *testing.T, l *Ledger, autoMerge bool) Commitment {
	t.Helper()
	c, _, err := l.AddCampaignCommitment("work", Commitment{Text: "work on acme/widgets#20", Trigger: Trigger{Kind: TriggerCampaign, Subject: "camp-1"}, Action: ActionWork, Harness: "claude", AutoMerge: autoMerge}, "admiralbot")
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func wantAutoMerge(t *testing.T, l *Ledger, when string, on bool) {
	t.Helper()
	open, err := l.Commitments("work")
	if err != nil || len(open) != 1 {
		t.Fatalf("%s: open commitments = %+v, %v; want the one", when, open, err)
	}
	if open[0].AutoMerge != on {
		t.Errorf("%s: auto-merge = %v, want %v", when, open[0].AutoMerge, on)
	}
}

func TestAutoMergeOnACampaignCommitmentIsRecordedWhenAskedFor(t *testing.T) {
	l, home := newLedger(t)
	if c := addCampaign(t, l, true); !c.AutoMerge {
		t.Errorf("the added commitment = %+v, want auto-merge on", c)
	}
	wantAutoMerge(t, New(home, l.now), "reread from the log", true)
}

func TestAutoMergeOnACampaignCommitmentIsOffUntilTurnedOnAndCanBeTurnedOff(t *testing.T) {
	l, home := newLedger(t)
	c := addCampaign(t, l, false)
	wantAutoMerge(t, l, "added without asking", false)

	if err := l.SetCommitmentAutoMerge("work", c.ID, true, "admiralbot"); err != nil {
		t.Fatal(err)
	}
	wantAutoMerge(t, New(home, l.now), "turned on", true)

	if err := l.SetCommitmentAutoMerge("work", c.ID, false, ""); err != nil {
		t.Fatal(err)
	}
	wantAutoMerge(t, New(home, l.now), "turned off", false)
}

func TestAutoMergeCannotBeSetOnlyOnAnOpenCampaignCommitment(t *testing.T) {
	l, _ := newLedger(t)
	c := addCampaign(t, l, false)
	if err := l.Done("work", c.ID, ""); err != nil {
		t.Fatal(err)
	}
	reminder, err := l.AddCommitment("work", Commitment{Text: "look again", Trigger: Trigger{Kind: TriggerNone}, Action: ActionRemind}, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{c.ID, "000000000000", reminder.ID} {
		if err := l.SetCommitmentAutoMerge("work", id, true, ""); err == nil {
			t.Errorf("turning auto-merge on for %s succeeded, want an error", id)
		}
	}
}
