package auth_test

import (
	"context"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
)

func TestStationGroupARemovalOutlivesTheStationThatMadeIt(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d")
	g.offlineDuring([]string{"a"}, func() {
		g.remove("b", "c")
		g.later("b")
		g.remove("b", "b")
	})

	g.later("d")

	g.wantListed("a", "once d has passed the removal on", "d")
}

func TestStationGroupAStationLeavingSendsWhatItHasQueuedFirst(t *testing.T) {
	g := joinedGroup(t, "a", "b")
	g.join("d", alice)
	g.mustAdd("b", "d")

	// d cannot answer first and cut the sending to a short.
	g.offlineDuring([]string{"d"}, func() { g.remove("b", "b") })

	g.wantListed("a", "after b left", "d")
}

func TestStationGroupALeaveAsksEveryMemberAtOnce(t *testing.T) {
	g := joinedGroup(t, "a", "b", "c", "d", "e")
	arrived, release := make(chan struct{}, 3), make(chan struct{})
	t.Cleanup(func() { close(release) })
	var givenUp atomic.Int32
	for _, k := range []string{"a", "b", "c", "d"} {
		g.set(k, func(m *member) {
			h := m.h
			m.h = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if strings.HasSuffix(r.URL.Path, leavePath) {
					if k != "d" {
						context.AfterFunc(r.Context(), func() { givenUp.Add(1) })
						arrived <- struct{}{}
						<-release
					} else {
						for range 3 {
							<-arrived
						}
						if n := givenUp.Load(); n != 0 {
							t.Errorf("d was asked after %d members had been given up on", n)
						}
					}
				}
				h.ServeHTTP(w, r)
			})
		})
	}

	g.remove("e", "e")

	g.wantListed("e", "after leaving")
}
