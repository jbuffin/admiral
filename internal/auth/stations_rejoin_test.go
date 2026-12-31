package auth_test

import (
	"net/http"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/jbuffin/admiral/internal/auth"
)

func TestStationGroupAStationNeverToldOfItsRemovalJoinsAsAFreshOne(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	c := g.hooks("c")
	g.members["c"].extra = append(g.members["c"].extra, auth.WithDefaultName(func() string { return "c-computer" }))
	g.open("c")
	g.link("a", ref("a", "work"), ref("c", "work"))
	g.link("a", ref("a", "home"), ref("b", "home"), ref("c", "home"))
	g.setHome("a", "b")
	g.settle()
	g.offlineDuring([]string{"c"}, func() {
		g.remove("a", "c")
		g.later("a")
		g.launchedOn("c", "b") // c's own set, newer than the group's
	})

	g.mustAdd("a", "c")
	g.settle()

	g.wantSameGroup("once added again", []string{"a", "b", "c"}, "a", "b", "c")
	g.wantLinks("once added again", []string{"a", "b", "c"}, []fleetRef{ref("a", "home"), ref("b", "home")})
	g.wantRecent("once added again", []string{"a", "b", "c"})
	if got := g.names("c")["self"]; got != "c-computer" {
		t.Errorf("station c is named %q, want its computer's name", got)
	}
	g.wantNoRemovalLine("c", "once added again")
	if !slices.Contains(c.after, id("a")) || !slices.Contains(c.after, id("b")) {
		t.Errorf("station c cleaned up after %v, want a and b", c.after)
	}
}

func TestStationGroupAStationStoppedWhileClearingIsClearedBeforeItJoinsAgain(t *testing.T) {
	for _, file := range removalFiles {
		t.Run(file, func(t *testing.T) {
			g := joinedGroup(t, "a", "b", "c")
			g.link("a", ref("a", "work"), ref("c", "work"))
			g.setHome("a", "c")
			g.settle()
			g.offlineDuring([]string{"c"}, func() {
				g.remove("a", "c")
				g.later("a")
				g.launchedOn("c", "b") // c's own set, newer than the group's
			})
			g.ping("c")
			restore := failWrites(t, filepath.Join(g.members["c"].home, file))
			g.later("c")
			restore()

			g.mustAdd("a", "c")
			g.settle()

			g.wantSameGroup("once added again", []string{"a", "b", "c"}, "a", "b", "c")
			g.wantLinks("once added again", []string{"a", "b", "c"})
			g.wantRecent("once added again", []string{"a", "b", "c"})
			if home, _ := g.mirror("c"); home != "" {
				t.Errorf("station c has home station %q, want none", home)
			}
			g.wantNoRemovalLine("c", "once added again")
		})
	}
}

func TestStationGroupNothingPairsWithAStationThatIsLeaving(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c")
	asked, release := make(chan struct{}, 2), make(chan struct{})
	for _, k := range []string{"a", "b"} {
		g.set(k, func(m *member) {
			h := m.h
			m.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, leavePath) {
					asked <- struct{}{}
					<-release
				}
				h.ServeHTTP(w, r)
			})
		})
	}
	left := make(chan int)
	go func() { left <- g.local("c", "DELETE", "/api/stations/"+id("c")).Code }()
	<-asked

	rec := g.addStation("a", "c", g.code("c"))
	close(release)

	if code := <-left; code != http.StatusNoContent {
		t.Fatalf("station c leaves: %d, want 204", code)
	}
	if rec.Code != http.StatusConflict || !strings.Contains(rec.Body.String(), "this station is leaving its group") {
		t.Errorf("a adds c while it leaves: %d %s, want 409 saying it is leaving", rec.Code, rec.Body)
	}
	g.wantListed("c", "after leaving")
}

func TestStationGroupAFailedAddSaysToAddItAgain(t *testing.T) {
	for name, fail := range map[string]func(t *testing.T, g *group){
		"the answer is lost": func(_ *testing.T, g *group) {
			g.set("b", func(m *member) {
				h := m.h
				m.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					h.ServeHTTP(w, r)
					if r.URL.Path == "/api/v1/stations/pair" {
						panic(http.ErrAbortHandler)
					}
				})
			})
		},
		"nothing is saved here": func(t *testing.T, g *group) {
			t.Cleanup(failWrites(t, filepath.Join(g.members["a"].home, "stations.json")))
		},
	} {
		t.Run(name, func(t *testing.T) {
			g := newGroup(t, "a")
			g.join("b", alice)
			code := g.code("b")
			fail(t, g)

			rec := g.addStation("a", "b", code)

			said := rec.Body.String()
			if rec.Code/100 == 2 || !strings.Contains(said, "add it again, and if that fails run `admiral stations leave` there") || strings.Contains(said, "stations remove") {
				t.Errorf("the failed add answered %d %s, want it to say to add again, then leave", rec.Code, said)
			}
		})
	}
}
