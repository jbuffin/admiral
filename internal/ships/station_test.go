package ships

// Every ship served names the station it is on.

import (
	"context"
	"encoding/json"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jbuffin/admiral/internal/server"
)

func TestALiveShipNamesItsStation(t *testing.T) {
	t.Parallel()
	s, _ := tailService(t)
	s.StationID = "0123456789abcdef0123456789abcdef"
	if ships := wireShips(t, s); len(ships) != 1 || ships[0]["station"] != s.StationID {
		t.Errorf("a live ship was served as %v, want station %s", ships, s.StationID)
	}
}

func TestEveryServedShipNamesItsStation(t *testing.T) {
	t.Parallel()
	const stationID = "0123456789abcdef0123456789abcdef"
	for _, c := range []struct{ name, id string }{{"with a station identity", stationID}, {"with none", ""}} {
		t.Run(c.name, func(t *testing.T) {
			f := mooredService(t, nil)
			f.s.StationID = c.id
			f.moor(t, "Saltpaw", "work", prSeven)
			f.moor(t, "Dory", "home", prSeven)
			check := func(from string, raw []byte) {
				t.Helper()
				var got struct {
					Ships []map[string]any
				}
				if err := json.Unmarshal(raw, &got); err != nil || len(got.Ships) != 2 {
					t.Fatalf("%s: %v %s", from, err, raw)
				}
				for _, sh := range got.Ships {
					id, has := sh["station"]
					if c.id == "" && has || c.id != "" && id != c.id {
						t.Errorf("%s: %v has station %v (present %v), want %q", from, sh["session"], id, has, c.id)
					}
				}
			}

			rec := httptest.NewRecorder()
			f.mux.ServeHTTP(rec, httptest.NewRequest("GET", "/api/ships", nil))
			check("GET /api/ships", rec.Body.Bytes())

			srv := httptest.NewServer((&server.Server{Hub: f.s.Hub, Modules: []server.Module{f.s}}).Handler())
			defer srv.Close()
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			conn, _, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(srv.URL, "http")+"/ws", nil)
			if err != nil {
				t.Fatal(err)
			}
			defer conn.CloseNow()
			conn.SetReadLimit(-1)
			for {
				_, data, err := conn.Read(ctx)
				if err != nil {
					t.Fatalf("no ships message: %v", err)
				}
				if strings.Contains(string(data), `"type":"ships"`) {
					check("the ships socket", data)
					return
				}
			}
		})
	}
}
