package cli

// `admiral stations remove` and `leave` say what will happen and ask first.

import (
	"net/http"
	"strings"
	"testing"
)

func wantOneDelete(t *testing.T, f *fakeStations, id string) {
	t.Helper()
	if m := f.changes(); len(m) != 1 || m[0].Method != http.MethodDelete || m[0].Path != "/api/stations/"+id {
		t.Errorf("sent %+v, want one DELETE of %s", m, id)
	}
}

func TestStationsRemoveSaysWhatStopsShowingBeforeItRemoves(t *testing.T) {
	for name, c := range map[string]struct{ removal, want string }{
		"ships heard of": {
			`{"name":"Mac Studio","ships":12,"moored":3,"keeps_running_on":"MacBook Pro","known":"last_known"}`,
			"12 ships, 3 moored, stop showing here; they keep running on MacBook Pro",
		},
		"never heard from": {
			`{"name":"Mac Studio","ships":0,"moored":0,"keeps_running_on":"MacBook Pro","known":"none"}`,
			"Its ships stop showing here; they keep running on MacBook Pro",
		},
	} {
		t.Run(name, func(t *testing.T) {
			f := startStationsFake(t)
			f.removal = c.removal
			out, errOut, err := runStationsBoth("y\n", "remove", "Mac Studio", "--port", f.port)
			if err != nil {
				t.Fatal(err)
			}
			if all := errOut + out; !strings.Contains(all, c.want) {
				t.Errorf("output %q lacks %q", all, c.want)
			}
			if strings.Contains(out, "still lists") {
				t.Errorf("output %q says the other station still lists this one", out)
			}
			wantOneDelete(t, f, studioID)
		})
	}
}

func TestStationsRemoveAndLeaveDoNothingUnlessAnsweredYes(t *testing.T) {
	for _, command := range []struct {
		args []string
		id   string
	}{{[]string{"remove", "Mac Studio"}, studioID}, {[]string{"leave"}, selfID}} {
		for _, stdin := range []string{"", "\n", "n\n", "y\n"} {
			f := startStationsFake(t)
			_, _, err := runStationsBoth(stdin, append(command.args, "--port", f.port)...)
			if stdin == "y\n" {
				if err != nil {
					t.Errorf("%v answered %q: %v", command.args, stdin, err)
				}
				wantOneDelete(t, f, command.id)
			} else if m := f.changes(); len(m) != 0 || isUsage(err) {
				t.Errorf("%v answered %q: sent %+v, err %v, want nothing sent and no usage error", command.args, stdin, m, err)
			}
		}
	}
}

func TestStationsLeaveWithYesAsksNothing(t *testing.T) {
	f := startStationsFake(t)
	if _, err := runStations("", "leave", "--yes", "--port", f.port); err != nil {
		t.Fatal(err)
	}
	wantOneDelete(t, f, selfID)
}

func TestStationsRemoveKeepsAnotherStationsNameHarmless(t *testing.T) {
	f := startStationsFake(t)
	f.removal = `{"name":"Mac\u202e\u001b[2J Studio","ships":2,"moored":0,"keeps_running_on":"Mac\u200bBook\u009b\u2066 Pro","known":"live"}`
	out, errOut, err := runStationsBoth("y\n", "remove", studioID, "--port", f.port)
	if err != nil {
		t.Fatal(err)
	}
	if all := errOut + out; !strings.Contains(all, "keep running on") || strings.ContainsAny(all, "\u202e\u001b\u200b\u009b\u2066") {
		t.Errorf("output %q must say where the ships keep running, without control or format characters", all)
	}
}
