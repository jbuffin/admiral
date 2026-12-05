// The colour each of another station's fleets is painted with, as listing the stations reports it.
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
		"a palette colour":    {`,"color":"#1a2B3c","ink":"#FFFFFF","color_index":0`, "work color=#1a2B3c ink=#FFFFFF color_index=0"},
		"a counter past five": {`,"color":"#101010","ink":"#ffffff","color_index":7`, "work color=#101010 ink=#ffffff color_index=7"},
		"a custom colour":     {`,"color":"#101010","ink":"#ffffff"`, "work color=#101010 ink=#ffffff color_index=absent"},
		"a colour that is no hex": {`,"color":"red;background:url(x)","ink":"#ffffff","color_index":1`,
			"work color= ink=#ffffff color_index=1"},
		"a short hex ink":    {`,"color":"#101010","ink":"#fff"`, "work color=#101010 ink= color_index=absent"},
		"a negative counter": {`,"color":"#101010","color_index":-1`, "work color=#101010 ink= color_index=absent"},
		"an absurd counter":  {`,"color":"#101010","color_index":1000000000000`, "work color=#101010 ink= color_index=absent"},
		"a broken counter":   {`,"color":"#101010","color_index":1.5`, "work color=#101010 ink= color_index=absent"},
		"a worded counter":   {`,"color":"#101010","color_index":"2"`, "work color=#101010 ink= color_index=absent"},
		"a numbered colour":  {`,"color":7,"ink":"#ffffff"`, "work color= ink=#ffffff color_index=absent"},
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
