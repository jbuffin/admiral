// The color each of another station's fleets is painted with, as listing the stations reports it.
package auth_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

type paintView struct {
	Key        string `json:"key"`
	Color      string `json:"color"`
	Ink        string `json:"ink"`
	ColorIndex *int   `json:"color_index"`
	CanLaunch  *bool  `json:"can_launch"`
}

func (v paintView) String() string {
	index := "absent"
	if v.ColorIndex != nil {
		index = strconv.Itoa(*v.ColorIndex)
	}
	return v.Key + " color=" + v.Color + " ink=" + v.Ink + " color_index=" + index
}

// peerPaint has B answer one fleet whose paint fields are fields, as raw JSON members.
func peerPaint(t *testing.T, p *statusRig, fields string) {
	t.Helper()
	var fleet map[string]any
	if err := json.Unmarshal([]byte(`{"key":"work","name":"Work Fleet"`+fields+`}`), &fleet); err != nil {
		t.Fatal(err)
	}
	p.peer.change(func(f *fakePeer) {
		f.summary = map[string]any{"version": "0.42.0", "ships": 3, "fleets": []any{fleet}}
	})
}

func listedPaint(t *testing.T, g *rig) paintView {
	t.Helper()
	rec := g.local("GET", "/api/stations", "")
	var got struct {
		Stations []struct {
			Fleets []paintView `json:"fleets"`
		} `json:"stations"`
	}
	if rec.Code != 200 || json.Unmarshal(rec.Body.Bytes(), &got) != nil || len(got.Stations) != 1 || len(got.Stations[0].Fleets) != 1 {
		t.Fatalf("GET /api/stations: %d %s, want B with its one fleet", rec.Code, rec.Body)
	}
	return got.Stations[0].Fleets[0]
}

func TestStationListPaintsAnotherStationsFleetsAsThatStationDoes(t *testing.T) {
	for name, c := range map[string]struct{ sent, want string }{
		"a palette color":     {`,"color":"#1a2B3c","ink":"#FFFFFF","color_index":0`, "work color=#1a2B3c ink=#FFFFFF color_index=0"},
		"a counter past five": {`,"color":"#101010","ink":"#ffffff","color_index":7`, "work color=#101010 ink=#ffffff color_index=7"},
		"a custom color":      {`,"color":"#101010","ink":"#ffffff"`, "work color=#101010 ink=#ffffff color_index=absent"},
		"a color that is no hex": {`,"color":"red;background:url(x)","ink":"#ffffff","color_index":1`,
			"work color= ink=#ffffff color_index=1"},
		"a short hex ink":    {`,"color":"#101010","ink":"#fff"`, "work color=#101010 ink= color_index=absent"},
		"a negative counter": {`,"color":"#101010","color_index":-1`, "work color=#101010 ink= color_index=absent"},
		"an absurd counter":  {`,"color":"#101010","color_index":1000000000000`, "work color=#101010 ink= color_index=absent"},
		"a broken counter":   {`,"color":"#101010","color_index":1.5`, "work color=#101010 ink= color_index=absent"},
		"a worded counter":   {`,"color":"#101010","color_index":"2"`, "work color=#101010 ink= color_index=absent"},
		"a numbered color":   {`,"color":7,"ink":"#ffffff"`, "work color= ink=#ffffff color_index=absent"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newStatusRig(t)
			peerPaint(t, p, c.sent)
			if got := listedPaint(t, p.rig).String(); got != c.want {
				t.Errorf("listed %s, want %s", got, c.want)
			}
			p.restartUnreachable()
			if got := listedPaint(t, p.rig).String(); got != c.want {
				t.Errorf("offline after a restart it lists %s, want %s", got, c.want)
			}
		})
	}
}

func TestStationListDoesNotSaveAnUnchangedColourAgain(t *testing.T) {
	p := newStatusRig(t)
	peerPaint(t, p, `,"color":"#101010","ink":"#ffffff","color_index":2`)
	const want = "work color=#101010 ink=#ffffff color_index=2"
	if got := listedPaint(t, p.rig).String(); got != want {
		t.Fatalf("listed %s, want %s", got, want)
	}
	store := filepath.Join(p.home, "stations.json")
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	listedPaint(t, p.rig)
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Errorf("the same answer wrote the stations file again (%v)", err)
	}
}

// launchFlag is the listed can_launch of B's one fleet: "true", "false" or "absent".
func launchFlag(t *testing.T, g *rig) string {
	t.Helper()
	if v := listedPaint(t, g).CanLaunch; v != nil {
		return strconv.FormatBool(*v)
	}
	return "absent"
}

func TestStationListCarriesWhetherEachFleetCanLaunch(t *testing.T) {
	for name, c := range map[string]struct{ sent, want string }{
		"it can":           {`,"can_launch":true`, "true"},
		"it cannot":        {`,"can_launch":false`, "false"},
		"an older station": {``, "absent"},
		"a worded flag":    {`,"can_launch":"false"`, "absent"},
		"a numbered flag":  {`,"can_launch":0`, "absent"},
		"a null flag":      {`,"can_launch":null`, "absent"},
	} {
		t.Run(name, func(t *testing.T) {
			p := newStatusRig(t)
			peerPaint(t, p, c.sent)
			if got := launchFlag(t, p.rig); got != c.want {
				t.Errorf("listed can_launch %s, want %s", got, c.want)
			}
			p.restartUnreachable()
			if got := launchFlag(t, p.rig); got != c.want {
				t.Errorf("offline after a restart it lists can_launch %s, want %s", got, c.want)
			}
		})
	}
}

func TestStationListSavesAChangedLaunchFlagAtOnceAndAnUnchangedOneNotAgain(t *testing.T) {
	p := newStatusRig(t)
	peerPaint(t, p, `,"can_launch":true`)
	if got := launchFlag(t, p.rig); got != "true" {
		t.Fatalf("listed can_launch %s, want true", got)
	}
	store := filepath.Join(p.home, "stations.json")
	saved, err := os.ReadFile(store)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(store); err != nil {
		t.Fatal(err)
	}
	launchFlag(t, p.rig)
	if _, err := os.Stat(store); !os.IsNotExist(err) {
		t.Errorf("the same answer wrote the stations file again (%v)", err)
	}
	if err := os.WriteFile(store, saved, 0o600); err != nil {
		t.Fatal(err)
	}
	// The clock has not moved, so only the change itself can make this a write.
	peerPaint(t, p, `,"can_launch":false`)
	launchFlag(t, p.rig)
	p.restartUnreachable()
	if got := launchFlag(t, p.rig); got != "false" {
		t.Errorf("offline after a restart it lists can_launch %s, want the changed false", got)
	}
}

func TestStationWhoseSummaryFailsListsNoLaunchFlag(t *testing.T) {
	p := newStatusRig(t)
	peerPaint(t, p, `,"can_launch":false`)
	if got := launchFlag(t, p.rig); got != "false" {
		t.Fatalf("listed can_launch %s, want false", got)
	}
	p.peer.change(func(f *fakePeer) { f.summary = nil })
	if got := launchFlag(t, p.rig); got != "absent" {
		t.Errorf("online with no summary it lists can_launch %s, want absent: the stored flag may be old", got)
	}
	p.restartUnreachable()
	if got := launchFlag(t, p.rig); got != "false" {
		t.Errorf("offline it lists can_launch %s, want the stored false", got)
	}
}
