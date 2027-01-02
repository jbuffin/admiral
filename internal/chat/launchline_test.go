package chat

import (
	"encoding/json"
	"testing"

	"github.com/jbuffin/admiral/internal/chatlog"
	"github.com/jbuffin/admiral/internal/ships"
)

type launchLineView struct {
	Ship          string `json:"ship"`
	Name          string `json:"name"`
	Title         string `json:"title"`
	FirstLaunched string `json:"first_launched"`
	Fleet         string `json:"fleet"`
	Kind          string `json:"kind"`
	Reason        string `json:"reason"`
	Text          string `json:"text"`
	Station       string `json:"station"`
}

func launchLinesIn(t *testing.T, r *briefRig, fleet string) []launchLineView {
	t.Helper()
	got, err := r.history().Recent(fleet, 500)
	if err != nil {
		t.Fatal(err)
	}
	var out []launchLineView
	for _, e := range got {
		if e.Kind != chatlog.KindLaunchLine {
			continue
		}
		var v launchLineView
		if err := json.Unmarshal(e.Card, &v); err != nil {
			t.Fatalf("card %s: %v", e.Card, err)
		}
		out = append(out, v)
	}
	return out
}

func TestALaunchLineCarriesTheShipItsKindTheReasonAndTheLaunchText(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	line := ships.LaunchLine{Ship: "calm-otter", Name: "Calm Otter", FirstLaunched: "2026-11-17T10:00:00Z", Kind: "quick_ship", Reason: "to read the AWS logs", Text: "Read the logs and fix the 500.", Station: thereStation}
	if err := r.PostLaunchLine("work", line); err != nil {
		t.Fatalf("PostLaunchLine = %v", err)
	}
	got := launchLinesIn(t, r, "work")
	if len(got) != 1 {
		t.Fatalf("%d launch lines in the work chat, want 1", len(got))
	}
	want := launchLineView{Ship: "calm-otter", Name: "Calm Otter", FirstLaunched: "2026-11-17T10:00:00Z", Fleet: "work", Kind: "quick_ship", Reason: "to read the AWS logs", Text: "Read the logs and fix the 500.", Station: thereStation}
	if got[0] != want {
		t.Errorf("launch line = %+v, want %+v", got[0], want)
	}
}

func TestALaunchLinePostsInItsOwnFleetAndNoOther(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	if err := r.PostLaunchLine("work", ships.LaunchLine{Ship: "calm-otter", Kind: "scout", Reason: "to look", Text: "look"}); err != nil {
		t.Fatalf("PostLaunchLine = %v", err)
	}
	if got := launchLinesIn(t, r, "work"); len(got) != 1 {
		t.Errorf("the work chat holds %d launch lines, want the one it was given", len(got))
	}
	if got := launchLinesIn(t, r, "home"); len(got) != 0 {
		t.Errorf("the home chat holds %+v, want none", got)
	}
}

func TestAStallLineIsOneLineOfItsFleetsChat(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	line := ships.StallLine{Ship: "calm-otter", Name: "Calm Otter", Text: "Calm Otter stalled and needs the engineer."}
	if err := r.PostStallLine("work", line); err != nil {
		t.Fatalf("PostStallLine = %v", err)
	}
	got, err := r.history().Recent("work", 500)
	if err != nil || len(got) != 1 || got[0].Kind != chatlog.KindStall || got[0].Text != line.Text {
		t.Errorf("work chat = %+v, %v, want the stall line", got, err)
	}
	if other, err := r.history().Recent("home", 500); err != nil || len(other) != 0 {
		t.Errorf("home chat = %+v, %v, want nothing", other, err)
	}
}

func rawLaunchLine(t *testing.T, r *briefRig, fleet string) map[string]any {
	t.Helper()
	got, err := r.history().Recent(fleet, 500)
	if err != nil || len(got) != 1 {
		t.Fatalf("chat = %v, %v, want one entry", got, err)
	}
	var m map[string]any
	if err := json.Unmarshal(got[0].Card, &m); err != nil {
		t.Fatal(err)
	}
	return m
}

func TestALaunchLineCarriesTheShipsTitleBesideItsName(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	line := ships.LaunchLine{Ship: "calm-otter", Name: "Calm Otter", Title: "Fix the login redirect", FirstLaunched: "2026-11-17T10:00:00Z", Kind: "scout", Reason: "to look", Text: "look"}
	if err := r.PostLaunchLine("work", line); err != nil {
		t.Fatal(err)
	}
	if m := rawLaunchLine(t, r, "work"); m["name"] != "Calm Otter" || m["title"] != "Fix the login redirect" {
		t.Errorf("launch line = %v, want name Calm Otter and title Fix the login redirect", m)
	}
}

func TestALaunchLineForALocalShipWithNoTitleHasNoTitleOrStationKey(t *testing.T) {
	t.Parallel()
	r := newBriefRig(t)
	line := ships.LaunchLine{Ship: "calm-otter", Name: "Calm Otter", FirstLaunched: "2026-11-17T10:00:00Z", Kind: "scout", Reason: "to look", Text: "look"}
	if err := r.PostLaunchLine("work", line); err != nil {
		t.Fatal(err)
	}
	if m := rawLaunchLine(t, r, "work"); m["name"] != "Calm Otter" {
		t.Fatalf("launch line = %v, want name Calm Otter", m)
	} else if _, has := m["title"]; has {
		t.Errorf("launch line = %v, want no title key", m)
	} else if _, has := m["station"]; has {
		t.Errorf("launch line = %v, want no station key", m)
	}
}
